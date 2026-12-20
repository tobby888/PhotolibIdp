package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

//go:embed mysql.sql
var mysqlSchema string

// The IdP is a single-instance service. The application reads its in-memory
// maps under idpStore.mu. A revision check rejects stale writes.
type mysqlStorage struct {
	db       *sql.DB
	revision int64
}

func openMySQL(dsn string) (*mysqlStorage, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		return nil, errors.New("invalid IDP_MYSQL_DSN: specify an existing MySQL database")
	}
	cfg.ParseTime, cfg.Loc = true, time.UTC
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 15 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 15 * time.Second
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, errors.New("invalid IDP_MYSQL_DSN connection settings")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := prepareMySQL(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize MySQL tables: %w", err)
	}
	return &mysqlStorage{db: db}, nil
}

func prepareMySQL(ctx context.Context, db *sql.DB) error {
	// Do not replace missing tables in a partially restored database with
	// empty ones. In particular, a missing users table is not a fresh install.
	var initialized bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM idp_state WHERE id=1)").Scan(&initialized)
	var dbErr *mysql.MySQLError
	if err != nil && (!errors.As(err, &dbErr) || dbErr.Number != 1146) { // ER_NO_SUCH_TABLE
		return err
	}
	if initialized {
		// The other tables are checked while loading the identity maps.
		_, err := db.ExecContext(ctx, "SELECT "+loginColumns+" FROM idp_login_logs LIMIT 0")
		return err
	}
	// DDL implicitly commits in MySQL. Finish it before starting any import.
	for statement := range strings.SplitSeq(mysqlSchema, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (m *mysqlStorage) load(state *persistentState, audit *loginAudit) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT revision, schema_version, next_user_id, next_app_id,
		next_code_id, next_application_id, slogan, updated_at, fingerprint_key FROM idp_state WHERE id=1`).
		Scan(&m.revision, &state.SchemaVersion, &state.NextUserID, &state.NextAppID, &state.NextCodeID,
			&state.NextApplicationID, &state.Settings.Slogan, utcColumn{&state.Settings.UpdatedAt}, &audit.key)
	if errors.Is(err, sql.ErrNoRows) {
		// The first successful transaction creates this row, even for an
		// empty installation. Subsequent starts never consult the JSON files.
		return nil
	}
	if err != nil {
		return err
	}
	if m.revision <= 0 || !validToken(audit.key) {
		return errors.New("invalid PhotolibIdp MySQL metadata")
	}
	if err := usersTable.load(ctx, tx, &state.Users); err != nil {
		return err
	}
	if err := appsTable.load(ctx, tx, &state.Apps); err != nil {
		return err
	}
	if err := codesTable.load(ctx, tx, &state.Codes); err != nil {
		return err
	}
	if err := applicationsTable.load(ctx, tx, &state.Applications); err != nil {
		return err
	}
	if err := state.prepareCollections(); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *mysqlStorage) save(s, previous *persistentState, audit *loginAudit) error {
	timeout := 15 * time.Second
	if m.revision == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	args := []any{s.SchemaVersion, s.NextUserID, s.NextAppID, s.NextCodeID,
		s.NextApplicationID, s.Settings.Slogan, utcColumn{&s.Settings.UpdatedAt}}
	if m.revision == 0 {
		// A plain INSERT arbitrates concurrent initializers. No upsert may
		// overwrite an existing installation or merge a partially populated DB.
		_, err = tx.ExecContext(ctx, `INSERT INTO idp_state (id, revision, schema_version, next_user_id,
			next_app_id, next_code_id, next_application_id, slogan, updated_at, fingerprint_key)
			VALUES (1,1,?,?,?,?,?,?,?,?)`, append(args, audit.key)...)
		if err != nil {
			return err
		}
		var populated bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM idp_users)
			OR EXISTS(SELECT 1 FROM idp_apps) OR EXISTS(SELECT 1 FROM idp_registration_codes)
			OR EXISTS(SELECT 1 FROM idp_registration_applications) OR EXISTS(SELECT 1 FROM idp_login_logs)`).Scan(&populated); err != nil {
			return err
		}
		if populated {
			return errors.New("refusing to import into nonempty MySQL tables without idp_state metadata")
		}
		for _, entry := range audit.entries {
			if err := insertLoginLog(ctx, tx, entry); err != nil {
				return err
			}
		}
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE idp_state SET revision=revision+1, schema_version=?,
			next_user_id=?, next_app_id=?, next_code_id=?, next_application_id=?, slogan=?, updated_at=?
			WHERE id=1 AND revision=?`, append(args, m.revision)...)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.New("MySQL state has changed since startup. Check for another running instance")
		}
	}
	if err := usersTable.sync(ctx, tx, previous.Users, s.Users); err != nil {
		return err
	}
	if err := appsTable.sync(ctx, tx, previous.Apps, s.Apps); err != nil {
		return err
	}
	if err := codesTable.sync(ctx, tx, previous.Codes, s.Codes); err != nil {
		return err
	}
	if err := applicationsTable.sync(ctx, tx, previous.Applications, s.Applications); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.revision++
	return nil
}
