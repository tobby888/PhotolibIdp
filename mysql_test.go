package main

import (
	"bytes"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Tests only create/drop a randomly named database which this call created.
// An existing database supplied in the DSN is never selected or modified.
func testMySQLDSN(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("IDP_TEST_MYSQL_DSN")
	if raw == "" {
		t.Skip("set IDP_TEST_MYSQL_DSN to run MySQL integration tests")
	}
	cfg, err := mysql.ParseDSN(raw)
	if err != nil {
		t.Fatal("invalid IDP_TEST_MYSQL_DSN")
	}
	cfg.DBName = ""
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	name := "photolib_idp_test_" + sha256Hex(randomToken())[:16]
	if _, err := db.Exec("CREATE DATABASE " + name + " CHARACTER SET utf8mb4"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP DATABASE " + name); err != nil {
			t.Error(err)
		}
	})
	cfg.DBName = name
	return cfg.FormatDSN()
}

func openTestMySQL(t *testing.T, cfg config) (*idpStore, http.Handler) {
	t.Helper()
	s, err := openStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	h, err := newServerHandler(s)
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func TestMySQLRegistrationAndOAuth(t *testing.T) {
	cfg := config{stateDir: t.TempDir(), mysqlDSN: testMySQLDSN(t), publicOrigin: "https://auth.example.test",
		adminUsername: "admin", adminPassword: "AdminPass123"}
	s, h := openTestMySQL(t, cfg)
	s.mailer = &recordingMailer{}
	s.background = func(f func()) { f() }
	testRegistrationAndOAuth(t, s, h)
	s.close()
	reloaded, h := openTestMySQL(t, cfg)
	if !reflect.DeepEqual(s.state, reloaded.state) {
		t.Fatal("registration or application permissions did not survive restart")
	}
	if code := login(t, h, "newmember@example.test", "MemberPass123"); code != http.StatusOK {
		t.Fatalf("approved member cannot log in after restart: %d", code)
	}
}

func TestMySQLImportsLegacyStateAndLoginHistoryOnce(t *testing.T) {
	dsn := testMySQLDSN(t)
	local, handler := newTestServer(t)
	adminSession(t, handler)
	cfg := config{stateDir: filepath.Dir(local.path), publicOrigin: local.origin, mysqlDSN: dsn, adminPassword: "Ignored12345"}
	now := time.Date(2026, 10, 20, 9, 10, 11, 123456000, time.UTC)
	st := &local.state
	st.SchemaVersion = 0
	st.Settings = siteSettings{Slogan: "摄影部 📷", UpdatedAt: now}
	st.NextUserID, st.NextAppID, st.NextCodeID, st.NextApplicationID = 81, 10, 12, 40
	st.Users[7] = userAccount{ID: 7, Username: "member", StudentID: "S200", DisplayName: "张三",
		Email: "test@example.test", Phone: "123", WecomUserid: "zhang", Enabled: true, MustChangePassword: true, Version: 3}
	st.Users[8] = userAccount{ID: 8, Username: "del.8.old", Deleted: true}
	st.Apps[4] = registeredApp{
		ID: 4, ClientID: "photolib", Name: "相册", Description: "照片", SecretHash: sha256Hex("app-secret"),
		RedirectURIs: []string{"https://example.test/auth?x=1&y=2"}, AllowedUserIDs: []int64{1, 7},
		HomepageURL: "https://example.test", WebhookURL: "https://example.test/hook",
		Permissions:     []appPermissionDef{{Code: "photos", Name: "照片", Description: "管理"}},
		UserPermissions: map[int64][]string{7: {"photos"}}, DefaultPermissions: []string{"photos"},
		Enabled: true, Version: 2, AccessPolicy: "RESTRICTED", CreatedAt: now, UpdatedAt: now,
	}
	st.Apps[5] = registeredApp{ID: 5, ClientID: "custom", Claims: []string{}}
	st.Codes[9] = registrationCode{
		ID: 9, Name: "入社", Code: "TESTCODE", AllowedAppIDs: []int64{4, 5},
		CreatedBy: 1, Enabled: true, MaxUses: 10, UsedCount: 2, Version: 3,
		ValidFrom: now, ValidUntil: now.Add(24 * time.Hour), CreatedAt: now, UpdatedAt: now,
	}
	st.Applications[15] = registrationApplication{
		ID: 15, CodeID: 9, Username: "pending", PendingUsername: "pending", PendingEmail: "pending@example.test",
		DisplayName: "李四", Status: "PENDING", PasswordHash: "pending-hash", Email: "pending@example.test", CreatedAt: now,
	}
	st.Applications[18] = registrationApplication{ID: 18, CodeID: 9, Status: "APPROVED", ReviewerID: 1, ReviewedAt: &now, UserID: 7, UpdatedAt: now}
	if err := local.persistLocked(); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	original, logs := read(local.path), read(local.audit.path)
	expected := st.clone()
	if _, err := migrateState(&expected); err != nil {
		t.Fatal(err)
	}

	s, h := openTestMySQL(t, cfg)
	if !reflect.DeepEqual(s.state, expected) || s.mysql.revision != 1 || s.audit.key != local.audit.key {
		t.Fatal("import did not preserve all fields or apply the legacy claims migration")
	}
	cookie := adminSession(t, h)
	rec, _ := requestJSON(t, h, "PUT", "/api/v1/settings", map[string]string{"slogan": "MySQL 📷"}, cookie, nil)
	if rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	expected.Settings = s.state.Settings
	if !bytes.Equal(original, read(local.path)) || !bytes.Equal(logs, read(local.audit.path)) {
		t.Fatal("import or subsequent updates mutated a JSON source")
	}
	s.close()
	// Even unreadable legacy content must be ignored on a restart.
	for _, path := range []string{local.path, local.audit.path} {
		if err := os.WriteFile(path, []byte("obsolete"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reloaded, h := openTestMySQL(t, cfg)
	if !reflect.DeepEqual(reloaded.state, expected) || reloaded.mysql.revision != 2 {
		t.Fatal("MySQL round trip changed persisted state")
	}
	if reloaded.audit.key != local.audit.key || reloaded.state.Users[1].PasswordHash != local.state.Users[1].PasswordHash {
		t.Fatal("password hash or fingerprint key changed")
	}
	items, err := reloaded.loginLogs(t.Context(), loginFilter{}, 10)
	if err != nil || len(items) != 2 || items[0].ID != 2 || !reflect.DeepEqual(items[1], local.audit.entries[0]) {
		t.Fatalf("expected original log and one SQL login after restart: %v (%d rows)", err, len(items))
	}
	adminSession(t, h)
	if len(reloaded.sessions) != 1 {
		t.Fatal("SQL persistence must not restore sessions")
	}
	cfg.mysqlDSN = ""
	if _, err := openStore(cfg); err == nil || !strings.Contains(err.Error(), "IDP_MYSQL_DSN") {
		t.Fatal("accidental downgrade to local JSON accepted")
	}
}

func TestMySQLMigrationIsAtomicAndRetryable(t *testing.T) {
	cfg := config{stateDir: t.TempDir(), mysqlDSN: testMySQLDSN(t)}
	m, err := openMySQL(cfg.mysqlDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer m.db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := m.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(cfg.stateDir, "idp-state.json")
	reject := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err := openStore(cfg); err == nil {
			s.close()
			t.Fatal("invalid import was accepted")
		}
		var count int
		if err := m.db.QueryRow("SELECT (SELECT COUNT(*) FROM idp_state) + (SELECT COUNT(*) FROM idp_users)").Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial state after failed import: %d, %v", count, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.stateDir, "idp-mysql.enabled")); !os.IsNotExist(err) {
			t.Fatal("written marker for a failed import")
		}
	}
	reject("{")
	reject("null")
	reject(`{"schemaVersion":99}`)
	reject(`{"users":{"1":{"id":2}}}`)
	raw := `{"users":{"4":{"id":4,"username":"test"}},"applications":{"9":{"id":9}}}`
	if err := insertLoginLog(t.Context(), m.db, loginLog{OccurredAt: time.Now(), Result: "SUCCESS"}); err != nil {
		t.Fatal(err)
	}
	reject(raw)
	exec("DELETE FROM idp_login_logs WHERE id=1")
	exec("ALTER TABLE idp_registration_applications ADD CONSTRAINT test_fail CHECK (id <> 9)")
	reject(raw)
	exec("ALTER TABLE idp_registration_applications DROP CHECK test_fail")
	s, _ := openTestMySQL(t, cfg)
	if s.state.NextApplicationID != 10 || s.state.NextUserID != 5 || s.state.NextCodeID != 1 {
		t.Fatal("missing sequences were not reconstructed")
	}
	exec("RENAME TABLE idp_users TO backup_users")
	if broken, err := openStore(cfg); err == nil {
		broken.close()
		t.Fatal("missing identity table silently recreated")
	}
	exec("RENAME TABLE backup_users TO idp_users")
	exec("RENAME TABLE idp_login_logs TO backup_logs")
	if broken, err := openStore(cfg); err == nil {
		broken.close()
		t.Fatal("missing audit table silently recreated")
	}
}

func TestMySQLUpdatesAndRollback(t *testing.T) {
	cfg := config{stateDir: t.TempDir(), mysqlDSN: testMySQLDSN(t), publicOrigin: "https://auth.example.test", adminUsername: "admin", adminPassword: "AdminPass123"}
	s, h := openTestMySQL(t, cfg)
	admin := adminSession(t, h)
	stale, _ := openTestMySQL(t, cfg)
	for id := int64(2); id < 207; id++ {
		s.state.Users[id] = userAccount{ID: id, Username: "member"}
	}
	s.state.NextUserID = 207
	s.state.Apps[8] = registeredApp{ID: 8, AllowedUserIDs: []int64{1, 3}, UserPermissions: map[int64][]string{3: {"view"}}}
	s.state.NextAppID = 9
	if err := s.persistLocked(); err != nil {
		t.Fatal(err)
	}
	stale.state.Settings.Slogan = "old"
	if err := stale.persistLocked(); err == nil || stale.state.Settings.Slogan == "old" {
		t.Fatal("stale writer accepted or its memory not rolled back")
	}
	if _, err := s.mysql.db.Exec("ALTER TABLE idp_users ADD CONSTRAINT test_fail CHECK (username <> 'invalid')"); err != nil {
		t.Fatal(err)
	}
	before := s.state.clone()
	u := s.state.Users[1]
	u.Username = "invalid"
	s.state.Users[1] = u
	delete(s.state.Users, 3)
	s.state.Apps[8].AllowedUserIDs[0] = 99
	delete(s.state.Apps[8].UserPermissions, 3)
	s.state.NextUserID++
	if err := s.persistLocked(); err == nil || !reflect.DeepEqual(before, s.state) {
		t.Fatal("failed transaction did not restore in-memory state")
	}
	reopened, _ := openTestMySQL(t, cfg)
	if !reflect.DeepEqual(reopened.state, before) {
		t.Fatal("partial DB changes after failed write")
	}
	delete(s.state.Apps, 8)
	if err := s.persistLocked(); err != nil {
		t.Fatal(err)
	}
	after, _ := openTestMySQL(t, cfg)
	if len(after.state.Apps) != 0 || len(after.state.Users) != 206 {
		t.Fatal("batch insertion or deletion not durable")
	}

	s.mysql.db.Close()
	rec, _ := requestJSON(t, h, "PUT", "/api/v1/settings", map[string]string{"slogan": "lost"}, admin, nil)
	if rec.Code != 500 || s.state.Settings.Slogan == "lost" {
		t.Fatal("failed update leaked into memory")
	}
	rec, _ = requestLogin(t, h, "admin", "AdminPass123")
	if rec.Code != 503 || len(rec.Result().Cookies()) > 0 || len(s.sessions) != 1 {
		t.Fatal("issued a session even though audit storage failed")
	}
}

func TestMySQLConfigErrorsHideCredentials(t *testing.T) {
	if _, err := loadConfig(".env.example"); err != nil {
		t.Fatalf("sample file should work without a mail service or database: %v", err)
	}
	for _, dsn := range []string{"user:verySecret@tcp(127.0.0.1:1)/", "user:verySecret@tcp(localhost)/test?timeout=verySecret"} {
		if _, err := openMySQL(dsn); err == nil || strings.Contains(err.Error(), "verySecret") {
			t.Fatal("malformed DSN accepted or credentials exposed")
		}
	}
	cfg, err := parseConfig(map[string]string{"IDP_PUBLIC_URL": "https://auth.example.test", "IDP_MYSQL_DSN": " example ", "IDP_GEOIP_DB": " city.mmdb "})
	if err != nil || cfg.mysqlDSN != "example" || cfg.geoIPDB != "city.mmdb" {
		t.Fatal("configuration not loaded")
	}
}

func TestFailedStateChangesPreserveSessionsAndTokens(t *testing.T) {
	s, h := newTestServer(t)
	admin := adminSession(t, h)
	s.state.Users[2] = userAccount{ID: 2, Username: "member", Enabled: true}
	s.state.NextUserID = 3
	s.state.Apps[1] = registeredApp{ID: 1, ClientID: "album", AllowedUserIDs: []int64{2},
		UserPermissions: map[int64][]string{2: {"edit"}}}
	s.state.NextAppID = 2
	if err := s.persistLocked(); err != nil {
		t.Fatal(err)
	}
	s.sessions["member"] = webSession{UserID: 2, ExpiresAt: s.now().Add(sessionDuration)}
	s.accessTokens["token"] = issuedToken{UserID: 2, ClientID: "album"}
	_, signals := trustedDevice(t, s, fingerprints{Browser: randomToken(), Device: randomToken()}, 2)
	s.path = filepath.Join(t.TempDir(), "missing", "state.json")
	before := s.state.clone()
	for _, op := range []struct{ method, path string }{
		{"POST", "/api/v1/users/2/disable"}, {"DELETE", "/api/v1/users/2"}, {"DELETE", "/api/v1/apps/1"},
	} {
		rec, _ := requestJSON(t, h, op.method, op.path, nil, admin, nil)
		if rec.Code != 500 || !reflect.DeepEqual(before, s.state) || len(s.sessions) != 2 ||
			len(s.accessTokens) != 1 || !s.risk.policy(signals, s.now(), true).skip {
			t.Fatalf("%s changed state, sessions or permissions despite failed write", op.path)
		}
	}
}
