package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestNormalizeStudentID(t *testing.T) {
	cases := map[string]string{
		"2023001":     "2023001",
		" ２０２３ ００１ ":  "2023001",
		"ab-12_c":     "AB-12_C",
		"2023​001":    "2023001",
		"":            "",
		"   ":         "",
		"　s2023　001 ": "S2023001",
	}
	for input, want := range cases {
		got, err := normalizeStudentID(input)
		if err != nil || got != want {
			t.Errorf("normalizeStudentID(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"1", "2023/001", "学号2023", strings.Repeat("9", 65)} {
		if _, err := normalizeStudentID(bad); err == nil {
			t.Errorf("normalizeStudentID(%q) should fail", bad)
		}
	}
}

func TestNormalizePersonName(t *testing.T) {
	if normalizePersonName(" 张 三 ") != normalizePersonName("张三") {
		t.Fatal("spaces must not matter when matching names")
	}
	if normalizePersonName("阿卜杜·热合曼") != normalizePersonName("阿卜杜热合曼") {
		t.Fatal("middle dot must not matter when matching names")
	}
	if normalizePersonName("Ｌｉ Ｌｅｉ") != normalizePersonName("li lei") {
		t.Fatal("full-width and case must not matter when matching names")
	}
}

func TestMigrationReleasesStudentIDsOnlyToPhotoLib(t *testing.T) {
	state := &persistentState{Apps: map[int64]registeredApp{
		1: {ID: 1, ClientID: "photolib"},
		2: {ID: 2, ClientID: "deplyt"},
		3: {ID: 3, ClientID: "custom", Claims: []string{}},
	}}
	changed, err := migrateState(state)
	if err != nil || !changed || state.SchemaVersion != currentSchemaVersion {
		t.Fatalf("migrateState = %v, %v, version %d", changed, err, state.SchemaVersion)
	}
	photo, deplyt := state.Apps[1], state.Apps[2]
	if !photo.releases(claimStudentID) || !photo.StudentIDFill {
		t.Fatalf("photolib should receive and be able to fill student IDs: %+v", photo)
	}
	if deplyt.releases(claimStudentID) || deplyt.StudentIDFill {
		t.Fatalf("deplyt must not receive student IDs: %+v", deplyt)
	}
	for _, claim := range legacyClaims {
		if !deplyt.releases(claim) {
			t.Fatalf("deplyt must keep legacy claim %q", claim)
		}
	}
	if len(state.Apps[3].Claims) != 0 {
		t.Fatal("an app with an explicit (empty) claim set must not be touched")
	}
	if changed, err := migrateState(state); err != nil || changed {
		t.Fatalf("second migration should be a no-op, got %v %v", changed, err)
	}
	state.SchemaVersion = currentSchemaVersion + 1
	if _, err := migrateState(state); err == nil {
		t.Fatal("a newer state file must be refused")
	}
}

func TestOpenStoreMigratesLegacyStateFile(t *testing.T) {
	dir := t.TempDir()
	// A state document as written before schema versioning: no schemaVersion, no claims.
	legacy := `{"nextUserId":10,"nextAppId":10,"users":{"1":{"id":1,"username":"admin","displayName":"管理员","admin":true,"enabled":true,
		"passwordHash":"x","version":1}},"apps":{"2":{"id":2,"clientId":"photolib","name":"PhotoLib","enabled":true,
		"redirectUris":["https://p.example/cb"],"accessPolicy":"ALL_AUTHENTICATED","version":1},
		"3":{"id":3,"clientId":"deplyt","name":"Deplyt","enabled":true,"redirectUris":["https://d.example/cb"],
		"accessPolicy":"RESTRICTED","version":1}}}`
	if err := os.WriteFile(filepath.Join(dir, "idp-state.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig(map[string]string{
		"IDP_PUBLIC_URL":     "https://auth.example.test",
		"IDP_STATE_DIR":      dir,
		"IDP_ADMIN_PASSWORD": "AdminPass123",
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := openStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !store.state.Apps[2].releases(claimStudentID) || store.state.Apps[3].releases(claimStudentID) {
		t.Fatalf("unexpected claims after migration: %+v", store.state.Apps)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "idp-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil || persisted.SchemaVersion != currentSchemaVersion {
		t.Fatalf("migrated state should be persisted with schemaVersion %d: %s", currentSchemaVersion, raw)
	}
}

type testApp struct{ clientID, secret, redirect string }

func adminLogin(t *testing.T, handler http.Handler) (*http.Cookie, string) {
	t.Helper()
	rec, body := requestPassword(t, handler, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": "admin", "password": "AdminPass123"}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Result().Cookies()[0], body["data"].(map[string]any)["user"].(map[string]any)["id"].(string)
}

func registerApp(t *testing.T, handler http.Handler, cookie *http.Cookie, clientID string, extra map[string]any) testApp {
	t.Helper()
	redirect := "https://" + clientID + ".example.test/auth/callback"
	body := map[string]any{"name": clientID, "clientId": clientID, "redirectUris": []string{redirect},
		"accessPolicy": "ALL_AUTHENTICATED"}
	for k, v := range extra {
		body[k] = v
	}
	rec, resp := requestJSON(t, handler, http.MethodPost, "/api/v1/apps", body, cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("register %s failed: %d %s", clientID, rec.Code, rec.Body.String())
	}
	return testApp{clientID, resp["data"].(map[string]any)["clientSecret"].(string), redirect}
}

func (a testApp) headers() map[string]string {
	return map[string]string{"X-Idp-Client-Id": a.clientID, "X-Idp-Client-Secret": a.secret}
}

// exchange runs the authorization-code + PKCE flow for the signed-in session and returns
// the raw token response.
func exchange(t *testing.T, handler http.Handler, cookie *http.Cookie, app testApp) *httptest.ResponseRecorder {
	t.Helper()
	verifier := randomToken()
	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/authorize", map[string]string{
		"clientId": app.clientID, "redirectUri": app.redirect, "state": randomToken(), "codeChallenge": pkceChallenge(verifier),
	}, cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize %s failed: %d %s", app.clientID, rec.Code, rec.Body.String())
	}
	callback, _ := url.Parse(body["data"].(map[string]any)["callbackUrl"].(string))
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/oauth/token", map[string]string{
		"clientId": app.clientID, "clientSecret": app.secret, "code": callback.Query().Get("code"), "verifier": verifier,
	}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("token exchange %s failed: %d %s", app.clientID, rec.Code, rec.Body.String())
	}
	return rec
}

func setStudentID(store *idpStore, id string, studentID string) {
	store.mu.Lock()
	defer store.mu.Unlock()
	for key, u := range store.state.Users {
		if u.ID == mustParseID(id) {
			u.StudentID = studentID
			store.state.Users[key] = u
		}
	}
}

// reopenStore loads the persisted state file again, as a restart would.
func reopenStore(t *testing.T, store *idpStore) *idpStore {
	t.Helper()
	cfg, err := parseConfig(map[string]string{
		"IDP_PUBLIC_URL":     "https://auth.example.test",
		"IDP_STATE_DIR":      filepath.Dir(store.path),
		"IDP_ADMIN_PASSWORD": "AdminPass123",
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

func mustParseID(id string) int64 {
	var n int64
	for _, r := range id {
		n = n*10 + int64(r-'0')
	}
	return n
}

func TestStudentIDClaimIsReleasedPerClient(t *testing.T) {
	store, handler := newTestServer(t)
	cookie, adminID := adminLogin(t, handler)
	photo := registerApp(t, handler, cookie, "photolib", map[string]any{
		"claims": []string{"email", "phone", "wecomUserid", "studentId"}, "studentIdFill": true})
	deplyt := registerApp(t, handler, cookie, "deplyt", nil) // default claims: no student ID
	setStudentID(store, adminID, "2023001")

	// Deplyt: payload unchanged from before (no studentId anywhere) and still small enough for
	// Deplyt's 4 KB response limit; the fields it decodes are present.
	rec := exchange(t, handler, cookie, deplyt)
	if strings.Contains(rec.Body.String(), "studentId") || strings.Contains(rec.Body.String(), "2023001") {
		t.Fatalf("deplyt must not receive the student ID: %s", rec.Body.String())
	}
	if rec.Body.Len() >= 4096 {
		t.Fatalf("token response is %d bytes, Deplyt reads at most 4096", rec.Body.Len())
	}
	var deplytToken struct {
		Data struct {
			ID, Username string
			Admin        bool
			Email        string
			AccessToken  string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &deplytToken); err != nil || deplytToken.Data.ID != adminID ||
		deplytToken.Data.Username != "admin" || !deplytToken.Data.Admin || deplytToken.Data.Email != "admin@example.test" {
		t.Fatalf("deplyt token payload lost legacy fields: %s", rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/userinfo", nil, nil,
		map[string]string{"Authorization": "Bearer " + deplytToken.Data.AccessToken})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "studentId") {
		t.Fatalf("deplyt userinfo must not contain the student ID: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users", nil, nil, deplyt.headers())
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "studentId") {
		t.Fatalf("deplyt user sync must not contain the student ID: %d %s", rec.Code, rec.Body.String())
	}

	// PhotoLib: student ID on the token response (top level and user), userinfo, sync, per-user.
	rec = exchange(t, handler, cookie, photo)
	var photoToken struct {
		Data struct {
			StudentID   string `json:"studentId"`
			AccessToken string `json:"accessToken"`
			User        struct {
				StudentID string `json:"studentId"`
			} `json:"user"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &photoToken); err != nil || photoToken.Data.StudentID != "2023001" ||
		photoToken.Data.User.StudentID != "2023001" {
		t.Fatalf("photolib token payload should carry the student ID: %s", rec.Body.String())
	}
	rec, body := requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/userinfo", nil, nil,
		map[string]string{"Authorization": "Bearer " + photoToken.Data.AccessToken})
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["studentId"] != "2023001" {
		t.Fatalf("photolib userinfo should carry the student ID: %d %s", rec.Code, rec.Body.String())
	}
	rec, body = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users", nil, nil, photo.headers())
	if rec.Code != http.StatusOK || body["data"].([]any)[0].(map[string]any)["studentId"] != "2023001" {
		t.Fatalf("photolib sync should carry the student ID: %d %s", rec.Code, rec.Body.String())
	}
	rec, body = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users/"+adminID, nil, nil, photo.headers())
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["studentId"] != "2023001" {
		t.Fatalf("photolib per-user lookup should carry the student ID: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users/"+adminID, nil, nil,
		map[string]string{"X-Idp-Client-Id": "photolib", "X-Idp-Client-Secret": "wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("per-user lookup needs valid client credentials, got %d", rec.Code)
	}

	// A student ID that is released but empty is sent as "" so PhotoLib can tell "none" apart.
	setStudentID(store, adminID, "")
	rec, body = requestJSON(t, handler, http.MethodGet, "/api/v1/oauth/users/"+adminID, nil, nil, photo.headers())
	if value, present := body["data"].(map[string]any)["studentId"]; rec.Code != http.StatusOK || !present || value != "" {
		t.Fatalf("an empty released student ID should be present as \"\": %s", rec.Body.String())
	}

	// The application's claims can be changed later; studentIdFill needs the studentId claim.
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/apps", map[string]any{
		"name": "bad", "clientId": "badapp", "redirectUris": []string{"https://bad.example.test/cb"},
		"accessPolicy": "ALL_AUTHENTICATED", "claims": []string{"email"}, "studentIdFill": true,
	}, cookie, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("studentIdFill without the studentId claim should be rejected, got %d", rec.Code)
	}
	rec, _ = requestJSON(t, handler, http.MethodPost, "/api/v1/apps", map[string]any{
		"name": "bad", "clientId": "badapp", "redirectUris": []string{"https://bad.example.test/cb"},
		"accessPolicy": "ALL_AUTHENTICATED", "claims": []string{"password"},
	}, cookie, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown claims should be rejected, got %d", rec.Code)
	}
}

func createUser(t *testing.T, handler http.Handler, cookie *http.Cookie, username, displayName, studentID string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return requestJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"username": username, "displayName": displayName, "studentId": studentID,
	}, cookie, nil)
}

func userData(body map[string]any) map[string]any {
	return body["data"].(map[string]any)["user"].(map[string]any)
}

func TestAdminManagesStudentIDs(t *testing.T) {
	_, handler := newTestServer(t)
	cookie, _ := adminLogin(t, handler)

	rec, body := createUser(t, handler, cookie, "zhangsan", "张三", " ２０２３ａ０１ ")
	if rec.Code != http.StatusOK || userData(body)["studentId"] != "2023A01" {
		t.Fatalf("create with student ID failed: %d %s", rec.Code, rec.Body.String())
	}
	user := userData(body)
	if rec, _ := createUser(t, handler, cookie, "lisi", "李四", "2023a01"); rec.Code != http.StatusConflict {
		t.Fatalf("a duplicate student ID (any case) should be rejected, got %d", rec.Code)
	}
	if rec, _ := createUser(t, handler, cookie, "wangwu", "王五", "20/23"); rec.Code != http.StatusBadRequest {
		t.Fatalf("an invalid student ID should be rejected, got %d", rec.Code)
	}

	update := func(fields map[string]any) (*httptest.ResponseRecorder, map[string]any) {
		payload := map[string]any{"username": "zhangsan", "displayName": "张三", "enabled": true, "version": user["version"]}
		for k, v := range fields {
			payload[k] = v
		}
		rec, body := requestJSON(t, handler, http.MethodPut, "/api/v1/users/"+user["id"].(string), payload, cookie, nil)
		if rec.Code == http.StatusOK {
			user = body["data"].(map[string]any)
		}
		return rec, body
	}
	// An older client that does not send studentId leaves it alone.
	if rec, _ := update(nil); rec.Code != http.StatusOK || user["studentId"] != "2023A01" {
		t.Fatalf("omitted studentId must keep the stored value: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := update(map[string]any{"studentId": "2023b02"}); rec.Code != http.StatusOK || user["studentId"] != "2023B02" {
		t.Fatalf("edit student ID failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := update(map[string]any{"studentId": ""}); rec.Code != http.StatusOK || user["studentId"] != nil {
		t.Fatalf("clearing the student ID failed: %d %s", rec.Code, rec.Body.String())
	}
	// The cleared ID is free again; the list search finds users by student ID.
	if rec, _ := createUser(t, handler, cookie, "lisi", "李四", "2023B02"); rec.Code != http.StatusOK {
		t.Fatalf("a released student ID should be reusable, got %d %s", rec.Code, rec.Body.String())
	}
	rec, body = requestJSON(t, handler, http.MethodGet, "/api/v1/users?keyword=2023b02", nil, cookie, nil)
	if rec.Code != http.StatusOK || len(body["data"].([]any)) != 1 {
		t.Fatalf("search by student ID failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestApplicationFillsMissingStudentIDOnly(t *testing.T) {
	store, handler := newTestServer(t)
	cookie, adminID := adminLogin(t, handler)
	photo := registerApp(t, handler, cookie, "photolib", map[string]any{
		"claims": []string{"studentId"}, "studentIdFill": true})
	readOnly := registerApp(t, handler, cookie, "reader", map[string]any{"claims": []string{"studentId"}})
	_, other := createUser(t, handler, cookie, "other", "其他人", "2023999")

	fill := func(app testApp, userID, value string) *httptest.ResponseRecorder {
		rec, _ := requestJSON(t, handler, http.MethodPut, "/api/v1/oauth/users/"+userID+"/student-id",
			map[string]string{"studentId": value}, nil, app.headers())
		return rec
	}
	if rec := fill(readOnly, adminID, "2023001"); rec.Code != http.StatusForbidden {
		t.Fatalf("an app without studentIdFill must not write student IDs, got %d", rec.Code)
	}
	if rec := fill(testApp{clientID: "photolib", secret: "nope"}, adminID, "2023001"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad client credentials must be rejected, got %d", rec.Code)
	}
	if rec := fill(photo, adminID, "x"); rec.Code != http.StatusBadRequest {
		t.Fatalf("an invalid student ID must be rejected, got %d", rec.Code)
	}
	if rec := fill(photo, adminID, "2023999"); rec.Code != http.StatusConflict {
		t.Fatalf("a student ID held by another account must be rejected, got %d", rec.Code)
	}
	if rec := fill(photo, "999999", "2023001"); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown account must be 404, got %d", rec.Code)
	}
	rec := fill(photo, adminID, " 2023001 ")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"studentId":"2023001"`) {
		t.Fatalf("filling an empty student ID failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := fill(photo, adminID, "2023001"); rec.Code != http.StatusOK {
		t.Fatalf("repeating the same value should be idempotent, got %d", rec.Code)
	}
	if rec := fill(photo, adminID, "2023002"); rec.Code != http.StatusConflict {
		t.Fatalf("an application must not change a recorded student ID, got %d", rec.Code)
	}
	if rec := fill(photo, userData(other)["id"].(string), "2023003"); rec.Code != http.StatusConflict {
		t.Fatalf("an application must not overwrite another recorded student ID, got %d", rec.Code)
	}

	// Persisted: a restart sees the filled value.
	reopened := reopenStore(t, store)
	if got := reopened.state.Users[mustParseID(adminID)].StudentID; got != "2023001" {
		t.Fatalf("filled student ID not persisted, got %q", got)
	}
}

func TestCleanCellAndColumnNames(t *testing.T) {
	cases := map[string]string{
		"2023001234.0":    "2023001234",
		"2.023001234E9":   "2023001234",
		"2.023001234e+09": "2023001234",
		" 张三 ":            "张三",
		"2023.5":          "2023.5",
		"00123":           "00123",
		"S2023":           "S2023",
		"1e20":            "1e20",
	}
	for in, want := range cases {
		if got := cleanCell(in); got != want {
			t.Errorf("cleanCell(%q) = %q, want %q", in, got, want)
		}
	}
	for index, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 701: "ZZ", 702: "AAA"} {
		if got := columnName(index); got != want {
			t.Errorf("columnName(%d) = %q, want %q", index, got, want)
		}
	}
}

func TestSuggestImportColumns(t *testing.T) {
	headers := func(labels ...string) []importHeader {
		out := make([]importHeader, len(labels))
		for i, l := range labels {
			out[i] = importHeader{Index: i, Column: columnName(i), Label: l}
		}
		return out
	}
	tests := []struct {
		labels          []string
		name, studentID int
	}{
		{[]string{"序号", "姓名", "学号", "班级"}, 1, 2},
		{[]string{"学生学号", "学生姓名"}, 1, 0},
		{[]string{"Student ID", "Name"}, 1, 0},
		{[]string{"学号（必填）", "真实姓名", "姓名拼音"}, 1, 0},
		{[]string{"用户名", "联系电话"}, -1, -1},
		{[]string{"姓名学号", "姓名"}, 1, 0},
	}
	for _, tc := range tests {
		name, sid := suggestImportColumns(headers(tc.labels...))
		if name != tc.name || sid != tc.studentID {
			t.Errorf("suggest(%v) = name %d, studentID %d; want %d, %d", tc.labels, name, sid, tc.name, tc.studentID)
		}
	}
}

func rosterXLSX(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	f.SetSheetName("Sheet1", "名单")
	rows := [][]any{
		nil, // blank first row: header is the first non-empty row
		{"序号", "学生姓名", "学号", "备注"},
		{1, "张三", 2023001, ""}, // numeric student ID
		{2, "李 四", "2023002", ""},
		nil, // blank spacer row is skipped
		{3, "王五", "２０２３００３", "全角"},
	}
	for i, row := range rows {
		if row == nil {
			continue
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow("名单", cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	// A cell formatted as a number with thousands separators must still come back as digits.
	style, _ := f.NewStyle(&excelize.Style{NumFmt: 3})
	_ = f.SetCellStyle("名单", "C3", "C3", style)
	if _, err := f.NewSheet("其他"); err != nil {
		t.Fatal(err)
	}
	_ = f.SetCellValue("其他", "A1", "姓名")
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadWorkbookXLSX(t *testing.T) {
	book, err := readWorkbook(rosterXLSX(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(book.Sheets, ",") != "名单,其他" || book.Sheet != "名单" {
		t.Fatalf("unexpected sheets: %v / %q", book.Sheets, book.Sheet)
	}
	table, err := extractImportTable(book.Rows)
	if err != nil {
		t.Fatal(err)
	}
	if table.HeaderRow != 2 || len(table.Headers) != 4 || table.Headers[2].Label != "学号" {
		t.Fatalf("unexpected header: row %d %+v", table.HeaderRow, table.Headers)
	}
	if len(table.Rows) != 3 || table.Rows[0].RowNumber != 3 || table.Rows[0].Cells[2] != "2023001" ||
		table.Rows[2].RowNumber != 6 {
		t.Fatalf("unexpected rows: %+v", table.Rows)
	}
	if name, sid := suggestImportColumns(table.Headers); name != 1 || sid != 2 {
		t.Fatalf("suggested columns %d/%d", name, sid)
	}
	if other, err := readWorkbook(rosterXLSX(t), "其他"); err != nil || other.Sheet != "其他" {
		t.Fatalf("selecting a sheet failed: %v %v", other.Sheet, err)
	}
	if _, err := readWorkbook(rosterXLSX(t), "不存在"); err == nil {
		t.Fatal("an unknown sheet must be an error")
	}
}

func TestReadWorkbookXLS(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "roster.xls"))
	if err != nil {
		t.Fatal(err)
	}
	book, err := readWorkbook(data, "")
	if err != nil {
		t.Fatal(err)
	}
	table, err := extractImportTable(book.Rows)
	if err != nil {
		t.Fatal(err)
	}
	name, sid := suggestImportColumns(table.Headers)
	if name < 0 || sid < 0 || len(table.Rows) != 3 {
		t.Fatalf("unexpected xls table: %+v (name %d, sid %d)", table, name, sid)
	}
	want := [][2]string{{"张三", "2023001"}, {"李四", "2023002"}, {"王五", "s2023003"}} // cells are raw; normalization happens at preview
	for i, row := range table.Rows {
		if row.Cells[name] != want[i][0] || row.Cells[sid] != want[i][1] {
			t.Fatalf("row %d = %v, want %v", i, row.Cells, want[i])
		}
	}
}

func TestReadWorkbookRejectsOtherFiles(t *testing.T) {
	inputs := map[string][]byte{
		"csv":         []byte("姓名,学号\n张三,2023001\n"),
		"empty":       nil,
		"corrupt xls": append(append([]byte{}, xlsMagic...), bytes.Repeat([]byte{0xFF}, 600)...),
		"corrupt zip": append(append([]byte{}, xlsxMagic...), []byte("not really a zip")...),
	}
	for name, data := range inputs {
		if _, err := readWorkbook(data, ""); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := extractImportTable([][]string{{"", " "}, nil}); err == nil {
		t.Error("a sheet without any content must be an error")
	}
}

func previewUsers() []userAccount {
	return []userAccount{
		{ID: 1, Username: "zhangsan", DisplayName: "张三"},
		{ID: 2, Username: "lisi", DisplayName: "李四", StudentID: "2023002"},
		{ID: 3, Username: "wang1", DisplayName: "王五"},
		{ID: 4, Username: "wang2", DisplayName: "王 五"},
		{ID: 5, Username: "zhao", DisplayName: "赵六", StudentID: "2023009"},
		{ID: 6, Username: "gone", DisplayName: "钱七", Deleted: true},
		{ID: 7, Username: "sun", DisplayName: "孙八"},
	}
}

func TestBuildImportPreviewClassifiesRows(t *testing.T) {
	rows := []importRow{
		{RowNumber: 2, Name: "张三", StudentID: "2023001"},               // DUPLICATE (张三 twice)
		{RowNumber: 3, Name: "李四", StudentID: "2023002"},               // UNCHANGED
		{RowNumber: 4, Name: "王五", StudentID: "2023005"},               // AMBIGUOUS (two 王五)
		{RowNumber: 5, Name: "钱七", StudentID: "2023007"},               // UNMATCHED (deleted)
		{RowNumber: 6, Name: "孙八", StudentID: "2023009"},               // CONFLICT (赵六 holds it)
		{RowNumber: 7, Name: "周九", StudentID: "2023010"},               // UNMATCHED
		{RowNumber: 8, Name: "孙八", StudentID: "bad/id"},                // INVALID
		{RowNumber: 9, Name: "", StudentID: "2023011"},                 // INVALID (no name)
		{RowNumber: 10, Name: "王五", StudentID: "2023012", UserID: "4"}, // READY (manual choice)
		{RowNumber: 11, Name: "张三", StudentID: "2023020"},              // DUPLICATE (张三 twice)
		{RowNumber: 12, Name: "李四", StudentID: ""},                     // INVALID (empty ID)
	}
	got := buildImportPreview(previewUsers(), rows)
	want := map[int]string{2: importDuplicate, 3: importUnchanged, 4: importAmbiguous, 5: importUnmatched,
		6: importConflict, 7: importUnmatched, 8: importInvalid, 9: importInvalid, 10: importReady,
		11: importDuplicate, 12: importInvalid}
	for _, row := range got {
		if row.Status != want[row.RowNumber] {
			t.Errorf("row %d: status %s (%s), want %s", row.RowNumber, row.Status, row.Message, want[row.RowNumber])
		}
	}
	if len(got[2].Candidates) != 2 {
		t.Errorf("ambiguous row should list both candidates, got %+v", got[2].Candidates)
	}
	if !got[8].ManualMatch || got[8].UserID != "4" {
		t.Errorf("manual choice not honoured: %+v", got[8])
	}

	// Without the second 张三 row the first one is ready, and the same student ID twice is a duplicate.
	got = buildImportPreview(previewUsers(), []importRow{
		{RowNumber: 2, Name: "张三", StudentID: "2023001"},
		{RowNumber: 3, Name: "孙八", StudentID: "2023001"},
	})
	if got[0].Status != importDuplicate || got[1].Status != importDuplicate {
		t.Errorf("the same student ID on two rows must be flagged: %+v", got)
	}
	got = buildImportPreview(previewUsers(), []importRow{{RowNumber: 2, Name: " 张 三 ", StudentID: "2023001"}})
	if got[0].Status != importReady || got[0].UserID != "1" {
		t.Errorf("name matching should ignore spaces: %+v", got[0])
	}
}

func TestBuildImportPreviewAllowsSwaps(t *testing.T) {
	// 李四 (2023002) and 赵六 (2023009) exchange student IDs: neither row is a conflict.
	got := buildImportPreview(previewUsers(), []importRow{
		{RowNumber: 2, Name: "李四", StudentID: "2023009"},
		{RowNumber: 3, Name: "赵六", StudentID: "2023002"},
	})
	for _, row := range got {
		if row.Status != importReady {
			t.Errorf("swap row %d: %s (%s)", row.RowNumber, row.Status, row.Message)
		}
	}
}

func userMap(users []userAccount) map[int64]userAccount {
	out := make(map[int64]userAccount, len(users))
	for _, u := range users {
		out[u.ID] = u
	}
	return out
}

func TestPlanStudentIDAssignments(t *testing.T) {
	users := userMap(previewUsers())
	changes, problems := planStudentIDAssignments(users, []importAssignment{
		{RowNumber: 2, UserID: "2", StudentID: "2023009"},
		{RowNumber: 3, UserID: "5", StudentID: "2023002"},
		{RowNumber: 4, UserID: "1", StudentID: " 2023001 "},
		{RowNumber: 5, UserID: "7", StudentID: "2023007"},
	})
	if len(problems) != 0 || len(changes) != 4 || changes[2] != "2023009" || changes[5] != "2023002" || changes[1] != "2023001" {
		t.Fatalf("swap + new assignments should be accepted: %v %v", changes, problems)
	}

	_, problems = planStudentIDAssignments(users, []importAssignment{{RowNumber: 2, UserID: "1", StudentID: "2023002"}})
	if len(problems) != 1 || problems[0].RowNumber != 2 {
		t.Fatalf("taking another account's ID must be rejected: %v", problems)
	}
	_, problems = planStudentIDAssignments(users, []importAssignment{
		{RowNumber: 2, UserID: "1", StudentID: "2023100"},
		{RowNumber: 3, UserID: "1", StudentID: "2023101"},
		{RowNumber: 4, UserID: "6", StudentID: "2023102"},
		{RowNumber: 5, UserID: "7", StudentID: "??"},
		{RowNumber: 6, UserID: "x", StudentID: "2023103"},
		{RowNumber: 7, UserID: "3", StudentID: "2023104"},
		{RowNumber: 8, UserID: "4", StudentID: "2023104"},
	})
	rowsWithProblems := map[int]bool{}
	for _, p := range problems {
		rowsWithProblems[p.RowNumber] = true
	}
	for _, row := range []int{3, 4, 5, 6, 8} {
		if !rowsWithProblems[row] {
			t.Errorf("row %d should be reported: %v", row, problems)
		}
	}
	changes, problems = planStudentIDAssignments(users, []importAssignment{{UserID: "2", StudentID: "2023002"}})
	if len(problems) != 0 || len(changes) != 0 {
		t.Fatalf("re-importing the current value is a no-op: %v %v", changes, problems)
	}
}

func multipartRequest(t *testing.T, path string, cookie *http.Cookie, fileName string, data []byte, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = writer.WriteField(k, v)
	}
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Origin", "https://auth.example.test")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func TestStudentIDImportEndToEnd(t *testing.T) {
	store, handler := newTestServer(t)
	cookie, _ := adminLogin(t, handler)
	_, zhang := createUser(t, handler, cookie, "zhangsan", "张三", "")
	_, li := createUser(t, handler, cookie, "lisi", "李四", "")
	_, _ = createUser(t, handler, cookie, "wangwu", "王五", "")

	// Parse: only administrators.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, multipartRequest(t, "/api/v1/student-id-imports/parse", nil, "roster.xlsx", rosterXLSX(t), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("parse without a session should be 401, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, multipartRequest(t, "/api/v1/student-id-imports/parse", cookie, "roster.xlsx", rosterXLSX(t), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("parse failed: %d %s", rec.Code, rec.Body.String())
	}
	var parsed struct {
		Data struct {
			Sheet                    string         `json:"sheet"`
			Rows                     []importRawRow `json:"rows"`
			Headers                  []importHeader `json:"headers"`
			SuggestedNameColumn      int            `json:"suggestedNameColumn"`
			SuggestedStudentIDColumn int            `json:"suggestedStudentIdColumn"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil || parsed.Data.SuggestedNameColumn != 1 ||
		parsed.Data.SuggestedStudentIDColumn != 2 || len(parsed.Data.Rows) != 3 {
		t.Fatalf("unexpected parse result: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, multipartRequest(t, "/api/v1/student-id-imports/parse", cookie, "roster.csv", []byte("a,b\n"), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a non-Excel file should be 400, got %d", rec.Code)
	}

	// Preview with the mapping the administrator confirmed.
	var rows []importRow
	for _, r := range parsed.Data.Rows {
		rows = append(rows, importRow{RowNumber: r.RowNumber, Name: r.Cells[1], StudentID: r.Cells[2]})
	}
	rec, body := requestJSON(t, handler, http.MethodPost, "/api/v1/student-id-imports/preview",
		map[string]any{"rows": rows}, cookie, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["summary"].(map[string]any)["READY"] != float64(3) {
		t.Fatalf("preview should find three ready rows: %d %s", rec.Code, rec.Body.String())
	}

	// A commit with a clash writes nothing at all.
	zhangID, liID := userData(zhang)["id"].(string), userData(li)["id"].(string)
	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/student-id-imports/commit", map[string]any{
		"assignments": []map[string]any{
			{"rowNumber": 3, "userId": zhangID, "studentId": "2023001"},
			{"rowNumber": 4, "userId": liID, "studentId": "2023001"},
		},
	}, cookie, nil)
	if rec.Code != http.StatusBadRequest || len(body["details"].([]any)) == 0 {
		t.Fatalf("a clashing commit should be rejected with details: %d %s", rec.Code, rec.Body.String())
	}
	if store.state.Users[mustParseID(zhangID)].StudentID != "" {
		t.Fatal("a rejected commit must not write anything")
	}

	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/student-id-imports/commit", map[string]any{
		"assignments": []map[string]any{
			{"rowNumber": 3, "userId": zhangID, "studentId": "2023001"},
			{"rowNumber": 4, "userId": liID, "studentId": "2023002"},
		},
	}, cookie, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["updated"] != float64(2) {
		t.Fatalf("commit failed: %d %s", rec.Code, rec.Body.String())
	}
	reopened := reopenStore(t, store)
	if reopened.state.Users[mustParseID(zhangID)].StudentID != "2023001" ||
		reopened.state.Users[mustParseID(liID)].StudentID != "2023002" {
		t.Fatal("committed student IDs were not persisted")
	}

	// Re-running the preview now reports the rows as unchanged.
	rec, body = requestJSON(t, handler, http.MethodPost, "/api/v1/student-id-imports/preview",
		map[string]any{"rows": rows[:2]}, cookie, nil)
	if rec.Code != http.StatusOK || body["data"].(map[string]any)["summary"].(map[string]any)["UNCHANGED"] != float64(2) {
		t.Fatalf("preview after commit should report unchanged rows: %s", rec.Body.String())
	}
}
