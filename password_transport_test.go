package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	challengeURL = "/api/v1/auth/password-challenge"
	loginURL     = "/api/v1/auth/login"
)

func TestCompiledPasswordClientOverTLS(t *testing.T) {
	if _, err := os.Stat("frontend/node_modules/vite"); os.IsNotExist(err) {
		t.Skip("run npm --prefix frontend ci for the JS/Go interoperability test")
	}
	store, handler := newTestServer(t)
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	store.origin = server.URL
	cert := filepath.Join(t.TempDir(), "test-server.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "test/passwordFlow.js", server.URL)
	cmd.Dir = "frontend"
	cmd.Env = append(os.Environ(), "NODE_EXTRA_CA_CERTS="+cert)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("JS/Go password flow: %v\n%s", err, out)
	}
}

func sealPassword(t *testing.T, handler http.Handler, method, path string, body any, requestCookies ...*http.Cookie) (passwordEnvelope, *http.Cookie) {
	t.Helper()
	rec, res := sendJSON(t, handler, http.MethodPost, challengeURL, nil, nil, requestCookies...)
	if rec.Code != http.StatusOK {
		t.Fatalf("password challenge failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Name != passwordCookieName ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("challenge must be private and bound to a secure, HttpOnly cookie")
	}
	challenge := res["data"].(map[string]any)
	id := challenge["id"].(string)
	raw, err := base64.StdEncoding.DecodeString(challenge["publicKey"].(string))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := hpke.DHKEM(ecdh.P384()).NewPublicKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	info := "PhotolibIdp/v1\nhttps://auth.example.test\n" + method + " " + path + "\n" + id
	ct, err := hpke.Seal(pub, hpke.HKDFSHA384(), hpke.AES256GCM(), []byte(info), plain)
	if err != nil {
		t.Fatal(err)
	}
	return passwordEnvelope{ChallengeID: id, Ciphertext: ct}, cookies[0]
}

func requestPassword(t *testing.T, handler http.Handler, method, path string, body any, session *http.Cookie, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	envelope, browser := sealPassword(t, handler, method, path, body, session)
	return sendJSON(t, handler, method, path, envelope, headers, session, browser)
}

func requestTemporaryPassword(t *testing.T, handler http.Handler, method, path string, body map[string]any, session *http.Cookie) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	replyKey, err := hpke.DHKEM(ecdh.P384()).GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	body["replyKey"] = replyKey.PublicKey().Bytes()
	var rec *httptest.ResponseRecorder
	var res map[string]any
	if method == http.MethodPut {
		rec, res = requestVerified(t, handler, method, path, "admin-reset", body, session)
	} else {
		rec, res = requestPassword(t, handler, method, path, body, session, nil)
	}
	if rec.Code == http.StatusOK {
		data := res["data"].(map[string]any)
		sealed, err := base64.StdEncoding.DecodeString(data["encryptedInitialPassword"].(string))
		if err != nil {
			t.Fatal(err)
		}
		info := "PhotolibIdp/initial-password/v1\nhttps://auth.example.test\n" + method + " " + path
		password, err := hpke.Open(replyKey, hpke.HKDFSHA384(), hpke.AES256GCM(), []byte(info), sealed)
		if err != nil || data["initialPassword"] != nil || bytes.Contains(rec.Body.Bytes(), password) {
			t.Fatal("temporary password must only be returned as decryptable ciphertext")
		}
		data["initialPassword"] = string(password)
	}
	return rec, res
}

func TestOnlyEncryptedPasswordRequests(t *testing.T) {
	_, handler := newTestServer(t)
	session := adminSession(t, handler)
	plain := map[string]string{"username": "admin", "password": "AdminPass123"}
	_, browser := sealPassword(t, handler, "POST", loginURL, plain, session)
	for _, tc := range []struct{ method, path string }{
		{"POST", loginURL}, {"POST", "/api/v1/public/registrations"},
		{"POST", policyURL}, {"POST", altchaURL}, {"POST", "/api/v1/public/password-resets"},
		{"POST", "/api/v1/users"}, {"PUT", "/api/v1/users/1/password"},
		{"POST", "/api/v1/public/password-resets/inspect"}, {"POST", "/api/v1/public/password-resets/confirm"},
		{"PUT", "/api/v1/auth/initial-password"}, {"PUT", "/api/v1/auth/password"},
	} {
		rec, res := sendJSON(t, handler, tc.method, tc.path, plain, nil, session, browser)
		if rec.Code != http.StatusBadRequest || res["code"] != "INVALID_PASSWORD_REQUEST" {
			t.Fatalf("%s accepted plaintext or passed it to validation: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{challengeURL, altchaURL, policyURL, loginURL} {
		rec, _ := requestJSON(t, handler, "POST", path, nil, nil, map[string]string{"Origin": "https://other.example.test"})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s did not check origin", path)
		}
	}
	rec, _ := requestPassword(t, handler, "PUT", "/api/v1/auth/password", map[string]string{
		"oldPassword": "AdminPass123", "newPassword": "摄影AdminPass456",
	}, session, nil)
	if rec.Code != http.StatusOK || login(t, handler, "admin", "摄影AdminPass456") != http.StatusOK {
		t.Fatalf("encrypted password change failed: %d %s", rec.Code, rec.Body)
	}
}

func TestInvalidReplyKeyDoesNotCreateOrResetAccounts(t *testing.T) {
	s, h := newTestServer(t)
	admin := adminSession(t, h)
	original := s.state.Users[1]
	rec, body := requestPassword(t, h, "POST", "/api/v1/users", map[string]string{
		"username": "new-user", "displayName": "User",
	}, admin, nil)
	if rec.Code != http.StatusBadRequest || body["code"] != "INVALID_PASSWORD_REQUEST" || len(s.state.Users) != 1 {
		t.Fatalf("a missing reply key must prevent account creation, got %d %s", rec.Code, rec.Body)
	}
	rec, body = requestVerified(t, h, "PUT", "/api/v1/users/1/password", "admin-reset", map[string]any{
		"replyKey": []byte("malformed"),
	}, admin)
	if rec.Code != http.StatusBadRequest || body["code"] != "INVALID_PASSWORD_REQUEST" ||
		s.state.Users[1].PasswordHash != original.PasswordHash || len(s.sessions) != 1 {
		t.Fatalf("invalid reply key affected the account, got %d %s", rec.Code, rec.Body)
	}
}

func TestFailedPasswordSavePreservesCredentials(t *testing.T) {
	s, h := newTestServer(t)
	admin := adminSession(t, h)
	_, signals := trustedDevice(t, s, fingerprints{Browser: randomToken(), Device: randomToken()}, 1)
	original := s.state.Users[1]
	s.path = filepath.Join(t.TempDir(), "missing", "state.json")
	rec, _ := requestPassword(t, h, "PUT", "/api/v1/auth/password", map[string]string{
		"oldPassword": "AdminPass123", "newPassword": "NewAdminPass456",
	}, admin, nil)
	if rec.Code != http.StatusInternalServerError || s.state.Users[1].PasswordHash != original.PasswordHash ||
		len(s.sessions) != 1 || !s.risk.policy(signals, s.now(), true).skip {
		t.Fatal("failed write must preserve the original password, sessions and device trust")
	}
}

func TestPasswordChallengeBindingsAndExpiry(t *testing.T) {
	store, handler := newTestServer(t)
	plain := map[string]string{"username": "admin", "password": "AdminPass123"}
	reject := func(body any, cookies ...*http.Cookie) {
		t.Helper()
		rec, res := sendJSON(t, handler, "POST", loginURL, body, nil, cookies...)
		if rec.Code != http.StatusBadRequest || res["code"] != "INVALID_PASSWORD_REQUEST" || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("expected a generic rejection without a session, got %d %s", rec.Code, rec.Body)
		}
	}
	a, first := sealPassword(t, handler, "POST", loginURL, plain, nil)
	b, second := sealPassword(t, handler, "POST", loginURL, plain, nil)
	reject(a)
	reject(a, second)
	reject(a, first, &http.Cookie{Name: sessionCookieName, Value: randomToken()})
	reject(map[string]any{"challengeId": a.ChallengeID, "ciphertext": a.Ciphertext, "password": "AdminPass123"}, first)
	damaged := append([]byte(nil), a.Ciphertext...)
	damaged[len(damaged)-1] ^= 1
	reject(passwordEnvelope{ChallengeID: a.ChallengeID, Ciphertext: damaged}, first)
	reject(a, first) // a failed decryption spent this challenge
	for _, context := range []struct{ method, path string }{
		{"PUT", loginURL}, {"POST", "/api/v1/public/registrations"},
	} {
		wrong, browser := sealPassword(t, handler, context.method, context.path, plain, nil)
		reject(wrong, browser)
	}
	shiftClock(store, passwordChallengeTTL)
	reject(b, second)
}

func TestPasswordChallengeConsumedAtomically(t *testing.T) {
	_, handler := newTestServer(t)
	proof, cookie := solveLoginAltcha(t, handler)
	envelope, browser := sealPassword(t, handler, "POST", loginURL, map[string]string{
		"username": "admin", "password": "AdminPass123", "altcha": encodeAltcha(t, proof),
	}, cookie)
	const n = 6
	results := make(chan string, n)
	for range n {
		go func() {
			_, res := requestJSON(t, handler, "POST", loginURL, envelope, browser, nil)
			code, _ := res["code"].(string)
			results <- code
		}()
	}
	success := 0
	for range n {
		switch code := <-results; code {
		case "OK":
			success++
		case "INVALID_PASSWORD_REQUEST":
		default:
			t.Fatalf("unexpected replay response: %q", code)
		}
	}
	if success != 1 {
		t.Fatalf("expected one successful login, got %d", success)
	}
}

func TestPasswordRateLimits(t *testing.T) {
	store, handler := newTestServer(t)
	store.passwords.account = newKeyRateLimiter(time.Minute, 1)
	if login(t, handler, "admin", "invalid") != http.StatusUnauthorized ||
		login(t, handler, "ADMIN@example.test", "AdminPass123") != http.StatusTooManyRequests {
		t.Fatal("username and e-mail should share one login budget")
	}
	store.passwords.loginIP = newKeyRateLimiter(time.Minute, 1)
	if login(t, handler, "unknown", "invalid") != http.StatusUnauthorized ||
		login(t, handler, "another", "invalid") != http.StatusTooManyRequests {
		t.Fatal("login IP budget must apply across identifiers")
	}
	store.passwords.altcha.issueIP = newKeyRateLimiter(time.Minute, 1)
	store.risk.policyIP = newKeyRateLimiter(time.Minute, 1)
	for _, path := range []string{altchaURL, policyURL, challengeURL} {
		if path == challengeURL {
			store.passwords.encryption.issueIP = newKeyRateLimiter(time.Minute, 1)
		}
		for _, want := range []int{http.StatusOK, http.StatusTooManyRequests} {
			var body any
			var browser *http.Cookie
			if path != challengeURL {
				body, browser = sealPassword(t, handler, "POST", path, map[string]string{"purpose": "login"})
			}
			rec, _ := requestJSON(t, handler, "POST", path, body, browser, nil)
			if rec.Code != want {
				t.Fatalf("%s got %d, want %d", path, rec.Code, want)
			}
		}
	}
}
