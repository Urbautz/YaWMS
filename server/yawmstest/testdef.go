// Package yawmstest runs the scenario tests of YaWMS (cmd/yawmstest): each
// test has its own database and, usually, its own running instance of
// yawms.exe, and works through its steps as the users and roles they name.
// See docs/DEV_SETUP.md, "yawmstest".
package yawmstest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// SetupStep is the name of the implicit first step of a test with an
// instance: the test's users and roles are created. It can be a breakpoint.
const SetupStep = "setup"

// What a new test database starts with (Test.Database).
const (
	DatabaseInitial = "initial"
	DatabaseSchema  = "schema"
	DatabaseEmpty   = "empty"
)

// Test is a test file (tests/<name>.json).
type Test struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// DropOnSuccess drops the database after a successful run. After a
	// failure the database is always kept.
	DropOnSuccess bool `json:"dropOnSuccess"`
	// Instance: a yawms instance runs on the database, and steps work
	// through its HTTP API. Missing: true.
	Instance *bool `json:"instance"`
	// FreshDatabase "step": every step gets a database of its own
	// (yawmstest_<test>_<step>); only without an instance.
	FreshDatabase string `json:"freshDatabase"`
	// Database is what a new database starts with: "initial" (default) the
	// schema and the initial data, "schema" only the schema, "empty"
	// nothing. An instance needs the initial data.
	Database string `json:"database"`
	// Records are created by admin in the step setup, before the roles and
	// users, which can then name them (e.g. warehouses and companies).
	Records []RecordDef `json:"records"`
	Roles   []RoleDef   `json:"roles"`
	Users   []UserDef   `json:"users"`
	Steps   []Step      `json:"steps"`

	file string
}

// RecordDef is a record the test creates in a list.
type RecordDef struct {
	List   string         `json:"list"`
	Values map[string]any `json:"values"`
}

// RoleDef is a role the test creates (base.role).
type RoleDef struct {
	Code               string   `json:"code"`
	Name               string   `json:"name"`
	Permissions        []string `json:"permissions"`
	AllowedDeviceTypes []string `json:"allowedDeviceTypes"`
}

// UserDef is a user of the test. The user admin exists already: it only
// gets the password. Others are created (base.user) with their roles and
// access to all warehouses and companies unless said otherwise.
type UserDef struct {
	Username   string   `json:"username"`
	Password   string   `json:"password"`
	Roles      []string `json:"roles"`
	Warehouses []string `json:"warehouses"`
	Companies  []string `json:"companies"`
}

// warehouse is the warehouse the user's sessions work in: the first of its
// warehouses, or the first warehouse of the system if it may work in all.
// The warehouse sessions of u work in: all of theirs (store.AllWarehouses)
// if they have more than one, since a step may act in any of them.
func (u UserDef) warehouse() string {
	if len(u.Warehouses) == 0 || u.Warehouses[0] == "*" || len(u.Warehouses) > 1 {
		return store.AllWarehouses
	}
	return u.Warehouses[0]
}

// Step is one step of a test: an action, run as a user in a role.
type Step struct {
	Name   string          `json:"name"`
	Title  string          `json:"title"`
	Action string          `json:"action"`
	User   string          `json:"user"`
	Role   string          `json:"role"`
	Params json.RawMessage `json:"params"`
}

// HasInstance reports whether a yawms instance runs for the test.
func (t *Test) HasInstance() bool { return t.Instance == nil || *t.Instance }

// StepNames are the names of the steps, setup first if there is one.
func (t *Test) StepNames() []string {
	var out []string
	if t.HasInstance() {
		out = append(out, SetupStep)
	}
	for _, s := range t.Steps {
		out = append(out, s.Name)
	}
	return out
}

// DatabaseName is the database of the test (or of one of its steps).
func (t *Test) DatabaseName(step string) string {
	name := "yawmstest_" + strings.ToLower(t.Name)
	if step != "" {
		name += "_" + strings.ToLower(step)
	}
	return name
}

// user returns the definition of a user of the test.
func (t *Test) user(name string) (UserDef, bool) {
	i := slices.IndexFunc(t.Users, func(u UserDef) bool { return u.Username == name })
	if i < 0 {
		return UserDef{}, false
	}
	return t.Users[i], true
}

var nameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,39}$`)

// check reports what is wrong with the test.
func (t *Test) check() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if !nameRE.MatchString(t.Name) {
		add("name %q: a letter, then letters, digits, _ . -, at most 40", t.Name)
	}
	switch t.FreshDatabase {
	case "":
	case "step":
		if t.HasInstance() {
			add(`freshDatabase "step" needs "instance": false`)
		}
	default:
		add("freshDatabase %q: only \"step\"", t.FreshDatabase)
	}
	switch t.Database {
	case "", DatabaseInitial:
	case DatabaseSchema, DatabaseEmpty:
		if t.HasInstance() {
			add("database %q needs \"instance\": false", t.Database)
		}
	default:
		add("database %q: initial, schema or empty", t.Database)
	}
	if t.HasInstance() {
		if _, ok := t.user("admin"); !ok {
			add("users: admin needs a password")
		}
		for _, u := range t.Users {
			if len(u.Password) < 5 {
				add("user %s: a password of at least 5 characters", u.Username)
			}
		}
	}
	seen := map[string]bool{SetupStep: true}
	if len(t.Steps) == 0 {
		add("no steps")
	}
	for i, s := range t.Steps {
		switch {
		case !nameRE.MatchString(s.Name):
			add("step %d: name %q", i+1, s.Name)
		case seen[s.Name]:
			add("step %s: name used twice (or %q)", s.Name, SetupStep)
		}
		seen[s.Name] = true
		if _, ok := actions[s.Action]; !ok {
			add("step %s: unknown action %q", s.Name, s.Action)
		}
		if t.HasInstance() && s.User != "" {
			if _, ok := t.user(s.User); !ok {
				add("step %s: user %q is not among the test's users", s.Name, s.User)
			}
			if s.Role == "" {
				add("step %s: a user needs a role", s.Name)
			}
		}
	}
	return errors.Join(errs...)
}

// LoadTests reads the tests of dir, sorted by name.
func LoadTests(dir string) ([]*Test, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no tests (*.json) in %s", dir)
	}
	var tests []*Test
	var errs []error
	names := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var t Test
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&t); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(f), err))
			continue
		}
		t.file = f
		if err := t.check(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(f), err))
			continue
		}
		key := strings.ToLower(t.Name)
		if other, ok := names[key]; ok {
			errs = append(errs, fmt.Errorf("%s: test %s is also in %s", filepath.Base(f), t.Name, other))
			continue
		}
		names[key] = filepath.Base(f)
		tests = append(tests, &t)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	slices.SortFunc(tests, func(a, b *Test) int { return strings.Compare(a.Name, b.Name) })
	return tests, nil
}

// FindTestsDir finds server/yawmstest/tests: next to the executable's
// folder (server\bin\..\yawmstest\tests), else above the current directory.
func FindTestsDir() (string, error) {
	var tried []string
	try := func(dir string) bool {
		tried = append(tried, dir)
		fi, err := os.Stat(dir)
		return err == nil && fi.IsDir()
	}
	if exe, err := os.Executable(); err == nil {
		if d := filepath.Join(filepath.Dir(filepath.Dir(exe)), "yawmstest", "tests"); try(d) {
			return d, nil
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for d := wd; ; d = filepath.Dir(d) {
		for _, c := range []string{filepath.Join(d, "yawmstest", "tests"), filepath.Join(d, "server", "yawmstest", "tests")} {
			if try(c) {
				return c, nil
			}
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return "", fmt.Errorf("cannot find the tests folder (tried %s); name it with -dir", strings.Join(tried, ", "))
}
