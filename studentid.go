package main

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// studentIDPattern matches PhotoLib's RecruitmentStudentId: after NFKC, removing every
// whitespace character and upper-casing, a student ID is 2-64 letters, digits, '_' or '-'.
// Keeping the two rules identical means an ID accepted here is accepted wherever PhotoLib
// records it (photographer and worklog snapshots, recruitment).
var studentIDPattern = regexp.MustCompile(`^[A-Z0-9_-]{2,64}$`)

var errInvalidStudentID = errors.New("学号只能包含字母、数字、下划线或连字符，移除空白后长度须为 2 至 64 位")

// isInvisible reports whitespace and the zero-width characters (ZWSP, ZWNJ, ZWJ, BOM) that
// copy-pasted spreadsheet cells and chat messages often carry.
func isInvisible(r rune) bool {
	return unicode.IsSpace(r) || r == 0x200B || r == 0x200C || r == 0x200D || r == 0xFEFF
}

// canonicalStudentID normalizes an operator- or spreadsheet-supplied student ID without
// validating it: full-width digits, stray spaces and lower case are common in hand-typed
// rosters. Spreadsheet numbers that arrive as "2023001.0" or "2.023001E6" are handled by
// cleanCell before they get here.
func canonicalStudentID(value string) string {
	var b strings.Builder
	for _, r := range norm.NFKC.String(value) {
		if !isInvisible(r) {
			b.WriteRune(r)
		}
	}
	return strings.ToUpper(b.String())
}

// normalizeStudentID returns the canonical form of a non-empty student ID, or an error.
// An empty input returns "" without error: the field is optional.
func normalizeStudentID(value string) (string, error) {
	id := canonicalStudentID(value)
	if id == "" {
		return "", nil
	}
	if !studentIDPattern.MatchString(id) {
		return "", errInvalidStudentID
	}
	return id, nil
}

// studentIDOwnerLocked returns the live account holding a student ID, other than excludeID.
func (s *idpStore) studentIDOwnerLocked(studentID string, excludeID int64) (userAccount, bool) {
	if studentID == "" {
		return userAccount{}, false
	}
	for id, u := range s.state.Users {
		if !u.Deleted && id != excludeID && u.StudentID != "" && strings.EqualFold(u.StudentID, studentID) {
			return u, true
		}
	}
	return userAccount{}, false
}

func (s *idpStore) studentIDTakenLocked(studentID string, excludeID int64) bool {
	_, taken := s.studentIDOwnerLocked(studentID, excludeID)
	return taken
}

// normalizePersonName is the comparison key for matching a roster name to an account's
// display name: NFKC (full-width letters and spaces), no whitespace at all (rosters write
// "张 三" as often as "张三"), no middle dot in transliterated names, case-folded.
func normalizePersonName(value string) string {
	var b strings.Builder
	for _, r := range norm.NFKC.String(value) {
		if isInvisible(r) || r == 0x00B7 || r == 0x30FB {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
