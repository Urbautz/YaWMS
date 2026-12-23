package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection describes a collection whose structure YaWMS owns. Definitions
// come from the JSON files in server/schema (LoadDefinitions). Dad keeps the
// database in line with them (EnsureSchema).
//
// Changing a definition:
//  1. Edit the JSON file, increase "version" and add a "changelog" line.
//  2. If existing documents must change (a new required field, a renamed
//     field, a removed index …), add an UpgradeFunc in upgrades.go.
//  3. Record the new validator in schema.lock.json:
//     go test ./internal/store -run TestSchemaLock -update-lock
//
// Index changes: creating indexes is idempotent for unchanged indexes.
// Changing an existing index (same name, different keys or options) fails,
// so drop the old index in an UpgradeFunc first.
type Collection struct {
	Name    string
	Version int
	Schema  bson.D // the $jsonSchema document; empty = no validator (history collections)
	Indexes []mongo.IndexModel
	Upgrade UpgradeFunc // optional, see upgrades.go

	FormerName string // optional: the collection's name before it was renamed (formerNames)

	Types []string // shared types (server/schema/types) used in Schema, already expanded

	History        bool     // changes are recorded in <Name>.history (versioned.go)
	HistoryExclude []string // fields never copied into the history, e.g. passwordHash
	// Statuses are the rules of the status fields, by field (status.go).
	Statuses map[string]StatusRules
	// Versioned: documents have a version and change only through the store,
	// but no history is recorded (an individual collection without history).
	Versioned bool
	// Custom: the definition contains additions from base.collection (custom.go).
	Custom    bool
	HistoryOf string // set on a history collection: the name of its main collection
}

// validator returns the collection's validator, or nil if it must have none.
func (c Collection) validator() bson.D {
	if len(c.Schema) == 0 {
		return nil
	}
	return bson.D{e("$jsonSchema", c.Schema)}
}

// ErrSchemaTooNew means the database was migrated by a newer YaWMS binary.
var ErrSchemaTooNew = errors.New("database schema is newer than this YaWMS binary")

// CollectionStatus compares one collection in the database with its definition.
type CollectionStatus struct {
	Name             string
	Version          int  // required by this binary
	DBVersion        int  // recorded in base.schema; 0 = none
	Exists           bool // the collection exists
	ValidatorCurrent bool // validator, validationLevel and validationAction match the definition
	// RenameFrom is set while the collection, or its record in base.schema,
	// still has this former name; the other fields then describe that one.
	RenameFrom string
	Custom     bool // the definition contains additions of an admin
}

// UpToDate reports whether nothing needs to be done.
func (s CollectionStatus) UpToDate() bool {
	return s.Exists && s.ValidatorCurrent && s.DBVersion == s.Version && s.RenameFrom == ""
}

// Drift reports a validator that differs although the recorded version
// matches, i.e. it was changed outside YaWMS.
func (s CollectionStatus) Drift() bool {
	return s.Exists && !s.ValidatorCurrent && s.DBVersion == s.Version && s.RenameFrom == ""
}

func (s CollectionStatus) String() string {
	switch {
	case s.Drift() && s.Custom:
		return "customized, will be applied"
	case s.DBVersion > s.Version:
		return fmt.Sprintf("database has v%d, binary only knows v%d", s.DBVersion, s.Version)
	case s.RenameFrom != "":
		return "will be renamed from " + s.RenameFrom
	case !s.Exists:
		return "missing, will be created"
	case s.Drift():
		return "validator differs from its definition at the same version, will be replaced"
	case !s.ValidatorCurrent || s.DBVersion < s.Version:
		return fmt.Sprintf("outdated (v%d), will be upgraded to v%d", s.DBVersion, s.Version)
	default:
		return "up to date"
	}
}

// SchemaReport is the result of CheckSchema.
type SchemaReport struct {
	Collections []CollectionStatus // in definition order
	Warnings    []string
}

// TooNew lists collections whose database version is ahead of this binary.
func (r SchemaReport) TooNew() []CollectionStatus {
	var out []CollectionStatus
	for _, s := range r.Collections {
		if s.DBVersion > s.Version {
			out = append(out, s)
		}
	}
	return out
}

// UpToDate reports whether every collection is up to date.
func (r SchemaReport) UpToDate() bool {
	for _, s := range r.Collections {
		if !s.UpToDate() {
			return false
		}
	}
	return true
}

// Usable reports whether every collection is up to date, or differs only by
// additions of an admin that could not be applied yet (ErrNotApplied): the
// system can run, and Dad applies them when it starts.
func (r SchemaReport) Usable() bool {
	for _, s := range r.Collections {
		if !s.UpToDate() && !(s.Custom && (s.Drift() || s.DBVersion == 0)) {
			return false
		}
	}
	return true
}

// CheckSchema compares the database with the definitions. It changes nothing.
func CheckSchema(ctx context.Context, db *mongo.Database, defs []Collection) (SchemaReport, error) {
	var rep SchemaReport

	versions, err := schemaVersions(ctx, db)
	if err != nil {
		return rep, err
	}
	specs, err := db.ListCollectionSpecifications(ctx, bson.D{})
	if err != nil {
		return rep, fmt.Errorf("listCollections: %w", err)
	}
	existing := make(map[string]bson.Raw, len(specs))
	for _, s := range specs {
		existing[s.Name] = s.Options
	}

	managed := make(map[string]bool, len(defs))
	for _, d := range defs {
		managed[d.Name] = true
		st := CollectionStatus{Name: d.Name, Version: d.Version, DBVersion: versions[d.Name], Custom: d.Custom}
		opts, ok := existing[d.Name]
		if d.FormerName != "" {
			oldOpts, oldExists := existing[d.FormerName]
			oldVersion := versions[d.FormerName]
			switch {
			case oldExists && ok:
				rep.Warnings = append(rep.Warnings, fmt.Sprintf(
					"collection %q exists besides %q, which replaced it; it is not used by YaWMS", d.FormerName, d.Name))
			case oldExists:
				st.RenameFrom, st.DBVersion = d.FormerName, oldVersion
				opts, ok = oldOpts, true
			case oldVersion > 0: // Dad stopped after renaming the collection, before its record
				st.RenameFrom, st.DBVersion = d.FormerName, max(oldVersion, st.DBVersion)
			}
		}
		if ok {
			st.Exists = true
			if st.ValidatorCurrent, err = validatorMatches(opts, d.validator()); err != nil {
				return rep, fmt.Errorf("%s: %w", d.Name, err)
			}
		}
		rep.Collections = append(rep.Collections, st)
	}

	// Names that differ from a managed collection only in case are almost
	// certainly mistakes, and break tools on case-insensitive filesystems.
	for name := range existing {
		if managed[name] {
			continue
		}
		for _, d := range defs {
			if strings.EqualFold(name, d.Name) {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf(
					"collection %q differs from %q only in case; it is not used by YaWMS and should be removed", name, d.Name))
			}
		}
	}
	return rep, nil
}

// EnsureSchema brings the database in line with the definitions: it renames
// collections that have a new name, creates missing ones, updates validators and indexes, runs upgrades and
// records versions. It changes nothing if any collection is newer than the
// binary. Initial documents are created separately (Bootstrap).
func EnsureSchema(ctx context.Context, db *mongo.Database, defs []Collection, appliedBy string, log *slog.Logger) error {
	rep, err := CheckSchema(ctx, db, defs)
	if err != nil {
		return err
	}
	for _, w := range rep.Warnings {
		log.Warn(w)
	}
	if tooNew := rep.TooNew(); len(tooNew) > 0 {
		parts := make([]string, len(tooNew))
		for i, s := range tooNew {
			parts[i] = s.Name + ": " + s.String()
		}
		return fmt.Errorf("%w (%s); update YaWMS", ErrSchemaTooNew, strings.Join(parts, "; "))
	}

	// Pass 1: structure (collections, validators, indexes) of all collections,
	// so that every collection exists before any data upgrade writes to it.
	for i, d := range defs {
		if rep.Collections[i].RenameFrom != "" {
			if err := renameCollection(ctx, db, d, rep.Collections[i], appliedBy, log.With("collection", d.Name)); err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
		}
		if err := ensureStructure(ctx, db, d, rep.Collections[i], log.With("collection", d.Name)); err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
	}

	// Pass 2: data upgrades and version records. History collections come
	// first: a new history collection gets its baseline entries before an
	// upgrade of its main collection adds "update" entries on top.
	s := New(db, defs)
	for _, history := range []bool{true, false} {
		for i, d := range defs {
			if (d.HistoryOf != "") != history {
				continue
			}
			if err := upgradeCollection(ctx, s, d, rep.Collections[i], appliedBy, log.With("collection", d.Name)); err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
		}
	}
	return nil
}

// renameCollection gives the collection and its record in base.schema their
// new name. It can run again if Dad stopped halfway.
func renameCollection(ctx context.Context, db *mongo.Database, d Collection, st CollectionStatus, appliedBy string, log *slog.Logger) error {
	names, err := db.ListCollectionNames(ctx, bson.D{e("name", st.RenameFrom)})
	if err != nil {
		return fmt.Errorf("listCollections: %w", err)
	}
	if len(names) > 0 {
		// Fails if the new name exists: nothing is ever overwritten.
		if err := db.Client().Database("admin").RunCommand(ctx, bson.D{
			e("renameCollection", db.Name()+"."+st.RenameFrom), e("to", db.Name()+"."+d.Name),
		}).Err(); err != nil {
			return fmt.Errorf("rename %s: %w", st.RenameFrom, err)
		}
		log.Info("collection renamed", "from", st.RenameFrom)
	}
	if st.DBVersion > 0 {
		if err := recordVersion(ctx, db, d.Name, st.DBVersion, appliedBy); err != nil {
			return err
		}
	}
	if _, err := db.Collection(CollSchema).DeleteOne(ctx, bson.D{e("_id", st.RenameFrom)}); err != nil {
		return fmt.Errorf("remove the record of %s: %w", st.RenameFrom, err)
	}
	return nil
}

func ensureStructure(ctx context.Context, db *mongo.Database, d Collection, st CollectionStatus, log *slog.Logger) error {
	switch {
	case !st.Exists:
		opts := options.CreateCollection()
		if v := d.validator(); v != nil {
			opts.SetValidator(v).SetValidationLevel("strict").SetValidationAction("error")
		}
		if err := db.CreateCollection(ctx, d.Name, opts); err != nil {
			return fmt.Errorf("create: %w", err)
		}
		log.Info("collection created", "version", d.Version)

	case !st.ValidatorCurrent:
		if st.Drift() && !d.Custom {
			log.Warn("validator differs from its definition at the same version: changed outside YaWMS, "+
				"or the schema file was edited without raising its version; applying the definition", "version", d.Version)
		}
		cmd := bson.D{e("collMod", d.Name)}
		msg := "validator updated"
		if v := d.validator(); v != nil {
			cmd = append(cmd, e("validator", v), e("validationLevel", "strict"), e("validationAction", "error"))
		} else {
			cmd = append(cmd, e("validator", bson.D{})) // an empty validator removes validation
			msg = "validator removed"
		}
		if err := db.RunCommand(ctx, cmd).Err(); err != nil {
			return fmt.Errorf("collMod: %w", err)
		}
		log.Info(msg, "version", d.Version)
	}

	if len(d.Indexes) > 0 {
		if _, err := db.Collection(d.Name).Indexes().CreateMany(ctx, d.Indexes); err != nil {
			return fmt.Errorf("indexes: %w", err)
		}
	}
	return nil
}

func upgradeCollection(ctx context.Context, s *Store, d Collection, st CollectionStatus, appliedBy string, log *slog.Logger) error {
	if st.DBVersion < d.Version {
		if d.Upgrade != nil {
			if err := d.Upgrade(ctx, s, st.DBVersion); err != nil {
				return fmt.Errorf("upgrade from v%d: %w", st.DBVersion, err)
			}
		}
		if err := recordVersion(ctx, s.db, d.Name, d.Version, appliedBy); err != nil {
			return err
		}
		log.Info("schema version recorded", "from", st.DBVersion, "to", d.Version)
	} else if st.UpToDate() {
		log.Debug("collection up to date", "version", d.Version)
	}
	return nil
}

// validatorMatches compares the stored collection options with the wanted
// validator. MongoDB stores validators verbatim, so a byte comparison is
// exact. A missing level or action means MongoDB's defaults, strict and error.
// want == nil means the collection must have no validator (missing or empty).
func validatorMatches(opts bson.Raw, want bson.D) (bool, error) {
	if want == nil {
		got, ok := opts.Lookup("validator").DocumentOK()
		if !ok {
			return true, nil
		}
		elems, err := got.Elements()
		if err != nil {
			return false, fmt.Errorf("read validator: %w", err)
		}
		return len(elems) == 0, nil
	}
	wantRaw, err := bson.Marshal(want)
	if err != nil {
		return false, fmt.Errorf("marshal validator: %w", err)
	}
	got, ok := opts.Lookup("validator").DocumentOK()
	if !ok || !bytes.Equal(got, wantRaw) {
		return false, nil
	}
	level, ok := opts.Lookup("validationLevel").StringValueOK()
	if ok && level != "strict" {
		return false, nil
	}
	action, ok := opts.Lookup("validationAction").StringValueOK()
	if ok && action != "error" {
		return false, nil
	}
	return true, nil
}

// schemaVersions reads the recorded version of every collection.
func schemaVersions(ctx context.Context, db *mongo.Database) (map[string]int, error) {
	cur, err := db.Collection(CollSchema).Find(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", CollSchema, err)
	}
	var recs []struct {
		Name    string `bson:"_id"`
		Version int    `bson:"version"`
	}
	if err := cur.All(ctx, &recs); err != nil {
		return nil, fmt.Errorf("read %s: %w", CollSchema, err)
	}
	versions := make(map[string]int, len(recs))
	for _, r := range recs {
		versions[r.Name] = r.Version
	}
	return versions, nil
}

func recordVersion(ctx context.Context, db *mongo.Database, name string, version int, appliedBy string) error {
	_, err := db.Collection(CollSchema).UpdateOne(ctx,
		bson.D{e("_id", name)},
		bson.D{e("$set", bson.D{
			e("version", version),
			e("appliedAt", time.Now().UTC()),
			e("appliedBy", appliedBy),
		})},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("record version in %s: %w", CollSchema, err)
	}
	return nil
}
