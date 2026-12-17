package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingMailer struct {
	mu   sync.Mutex
	sent []outgoingMail
	fail error
}

func (m *recordingMailer) Send(_ context.Context, msg outgoingMail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, msg)
	return nil
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *recordingMailer) last(t *testing.T) outgoingMail {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		t.Fatal("expected an e-mail to have been sent")
	}
	return m.sent[len(m.sent)-1]
}

func testMailer(store *idpStore) *recordingMailer {
	return store.mailer.(*recordingMailer)
}

// shiftClock moves the store's clock forward by d from now on.
func shiftClock(store *idpStore, d time.Duration) {
	store.mu.Lock()
	previous := store.now
	store.now = func() time.Time { return previous().Add(d) }
	store.mu.Unlock()
}

func adminSession(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	rec, _ := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "AdminPass123",
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Result().Cookies()[0]
}

func createRegistrationCode(t *testing.T, handler http.Handler, admin *http.Cookie) string {
	t.Helper()
	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/registration-codes", map[string]any{
		"name":       "招新码",
		"maxUses":    5,
		"validUntil": time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
	}, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create registration code failed: %d %s", rec.Code, rec.Body.String())
	}
	return body["data"].(map[string]any)["code"].(string)
}

// verifyRegistrationEmail runs the send-code + verify steps and returns the e-mail ticket.
func verifyRegistrationEmail(t *testing.T, store *idpStore, handler http.Handler, regCode, email string) string {
	t.Helper()
	rec, _ := requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": regCode, "email": email,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("send e-mail code failed: %d %s", rec.Code, rec.Body.String())
	}
	mail := testMailer(store).last(t)
	if mail.To != email || mail.TemplateCode != mailTemplateRegisterVerification {
		t.Fatalf("unexpected verification mail: %+v", mail)
	}
	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code/verify", map[string]string{
		"email": email, "code": mail.Variables["code"],
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("verify e-mail code failed: %d %s", rec.Code, rec.Body.String())
	}
	return body["data"].(map[string]any)["emailToken"].(string)
}

func createMember(t *testing.T, handler http.Handler, admin *http.Cookie, username, email string) (id, password string) {
	t.Helper()
	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"username": username, "displayName": "成员" + username, "email": email,
	}, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create user failed: %d %s", rec.Code, rec.Body.String())
	}
	data := body["data"].(map[string]any)
	initial := data["initialPassword"].(string)
	rec, _ = requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": username, "password": initial,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("member login failed: %d %s", rec.Code, rec.Body.String())
	}
	cookie := rec.Result().Cookies()[0]
	rec, _ = requestPassword(t, handler, http.MethodPut, "/api/v1/auth/initial-password", map[string]string{
		"initialPassword": initial, "newPassword": "MemberPass123",
	}, cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("change initial password failed: %d %s", rec.Code, rec.Body.String())
	}
	return data["user"].(map[string]any)["id"].(string), "MemberPass123"
}

func resetTokenFromMail(t *testing.T, mail outgoingMail) string {
	t.Helper()
	u, err := url.Parse(mail.Variables["resetUrl"])
	if err != nil || u.Scheme != "https" || u.Host != "auth.example.test" || !strings.HasPrefix(u.Fragment, "reset-password?") {
		t.Fatalf("unexpected reset URL %q", mail.Variables["resetUrl"])
	}
	q, _ := url.ParseQuery(strings.TrimPrefix(u.Fragment, "reset-password?"))
	return q.Get("token")
}

func login(t *testing.T, handler http.Handler, username, password string) int {
	t.Helper()
	rec, _ := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": username, "password": password,
	}, nil, nil)
	return rec.Code
}

func TestRegistrationRequiresVerifiedEmail(t *testing.T) {
	store, handler := newTestServer(t)
	mailer := testMailer(store)
	admin := adminSession(t, handler)
	regCode := createRegistrationCode(t, handler, admin)
	application := map[string]string{
		"code":            regCode,
		"username":        "fresh",
		"displayName":     "新同学",
		"email":           "fresh@example.test",
		"password":        "FreshPass123",
		"confirmPassword": "FreshPass123",
	}

	// Submitting without verifying the e-mail is refused.
	rec, body := requestPassword(t, handler, http.MethodPost, "/api/v1/public/registrations", application, nil, nil)
	if rec.Code != http.StatusBadRequest || body["code"] != "EMAIL_NOT_VERIFIED" {
		t.Fatalf("expected EMAIL_NOT_VERIFIED, got %d %s", rec.Code, rec.Body.String())
	}

	// A code is only mailed for a usable registration code and an unused address.
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": "AAAA-BBBB-CCCC-DDDD", "email": "fresh@example.test",
	}, nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid registration code to be refused, got %d", rec.Code)
	}
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": regCode, "email": "ADMIN@example.test",
	}, nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected taken e-mail to be refused, got %d", rec.Code)
	}
	if mailer.count() != 0 {
		t.Fatalf("no e-mail should be sent for refused requests, got %d", mailer.count())
	}

	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": regCode, "email": " Fresh@Example.test ",
	}, nil, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["resendAfter"].(float64) != 60 {
		t.Fatalf("send code failed: %d %s", rec.Code, rec.Body.String())
	}
	mail := mailer.last(t)
	code := mail.Variables["code"]
	if mail.To != "fresh@example.test" || len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		t.Fatalf("unexpected verification mail: %+v", mail)
	}

	// Immediate resend is throttled per address.
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": regCode, "email": "fresh@example.test",
	}, nil, nil)
	if rec.Code != http.StatusTooManyRequests || mailer.count() != 1 {
		t.Fatalf("expected resend to be throttled, got %d (mails=%d)", rec.Code, mailer.count())
	}

	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code/verify", map[string]string{
		"email": "fresh@example.test", "code": wrong,
	}, nil, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(body["message"].(string), "4 次") {
		t.Fatalf("expected wrong code to be refused with remaining attempts, got %d %s", rec.Code, rec.Body.String())
	}
	// Full-width digits typed on a phone keyboard are accepted.
	fullWidth := strings.Map(func(r rune) rune { return r + 0xFEE0 }, code)
	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code/verify", map[string]string{
		"email": "fresh@example.test", "code": fullWidth,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("verify failed: %d %s", rec.Code, rec.Body.String())
	}
	emailToken := body["data"].(map[string]any)["emailToken"].(string)

	// The code is single-use.
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code/verify", map[string]string{
		"email": "fresh@example.test", "code": code,
	}, nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected spent code to be refused, got %d", rec.Code)
	}

	// The ticket only vouches for the verified address.
	application["emailToken"] = emailToken
	application["email"] = "other@example.test"
	rec, body = requestPassword(t, handler, http.MethodPost, "/api/v1/public/registrations", application, nil, nil)
	if rec.Code != http.StatusBadRequest || body["code"] != "EMAIL_NOT_VERIFIED" {
		t.Fatalf("expected mismatched e-mail to be refused, got %d %s", rec.Code, rec.Body.String())
	}
	application["email"] = "fresh@example.test"
	rec, _ = requestPassword(t, handler, http.MethodPost, "/api/v1/public/registrations", application, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("registration with verified e-mail failed: %d %s", rec.Code, rec.Body.String())
	}

	// The ticket is spent by the application.
	application["username"] = "fresh2"
	rec, body = requestPassword(t, handler, http.MethodPost, "/api/v1/public/registrations", application, nil, nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("e-mail ticket must not be reusable: %s", rec.Body.String())
	}
}

func TestEmailCodeExpiryAttemptLimitAndDeliveryFailure(t *testing.T) {
	store, handler := newTestServer(t)
	mailer := testMailer(store)
	admin := adminSession(t, handler)
	regCode := createRegistrationCode(t, handler, admin)
	send := func() int {
		rec, _ := requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
			"code": regCode, "email": "late@example.test",
		}, nil, nil)
		return rec.Code
	}
	verify := func(code string) (int, string) {
		rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code/verify", map[string]string{
			"email": "late@example.test", "code": code,
		}, nil, nil)
		msg, _ := body["message"].(string)
		return rec.Code, msg
	}

	// A failed delivery is reported and does not start the resend interval.
	mailer.fail = errors.New("smtp down")
	if code := send(); code != http.StatusBadGateway {
		t.Fatalf("expected 502 on delivery failure, got %d", code)
	}
	mailer.fail = nil
	if code := send(); code != http.StatusOK {
		t.Fatalf("expected immediate retry after failed delivery to succeed, got %d", code)
	}

	// Codes expire after 10 minutes.
	expired := mailer.last(t).Variables["code"]
	shiftClock(store, 11*time.Minute)
	if code, msg := verify(expired); code != http.StatusBadRequest || !strings.Contains(msg, "失效") {
		t.Fatalf("expected expired code to be refused, got %d %s", code, msg)
	}

	// Five wrong guesses burn the code, even if the right one follows.
	if code := send(); code != http.StatusOK {
		t.Fatalf("resend after expiry failed: %d", code)
	}
	good := mailer.last(t).Variables["code"]
	bad := "000000"
	if good == bad {
		bad = "111111"
	}
	for i := range emailCodeMaxAttempts {
		if code, _ := verify(bad); code != http.StatusBadRequest {
			t.Fatalf("wrong guess %d: expected 400, got %d", i+1, code)
		}
	}
	if code, msg := verify(good); code != http.StatusBadRequest || !strings.Contains(msg, "失效") {
		t.Fatalf("expected code to be locked after too many attempts, got %d %s", code, msg)
	}
}

func TestPasswordResetByEmail(t *testing.T) {
	store, handler := newTestServer(t)
	mailer := testMailer(store)
	admin := adminSession(t, handler)
	_, password := createMember(t, handler, admin, "member1", "member1@example.test")
	rec, _ := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "member1", "password": password,
	}, nil, nil)
	memberSession := rec.Result().Cookies()[0]

	requestReset := func(identifier string) map[string]any {
		t.Helper()
		rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/public/password-resets", map[string]string{
			"identifier": identifier,
		}, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("reset request for %q failed: %d %s", identifier, rec.Code, rec.Body.String())
		}
		return body["data"].(map[string]any)
	}

	// Unknown accounts get the same answer and no e-mail.
	unknown := requestReset("nobody@example.test")
	if mailer.count() != 0 {
		t.Fatal("no e-mail should be sent for an unknown account")
	}

	// Username matching is case-insensitive; the link goes to the account's e-mail.
	known := requestReset("MEMBER1")
	if known["message"] != unknown["message"] {
		t.Fatalf("response must not reveal whether the account exists: %v vs %v", known, unknown)
	}
	mail := mailer.last(t)
	if mail.To != "member1@example.test" || mail.TemplateCode != mailTemplatePasswordReset ||
		mail.Variables["username"] != "member1" || mail.Variables["expiresMinutes"] != "30" {
		t.Fatalf("unexpected reset mail: %+v", mail)
	}
	token := resetTokenFromMail(t, mail)

	// A second request within a minute is silently ignored.
	requestReset("member1@example.test")
	if mailer.count() != 1 {
		t.Fatalf("expected the resend interval to suppress a second mail, got %d", mailer.count())
	}

	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/public/password-resets/inspect", map[string]string{"token": token}, nil, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["username"] != "member1" {
		t.Fatalf("inspect failed: %d %s", rec.Code, rec.Body.String())
	}

	confirm := func(newPassword, confirmPassword string) (*httptest.ResponseRecorder, map[string]any) {
		return requestPassword(t, handler, http.MethodPost, "/api/v1/public/password-resets/confirm", map[string]string{
			"token": token, "newPassword": newPassword, "confirmPassword": confirmPassword,
		}, nil, nil)
	}
	if rec, body := confirm("BrandNew12345", "BrandNew12346"); rec.Code != http.StatusBadRequest || !strings.Contains(body["message"].(string), "不一致") {
		t.Fatalf("expected mismatched confirmation to be refused, got %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := confirm("short1", "short1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected weak password to be refused, got %d", rec.Code)
	}
	if rec, _ := confirm("BrandNew12345", "BrandNew12345"); rec.Code != http.StatusOK {
		t.Fatalf("confirm reset failed: %d %s", rec.Code, rec.Body.String())
	}

	// Old sessions are revoked, the old password stops working, the new one works.
	if rec, _ := requestJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, memberSession, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("existing session should be revoked after reset, got %d", rec.Code)
	}
	if code := login(t, handler, "member1", password); code != http.StatusUnauthorized {
		t.Fatalf("old password should no longer work, got %d", code)
	}
	if code := login(t, handler, "member1", "BrandNew12345"); code != http.StatusOK {
		t.Fatalf("new password should work, got %d", code)
	}

	// The link is single-use.
	if rec, _ := confirm("Another12345", "Another12345"); rec.Code != http.StatusBadRequest {
		t.Fatalf("reset link must be single-use, got %d", rec.Code)
	}
}

func TestPasswordResetLinkInvalidatedAndAdminTemporaryPasswordUnchanged(t *testing.T) {
	store, handler := newTestServer(t)
	mailer := testMailer(store)
	admin := adminSession(t, handler)
	memberID, _ := createMember(t, handler, admin, "member2", "member2@example.test")
	inspect := func(token string) int {
		rec, _ := requestJSON(t, handler, http.MethodPost, "/api/v1/public/password-resets/inspect", map[string]string{"token": token}, nil, nil)
		return rec.Code
	}
	requestReset := func(identifier string) {
		rec, _ := requestJSON(t, handler, http.MethodPost, "/api/v1/public/password-resets", map[string]string{"identifier": identifier}, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("reset request failed: %d", rec.Code)
		}
	}

	requestReset("member2@example.test")
	token := resetTokenFromMail(t, mailer.last(t))
	if inspect(token) != http.StatusOK {
		t.Fatal("fresh link should be valid")
	}

	// The administrator's temporary-password reset still works exactly as before: it returns a
	// one-time password, forces a change at next login, sends no e-mail, and kills the link.
	rec, body := requestJSON(t, handler, http.MethodPut, "/api/v1/users/"+memberID+"/password", nil, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin reset failed: %d %s", rec.Code, rec.Body.String())
	}
	temporary := body["data"].(map[string]any)["initialPassword"].(string)
	if mailer.count() != 1 {
		t.Fatalf("admin reset must not send e-mail, got %d mails", mailer.count())
	}
	if inspect(token) != http.StatusBadRequest {
		t.Fatal("reset link must die once the password is changed elsewhere")
	}
	rec, body = requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "member2", "password": temporary,
	}, nil, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["mustChangePassword"] != true {
		t.Fatalf("temporary password login should require a change, got %d %s", rec.Code, rec.Body.String())
	}

	// Links expire after 30 minutes.
	shiftClock(store, 2*time.Minute)
	requestReset("member2")
	token = resetTokenFromMail(t, mailer.last(t))
	shiftClock(store, 31*time.Minute)
	if inspect(token) != http.StatusBadRequest {
		t.Fatal("expired link must be refused")
	}

	// Disabled accounts get no link.
	before := mailer.count()
	if rec, _ := requestJSON(t, handler, http.MethodPost, "/api/v1/users/"+memberID+"/disable", nil, admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("disable failed: %d", rec.Code)
	}
	requestReset("member2")
	if mailer.count() != before {
		t.Fatal("disabled account must not receive a reset link")
	}
}

func TestEmailFlowsWithoutMailService(t *testing.T) {
	store, handler := newTestServer(t)
	store.mailer = nil
	admin := adminSession(t, handler)
	regCode := createRegistrationCode(t, handler, admin)

	rec, body := requestJSON(t, handler, http.MethodGet, "/api/v1/settings", nil, nil, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["mailEnabled"] != false {
		t.Fatalf("expected mailEnabled=false, got %s", rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/registrations/email-code", map[string]string{
		"code": regCode, "email": "x@example.test",
	}, nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without mail service, got %d", rec.Code)
	}
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/public/password-resets", map[string]string{
		"identifier": "admin",
	}, nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without mail service, got %d", rec.Code)
	}
}

func TestPublicEmailEndpointsRequireSameOrigin(t *testing.T) {
	_, handler := newTestServer(t)
	for _, path := range []string{
		"/api/v1/public/registrations/email-code",
		"/api/v1/public/registrations/email-code/verify",
		"/api/v1/public/password-resets",
		"/api/v1/public/password-resets/inspect",
		"/api/v1/public/password-resets/confirm",
	} {
		rec, _ := requestJSON(t, handler, http.MethodPost, path, map[string]string{}, nil, map[string]string{
			"Origin": "https://evil.example.test",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403 for foreign origin, got %d", path, rec.Code)
		}
	}
}

func TestPhotolibMailClientRequest(t *testing.T) {
	var got map[string]any
	var auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/send" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["to"] == "bounce@example.test" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"code":"MAIL_DELIVERY_FAILED","message":"550"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":"OK","message":"success","data":{"id":"1","status":"SENT"}}`))
	}))
	defer server.Close()

	client := newPhotolibMailClient(server.URL, "mail-token")
	err := client.Send(context.Background(), outgoingMail{
		To: "a@example.test", TemplateCode: mailTemplateRegisterVerification,
		Variables: map[string]string{"code": "123456", "expiresMinutes": "10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer mail-token" || got["mode"] != "sync" || got["storeContent"] != false ||
		got["templateCode"] != mailTemplateRegisterVerification || got["variables"].(map[string]any)["code"] != "123456" {
		t.Fatalf("unexpected request: auth=%q body=%v", auth, got)
	}
	if err := client.Send(context.Background(), outgoingMail{To: "bounce@example.test", TemplateCode: mailTemplatePasswordReset}); err == nil {
		t.Fatal("expected delivery failure to surface as an error")
	}
}

func TestMailConfigValidation(t *testing.T) {
	base := func(extra map[string]string) map[string]string {
		values := map[string]string{"IDP_PUBLIC_URL": "https://auth.example.test", "IDP_STATE_DIR": t.TempDir()}
		maps.Copy(values, extra)
		return values
	}
	cfg, err := parseConfig(base(nil))
	if err != nil || cfg.mailURL != "" {
		t.Fatalf("mail should be optional: %v %q", err, cfg.mailURL)
	}
	cfg, err = parseConfig(base(map[string]string{"IDP_MAIL_URL": "http://127.0.0.1:8092/", "IDP_MAIL_TOKEN": "'tok'"}))
	if err != nil || cfg.mailURL != "http://127.0.0.1:8092" || cfg.mailToken != "tok" {
		t.Fatalf("loopback HTTP should be accepted: %v %+v", err, cfg)
	}
	for _, bad := range []map[string]string{
		{"IDP_MAIL_URL": "http://mail.example.test", "IDP_MAIL_TOKEN": "tok"},
		{"IDP_MAIL_URL": "https://mail.example.test"},
		{"IDP_MAIL_TOKEN": "tok"},
	} {
		if _, err := parseConfig(base(bad)); err == nil {
			t.Fatalf("expected config %v to be rejected", bad)
		}
	}
}
