package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Optional profile claims. Every registered application always receives the account's
// identity (id/sub, username, displayName, admin, enabled and bookkeeping fields); the
// claims below are released only to applications that list them in registeredApp.Claims.
const (
	claimEmail     = "email"
	claimPhone     = "phone"
	claimWecom     = "wecomUserid"
	claimStudentID = "studentId"
)

// optionalClaims is the canonical order used when storing and displaying claim lists.
var optionalClaims = []string{claimEmail, claimPhone, claimWecom, claimStudentID}

// legacyClaims is what every application received before claims became configurable
// (schema version 1). Migrated applications keep exactly this set, so their payloads do
// not change; new applications start from it too, and student IDs must be opted into.
var legacyClaims = []string{claimEmail, claimPhone, claimWecom}

func normalizeClaims(raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		claim := strings.TrimSpace(item)
		if claim == "" {
			continue
		}
		if !slices.Contains(optionalClaims, claim) {
			return nil, errors.New("未知的用户信息字段：" + claim)
		}
		seen[claim] = true
	}
	claims := make([]string, 0, len(seen))
	for _, claim := range optionalClaims {
		if seen[claim] {
			claims = append(claims, claim)
		}
	}
	return claims, nil
}

func (a registeredApp) releases(claim string) bool {
	return slices.Contains(a.Claims, claim)
}

// userClaims is the profile an application receives for an account: the identity fields
// every application gets, plus the optional claims released to this application.
//
// Email, phone and WeCom ID keep their historical "omit when empty" behaviour so payloads of
// existing clients (e.g. Deplyt, which reads the token response through a 4 KiB limit) stay
// byte-for-byte compatible. A released student ID is always present, as an empty string when
// unknown, so a client can tell "not recorded" apart from "not released to me".
func (a registeredApp) userClaims(u userAccount, enabled bool) map[string]any {
	id := strconv.FormatInt(u.ID, 10)
	claims := map[string]any{
		"id":                 id,
		"sub":                id,
		"username":           u.Username,
		"displayName":        u.DisplayName,
		"admin":              u.Admin,
		"enabled":            enabled,
		"mustChangePassword": u.MustChangePassword,
		"version":            u.Version,
		"createdAt":          u.CreatedAt.Format(time.RFC3339Nano),
		"updatedAt":          u.UpdatedAt.Format(time.RFC3339Nano),
	}
	if a.releases(claimEmail) && u.Email != "" {
		claims["email"] = u.Email
	}
	if a.releases(claimPhone) && u.Phone != "" {
		claims["phone"] = u.Phone
	}
	if a.releases(claimWecom) && u.WecomUserid != "" {
		claims["wecomUserid"] = u.WecomUserid
	}
	if a.releases(claimStudentID) {
		claims["studentId"] = u.StudentID
	}
	return claims
}
