package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRiskSignalsTrustOnlyLocalProxyAndEncryptedDigests(t *testing.T) {
	p := newLoginRisk()
	r := httptest.NewRequest("POST", loginURL, nil)
	r.RemoteAddr = "127.0.0.1:52831"
	r.Header.Set("X-Real-IP", "203.0.113.7")
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	r.Header.Set("X-IdP-Browser", randomToken())
	r.Header.Set("X-IdP-Device", randomToken())
	c := p.signals(r, fingerprints{Browser: "bad", Device: "bad"})
	if c.ip != p.digest("ip", "203.0.113.7") || c.browser != "" || c.device != "" {
		t.Fatal("expected only the address passed by the loopback proxy")
	}
	r.RemoteAddr = "192.0.2.5:1234"
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	c = p.signals(r, fp)
	if c.ip != p.digest("ip", "192.0.2.5") || c.browser == "" || c.device == "" ||
		c.browser == fp.Browser || c.device == fp.Device || c == newLoginRisk().signals(r, fp) {
		t.Fatal("remote clients cannot override their IP and risk keys must be process-specific digests")
	}
}

func TestRiskThresholdsAndRollingWindow(t *testing.T) {
	source := riskSignals{ip: "ip", browser: "browser", device: "device"}
	for _, tc := range []struct {
		name      string
		match     riskSignals
		threshold int
	}{
		{"ip", riskSignals{ip: "ip"}, 3},
		{"browser", riskSignals{browser: "browser"}, 6},
		{"device", riskSignals{device: "device"}, 3},
		{"all", source, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			p := newLoginRisk()
			for i := 0; i <= 2*tc.threshold; i++ {
				want := highCost + i/tc.threshold*normalCost
				if got := p.policy(tc.match, now, true); got.cost != want || got.skip {
					t.Fatalf("after %d failures: %+v, want mandatory cost %d", i, got, want)
				}
				if got := p.policy(riskSignals{ip: "other"}, now, true); got.cost != highCost {
					t.Fatal("unrelated devices must not inherit failures")
				}
				if i < 2*tc.threshold {
					p.failed(source, now, 1)
					now = now.Add(time.Second)
				}
			}
			// The oldest entry has just left the window. The others remain.
			later := now.Add(failureWindow - time.Duration(2*tc.threshold)*time.Second)
			if got := p.policy(tc.match, later, true).cost; got != highCost+normalCost {
				t.Fatalf("expected a single penalty level, got %d", got)
			}
			if got := p.policy(tc.match, now.Add(failureWindow), true).cost; got != highCost {
				t.Fatal("expired failures still penalized")
			}
			p.failed(source, now.Add(failureWindow), 15)
			if len(p.failures[source.ip]) > 12 || p.policy(tc.match, now.Add(failureWindow), false).cost != 20000 {
				t.Fatal("history and maximum cost must be bounded")
			}
		})
	}
}

func TestLoginRiskBehindLoopbackProxy(t *testing.T) {
	s, h := newTestServer(t)
	proxy := func(ip string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = "127.0.0.1:52831"
			r.Header.Set("X-Real-IP", ip)
			h.ServeHTTP(w, r)
		})
	}
	a, b := proxy("203.0.113.7"), proxy("203.0.113.8")
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	proof, browser := solveAltcha(t, a, "login", fp)
	data := map[string]any{
		"username": "admin", "password": "AdminPass123", "fingerprints": fp, "altcha": encodeAltcha(t, proof),
	}
	envelope, browser := sealPassword(t, b, "POST", loginURL, data, browser)
	if _, body := requestJSON(t, b, "POST", loginURL, envelope, browser, nil); body["code"] != "INVALID_ALTCHA" {
		t.Fatal("challenge accepted from a different client IP")
	}
	// Start two attempts into the window, then cross the threshold via the
	// actual password check. Changing only the IP must preserve device risk.
	r := httptest.NewRequest("POST", loginURL, nil)
	r.RemoteAddr = "203.0.113.7:1234"
	c := s.risk.signals(r, fp)
	s.risk.failed(c, s.now(), 2)
	proof, browser = solveAltcha(t, a, "login", fp)
	data["altcha"], data["password"] = encodeAltcha(t, proof), "incorrect"
	envelope, browser = sealPassword(t, a, "POST", loginURL, data, browser)
	if rec, _ := requestJSON(t, a, "POST", loginURL, envelope, browser, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected a password failure, got %d", rec.Code)
	}
	for _, key := range []string{c.ip, c.device, c.browser} {
		if len(s.risk.failures[key]) != 3 {
			t.Fatal("password failure did not update all risk dimensions")
		}
	}
	sameIP, _ := issueAltcha(t, a, "login", fingerprints{})
	sameDevice, _ := issueAltcha(t, b, "login", fingerprints{Device: fp.Device})
	other, _ := issueAltcha(t, b, "login", fingerprints{})
	if sameIP.Parameters.Cost != 15000 || sameDevice.Parameters.Cost != 15000 || other.Parameters.Cost != 10000 {
		t.Fatal("expected elevated cost only for a matching IP or device")
	}
}

func TestExemptionProbabilityAndDeviceLifetime(t *testing.T) {
	for successes, want := range []int{0, 0, 0, 128, 128, 192, 192} {
		got := 0
		for i := range 256 {
			if skipNextLogin(successes, byte(i)) {
				got++
			}
		}
		if got != want {
			t.Fatalf("%d successes: %d/256 exemptions, want %d/256", successes, got, want)
		}
	}
	p := newLoginRisk()
	now := time.Now()
	c := riskSignals{ip: "ip", browser: "b", device: "d"}
	for i := 1; i <= 5; i++ {
		w := httptest.NewRecorder()
		p.remember(w, c, now, userAccount{ID: 1})
		if got := p.policy(c, now, true); got.skip || got.cost != highCost {
			t.Fatal("a missing or rotated cookie must not grant trust")
		}
		cookie := w.Result().Cookies()[0]
		if cookie.Name != deviceCookieName || !cookie.HttpOnly || !cookie.Secure ||
			cookie.Path != "/" || cookie.MaxAge != int(deviceLifetime.Seconds()) {
			t.Fatal("invalid device cookie")
		}
		c.cookie = p.digest("cookie", cookie.Value)
		if len(p.devices) != 1 || p.devices[c.cookie].successes != i || p.policy(c, now, true).cost != normalCost {
			t.Fatal("expected one rotated device with the same history")
		}
	}
	if policy := p.policy(c, now.Add(deviceLifetime), true); policy.skip || policy.cost != highCost {
		t.Fatal("expired device accepted")
	}
	for _, tc := range []struct {
		c    riskSignals
		user userAccount
	}{
		{riskSignals{browser: "browser"}, userAccount{ID: 1}},
		{riskSignals{device: "device"}, userAccount{ID: 1}},
		{c, userAccount{ID: 1, MustChangePassword: true}},
	} {
		w := httptest.NewRecorder()
		p.remember(w, tc.c, now, tc.user)
		if len(w.Result().Cookies()) != 0 {
			t.Fatal("partial fingerprints or an initial password granted device trust")
		}
	}
}

func TestRiskStorageLimits(t *testing.T) {
	now := time.Now()
	p := newLoginRisk()
	for i := range maxRiskKeys {
		p.failures[strconv.Itoa(i)] = []time.Time{now}
	}
	c := riskSignals{ip: "ip", device: "device", browser: "browser"}
	p.failed(c, now, 1)
	if len(p.failures) != maxRiskKeys || p.policy(c, now, true).cost != 20000 {
		t.Fatal("full risk store must cap storage and apply the highest penalty")
	}
	for i := range maxKnownDevices {
		p.devices[strconv.Itoa(i)] = knownDevice{expires: now.Add(deviceLifetime)}
	}
	w := httptest.NewRecorder()
	p.remember(w, c, now, userAccount{ID: 1})
	if len(p.devices) != maxKnownDevices || len(w.Result().Cookies()) != 0 {
		t.Fatal("full device store must stop granting trust")
	}
	if p.policy(c, now.Add(deviceLifetime), true).cost != highCost || len(p.failures)+len(p.devices) != 0 {
		t.Fatal("expired records must make space for new devices")
	}
}

// Seed a single positive draw so the HTTP tests do not depend on chance.
func trustedDevice(t *testing.T, s *idpStore, fp fingerprints, userID int64) (*http.Cookie, riskSignals) {
	t.Helper()
	cookie := &http.Cookie{Name: deviceCookieName, Value: randomToken()}
	r := httptest.NewRequest("POST", loginURL, nil)
	r.AddCookie(cookie)
	c := s.risk.signals(r, fp)
	s.risk.devices[c.cookie] = knownDevice{
		userID: userID, browser: c.browser, device: c.device, ip: c.ip,
		successes: 5, skipNext: true, expires: s.now().Add(deviceLifetime),
	}
	return cookie, c
}

func TestLoginExemptionIsSingleUseAndAccountBound(t *testing.T) {
	s, h := newTestServer(t)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	cookie, signals := trustedDevice(t, s, fp, 1)
	check := func(fp fingerprints, cookie *http.Cookie, required bool) {
		t.Helper()
		rec, body := requestPassword(t, h, "POST", policyURL, map[string]any{"fingerprints": fp}, cookie, nil)
		if rec.Code != http.StatusOK || body["data"].(map[string]any)["required"] != required {
			t.Fatalf("expected required=%v, got %d %s", required, rec.Code, rec.Body)
		}
	}
	check(fp, nil, true)
	check(fingerprints{Browser: fp.Browser, Device: randomToken()}, cookie, true)
	check(fingerprints{Browser: randomToken(), Device: fp.Device}, cookie, true)
	check(fingerprints{}, cookie, true)
	changedIP := signals
	changedIP.ip = "another-ip"
	if s.risk.policy(changedIP, s.now(), true).skip {
		t.Fatal("changed IP granted an exemption")
	}
	for range 3 {
		check(fp, cookie, false)
	}
	data := map[string]any{"username": "admin@example.test", "password": "AdminPass123", "fingerprints": fp}
	other, _ := trustedDevice(t, s, fp, 2)
	if _, body := requestPassword(t, h, "POST", loginURL, data, other, nil); body["code"] != "INVALID_ALTCHA" {
		t.Fatal("another account used the exemption")
	}
	check(fp, other, true)
	data["altcha"] = "invalid"
	if _, body := requestPassword(t, h, "POST", loginURL, data, cookie, nil); body["code"] != "INVALID_ALTCHA" {
		t.Fatal("an invalid explicit proof fell back to an exemption")
	}
	delete(data, "altcha")
	var envelopes [2]passwordEnvelope
	var browsers [2]*http.Cookie
	for i := range envelopes {
		envelopes[i], browsers[i] = sealPassword(t, h, "POST", loginURL, data, cookie)
	}
	results := make(chan string, len(envelopes))
	for i := range envelopes {
		go func() {
			_, res := sendJSON(t, h, "POST", loginURL, envelopes[i], nil, browsers[i], cookie)
			results <- res["code"].(string)
		}()
	}
	counts := map[string]int{}
	for range envelopes {
		counts[<-results]++
	}
	if counts["OK"] != 1 || counts["INVALID_ALTCHA"] != 1 {
		t.Fatalf("exemption must allow one submission, got %v", counts)
	}
	check(fp, cookie, true)
}

func TestRiskOverridesPreviouslyGrantedExemption(t *testing.T) {
	s, h := newTestServer(t)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	cookie, c := trustedDevice(t, s, fp, 1)
	for _, purpose := range []string{"login", "initial", "reset-request", "reset", "admin-reset"} {
		challenge, _ := issueAltcha(t, h, purpose, fp, cookie)
		want := highCost
		if purpose == "login" {
			want = normalCost
		}
		if challenge.Parameters.Cost != want {
			t.Fatalf("%s: cost %d, want %d", purpose, challenge.Parameters.Cost, want)
		}
	}
	for _, tc := range []struct {
		match riskSignals
		count int
	}{
		{riskSignals{ip: c.ip}, 1}, {riskSignals{device: c.device}, 1}, {riskSignals{browser: c.browser}, 6},
	} {
		s.risk.failed(tc.match, s.now(), tc.count)
		if s.risk.takeExemption(c, s.now()) != 0 {
			t.Fatal("active risk allowed a previously-granted exemption")
		}
		shiftClock(s, failureWindow)
	}
	s.revokeUserSessionsLocked(1)
	if policy := s.risk.policy(c, s.now(), true); policy.skip || policy.cost != highCost {
		t.Fatal("revocation left device trust behind")
	}
}

func TestHoneypotAndStaleChallenges(t *testing.T) {
	s, h := newTestServer(t)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	cookie, c := trustedDevice(t, s, fp, 1)
	stale, browser := solveAltcha(t, h, "login", fp, cookie)
	data := map[string]any{
		"username": "admin", "password": "AdminPass123", "website": "filled", "fingerprints": fp,
	}
	rec, body := requestPassword(t, h, "POST", loginURL, data, cookie, nil)
	if body["code"] != "INVALID_ALTCHA" || len(rec.Result().Cookies()) != 0 || len(s.passwords.account.visitors) != 0 {
		t.Fatal("honeypot must reject even an exempt login before checking the password")
	}
	if policy := s.risk.policy(c, s.now(), true); policy.skip || policy.cost != highCost+normalCost {
		t.Fatal("honeypot must revoke trust and increase cost")
	}
	delete(data, "website")
	data["altcha"] = encodeAltcha(t, stale)
	envelope, browser := sealPassword(t, h, "POST", loginURL, data, browser, cookie)
	if _, body := sendJSON(t, h, "POST", loginURL, envelope, nil, browser, cookie); body["code"] != "INVALID_ALTCHA" {
		t.Fatal("a lower-cost proof survived an increase in risk")
	}
	challenge, _ := issueAltcha(t, h, "login", fp)
	if challenge.Parameters.Cost != highCost+normalCost {
		t.Fatal("discarding the device cookie cleared risk")
	}
}
