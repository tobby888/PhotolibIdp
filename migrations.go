package main

import (
	"fmt"
	"slices"
	"strings"
)

// currentSchemaVersion is the layout of idp-state.json this binary writes.
//
// PhotolibIdp keeps its state in one JSON document rather than a SQL database, so schema
// changes are applied by numbered, idempotent steps when the state file is opened. A file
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
