package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// Only nested lists and permission maps use JSON columns. A JSON null and
// an explicit [] are distinct (in particular, for per-app claim release).
type jsonColumn struct{ dest any }

func (c jsonColumn) Value() (driver.Value, error) {
	data, err := json.Marshal(c.dest)
	return string(data), err
}

func (c jsonColumn) Scan(src any) error {
	data, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("unexpected MySQL JSON value %T", src)
	}
	return json.Unmarshal(data, c.dest)
}

// Legacy records may lack timestamps. Use SQL NULL for Go's zero time,
// including on databases running in strict mode.
type utcColumn struct{ dest *time.Time }

func (c utcColumn) Value() (driver.Value, error) {
	if c.dest.IsZero() {
		return nil, nil
	}
	return c.dest.UTC(), nil
}

func (c utcColumn) Scan(src any) error {
	var t sql.NullTime
	if err := t.Scan(src); err != nil {
		return err
	}
	*c.dest = t.Time
	return nil
}

// The same ordered bindings are used by Scan and Exec. All identifiers
// below are constants, never request parameters.
type stateTable[T any] struct {
	name    string
	columns string
	fields  func(*T) (*int64, []any)
}

var usersTable = stateTable[userAccount]{
	"idp_users",
	"username,password_hash,display_name,email,phone,wecom_userid,student_id,admin,enabled,must_change_password,version,created_at,updated_at,deleted",
	func(u *userAccount) (*int64, []any) {
		return &u.ID, []any{&u.Username, &u.PasswordHash, &u.DisplayName, &u.Email, &u.Phone, &u.WecomUserid,
			&u.StudentID, &u.Admin, &u.Enabled, &u.MustChangePassword, &u.Version,
			utcColumn{&u.CreatedAt}, utcColumn{&u.UpdatedAt}, &u.Deleted}
	},
}

var appsTable = stateTable[registeredApp]{
	"idp_apps",
	"name,description,client_id,secret_hash,redirect_uris,homepage_url,webhook_url,access_policy,allowed_user_ids,claims,student_id_fill,permissions,default_permissions,user_permissions,enabled,version,created_at,updated_at",
	func(a *registeredApp) (*int64, []any) {
		return &a.ID, []any{&a.Name, &a.Description, &a.ClientID, &a.SecretHash, jsonColumn{&a.RedirectURIs},
			&a.HomepageURL, &a.WebhookURL, &a.AccessPolicy, jsonColumn{&a.AllowedUserIDs}, jsonColumn{&a.Claims},
			&a.StudentIDFill, jsonColumn{&a.Permissions}, jsonColumn{&a.DefaultPermissions}, jsonColumn{&a.UserPermissions},
			&a.Enabled, &a.Version, utcColumn{&a.CreatedAt}, utcColumn{&a.UpdatedAt}}
	},
}

var codesTable = stateTable[registrationCode]{
	"idp_registration_codes",
	"code,name,allowed_app_ids,max_uses,used_count,valid_from,valid_until,enabled,version,created_by,created_at,updated_at",
	func(c *registrationCode) (*int64, []any) {
		return &c.ID, []any{&c.Code, &c.Name, jsonColumn{&c.AllowedAppIDs}, &c.MaxUses, &c.UsedCount,
			utcColumn{&c.ValidFrom}, utcColumn{&c.ValidUntil}, &c.Enabled, &c.Version, &c.CreatedBy,
			utcColumn{&c.CreatedAt}, utcColumn{&c.UpdatedAt}}
	},
}

var applicationsTable = stateTable[registrationApplication]{
	"idp_registration_applications",
	"code_id,username,display_name,email,password_hash,status,pending_username,pending_email,reviewer_id,reviewed_at,reject_reason,user_id,created_at,updated_at",
	func(a *registrationApplication) (*int64, []any) {
		return &a.ID, []any{&a.CodeID, &a.Username, &a.DisplayName, &a.Email, &a.PasswordHash, &a.Status,
			&a.PendingUsername, &a.PendingEmail, &a.ReviewerID, &a.ReviewedAt, &a.RejectReason, &a.UserID,
			utcColumn{&a.CreatedAt}, utcColumn{&a.UpdatedAt}}
	},
}

func (t stateTable[T]) load(ctx context.Context, tx *sql.Tx, dst *map[int64]T) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,"+t.columns+" FROM "+t.name)
	if err != nil {
		return err
	}
	defer rows.Close()
	*dst = make(map[int64]T)
	for rows.Next() {
		var v T
		id, fields := t.fields(&v)
		if err := rows.Scan(append([]any{id}, fields...)...); err != nil {
			return err
		}
		(*dst)[*id] = v
	}
	return rows.Err()
}

// Batch imports and bulk account updates. Normal edits only write changed
// rows, and all four tables share the metadata row's transaction.
func (t stateTable[T]) sync(ctx context.Context, tx *sql.Tx, previous, current map[int64]T) error {
	for id := range previous {
		if _, ok := current[id]; !ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+t.name+" WHERE id=?", id); err != nil {
				return err
			}
		}
	}
	cols := strings.Split(t.columns, ",")
	assignments := make([]string, len(cols))
	for i, col := range cols {
		assignments[i] = col + "=incoming." + col
	}
	prefix := "INSERT INTO " + t.name + " (id," + t.columns + ") VALUES "
	slot := "(" + strings.Repeat("?,", len(cols)) + "?)"
	suffix := " AS incoming ON DUPLICATE KEY UPDATE " + strings.Join(assignments, ",")
	var args []any
	var slots []string
	flush := func() error {
		if len(slots) == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, prefix+strings.Join(slots, ",")+suffix, args...)
		slots, args = nil, nil
		return err
	}
	for key, value := range current {
		if before, ok := previous[key]; ok && reflect.DeepEqual(value, before) {
			continue
		}
		id, fields := t.fields(&value)
		if *id != key || key <= 0 {
			return fmt.Errorf("inconsistent ID in %s", t.name)
		}
		slots = append(slots, slot)
		args = append(append(args, key), fields...)
		if len(slots) == 100 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
