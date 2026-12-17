package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) (*idpStore, http.Handler) {
	t.Helper()
	cfg, err := parseConfig(map[string]string{
		"IDP_PUBLIC_URL":         "https://auth.example.test",
		"IDP_STATE_DIR":          t.TempDir(),
		"IDP_ADMIN_USERNAME":     "admin",
		"IDP_ADMIN_DISPLAY_NAME": "系统管理员",
		"IDP_ADMIN_PASSWORD":     "AdminPass123",
		"IDP_ADMIN_EMAIL":        "admin@example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := openStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.mailer = &recordingMailer{}
	store.background = func(f func()) { f() }
	handler, err := newServerHandler(store)
	if err != nil {
		t.Fatal(err)
	}
	return store, handler
}

func requestJSON(t *testing.T, handler http.Handler, method, path string, body any, cookie *http.Cookie, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return sendJSON(t, handler, method, path, body, headers, cookie)
}

func sendJSON(t *testing.T, handler http.Handler, method, path string, body any, headers map[string]string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if method != http.MethodGet {
		req.Header.Set("Origin", "https://auth.example.test")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var payload map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	return rec, payload
}

func TestAdminLoginSloganAndAccountLifecycle(t *testing.T) {
	_, handler := newTestServer(t)

	rec, body := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin",
		"password": "AdminPass123",
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %s", rec.Code, rec.Body.String())
	}
	adminCookie := rec.Result().Cookies()[0]

	// Update slogan (IdP has no icon, only admin-configurable slogan)
	rec, body = requestJSON(t, handler, http.MethodPut, "/api/v1/settings", map[string]string{
		"slogan": "校园摄影部统一身份认证与门禁中心",
	}, adminCookie, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["slogan"] != "校园摄影部统一身份认证与门禁中心" {
		t.Fatalf("update slogan failed: %d %s", rec.Code, rec.Body.String())
	}

	// Create a regular user account
	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"username":    "photographer1",
		"displayName": "张摄影",
		"email":       "photo1@example.test",
		"wecomUserid": "ZhangPhoto",
		"admin":       false,
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create user failed: %d %s", rec.Code, rec.Body.String())
	}
	data := body["data"].(map[string]any)
	initialPassword := data["initialPassword"].(string)
	createdUser := data["user"].(map[string]any)
	userID := createdUser["id"].(string)

	// New user logs in and must change initial password first
	rec, _ = requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "photo1@example.test",
		"password": initialPassword,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("email login failed: %d %s", rec.Code, rec.Body.String())
	}
	memberCookie := rec.Result().Cookies()[0]

	rec, _ = requestPassword(t, handler, http.MethodPut, "/api/v1/auth/initial-password", map[string]string{
		"initialPassword": initialPassword,
		"newPassword":     "NewSecure123",
	}, memberCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("change initial password failed: %d %s", rec.Code, rec.Body.String())
	}

	// Admin disables and deletes user, releasing username and email
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/users/"+userID+"/disable", nil, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable user failed: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, memberCookie, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user session should be revoked, got %d", rec.Code)
	}
	rec, _ = requestJSON(t, handler, http.MethodDelete, "/api/v1/users/"+userID, nil, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete user failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistrationCodeApplicationAndAppAccessOAuthFlow(t *testing.T) {
	store, handler := newTestServer(t)

	rec, _ := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin",
		"password": "AdminPass123",
	}, nil, nil)
	adminCookie := rec.Result().Cookies()[0]

	// 1. Register two applications: PhotoLib (ALL_AUTHENTICATED) and Deplyt (RESTRICTED)
	rec, photoAppBody := requestJSON(t, handler, http.MethodPost, "/api/v1/apps", map[string]any{
		"name":         "PhotoLib",
		"clientId":     "photolib",
		"redirectUris": []string{"https://photolib.example.test/auth/callback"},
		"accessPolicy": "ALL_AUTHENTICATED",
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create photolib app failed: %d %s", rec.Code, rec.Body.String())
	}
	photoSecret := photoAppBody["data"].(map[string]any)["clientSecret"].(string)

	rec, deplytAppBody := requestJSON(t, handler, http.MethodPost, "/api/v1/apps", map[string]any{
		"name":         "Deplyt",
		"clientId":     "deplyt",
		"redirectUris": []string{"https://deploy.example.test/auth/callback"},
		"accessPolicy": "RESTRICTED",
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create deplyt app failed: %d %s", rec.Code, rec.Body.String())
	}
	deplytData := deplytAppBody["data"].(map[string]any)
	deplytApp := deplytData["app"].(map[string]any)
	deplytAppID := deplytApp["id"].(string)
	deplytSecret := deplytData["clientSecret"].(string)

	// 2. Create a registration code
	rec, codeBody := requestJSON(t, handler, http.MethodPost, "/api/v1/registration-codes", map[string]any{
		"name":       "秋季招新码",
		"maxUses":    2,
		"validUntil": time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create registration code failed: %d %s", rec.Code, rec.Body.String())
	}
	regCode := codeBody["data"].(map[string]any)["code"].(string)

	// 3. Student verifies their e-mail, then submits the application with a formatted code
	emailToken := verifyRegistrationEmail(t, store, handler, regCode, "newmember@example.test")
	rec, subBody := requestPassword(t, handler, http.MethodPost, "/api/v1/public/registrations", map[string]string{
		"code":            regCode[:4] + "-" + regCode[4:],
		"username":        "newmember",
		"displayName":     "李新同",
		"email":           "newmember@example.test",
		"password":        "MemberPass123",
		"confirmPassword": "MemberPass123",
		"emailToken":      emailToken,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit registration failed: %d %s", rec.Code, rec.Body.String())
	}
	appID := subBody["data"].(map[string]any)["id"].(string)

	// Before approval, login must fail
	rec, _ = requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "newmember",
		"password": "MemberPass123",
	}, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unapproved applicant should not log in, got %d", rec.Code)
	}

	// 4. Admin approves registration application
	rec, approveBody := requestJSON(t, handler, http.MethodPost, "/api/v1/registration-applications/approve", map[string]any{
		"ids": []string{appID},
	}, adminCookie, nil)
	if rec.Code != http.StatusOK || len(approveBody["data"].(map[string]any)["succeeded"].([]any)) != 1 {
		t.Fatalf("approve application failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Approved member logs in
	rec, loginBody := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "newmember",
		"password": "MemberPass123",
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved member login failed: %d %s", rec.Code, rec.Body.String())
	}
	memberCookie := rec.Result().Cookies()[0]
	memberID := loginBody["data"].(map[string]any)["user"].(map[string]any)["id"].(string)

	// 6. Member can authorize PhotoLib (ALL_AUTHENTICATED) via OAuth2 PKCE
	state := randomToken()
	verifier := randomToken()
	challenge := pkceChallenge(verifier)
	rec, authBody := requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/authorize", map[string]string{
		"clientId":      "photolib",
		"redirectUri":   "https://photolib.example.test/auth/callback",
		"state":         state,
		"codeChallenge": challenge,
	}, memberCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize photolib failed: %d %s", rec.Code, rec.Body.String())
	}
	callbackURL, err := url.Parse(authBody["data"].(map[string]any)["callbackUrl"].(string))
	if err != nil || callbackURL.Query().Get("state") != state {
		t.Fatalf("unexpected callback URL: %v", authBody)
	}
	code := callbackURL.Query().Get("code")

	// Exchange code for token
	rec, tokenBody := requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/token", map[string]string{
		"clientId":     "photolib",
		"clientSecret": photoSecret,
		"code":         code,
		"verifier":     verifier,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange photolib token failed: %d %s", rec.Code, rec.Body.String())
	}
	tokenData := tokenBody["data"].(map[string]any)
	if tokenData["username"] != "newmember" || tokenData["id"] != memberID {
		t.Fatalf("unexpected exchanged user: %v", tokenData)
	}
	accessToken := tokenData["accessToken"].(string)
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/userinfo", nil, nil, map[string]string{
		"Authorization": "Bearer " + accessToken,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("userinfo failed: %d %s", rec.Code, rec.Body.String())
	}

	// 7. Member is DENIED access to Deplyt (RESTRICTED) until admin grants access
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/authorize", map[string]string{
		"clientId":      "deplyt",
		"redirectUri":   "https://deploy.example.test/auth/callback",
		"state":         state,
		"codeChallenge": challenge,
	}, memberCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for restricted app before grant, got %d", rec.Code)
	}

	// Admin grants member access to Deplyt
	rec, _ = requestJSON(t, handler, http.MethodPut, "/api/v1/apps/"+deplytAppID, map[string]any{
		"name":           "Deplyt",
		"redirectUris":   []string{"https://deploy.example.test/auth/callback"},
		"accessPolicy":   "RESTRICTED",
		"allowedUserIds": []string{memberID},
		"enabled":        true,
		"version":        1,
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant app access failed: %d %s", rec.Code, rec.Body.String())
	}

	// Now member can authorize and exchange token for Deplyt
	rec, authBody = requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/authorize", map[string]string{
		"clientId":      "deplyt",
		"redirectUri":   "https://deploy.example.test/auth/callback",
		"state":         state,
		"codeChallenge": challenge,
	}, memberCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize deplyt after grant failed: %d %s", rec.Code, rec.Body.String())
	}
	deplytCallback, _ := url.Parse(authBody["data"].(map[string]any)["callbackUrl"].(string))
	deplytCode := deplytCallback.Query().Get("code")

	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/token", map[string]string{
		"code":     deplytCode,
		"verifier": verifier,
	}, nil, map[string]string{
		"X-Deplyt-Client-Secret": "'" + deplytSecret + "'", // Even single-quoted secret header is tolerated!
	})
	if rec.Code != http.StatusOK && !strings.Contains(rec.Body.String(), "newmember") {
		t.Fatalf("deplyt token exchange failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAppPermissionsAssignmentPropagationAndRevocation(t *testing.T) {
	_, handler := newTestServer(t)

	rec, _ := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin",
		"password": "AdminPass123",
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d", rec.Code)
	}
	adminCookie := rec.Result().Cookies()[0]

	// Create a minister user
	rec, createUserBody := requestJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"username":    "minister1",
		"displayName": "张部长",
		"email":       "minister1@example.test",
		"admin":       false,
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create user failed: %d %s", rec.Code, rec.Body.String())
	}
	userData := createUserBody["data"].(map[string]any)
	initialPwd := userData["initialPassword"].(string)
	ministerID := userData["user"].(map[string]any)["id"].(string)

	// Minister logs in and changes initial password
	rec, _ = requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "minister1",
		"password": initialPwd,
	}, nil, nil)
	ministerCookie := rec.Result().Cookies()[0]
	rec, _ = requestPassword(t, handler, http.MethodPut, "/api/v1/auth/initial-password", map[string]string{
		"initialPassword": initialPwd,
		"newPassword":     "MinisterPass123",
	}, ministerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("change initial password failed: %d %s", rec.Code, rec.Body.String())
	}

	// Register PhotolibMail with application permissions and assign mail.compose to minister
	rec, mailAppBody := requestJSON(t, handler, http.MethodPost, "/api/v1/apps", map[string]any{
		"name":           "PhotolibMail",
		"clientId":       "photolib-mail",
		"redirectUris":   []string{"https://mail.example.test/auth/callback"},
		"accessPolicy":   "RESTRICTED",
		"allowedUserIds": []string{ministerID},
		"permissions": []map[string]string{
			{"code": "mail.compose", "name": "自定义消息发信"},
			{"code": "mail.templates", "name": "模板管理"},
			{"code": "mail.admin", "name": "邮件系统管理"},
		},
		"userPermissions": map[string][]string{
			ministerID: {"mail.compose"},
		},
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create photolib-mail app failed: %d %s", rec.Code, rec.Body.String())
	}
	appData := mailAppBody["data"].(map[string]any)
	mailAppID := appData["app"].(map[string]any)["id"].(string)
	mailSecret := appData["clientSecret"].(string)

	// Minister authorizes and exchanges token -> receives only mail.compose
	state, verifier := randomToken(), randomToken()
	challenge := pkceChallenge(verifier)
	rec, authBody := requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/authorize", map[string]string{
		"clientId":      "photolib-mail",
		"redirectUri":   "https://mail.example.test/auth/callback",
		"state":         state,
		"codeChallenge": challenge,
	}, ministerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize mail failed: %d %s", rec.Code, rec.Body.String())
	}
	cb, _ := url.Parse(authBody["data"].(map[string]any)["callbackUrl"].(string))
	rec, tokenBody := requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/token", map[string]string{
		"clientId":     "photolib-mail",
		"clientSecret": mailSecret,
		"code":         cb.Query().Get("code"),
		"verifier":     verifier,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange token failed: %d %s", rec.Code, rec.Body.String())
	}
	tokenData := tokenBody["data"].(map[string]any)
	perms := tokenData["permissions"].([]any)
	if len(perms) != 1 || perms[0] != "mail.compose" {
		t.Fatalf("expected [mail.compose], got %v", perms)
	}
	accessToken := tokenData["accessToken"].(string)

	// Userinfo returns permissions
	rec, infoBody := requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/userinfo", nil, nil, map[string]string{
		"Authorization": "Bearer " + accessToken,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("userinfo failed: %d %s", rec.Code, rec.Body.String())
	}
	infoPerms := infoBody["data"].(map[string]any)["permissions"].([]any)
	if len(infoPerms) != 1 || infoPerms[0] != "mail.compose" {
		t.Fatalf("expected userinfo permissions [mail.compose], got %v", infoPerms)
	}

	// App users sync includes permissions (admin automatically has all 3)
	rec, syncBody := requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users?clientId=photolib-mail", nil, nil, map[string]string{
		"X-Idp-Client-Secret": mailSecret,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("app users sync failed: %d %s", rec.Code, rec.Body.String())
	}
	synced := syncBody["data"].([]any)
	if len(synced) != 2 {
		t.Fatalf("expected 2 synced users, got %d", len(synced))
	}
	var adminPermCount int
	for _, raw := range synced {
		u := raw.(map[string]any)
		if u["username"] == "admin" {
			adminPermCount = len(u["permissions"].([]any))
		}
	}
	if adminPermCount != 3 {
		t.Fatalf("expected admin to automatically inherit all 3 permissions, got %d", adminPermCount)
	}

	// Updating minister's permissions revokes existing access token immediately
	rec, _ = requestJSON(t, handler, http.MethodPut, "/api/v1/apps/"+mailAppID, map[string]any{
		"name":           "PhotolibMail",
		"redirectUris":   []string{"https://mail.example.test/auth/callback"},
		"accessPolicy":   "RESTRICTED",
		"allowedUserIds": []string{ministerID},
		"permissions": []map[string]string{
			{"code": "mail.compose", "name": "自定义消息发信"},
			{"code": "mail.templates", "name": "模板管理"},
			{"code": "mail.admin", "name": "邮件系统管理"},
		},
		"userPermissions": map[string][]string{
			ministerID: {"mail.compose", "mail.templates"},
		},
		"enabled": true,
		"version": 1,
	}, adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update app permissions failed: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/userinfo", nil, nil, map[string]string{
		"Authorization": "Bearer " + accessToken,
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old token to be revoked after permission change, got %d", rec.Code)
	}
}
