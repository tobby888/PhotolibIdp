package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Student-ID roster import, in three stateless steps driven by the admin console:
//
//  1. parse   — upload an .xlsx/.xls; get the sheet list, the header row, the data rows and a
//     suggested name / student-ID column. Nothing about column names is hard-coded: the
//     administrator picks (or confirms) both columns.
//  2. preview — send {rowNumber, name, studentId[, userId]} rows built from the chosen columns;
//     each row is matched to an account by display name and classified (ready, unchanged,
//     unmatched, ambiguous, duplicate, conflict, invalid). The administrator can re-run it
//     after picking accounts or editing IDs by hand.
//  3. commit  — send the confirmed {userId, studentId} assignments. They are validated as a
//     whole (the result must keep student IDs unique; swaps are fine) and applied in one
//     persisted write, or not at all.

const maxImportJSONBytes = 2 << 20

// Preview row statuses. Only READY rows change anything when committed as suggested.
const (
	importReady     = "READY"
	importUnchanged = "UNCHANGED"
	importUnmatched = "UNMATCHED"
	importAmbiguous = "AMBIGUOUS"
	importDuplicate = "DUPLICATE"
	importConflict  = "CONFLICT"
	importInvalid   = "INVALID"
)

type importRow struct {
	RowNumber int    `json:"rowNumber"`
	Name      string `json:"name"`
	StudentID string `json:"studentId"`
	// UserID, when set, is the administrator's explicit choice and overrides name matching.
	UserID string `json:"userId,omitempty"`
}

type importCandidate struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email,omitempty"`
	StudentID   string `json:"studentId,omitempty"`
}

type importPreviewRow struct {
	RowNumber        int               `json:"rowNumber"`
	Name             string            `json:"name"`
	StudentID        string            `json:"studentId"`
	Status           string            `json:"status"`
	Message          string            `json:"message,omitempty"`
	UserID           string            `json:"userId,omitempty"`
	ManualMatch      bool              `json:"manualMatch,omitempty"`
	CurrentStudentID string            `json:"currentStudentId,omitempty"`
	Candidates       []importCandidate `json:"candidates"`
}

func candidateOf(u userAccount) importCandidate {
	return importCandidate{ID: strconv.FormatInt(u.ID, 10), Username: u.Username,
		DisplayName: u.DisplayName, Email: u.Email, StudentID: u.StudentID}
}

func describeAccount(u userAccount) string {
	return u.DisplayName + "（@" + u.Username + "）"
}

// buildImportPreview matches roster rows to accounts and classifies each row. It is a pure
// function of the live accounts and the rows, so the console can call preview repeatedly.
func buildImportPreview(users []userAccount, rows []importRow) []importPreviewRow {
	live := make([]userAccount, 0, len(users))
	for _, u := range users {
		if !u.Deleted {
			live = append(live, u)
		}
	}
	slices.SortFunc(live, func(a, b userAccount) int { return cmp.Compare(a.ID, b.ID) })
	byID := make(map[string]userAccount, len(live))
	byName := make(map[string][]userAccount)
	for _, u := range live {
		byID[strconv.FormatInt(u.ID, 10)] = u
		if key := normalizePersonName(u.DisplayName); key != "" {
			byName[key] = append(byName[key], u)
		}
	}

	result := make([]importPreviewRow, len(rows))
	for i, row := range rows {
		out := importPreviewRow{RowNumber: row.RowNumber, Name: strings.TrimSpace(row.Name), Candidates: []importCandidate{}}
		for _, u := range byName[normalizePersonName(row.Name)] {
			out.Candidates = append(out.Candidates, candidateOf(u))
		}
		studentID, err := normalizeStudentID(row.StudentID)
		out.StudentID = studentID
		if err != nil {
			out.StudentID = strings.TrimSpace(row.StudentID)
		}
		switch {
		case row.UserID != "":
			u, ok := byID[row.UserID]
			if !ok {
				out.Status, out.Message = importInvalid, "所选账号不存在或已删除"
			} else {
				out.UserID, out.ManualMatch, out.CurrentStudentID = row.UserID, true, u.StudentID
			}
		case out.Name == "":
			out.Status, out.Message = importInvalid, "姓名为空"
		case len(out.Candidates) == 0:
			out.Status, out.Message = importUnmatched, "没有显示姓名与之相同的账号，可手动选择账号"
		case len(out.Candidates) > 1:
			out.Status, out.Message = importAmbiguous, fmt.Sprintf("有 %d 个同名账号，请手动选择", len(out.Candidates))
		default:
			out.UserID, out.CurrentStudentID = out.Candidates[0].ID, out.Candidates[0].StudentID
		}
		if out.Status == "" {
			switch {
			case err != nil:
				out.Status, out.Message = importInvalid, err.Error()
			case studentID == "":
				out.Status, out.Message = importInvalid, "学号为空"
			}
		}
		result[i] = out
	}

	// Rows still unclassified would write something: an account and a valid student ID.
	pending := func(r importPreviewRow) bool { return r.Status == "" }
	idRows := make(map[string][]int)
	userRows := make(map[string][]int)
	for _, r := range result {
		if pending(r) {
			idRows[r.StudentID] = append(idRows[r.StudentID], r.RowNumber)
			userRows[r.UserID] = append(userRows[r.UserID], r.RowNumber)
		}
	}
	planned := make(map[string]string) // account ID -> student ID it would receive
	for i, r := range result {
		if !pending(r) {
			continue
		}
		if rowsWithID := idRows[r.StudentID]; len(rowsWithID) > 1 {
			result[i].Status, result[i].Message = importDuplicate, "学号在表格中重复出现（第 "+joinRows(rowsWithID)+" 行）"
			continue
		}
		if rowsForUser := userRows[r.UserID]; len(rowsForUser) > 1 {
			result[i].Status, result[i].Message = importDuplicate, "同一账号对应表格中的多行（第 "+joinRows(rowsForUser)+" 行）"
			continue
		}
		planned[r.UserID] = r.StudentID
	}
	for i, r := range result {
		if !pending(r) {
			continue
		}
		if strings.EqualFold(r.CurrentStudentID, r.StudentID) {
			result[i].Status, result[i].Message = importUnchanged, "账号已登记同一学号"
			continue
		}
		var owner *userAccount
		for _, u := range live {
			if u.StudentID != "" && strings.EqualFold(u.StudentID, r.StudentID) && strconv.FormatInt(u.ID, 10) != r.UserID {
				owner = &u
				break
			}
		}
		if owner != nil {
			// Not a conflict when the current holder is given a different ID in this same
			// import: the commit checks the end state, so the two accounts simply swap.
			next, reassigned := planned[strconv.FormatInt(owner.ID, 10)]
			if !reassigned || strings.EqualFold(next, r.StudentID) {
				result[i].Status, result[i].Message = importConflict, "学号已登记在 "+describeAccount(*owner)+" 名下"
				continue
			}
		}
		result[i].Status = importReady
		if r.CurrentStudentID != "" {
			result[i].Message = "将把原学号 " + r.CurrentStudentID + " 改为 " + r.StudentID
		}
	}
	return result
}

func joinRows(rows []int) string {
	parts := make([]string, len(rows))
	for i, n := range rows {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, "、")
}

type importAssignment struct {
	RowNumber int    `json:"rowNumber,omitempty"`
	UserID    string `json:"userId"`
	StudentID string `json:"studentId"`
}

type importProblem struct {
	RowNumber int    `json:"rowNumber,omitempty"`
	UserID    string `json:"userId,omitempty"`
	Message   string `json:"message"`
}

// planStudentIDAssignments validates a commit against the live accounts and returns the
// student ID each account will hold afterwards (only accounts whose value changes). The
// uniqueness check is on the end state, so two accounts may swap IDs in one import.
func planStudentIDAssignments(users map[int64]userAccount, assignments []importAssignment) (map[int64]string, []importProblem) {
	var problems []importProblem
	next := make(map[int64]string, len(assignments))
	rowOf := make(map[int64]int)
	for _, a := range assignments {
		fail := func(message string) {
			problems = append(problems, importProblem{RowNumber: a.RowNumber, UserID: a.UserID, Message: message})
		}
		id, err := strconv.ParseInt(strings.TrimSpace(a.UserID), 10, 64)
		u, ok := users[id]
		if err != nil || !ok || u.Deleted {
			fail("账号不存在或已删除")
			continue
		}
		studentID, err := normalizeStudentID(a.StudentID)
		if err != nil {
			fail(err.Error())
			continue
		}
		if studentID == "" {
			fail("学号为空")
			continue
		}
		if row, dup := rowOf[id]; dup {
			fail(fmt.Sprintf("账号 %s 在本次导入中出现了两次（另见第 %d 行）", describeAccount(u), row))
			continue
		}
		rowOf[id] = a.RowNumber
		next[id] = studentID
	}

	ids := make([]int64, 0, len(users))
	for id := range users {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	holder := make(map[string]int64)
	for _, id := range ids {
		u := users[id]
		if u.Deleted {
			continue
		}
		value := u.StudentID
		if v, ok := next[id]; ok {
			value = v
		}
		if value == "" {
			continue
		}
		key := strings.ToUpper(value)
		other, taken := holder[key]
		if !taken {
			holder[key] = id
			continue
		}
		// Blame the account this import assigns; if both were assigned, the later one.
		blame, clash := id, other
		if _, assigned := next[id]; !assigned {
			blame, clash = other, id
		}
		problems = append(problems, importProblem{RowNumber: rowOf[blame], UserID: strconv.FormatInt(blame, 10),
			Message: "学号 " + value + " 将与 " + describeAccount(users[clash]) + " 重复"})
	}

	changes := make(map[int64]string)
	for id, value := range next {
		if users[id].StudentID != value {
			changes[id] = value
		}
	}
	slices.SortFunc(problems, func(a, b importProblem) int { return cmp.Compare(a.RowNumber, b.RowNumber) })
	return changes, problems
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	return json.NewDecoder(body).Decode(dst)
}

func (s *idpStore) handleParseStudentIDImport(w http.ResponseWriter, r *http.Request, _ userAccount) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportFileBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "Excel 文件不能超过 10 MB")
			return
		}
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请选择要导入的 Excel 文件")
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请选择要导入的 Excel 文件")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxImportFileBytes+1))
	if err != nil || len(data) == 0 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "无法读取上传的文件")
		return
	}
	if len(data) > maxImportFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "Excel 文件不能超过 10 MB")
		return
	}
	book, err := readWorkbook(data, r.FormValue("sheet"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	table, err := extractImportTable(book.Rows)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	nameColumn, studentIDColumn := suggestImportColumns(table.Headers)
	writeOK(w, map[string]any{
		"fileName":                 filepath.Base(header.Filename),
		"sheets":                   book.Sheets,
		"sheet":                    book.Sheet,
		"headerRow":                table.HeaderRow,
		"headers":                  table.Headers,
		"rows":                     table.Rows,
		"truncated":                table.Truncated,
		"maxRows":                  maxImportDataRows,
		"suggestedNameColumn":      nameColumn,
		"suggestedStudentIdColumn": studentIDColumn,
	})
}

func (s *idpStore) handlePreviewStudentIDImport(w http.ResponseWriter, r *http.Request, _ userAccount) {
	var req struct {
		Rows []importRow `json:"rows"`
	}
	if err := readJSONLimit(w, r, &req, maxImportJSONBytes); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	if len(req.Rows) == 0 || len(req.Rows) > maxImportDataRows {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("请提供 1 至 %d 行数据", maxImportDataRows))
		return
	}
	s.mu.Lock()
	users := make([]userAccount, 0, len(s.state.Users))
	for _, u := range s.state.Users {
		users = append(users, u)
	}
	s.mu.Unlock()
	rows := buildImportPreview(users, req.Rows)
	summary := map[string]int{}
	for _, row := range rows {
		summary[row.Status]++
	}
	writeOK(w, map[string]any{"rows": rows, "summary": summary})
}

func (s *idpStore) handleCommitStudentIDImport(w http.ResponseWriter, r *http.Request, _ userAccount) {
	var req struct {
		Assignments []importAssignment `json:"assignments"`
	}
	if err := readJSONLimit(w, r, &req, maxImportJSONBytes); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	if len(req.Assignments) == 0 || len(req.Assignments) > maxImportDataRows {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("请确认 1 至 %d 条学号", maxImportDataRows))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changes, problems := planStudentIDAssignments(s.state.Users, req.Assignments)
	if len(problems) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "VALIDATION_ERROR",
			"message": fmt.Sprintf("有 %d 条学号无法导入，请修正后重试；本次没有写入任何数据", len(problems)),
			"details": problems,
		})
		return
	}
	previous := make(map[int64]userAccount, len(changes))
	now := s.now()
	for id, studentID := range changes {
		u := s.state.Users[id]
		previous[id] = u
		u.StudentID = studentID
		u.Version++
		u.UpdatedAt = now
		s.state.Users[id] = u
	}
	if len(changes) > 0 {
		if err := s.persistLocked(); err != nil {
			for id, u := range previous {
				s.state.Users[id] = u
			}
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存学号，本次没有写入任何数据")
			return
		}
	}
	writeOK(w, map[string]int{
		"updated":   len(changes),
		"unchanged": len(req.Assignments) - len(changes),
	})
}
