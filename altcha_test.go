package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

const altchaURL = "/api/v1/auth/altcha-challenge"
const policyURL = "/api/v1/auth/login-policy"

func loginChallenge(t *testing.T, handler http.Handler) (altcha.Challenge, *http.Cookie) {
	t.Helper()
	return issueAltcha(t, handler, "login", fingerprints{})
}

func issueAltcha(t *testing.T, handler http.Handler, purpose string, fp fingerprints, cookies ...*http.Cookie) (altcha.Challenge, *http.Cookie) {
	t.Helper()
	envelope, browser := sealPassword(t, handler, "POST", altchaURL, map[string]any{
		"purpose": purpose, "fingerprints": fp,
	}, cookies...)
	rec, _ := sendJSON(t, handler, "POST", altchaURL, envelope, nil, append(cookies, browser)...)
	var challenge altcha.Challenge
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &challenge) != nil ||
		challenge.Signature == "" || challenge.Parameters.ExpiresAt == 0 || challenge.Parameters.Data["purpose"] != purpose {
		t.Fatalf("invalid ALTCHA challenge: %d %s", rec.Code, rec.Body)
	}
	issued := rec.Result().Cookies()
	if rec.Header().Get("Cache-Control") != "no-store" || len(issued) != 1 ||
		issued[0].Name != passwordCookieName || !issued[0].Secure || !issued[0].HttpOnly || issued[0].Value != browser.Value {
		t.Fatal("ALTCHA challenge must be private and bound to the browser")
	}
	return challenge, browser
}

func encodeAltcha(t *testing.T, payload altcha.Payload) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func solveLoginAltcha(t *testing.T, handler http.Handler) (altcha.Payload, *http.Cookie) {
	t.Helper()
	return solveAltcha(t, handler, "login", fingerprints{})
}

func solveAltcha(t *testing.T, handler http.Handler, purpose string, fp fingerprints, cookies ...*http.Cookie) (altcha.Payload, *http.Cookie) {
	t.Helper()
	challenge, browser := issueAltcha(t, handler, purpose, fp, cookies...)
	solution, err := altcha.SolveChallenge(altcha.SolveChallengeOptions{
		Challenge: challenge, DeriveKey: altcha.DeriveKeyPBKDF2(),
	})
	if err != nil || solution == nil {
		t.Fatalf("solving ALTCHA: %v", err)
	}
	return altcha.Payload{Challenge: challenge, Solution: *solution}, browser
}

func requestVerified(t *testing.T, handler http.Handler, method, path, purpose string, data map[string]any, session *http.Cookie) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	proof, browser := solveAltcha(t, handler, purpose, fingerprints{}, session)
	data["altcha"] = encodeAltcha(t, proof)
	envelope, browser := sealPassword(t, handler, method, path, data, browser, session)
	return sendJSON(t, handler, method, path, envelope, nil, browser, session)
}

func requestLogin(t *testing.T, handler http.Handler, username, password string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	proof, browser := solveLoginAltcha(t, handler)
	envelope, browser := sealPassword(t, handler, "POST", loginURL, map[string]string{
		"username": username, "password": password, "altcha": encodeAltcha(t, proof),
	}, browser)
	return requestJSON(t, handler, "POST", loginURL, envelope, browser, nil)
}

func TestLoginRequiresAltchaBeforeCheckingCredentials(t *testing.T) {
	store, handler := newTestServer(t)
	store.passwords.account = newKeyRateLimiter(time.Minute, 1)
	reject := func(proof string, browser, session *http.Cookie) {
		t.Helper()
		envelope, browser := sealPassword(t, handler, "POST", loginURL, map[string]string{
			"username": "admin", "password": "AdminPass123", "altcha": proof,
		}, browser, session)
		rec, res := sendJSON(t, handler, "POST", loginURL, envelope, nil, browser, session)
		if rec.Code != http.StatusBadRequest || res["code"] != "INVALID_ALTCHA" || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("expected ALTCHA rejection without session, got %d %s", rec.Code, rec.Body)
		}
	}
	reject("", nil, nil)
	reject("not-base64", nil, nil)
	reject(base64.StdEncoding.EncodeToString([]byte("not-json")), nil, nil)
	challenge, browser := loginChallenge(t, handler)
	reject(encodeAltcha(t, altcha.Payload{Challenge: challenge}), browser, nil)

	tampered, browser := solveLoginAltcha(t, handler)
	tampered.Challenge.Signature = sha256Hex("invalid signature")
	reject(encodeAltcha(t, tampered), browser, nil)

	proof, browser := solveLoginAltcha(t, handler)
	encoded := encodeAltcha(t, proof)
	reject(encoded, nil, nil) // Different browser, with a fresh, valid encryption challenge.
	reject(encoded, browser, &http.Cookie{Name: sessionCookieName, Value: randomToken()})
	shiftClock(store, altchaChallengeTTL)
	reject(encoded, browser, nil)
	if code := login(t, handler, "admin", "AdminPass123"); code != http.StatusOK {
		t.Fatalf("bad proofs should not spend the account budget, got %d", code)
	}
}

func TestAltchaConsumedAfterFailedLogin(t *testing.T) {
	_, handler := newTestServer(t)
	proof, browser := solveLoginAltcha(t, handler)
	for _, tc := range []struct {
		password string
		code     string
	}{
		{"wrong", "UNAUTHORIZED"},
		{"AdminPass123", "INVALID_ALTCHA"},
	} {
		envelope, cookie := sealPassword(t, handler, "POST", loginURL, map[string]string{
			"username": "admin", "password": tc.password, "altcha": encodeAltcha(t, proof),
		}, browser)
		rec, res := requestJSON(t, handler, "POST", loginURL, envelope, cookie, nil)
		if res["code"] != tc.code || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("want %s without session, got %d %s", tc.code, rec.Code, rec.Body)
		}
	}
}

func TestAltchaConsumedAtomically(t *testing.T) {
	_, handler := newTestServer(t)
	proof, browser := solveLoginAltcha(t, handler)
	// Use two distinct encryption challenges so HPKE replay protection alone
	// cannot satisfy the test.
	var envelopes [2]passwordEnvelope
	for i := range envelopes {
		envelopes[i], _ = sealPassword(t, handler, "POST", loginURL, map[string]string{
			"username": "admin", "password": "AdminPass123", "altcha": encodeAltcha(t, proof),
		}, browser)
	}
	results := make(chan string, len(envelopes))
	for _, envelope := range envelopes {
		go func() {
			_, res := requestJSON(t, handler, "POST", loginURL, envelope, browser, nil)
			code, _ := res["code"].(string)
			results <- code
		}()
	}
	counts := map[string]int{}
	for range envelopes {
		counts[<-results]++
	}
	if counts["OK"] != 1 || counts["INVALID_ALTCHA"] != 1 {
		t.Fatalf("expected exactly one successful login, got %v", counts)
	}
}

func TestAltchaBindingsAndHoneypot(t *testing.T) {
	s, h := newTestServer(t)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	if rec, _ := requestPassword(t, h, "POST", altchaURL, map[string]string{"purpose": "other"}, nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatal("unknown challenge purpose accepted")
	}
	for _, tc := range []struct {
		name, purpose string
		submitted     fingerprints
		cookie        *http.Cookie
		website       string
	}{
		{"purpose", "reset", fp, nil, ""},
		{"browser", "login", fingerprints{randomToken(), fp.Device}, nil, ""},
		{"device", "login", fingerprints{fp.Browser, randomToken()}, nil, ""},
		{"cookie", "login", fp, &http.Cookie{Name: deviceCookieName, Value: randomToken()}, ""},
		{"honeypot", "login", fp, nil, "example.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof, browser := solveAltcha(t, h, tc.purpose, fp)
			envelope, browser := sealPassword(t, h, "POST", loginURL, map[string]any{
				"username": "admin", "password": "AdminPass123", "website": tc.website,
				"altcha": encodeAltcha(t, proof), "fingerprints": tc.submitted,
			}, browser)
			rec, body := sendJSON(t, h, "POST", loginURL, envelope, nil, browser, tc.cookie)
			if body["code"] != "INVALID_ALTCHA" || len(rec.Result().Cookies()) != 0 || len(s.passwords.account.visitors) != 0 {
				t.Fatalf("unexpected login response %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestSensitiveActionsCannotSkipAltcha(t *testing.T) {
	s, h := newTestServer(t)
	admin := adminSession(t, h)
	fp := fingerprints{Browser: randomToken(), Device: randomToken()}
	cookie, _ := trustedDevice(t, s, fp, 1)
	for _, tc := range []struct {
		method, path string
	}{
		{"POST", "/api/v1/public/password-resets"}, {"POST", "/api/v1/public/password-resets/confirm"},
		{"PUT", "/api/v1/auth/initial-password"}, {"PUT", "/api/v1/users/1/password"},
	} {
		data := map[string]any{
			"identifier": "admin", "initialPassword": "AdminPass123", "newPassword": "Changed1234",
			"confirmPassword": "Changed1234", "fingerprints": fp,
		}
		envelope, browser := sealPassword(t, h, tc.method, tc.path, data, admin, cookie)
		rec, body := sendJSON(t, h, tc.method, tc.path, envelope, nil, admin, cookie, browser)
		if rec.Code != http.StatusBadRequest || body["code"] != "INVALID_ALTCHA" {
			t.Fatalf("%s must require a fresh proof: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	if testMailer(s).count() != 0 || len(s.resetTokens) != 0 || len(s.sessions) != 1 {
		t.Fatal("unverified requests must not send mail, issue reset tokens or change sessions")
	}
}
