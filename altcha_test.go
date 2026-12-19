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

func loginChallenge(t *testing.T, handler http.Handler) (altcha.Challenge, *http.Cookie) {
	t.Helper()
	rec, _ := requestJSON(t, handler, "POST", altchaURL, nil, nil, nil)
	var challenge altcha.Challenge
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &challenge) != nil ||
		challenge.Signature == "" || challenge.Parameters.ExpiresAt == 0 {
		t.Fatalf("invalid ALTCHA challenge: %d %s", rec.Code, rec.Body)
	}
	cookies := rec.Result().Cookies()
	if rec.Header().Get("Cache-Control") != "no-store" || len(cookies) != 1 ||
		cookies[0].Name != passwordCookieName || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("ALTCHA challenge must be private and bound to the browser")
	}
	return challenge, cookies[0]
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
	challenge, browser := loginChallenge(t, handler)
	solution, err := altcha.SolveChallenge(altcha.SolveChallengeOptions{
		Challenge: challenge, DeriveKey: altcha.DeriveKeyPBKDF2(),
	})
	if err != nil || solution == nil {
		t.Fatalf("solving ALTCHA: %v", err)
	}
	return altcha.Payload{Challenge: challenge, Solution: *solution}, browser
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
