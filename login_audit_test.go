package main

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oschwald/geoip2-golang/v2"
)

func TestLoginAuditVerifiedAndRejected(t *testing.T) {
	s, h := newTestServer(t)
	const ip = "8.8.8.8"
	const ua = "Browser/Private-Test-Value"
	proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "127.0.0.1:8080"
		r.Header.Set("X-Real-IP", ip)
		r.Header.Set("User-Agent", ua)
		h.ServeHTTP(w, r)
	})
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	proof, browser := solveAltcha(t, proxy, "login", fp)
	submit := func(want int, password string) *httptest.ResponseRecorder {
		t.Helper()
		envelope, cookie := sealPassword(t, proxy, "POST", loginURL, map[string]any{
			"username": "admin@example.test", "password": password, "fingerprints": fp, "altcha": encodeAltcha(t, proof),
		}, browser)
		rec, _ := requestJSON(t, proxy, "POST", loginURL, envelope, cookie, nil)
		if rec.Code != want {
			t.Fatalf("login: got %d, want %d", rec.Code, want)
		}
		return rec
	}
	// Increase the risk after issuance. We must retain the original cost,
	// not the new minimum and not a tampered value from the browser.
	s.risk.failed(riskSignals{ip: s.risk.digest("ip", ip)}, s.now(), failureStep)
	proof.Challenge.Parameters.Cost = 999999
	submit(400, "AdminPass123")
	if len(s.audit.entries) != 1 || s.audit.entries[0].AltchaCost != highCost || s.audit.entries[0].Verification != "REJECTED" {
		t.Fatal("untrusted challenge cost recorded")
	}
	proof, browser = solveAltcha(t, proxy, "login", fp)
	submit(401, "bad-password")
	proof, browser = solveAltcha(t, proxy, "login", fp)
	rec := submit(200, "AdminPass123")
	if len(s.audit.entries) != 3 {
		t.Fatalf("got %d entries", len(s.audit.entries))
	}
	wrong, ok := s.audit.entries[1], s.audit.entries[2]
	if ok.Result != "SUCCESS" || wrong.Result != "INVALID_CREDENTIALS" || ok.Verification != "VERIFIED" ||
		ok.AltchaCost != 15000 || wrong.AltchaCost != 15000 || ok.Username != "admin" || wrong.UserID != 1 || ok.UserID != 1 ||
		ok.IP != ip || ok.Location != "美国" || ok.OccurredAt.IsZero() || ok.BrowserFingerprint != wrong.BrowserFingerprint ||
		!validToken(ok.BrowserFingerprint) || ok.BrowserFingerprint == fp.Browser {
		t.Fatalf("incorrect audit metadata: %+v / %+v", wrong, ok)
	}
	raw, err := os.ReadFile(s.audit.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{fp.Browser, fp.Device, ua, "bad-password", "AdminPass123", "admin@example.test",
		browser.Value, encodeAltcha(t, proof), rec.Result().Cookies()[0].Value, s.state.Users[1].PasswordHash} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("sensitive input appeared in login history")
		}
	}
	reopened := reopenStore(t, s)
	r := httptest.NewRequest("POST", loginURL, nil)
	r.Header.Set("User-Agent", ua)
	if len(reopened.audit.entries) != 3 || reopened.audit.attempt(r, fp).BrowserFingerprint != ok.BrowserFingerprint ||
		len(reopened.risk.devices) != 0 {
		t.Fatal("restart changed the audit digest or restored device trust")
	}
	r.Header.Set("User-Agent", "new browser")
	if reopened.audit.attempt(r, fp).BrowserFingerprint == ok.BrowserFingerprint {
		t.Fatal("user agent not bound to browser digest")
	}
}

func TestLoginAuditExemptionAndMissingFingerprint(t *testing.T) {
	s, h := newTestServer(t)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	cookie, _ := trustedDevice(t, s, fp, 1)
	data := map[string]any{"username": "admin", "password": "AdminPass123", "fingerprints": fp}
	rec, _ := requestPassword(t, h, "POST", loginURL, data, cookie, nil)
	if rec.Code != 200 || len(s.audit.entries) != 1 {
		t.Fatal("missing exempt login")
	}
	e := s.audit.entries[0]
	if e.AltchaCost != 0 || e.Verification != "EXEMPT" || e.Result != "SUCCESS" {
		t.Fatal("incorrect exemption")
	}
	if code := login(t, h, "unknown@example.test", "wrong"); code != 401 {
		t.Fatalf("unknown account returned %d", code)
	}
	e = s.audit.entries[1]
	if e.UserID != 0 || e.Username != "" || e.BrowserFingerprint != "" || e.AltchaCost != highCost || e.Verification != "VERIFIED" {
		t.Fatal("unexpected identity or verification metadata")
	}
	requestJSON(t, h, "POST", loginURL, data, nil, nil)
	requestJSON(t, h, "POST", loginURL, data, nil, map[string]string{"Origin": "https://invalid.example.test"})
	if len(s.audit.entries) != 2 {
		t.Fatal("unauthenticated plaintext polluted login history")
	}
	s.audit.path = filepath.Join(t.TempDir(), "missing", "history.json")
	if rec, _ := requestLogin(t, h, "admin", "AdminPass123"); rec.Code != 503 || len(rec.Result().Cookies()) != 0 ||
		len(s.sessions) != 1 || len(s.audit.entries) != 2 {
		t.Fatal("failed audit write must not grant a session")
	}
}

func TestLoginLocationAndProxyTrust(t *testing.T) {
	var a loginAudit
	for raw, want := range map[string]string{"::1": "本机", "10.1.2.3": "内网", "fc00::1": "内网", "fe80::1": "内网",
		"8.8.8.8": "美国", "2001:4860:4860::8888": "美国", "invalid": "未知"} {
		ip, _ := netip.ParseAddr(raw)
		if got := a.location(ip); got != want {
			t.Errorf("location(%s)=%s want %s", raw, got, want)
		}
	}
	r := httptest.NewRequest("POST", loginURL, nil)
	r.RemoteAddr = "10.10.0.1:8080"
	r.Header.Set("X-Real-IP", "8.8.8.8")
	r.Header.Set("X-Forwarded-For", "1.1.1.1")
	if got := a.attempt(r, fingerprints{Browser: "invalid"}); got.IP != "10.10.0.1" || got.Location != "内网" || got.BrowserFingerprint != "" {
		t.Fatal("untrusted source overrode address or malformed fingerprint accepted")
	}
	city := &geoip2.City{}
	city.Country.Names = geoip2.Names{English: "China", SimplifiedChinese: "中国"}
	city.Subdivisions = []geoip2.CitySubdivision{{Names: geoip2.Names{SimplifiedChinese: "广东"}}}
	city.City.Names.English = "Guangzhou"
	if got := cityName(city); got != "中国 · 广东 · Guangzhou" {
		t.Fatalf("city = %q", got)
	}
	if err := a.openCityDB(filepath.Join(t.TempDir(), "missing.mmdb")); err == nil {
		t.Fatal("invalid city database ignored")
	}
}

func TestLoginFileHistoryBound(t *testing.T) {
	var a loginAudit
	a.path = filepath.Join(t.TempDir(), "history.json")
	a.entries = make([]loginLog, maxFileLoginLogs)
	for i := range a.entries {
		a.entries[i].ID = int64(i) + 1
	}
	if err := a.appendFile(loginLog{Result: "SUCCESS"}); err != nil {
		t.Fatal(err)
	}
	if len(a.entries) != maxFileLoginLogs || a.entries[0].ID != 2 || a.entries[maxFileLoginLogs-1].ID != maxFileLoginLogs+1 {
		t.Fatal("bounded history lost sequence or failed to evict oldest entry")
	}
}
