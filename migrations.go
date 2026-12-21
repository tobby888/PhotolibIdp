package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Older exports may omit an unused collection or its sequence. Never reuse
// an allocated ID, including one still referenced by a deleted account.
func (s *persistentState) prepareCollections() error {
	if err := prepareCollection("users", &s.Users, &s.NextUserID, func(u userAccount) int64 { return u.ID }); err != nil {
		return err
	}
	if err := prepareCollection("apps", &s.Apps, &s.NextAppID, func(a registeredApp) int64 { return a.ID }); err != nil {
		return err
	}
	if err := prepareCollection("codes", &s.Codes, &s.NextCodeID, func(c registrationCode) int64 { return c.ID }); err != nil {
		return err
	}
	return prepareCollection("applications", &s.Applications, &s.NextApplicationID, func(a registrationApplication) int64 { return a.ID })
}

func prepareCollection[T any](name string, entries *map[int64]T, next *int64, id func(T) int64) error {
	if *entries == nil {
		*entries = make(map[int64]T)
	}
	*next = max(1, *next)
	for key, item := range *entries {
		if key <= 0 || key == math.MaxInt64 || key != id(item) {
			return fmt.Errorf("invalid or inconsistent ID in %s at key %d", name, key)
		}
		*next = max(*next, key+1)
	}
	return nil
}

// currentSchemaVersion is the logical data version shared by JSON and MySQL.
// Numbered, idempotent steps also run before the first SQL import. A file
// without "schemaVersion" predates versioning and is treated as version 1.
//
//	1 → 2  student IDs (userAccount.StudentID) and per-application claim release
//	       (registeredApp.Claims, registeredApp.StudentIDFill)
const currentSchemaVersion = 2

// photoLibClientID is the client ID the README tells administrators to register PhotoLib
// under. The 1 → 2 step releases student IDs to it (and lets it record a missing one),
// which is the purpose of introducing them; every other application keeps its old payload.
const photoLibClientID = "photolib"

type schemaMigration struct {
	to    int
	apply func(*persistentState)
}

var schemaMigrations = []schemaMigration{
	{to: 2, apply: migrateToClaimsAndStudentIDs},
}

func migrateToClaimsAndStudentIDs(state *persistentState) {
	for id, app := range state.Apps {
		if app.Claims == nil {
			app.Claims = slices.Clone(legacyClaims)
			if strings.EqualFold(app.ClientID, photoLibClientID) {
				app.Claims = append(app.Claims, claimStudentID)
				app.StudentIDFill = true
			}
			state.Apps[id] = app
		}
	}
}

// migrateState brings a loaded state document up to currentSchemaVersion. It reports
// whether anything changed, so the caller persists the upgraded document exactly once.
func migrateState(state *persistentState) (bool, error) {
	if state.SchemaVersion == 0 {
		state.SchemaVersion = 1
	}
	if state.SchemaVersion > currentSchemaVersion {
		return false, fmt.Errorf("PhotolibIdp state file has schema version %d, newer than this binary supports (%d)",
			state.SchemaVersion, currentSchemaVersion)
	}
	changed := false
	for _, step := range schemaMigrations {
		if state.SchemaVersion < step.to {
			step.apply(state)
			state.SchemaVersion = step.to
			changed = true
		}
	}
	return changed, nil
}
