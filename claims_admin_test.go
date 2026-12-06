package main

import (
	"net/http"
	"testing"
)

// TestAdminDecidesWhichAppsReceiveTheStudentID checks that releasing the student ID is a
// per-application setting an IdP administrator can change at any time (not something fixed to
// PhotoLib), that it takes effect on the next request, and that only administrators can change it.
func TestAdminDecidesWhichAppsReceiveTheStudentID(t *testing.T) {
	store, handler := newTestServer(t)
	cookie, adminID := adminLogin(t, handler)
	photo := registerApp(t, handler, cookie, "photolib", map[string]any{
		"claims": []string{"email", "studentId"}, "studentIdFill": true})
	deplyt := registerApp(t, handler, cookie, "deplyt", nil)
	setStudentID(store, adminID, "2023001")

	appID := func(clientID string) string {
		rec, body := requestJSON(t, handler, http.MethodGet, "/api/v1/apps", nil, cookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list apps: %d %s", rec.Code, rec.Body.String())
		}
		for _, item := range body["data"].([]any) {
			app := item.(map[string]any)
			if app["clientId"] == clientID {
				return app["id"].(string)
			}
		}
		t.Fatalf("app %s not found", clientID)
		return ""
	}
	ids := map[string]string{photo.clientID: appID(photo.clientID), deplyt.clientID: appID(deplyt.clientID)}
	update := func(app testApp, fields map[string]any) (int, map[string]any) {
		payload := map[string]any{"name": app.clientID, "redirectUris": []string{app.redirect},
			"accessPolicy": "ALL_AUTHENTICATED", "enabled": true}
		for k, v := range fields {
			payload[k] = v
		}
		rec, body := requestJSON(t, handler, http.MethodPut, "/api/v1/apps/"+ids[app.clientID], payload, cookie, nil)
		return rec.Code, body
	}
	studentIDFor := func(app testApp) (any, bool) {
		rec, body := requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users/"+adminID, nil, nil, app.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("per-user lookup for %s: %d %s", app.clientID, rec.Code, rec.Body.String())
		}
		value, present := body["data"].(map[string]any)["studentId"]
		return value, present
	}
	fill := func(app testApp) int {
		rec, _ := requestJSON(t, handler, http.MethodPut, "/api/v1/oauth/users/"+adminID+"/student-id",
			map[string]any{"studentId": "2023001"}, nil, app.headers())
		return rec.Code
	}

	// Start: PhotoLib receives it, Deplyt (default claims) does not.
	if value, present := studentIDFor(photo); !present || value != "2023001" {
		t.Fatalf("photolib should start with the student ID, got %v", value)
	}
	if _, present := studentIDFor(deplyt); present {
		t.Fatal("deplyt should start without the student ID")
	}

	// The admin grants it to Deplyt: effective on the very next request.
	if code, body := update(deplyt, map[string]any{"claims": []string{"email", "phone", "wecomUserid", "studentId"}}); code != http.StatusOK {
		t.Fatalf("granting the claim to deplyt failed: %d %v", code, body)
	}
	if value, present := studentIDFor(deplyt); !present || value != "2023001" {
		t.Fatalf("deplyt should now receive the student ID, got %v (present=%v)", value, present)
	}
	// Receiving it does not imply being allowed to fill it in.
	if code := fill(deplyt); code != http.StatusForbidden {
		t.Fatalf("deplyt was not allowed to fill student IDs, got %d", code)
	}

	// Saving an app without the claims field keeps what was configured.
	if code, _ := update(deplyt, map[string]any{"name": "Deplyt renamed"}); code != http.StatusOK {
		t.Fatalf("plain update failed: %d", code)
	}
	if _, present := studentIDFor(deplyt); !present {
		t.Fatal("an update that omits claims must not drop the student ID")
	}

	// The admin takes it away from PhotoLib: no field any more, and filling is refused.
	if code, _ := update(photo, map[string]any{"claims": []string{"email"}, "studentIdFill": true}); code != http.StatusBadRequest {
		t.Fatalf("fill permission without the studentId claim must be rejected, got %d", code)
	}
	if code, body := update(photo, map[string]any{"claims": []string{"email"}, "studentIdFill": false}); code != http.StatusOK {
		t.Fatalf("revoking the claim from photolib failed: %d %v", code, body)
	}
	if _, present := studentIDFor(photo); present {
		t.Fatal("photolib should no longer receive the student ID")
	}
	if code := fill(photo); code != http.StatusForbidden {
		t.Fatalf("photolib should no longer be allowed to fill student IDs, got %d", code)
	}

	// Only IdP administrators can change it.
	store.mu.Lock()
	for key, u := range store.state.Users {
		if u.ID == mustParseID(adminID) {
			u.Admin = false
			store.state.Users[key] = u
		}
	}
	store.mu.Unlock()
	if code, _ := update(photo, map[string]any{"claims": []string{"email", "studentId"}}); code != http.StatusForbidden {
		t.Fatalf("a non-admin must not change an app's claims, got %d", code)
	}
	rec, _ := requestJSON(t, handler, http.MethodPut, "/api/v1/apps/"+ids[photo.clientID],
		map[string]any{"claims": []string{"studentId"}}, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an anonymous request must not change an app's claims, got %d", rec.Code)
	}
}
