package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type loginFilter struct {
	username, status string
	from, until      time.Time
	before           int64
}

func parseLoginFilter(r *http.Request) (loginFilter, error) {
	q := r.URL.Query()
	f := loginFilter{username: cleanUsername(q.Get("username")), status: q.Get("status")}
	if utf8.RuneCountInString(f.username) > 64 || !utf8.ValidString(f.username) {
		return f, errors.New("账号不能超过 64 个字符")
	}
	if f.status != "" && f.status != "success" && f.status != "failure" {
		return f, errors.New("登录结果筛选条件无效")
	}
	for name, dest := range map[string]*time.Time{"from": &f.from, "to": &f.until} {
		if raw := q.Get(name); raw != "" {
			date, err := time.ParseInLocation(time.DateOnly, raw, beijing)
			if err != nil || date.Year() < 1001 || date.Year() > 9998 {
				return f, errors.New("日期格式应为 YYYY-MM-DD")
			}
			*dest = date.UTC()
		}
	}
	if !f.until.IsZero() {
		// Both dates are inclusive in the UI. Use a half-open UTC interval.
		f.until = f.until.AddDate(0, 0, 1)
		if !f.from.Before(f.until) {
			return f, errors.New("开始日期不能晚于结束日期")
		}
	}
	return f, nil
}

func (f loginFilter) matches(e loginLog) bool {
	return (f.before == 0 || e.ID < f.before) &&
		(f.username == "" || e.Username == f.username) &&
		(f.status == "" || (e.Result == "SUCCESS") == (f.status == "success")) &&
		!e.OccurredAt.Before(f.from) && (f.until.IsZero() || e.OccurredAt.Before(f.until))
}

func (s *idpStore) loginLogs(ctx context.Context, f loginFilter, limit int) ([]loginLog, error) {
	items := make([]loginLog, 0, limit)
	if s.mysql == nil {
		s.audit.mu.Lock()
		defer s.audit.mu.Unlock()
		for i := len(s.audit.entries) - 1; i >= 0 && len(items) < limit; i-- {
			if entry := s.audit.entries[i]; f.matches(entry) {
				items = append(items, entry)
			}
		}
		return items, nil
	}
	query := "SELECT " + loginColumns + " FROM idp_login_logs WHERE 1=1"
	var args []any
	if f.before > 0 {
		query += " AND id < ?"
		args = append(args, f.before)
	}
	if f.username != "" {
		query += " AND username = ?"
		args = append(args, f.username)
	}
	if f.status == "success" {
		query += " AND result = 'SUCCESS'"
	} else if f.status == "failure" {
		query += " AND result <> 'SUCCESS'"
	}
	if !f.from.IsZero() {
		query += " AND occurred_at >= ?"
		args = append(args, f.from)
	}
	if !f.until.IsZero() {
		query += " AND occurred_at < ?"
		args = append(args, f.until)
	}
	rows, err := s.mysql.db.QueryContext(ctx, query+" ORDER BY id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e loginLog
		if err := rows.Scan(&e.ID, &e.OccurredAt, &e.UserID, &e.Username, &e.IP, &e.Location,
			&e.BrowserFingerprint, &e.Verification, &e.AltchaCost, &e.Result); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

const loginPageSize = 30

func (s *idpStore) handleListLoginLogs(w http.ResponseWriter, r *http.Request, _ userAccount) {
	f, err := parseLoginFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		f.before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || f.before <= 0 {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "分页参数无效")
			return
		}
	}
	items, err := s.loginLogs(r.Context(), f, loginPageSize+1)
	if err != nil {
		s.logger.Error("read login logs", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法读取登录日志")
		return
	}
	var next string
	if len(items) > loginPageSize {
		items = items[:loginPageSize]
		next = strconv.FormatInt(items[len(items)-1].ID, 10)
	}
	writeOK(w, map[string]any{"items": items, "nextBefore": next})
}

var loginResultLabels = map[string]string{
	"SUCCESS": "成功", "INVALID_CREDENTIALS": "账号或密码错误", "DISABLED": "账号已停用",
	"INVALID_ALTCHA": "人机验证失败", "HONEYPOT": "触发隐藏字段", "INVALID_INPUT": "输入不完整",
	"RATE_LIMITED": "登录限流", "ACCOUNT_CHANGED": "账号状态已变更",
}

var loginVerificationLabels = map[string]string{"VERIFIED": "已通过", "EXEMPT": "免验", "REJECTED": "未通过"}

// CSV quoting alone does not neutralize spreadsheet formulas. A leading
// tab is quoted by encoding/csv and keeps these cells textual in Excel.
func csvText(value string) string {
	trimmed := strings.TrimLeftFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff'
	})
	if first, _ := utf8.DecodeRuneInString(trimmed); strings.ContainsRune("=+-@＝＋－＠", first) {
		return "\t" + value
	}
	return value
}

func (e loginLog) csvRecord() []string {
	var uid, cost string
	if e.UserID != 0 {
		uid = strconv.FormatInt(e.UserID, 10)
	}
	if e.AltchaCost > 0 {
		cost = strconv.Itoa(e.AltchaCost)
	}
	return []string{strconv.FormatInt(e.ID, 10), e.OccurredAt.In(beijing).Format(time.DateTime),
		uid, csvText(e.Username), loginResultLabels[e.Result], csvText(e.IP), csvText(e.Location),
		csvText(e.BrowserFingerprint), loginVerificationLabels[e.Verification], cost}
}

func (s *idpStore) handleExportLoginLogs(w http.ResponseWriter, r *http.Request, _ userAccount) {
	f, err := parseLoginFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	// Fetch a page before sending attachment headers, then follow the same
	// exclusive cursor as the UI. No DB connection is held by a slow client.
	batchSize := 500
	if s.mysql == nil {
		// Snapshot the bounded file history under one lock. A new login
		// could otherwise evict the oldest row before the next batch.
		batchSize = maxFileLoginLogs + 1
	}
	writer := csv.NewWriter(w)
	writer.UseCRLF = true
	controller := http.NewResponseController(w)
	for {
		// Keep the server's 30-second write budget per batch, so a large
		// download making progress isn't cut off at 30 seconds in total.
		_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
		batch, err := s.loginLogs(r.Context(), f, batchSize)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			s.logger.Error("export login logs", "error", err)
			if f.before != 0 {
				// Force an incomplete download instead of a valid but truncated CSV.
				panic(http.ErrAbortHandler)
			}
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法导出登录日志")
			return
		}
		if f.before == 0 {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="login-logs-%s.csv"`, s.now().In(beijing).Format("20060102-150405")))
			if _, err := w.Write([]byte("\ufeff")); err != nil {
				return
			}
			if err := writer.Write([]string{"记录 ID", "登录时间（北京时间）", "用户 ID", "账号", "登录结果", "IP 地址", "登录地点（估算）", "浏览器指纹摘要", "人机验证", "ALTCHA 难度"}); err != nil {
				return
			}
		}
		for _, entry := range batch {
			if err := writer.Write(entry.csvRecord()); err != nil {
				return
			}
		}
		writer.Flush()
		if writer.Error() != nil || len(batch) < batchSize {
			return
		}
		f.before = batch[len(batch)-1].ID
	}
}
