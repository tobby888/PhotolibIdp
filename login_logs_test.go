package main

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const logsPath = "/api/v1/login-logs"
const exportPath = logsPath + "/export.csv"

func TestLoginLogAccessAndValidation(t *testing.T) {
	s, h := newTestServer(t)
	admin := adminSession(t, h)
	token := randomToken()
	member := &http.Cookie{Name: sessionCookieName, Value: token}
	s.state.Users[2] = userAccount{ID: 2, Username: "member", Enabled: true}
	s.sessions[token] = webSession{UserID: 2, ExpiresAt: s.now().Add(sessionDuration)}
	for _, path := range []string{logsPath, exportPath} {
		for _, tc := range []struct {
			cookie *http.Cookie
			code   int
		}{{nil, 401}, {member, 403}} {
			rec, _ := requestJSON(t, h, "GET", path, nil, tc.cookie, nil)
			if rec.Code != tc.code || rec.Header().Get("Content-Disposition") != "" || strings.Contains(rec.Body.String(), "admin") {
				t.Fatalf("unauthorized access to %s: %d %s", path, rec.Code, rec.Body)
			}
		}
		for _, query := range []string{"status=unexpected", "from=2026-02-29", "from=2026-03-02&to=2026-03-01", "username=" + strings.Repeat("a", 65)} {
			rec, _ := requestJSON(t, h, "GET", path+"?"+query, nil, admin, nil)
			if rec.Code != 400 || rec.Header().Get("Content-Disposition") != "" {
				t.Fatalf("accepted %s?%s", path, query)
			}
		}
	}
	for _, cursor := range []string{"-1", "0", "bad", "12345678901234567890123"} {
		if rec, _ := requestJSON(t, h, "GET", logsPath+"?before="+cursor, nil, admin, nil); rec.Code != 400 {
			t.Fatalf("accepted cursor %s", cursor)
		}
	}
}

func TestLoginLogsPagingAndExport(t *testing.T) {
	s, h := newTestServer(t)
	testPagingAndExport(t, s, h)
}

func TestMySQLLoginLogsPagingAndExport(t *testing.T) {
	cfg := config{stateDir: t.TempDir(), mysqlDSN: testMySQLDSN(t), publicOrigin: "https://auth.example.test", adminUsername: "admin", adminPassword: "AdminPass123"}
	s, h := openTestMySQL(t, cfg)
	testPagingAndExport(t, s, h)
}

func testPagingAndExport(t *testing.T, s *idpStore, h http.Handler) {
	t.Helper()
	admin := adminSession(t, h)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, beijing).UTC()
	log := loginLog{UserID: 7, Username: "alice", OccurredAt: start, Location: "中国 · 广东,广州", IP: "2001:db8::1",
		BrowserFingerprint: "browserDigest", AltchaCost: 20000, Verification: "VERIFIED", Result: "SUCCESS"}
	var entries []loginLog
	add := func(e loginLog) {
		e.ID = int64(len(entries)) + 2
		entries = append(entries, e)
	}
	for range 500 {
		add(log)
	}
	log.OccurredAt = start.Add(24*time.Hour - time.Microsecond)
	add(log)
	log.OccurredAt = start.Add(24 * time.Hour)
	add(log)
	log.OccurredAt = start.Add(-time.Microsecond)
	add(log)
	log.OccurredAt = start
	log.Username = "Alice"
	add(log)
	log.Username = "alice"
	log.Result = "INVALID_CREDENTIALS"
	log.Verification = "EXEMPT"
	log.AltchaCost = 0
	add(log)
	if s.mysql != nil {
		tx, err := s.mysql.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for _, e := range entries {
			if err := insertLoginLog(t.Context(), tx, e); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	} else {
		s.audit.entries = append(s.audit.entries, entries...)
	}
	const query = "?username=alice&from=2026-01-01&to=2026-01-01&status="
	page := func(q string) ([]any, string) {
		t.Helper()
		rec, body := requestJSON(t, h, "GET", logsPath+q, nil, admin, nil)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" ||
			strings.Contains(rec.Body.String(), s.audit.key) || strings.Contains(rec.Body.String(), "passwordHash") {
			t.Fatalf("invalid login logs response %d", rec.Code)
		}
		data := body["data"].(map[string]any)
		return data["items"].([]any), data["nextBefore"].(string)
	}
	top, before := page(query + "success")
	if len(top) != loginPageSize || before != "473" || top[0].(map[string]any)["id"] != "502" {
		t.Fatal("incorrect first page")
	}
	next, _ := page(query + "success&before=" + before)
	if next[0].(map[string]any)["id"] != "472" {
		t.Fatal("duplicate or missing entry at cursor")
	}
	failure, before := page(query + "failure")
	if len(failure) != 1 || before != "" || failure[0].(map[string]any)["verification"] != "EXEMPT" {
		t.Fatal("result or date filter did not match")
	}
	export := func(q string) [][]string {
		t.Helper()
		rec, _ := requestJSON(t, h, "GET", exportPath+q, nil, admin, nil)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" ||
			rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
			!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") ||
			!bytes.HasPrefix(rec.Body.Bytes(), []byte("\ufeff")) ||
			!strings.Contains(rec.Body.String(), "\r\n") || strings.Contains(rec.Body.String(), s.audit.key) {
			t.Fatalf("unexpected export: %d %v", rec.Code, rec.Header())
		}
		rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\ufeff"))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows[0]) != 10 || rows[0][1] != "登录时间（北京时间）" {
			t.Fatal("missing CSV columns")
		}
		return rows[1:]
	}
	rows := export(query + "success&before=100")
	if len(rows) != 501 || rows[0][1] != "2026-01-01 23:59:59" || rows[500][1] != "2026-01-01 00:00:00" {
		t.Fatal("incomplete export or incorrect timezone")
	}
	for i, row := range rows {
		if row[0] != strconv.Itoa(502-i) || row[2] != "7" || row[3] != "alice" || row[4] != "成功" || row[5] != log.IP ||
			row[6] != log.Location || row[7] != log.BrowserFingerprint || row[8] != "已通过" || row[9] != "20000" {
			t.Fatalf("bad CSV row %d: %v", i, row)
		}
	}
	rows = export(query + "failure")
	if len(rows) != 1 || rows[0][8] != "免验" || rows[0][9] != "" {
		t.Fatal("exemption missing or charged a cost")
	}
	if len(export("?username=unmatched")) != 0 {
		t.Fatal("empty export should have only a header")
	}
}

type onFirstWrite struct {
	http.ResponseWriter
	callback func()
}

func (w *onFirstWrite) Write(p []byte) (int, error) {
	if w.callback != nil {
		w.callback()
		w.callback = nil
	}
	return w.ResponseWriter.Write(p)
}

func TestFileLoginExportDuringRotation(t *testing.T) {
	s, _ := newTestServer(t)
	log := loginLog{OccurredAt: s.now(), Result: "SUCCESS", Verification: "EXEMPT"}
	for i := range maxFileLoginLogs {
		log.ID = int64(i + 1)
		s.audit.entries = append(s.audit.entries, log)
	}
	rec := httptest.NewRecorder()
	w := &onFirstWrite{ResponseWriter: rec, callback: func() {
		// A login arrives after the export has started, evicting ID 1.
		if err := s.audit.appendFile(log); err != nil {
			t.Fatal(err)
		}
	}}
	s.handleExportLoginLogs(w, httptest.NewRequest("GET", exportPath, nil), userAccount{})
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\ufeff"))).ReadAll()
	if err != nil || len(rows) != maxFileLoginLogs+1 || rows[1][0] != strconv.Itoa(maxFileLoginLogs) ||
		rows[maxFileLoginLogs][0] != "1" || s.audit.entries[0].ID != 2 {
		t.Fatalf("history changed mid-export: %d rows including header, error %v", len(rows), err)
	}
}

func TestCSVTextCells(t *testing.T) {
	for _, value := range []string{"=1+1", "+123", "-2", "@cmd", "\r\n=1", " \t＋1", "\ufeff＠test", "－9", "＝5"} {
		if got := csvText(value); got != "\t"+value {
			t.Fatalf("unsafe CSV cell %q", got)
		}
	}
	for _, value := range []string{"alice", "a,b", "中国", "quote\"", "a\nb", ""} {
		if got := csvText(value); got != value {
			t.Fatalf("unexpected escaping %q", got)
		}
	}
}
