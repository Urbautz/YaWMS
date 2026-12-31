package yawmstest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// Options of a run.
type Options struct {
	Tests       []*Test  // the tests to run, in order
	Breakpoints []string // step names: pause before them
	Port        int
	Keep        bool   // never drop a database
	Yawms       string // path of yawms.exe
	ResultsDir  string // the report goes into a new folder below
	Config      *config.Config
	MongoURI    string
	In          io.Reader // the prompt's input
	Interactive bool      // In is a terminal
	Out         io.Writer
	Command     string // as typed, for the report
	Open        bool   // open the report in the browser
}

// ErrAborted: the user aborted the run at a prompt (q, or Ctrl+C).
var ErrAborted = errors.New("aborted")

// Run runs the tests and writes the report. It returns the report and the
// folder it is in.
func Run(ctx context.Context, opts Options) (*Report, string, error) {
	if opts.Config.Env == config.EnvProduction {
		return nil, "", errors.New("refusing to run while YAWMS_ENV=production")
	}
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return nil, "", err
	}
	name := "all"
	if len(opts.Tests) == 1 {
		name = opts.Tests[0].Name
	}
	start := time.Now()
	dir := filepath.Join(opts.ResultsDir, name+"-"+start.Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	rep := &Report{Started: start, Command: opts.Command, Version: yawmsVersion(opts.Yawms)}

	cctx, cancel := context.WithTimeout(ctx, opts.Config.MongoConnectTimeout+5*time.Second)
	client, err := store.Connect(cctx, opts.MongoURI, "yawmstest", opts.Config.MongoConnectTimeout)
	cancel()
	if err != nil {
		return nil, "", fmt.Errorf("connect to MongoDB (%s): %w", store.RedactURI(opts.MongoURI), err)
	}
	defer client.Disconnect(context.Background())

	out := &console{w: opts.Out}
	prompt := newPrompt(opts.In, opts.Interactive)
	breaks := map[string]bool{}
	for _, b := range opts.Breakpoints {
		breaks[b] = true
	}
	page := filepath.Join(dir, "report.html")
	opened := false
	open := func() {
		if opts.Open && !opened {
			opened = true
			if err := OpenInBrowser(page); err != nil {
				out.printf("  cannot open the report: %v\n", err)
			}
		}
	}
	// show writes the report so far, with the test that is ending, and
	// opens it, while that test's instance still runs.
	show := func(res *TestResult) {
		so := *rep
		so.Tests = append(slices.Clip(rep.Tests), res)
		so.Duration = time.Since(start)
		if err := writeReport(&so, page); err != nil {
			out.printf("  cannot write the report: %v\n", err)
			return
		}
		out.printf("  Report: %s\n", page)
		open()
	}
	for _, t := range opts.Tests {
		r := &testRun{test: t, opts: opts, defs: defs, client: client, out: out, prompt: prompt, breaks: breaks, dir: dir,
			state: map[string]any{}, pool: map[string][]*Session{}, showReport: show}
		res := r.run(ctx)
		rep.Tests = append(rep.Tests, res)
		if errors.Is(r.abort, ErrAborted) {
			break
		}
	}
	rep.Duration = time.Since(start)
	if err := writeReport(rep, page); err != nil {
		return rep, dir, err
	}
	open()
	return rep, dir, nil
}

// testRun is the run of one test.
type testRun struct {
	test   *Test
	opts   Options
	defs   []store.Collection
	client *mongo.Client
	out    *console
	prompt *prompt
	breaks map[string]bool
	dir    string

	db     *mongo.Database
	inst   *instance
	res    *TestResult
	abort  error
	state  map[string]any
	poolMu sync.Mutex
	pool   map[string][]*Session // logged-in sessions by user and role

	showReport func(*TestResult) // writes and opens the report so far
	reset      map[string]bool   // users whose password is now UserPassword
}

func (r *testRun) run(ctx context.Context) *TestResult {
	t := r.test
	res := &TestResult{Name: t.Name, Description: t.Description, Status: StatusPassed, Started: time.Now()}
	r.res = res
	for _, name := range t.StepNames() {
		sr := &StepResult{Name: name, Status: StatusNotRun}
		if name == SetupStep {
			sr.Title, sr.User, sr.Role = "Create the users and roles of the test", "admin", "ADMIN"
		} else {
			s := t.Steps[slices.IndexFunc(t.Steps, func(s Step) bool { return s.Name == name })]
			sr.Title, sr.Action, sr.User, sr.Role = s.Title, s.Action, s.User, s.Role
		}
		res.Steps = append(res.Steps, sr)
	}
	r.out.printf("\n=== %s  %s\n", t.Name, t.Description)

	fail := func(err error) {
		res.Status, res.Error = StatusFailed, err.Error()
		if errors.Is(err, ErrAborted) {
			res.Status = StatusAborted
		}
	}
	// failEarly: the test cannot start; no step reports it.
	failEarly := func(err error) {
		r.out.printf("  %v\n", err)
		fail(err)
	}
	defer func() {
		if res.Duration == 0 {
			res.Duration = time.Since(res.Started)
		}
	}()

	unlock, err := lockTest(t)
	if err != nil {
		failEarly(err)
		return res
	}
	defer unlock()
	if t.FreshDatabase == "" {
		res.Database = t.DatabaseName("")
		if err := checkNoInstance(ctx, r.client.Database(res.Database), r.opts.Config.HeartbeatTimeout); err != nil {
			failEarly(err)
			return res
		}
		db, err := r.freshDatabase(ctx, res.Database)
		if err != nil {
			failEarly(err)
			return res
		}
		r.db = db
		res.DatabaseState = "kept"
	}
	if t.HasInstance() {
		res.Log = "yawms-" + strings.ToLower(t.Name) + ".log"
		addr := fmt.Sprintf("127.0.0.1:%d", r.opts.Port)
		r.out.printf("  starting yawms on %s, database %s\n", addr, res.Database)
		in, err := startInstance(ctx, r.opts.Yawms, r.opts.Config.EnvFile, r.opts.MongoURI, res.Database, addr, filepath.Join(r.dir, res.Log))
		if err != nil {
			failEarly(err)
			r.finish(ctx, res)
			return res
		}
		r.inst, res.URL = in, in.URL
	}

	for i, sr := range res.Steps {
		if r.breaks[sr.Name] {
			if err := r.pause(ctx, sr, i); err != nil {
				r.abort = err
				sr.Status = StatusAborted
				fail(err)
				break
			}
		}
		if err := r.step(ctx, sr); err != nil {
			sr.Error = err.Error()
			if ctx.Err() != nil {
				r.abort, sr.Status = ErrAborted, StatusAborted
				fail(ErrAborted)
				break
			}
			fail(fmt.Errorf("step %s: %w", sr.Name, err))
			break
		}
		if ctx.Err() != nil {
			r.abort = ErrAborted
			fail(ErrAborted)
			break
		}
	}
	r.finish(ctx, res)
	return res
}

// finish ends the test. An instance keeps running until the user says
// whether to delete the database; then it is stopped, and the database is
// dropped or kept. Without a terminal to ask, a passed test's database is
// dropped if the test says dropOnSuccess.
func (r *testRun) finish(ctx context.Context, res *TestResult) {
	res.Duration = time.Since(res.Started)
	drop := res.Status == StatusPassed && r.test.DropOnSuccess && !r.opts.Keep
	if r.inst != nil {
		if r.prompt.interactive && ctx.Err() == nil {
			r.resetPasswords(ctx)
			res.Running, res.Logins = true, r.logins()
			r.showReport(res)
			drop = r.askDrop(ctx, res)
			res.Running = false
		}
		r.out.printf("  stopping yawms\n")
		if err := r.inst.stop(r.db, r.opts.Config.HeartbeatTimeout); err != nil {
			r.out.printf("  %v\n", err)
		}
	}
	if r.db == nil {
		return
	}
	if drop {
		if err := r.dropDatabase(r.db); err != nil {
			r.out.printf("  cannot drop %s: %v\n", r.db.Name(), err)
			return
		}
		res.DatabaseState = "dropped"
		return
	}
	r.out.printf("  database %s is kept\n", r.db.Name())
}

// step runs one step.
func (r *testRun) step(ctx context.Context, sr *StepResult) (err error) {
	sr.Started = time.Now()
	sr.Status = StatusFailed
	rec := &recorder{}
	who := ""
	if sr.User != "" {
		who = "  (" + sr.User + " / " + sr.Role + ")"
	}
	r.out.printf("  %-8s %s%s\n", sr.Name, sr.Title, who)
	t := &T{run: r, result: sr, rec: rec, db: r.db}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
		sr.Duration = time.Since(sr.Started)
		rec.metrics(sr, sr.Duration)
		if err == nil && sr.Failed() > 0 {
			err = fmt.Errorf("%d checks failed", sr.Failed())
		}
		if err == nil {
			sr.Status = StatusPassed
		}
		mark := "ok"
		if err != nil {
			mark = "FAILED: " + firstLine(err.Error())
		}
		r.out.printf("           %s  %s\n", fmtDuration(sr.Duration), mark)
	}()

	if sr.Name == SetupStep {
		return r.setup(ctx, t)
	}
	def := r.test.Steps[slices.IndexFunc(r.test.Steps, func(s Step) bool { return s.Name == sr.Name })]
	t.def = def
	if r.test.FreshDatabase == "step" {
		name := r.test.DatabaseName(def.Name)
		db, err := r.freshDatabase(ctx, name)
		if err != nil {
			return err
		}
		t.db = db
		defer func() {
			if err == nil && !r.opts.Keep {
				_ = r.dropDatabase(db)
			} else {
				t.Logf("database %s is kept", name)
			}
		}()
	}
	return actions[def.Action](ctx, t)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// freshDatabase drops the database name if it is there, then creates it as
// the test says: the schema and the initial data (purgeable), the schema
// only, or nothing.
func (r *testRun) freshDatabase(ctx context.Context, name string) (*mongo.Database, error) {
	if !strings.HasPrefix(name, "yawmstest_") {
		return nil, fmt.Errorf("refusing database %s: test databases are named yawmstest_…", name)
	}
	db := r.client.Database(name)
	if err := dropTestDatabase(ctx, db, r.test.ownsDatabase()); err != nil {
		return nil, fmt.Errorf("drop the old %s: %w", name, err)
	}
	if r.test.Database == DatabaseEmpty {
		return db, nil
	}
	if err := store.EnsureSchema(ctx, db, r.defs, "yawmstest", slog.New(slog.DiscardHandler)); err != nil {
		return nil, fmt.Errorf("schema of %s: %w", name, err)
	}
	if r.test.Database == DatabaseSchema {
		return db, nil
	}
	if _, err := store.Bootstrap(ctx, store.New(db, r.defs), store.BootstrapOptions{AdminPassword: initialAdminPassword, PurgeAllowed: true}); err != nil {
		return nil, fmt.Errorf("initial data of %s: %w", name, err)
	}
	return db, nil
}

// initialAdminPassword is the password of admin in a new test database.
const initialAdminPassword = config.DefaultAdminInitialPassword

func (r *testRun) dropDatabase(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return dropTestDatabase(ctx, db, r.test.ownsDatabase())
}

// dropTestDatabase drops a test database (yawmstest_…). own: the test
// starts it empty or with the schema only, so all that is in it the test
// wrote, a configuration too. Else one whose base.config forbids purging is
// refused (store.PurgeDatabase), and one without a configuration dropped.
func dropTestDatabase(ctx context.Context, db *mongo.Database, own bool) error {
	if !strings.HasPrefix(db.Name(), "yawmstest_") {
		return fmt.Errorf("refusing to drop %s: not a test database", db.Name())
	}
	n, err := db.Collection(store.CollConfig).CountDocuments(ctx, bson.D{})
	if err != nil {
		return err
	}
	if own || n == 0 {
		return db.Drop(ctx)
	}
	_, err = store.PurgeDatabase(ctx, db)
	return err
}

// ownsDatabase reports whether the test writes all of its database itself
// (dropTestDatabase).
func (t *Test) ownsDatabase() bool {
	return t.Database == DatabaseEmpty || t.Database == DatabaseSchema
}

// setup gives admin its password and creates the roles and users of the test.
func (r *testRun) setup(ctx context.Context, t *T) error {
	base := r.inst.URL
	admin, _ := r.test.user("admin")
	s, must, err := Login(ctx, base, "admin", initialAdminPassword)
	if err != nil {
		return err
	}
	if must {
		if err := s.ChangePassword(ctx, initialAdminPassword, admin.Password); err != nil {
			return err
		}
	}
	if err := selectWarehouse(ctx, s, admin.warehouse(), store.AdminRole); err != nil {
		return err
	}
	s.setRecorder(t.rec)
	r.addSession("admin", store.AdminRole, s)
	for _, rec := range r.test.Records {
		name := rec.List + " " + Str(rec.Values["code"])
		rep, err := s.Create(ctx, rec.List, rec.Values)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		row, err := s.Row(ctx, rec.List, Str(rep.Row["id"]))
		if err != nil {
			return err
		}
		checkValues(t, name, rec.Values, row)
	}
	if len(r.test.Records) > 0 {
		t.Logf("%d records created", len(r.test.Records))
		// Of the warehouses created too.
		if err := selectWarehouse(ctx, s, admin.warehouse(), store.AdminRole); err != nil {
			return err
		}
	}
	for _, role := range r.test.Roles {
		devices := role.AllowedDeviceTypes
		if devices == nil {
			devices = []string{}
		}
		perms := role.Permissions
		if perms == nil {
			perms = []string{}
		}
		if _, err := s.Create(ctx, store.CollRole, map[string]any{"code": role.Code, "name": cmpOr(role.Name, role.Code),
			"permissions": perms, "allowedDeviceTypes": devices}); err != nil {
			return fmt.Errorf("role %s: %w", role.Code, err)
		}
		t.Logf("role %s created", role.Code)
	}
	for _, u := range r.test.Users {
		if u.Username == "admin" {
			continue
		}
		all := []string{"*"}
		rep, err := s.Create(ctx, store.CollUser, map[string]any{"username": u.Username, "roles": u.Roles,
			"warehouses": cmpOrSlice(u.Warehouses, all), "companies": cmpOrSlice(u.Companies, all), "active": true})
		if err != nil {
			return fmt.Errorf("user %s: %w", u.Username, err)
		}
		us, must, err := Login(ctx, base, u.Username, rep.Secret)
		if err != nil {
			return fmt.Errorf("user %s, first login: %w", u.Username, err)
		}
		t.Check("user "+u.Username+" must change the temporary password", true, must)
		if err := us.ChangePassword(ctx, rep.Secret, u.Password); err != nil {
			return fmt.Errorf("user %s: %w", u.Username, err)
		}
		t.Logf("user %s created, roles %s", u.Username, strings.Join(u.Roles, ", "))
	}
	return nil
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func cmpOrSlice(s, def []string) []string {
	if s == nil {
		return def
	}
	return s
}

// addSession keeps a logged-in session for the following steps.
func (r *testRun) addSession(user, role string, s *Session) {
	r.poolMu.Lock()
	defer r.poolMu.Unlock()
	k := user + "\x00" + role
	r.pool[k] = append(r.pool[k], s)
}

// sessions are n sessions of user in role: kept ones, and new logins for
// the rest.
func (r *testRun) sessions(ctx context.Context, user, role string, n int) ([]*Session, error) {
	if r.inst == nil {
		return nil, errors.New("the test runs without an instance")
	}
	u, ok := r.test.user(user)
	if !ok {
		return nil, fmt.Errorf("user %s is not among the test's users", user)
	}
	k := user + "\x00" + role
	r.poolMu.Lock()
	have := slices.Clone(r.pool[k])
	r.poolMu.Unlock()
	for len(have) < n {
		s, must, err := Login(ctx, r.inst.URL, user, u.Password)
		if err != nil {
			return nil, fmt.Errorf("login %s: %w", user, err)
		}
		if must {
			return nil, fmt.Errorf("login %s: the user must still change the password", user)
		}
		if err := selectWarehouse(ctx, s, u.warehouse(), role); err != nil {
			return nil, fmt.Errorf("login %s as %s: %w", user, role, err)
		}
		r.addSession(user, role, s)
		have = append(have, s)
	}
	return have[:n], nil
}

// askDrop keeps the instance running until the user answers whether to
// delete the database: y or n. With -keep, Enter stops it and the database
// is kept; so it is at the end of the input or on Ctrl+C.
func (r *testRun) askDrop(ctx context.Context, res *TestResult) bool {
	r.out.printf("\n  %s %s. The instance is still running at %s\n  logins: %s\n", r.test.Name, strings.ToUpper(res.Status), r.inst.URL, r.logins())
	if r.opts.Keep {
		r.out.printf("  Press Enter to stop it; database %s is kept (-keep). ", r.db.Name())
		r.prompt.line(ctx)
		return false
	}
	for {
		r.out.printf("  Delete database %s and stop the instance? [y/n] ", r.db.Name())
		line, ok := r.prompt.line(ctx)
		if !ok {
			r.out.printf("\n")
			return false
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
}

// UserPassword is the password of every user of a test once the test is
// over, for signing in to the instance that keeps running.
const UserPassword = "yawms"

// resetPasswords sets the password of every user of the test to
// UserPassword, each user changing its own.
func (r *testRun) resetPasswords(ctx context.Context) {
	r.reset = map[string]bool{}
	for _, u := range r.test.Users {
		if u.Password == UserPassword {
			r.reset[u.Username] = true
			continue
		}
		s, _, err := Login(ctx, r.inst.URL, u.Username, u.Password)
		if err == nil {
			err = s.ChangePassword(ctx, u.Password, UserPassword)
		}
		if err != nil {
			r.out.printf("  password of %s stays %s: %v\n", u.Username, u.Password, err)
			continue
		}
		r.reset[u.Username] = true
	}
}

// logins lists the users of the test and their passwords, for the prompt.
func (r *testRun) logins() string {
	var parts []string
	for _, u := range r.test.Users {
		pw := u.Password
		if r.reset[u.Username] {
			pw = UserPassword
		}
		parts = append(parts, u.Username+" / "+pw)
	}
	return strings.Join(parts, ", ")
}

// pause waits at the breakpoint before step i.
func (r *testRun) pause(ctx context.Context, sr *StepResult, i int) error {
	later := map[string]bool{}
	var names []string
	for _, s := range r.res.Steps[i+1:] {
		later[s.Name] = true
		names = append(names, s.Name)
	}
	r.out.printf("\n  ── breakpoint before %s: %s\n", sr.Name, sr.Title)
	if r.inst != nil {
		r.out.printf("     instance %s, database %s\n     logins: %s\n", r.inst.URL, r.db.Name(), r.logins())
	} else if r.db != nil {
		r.out.printf("     database %s\n", r.db.Name())
	}
	for {
		r.out.printf("     Enter: run to the next breakpoint · a step name: run to that step · q: abort\n     > ")
		line, ok := r.prompt.line(ctx)
		line = strings.TrimSpace(line)
		switch {
		case !ok || line == "q":
			return ErrAborted
		case line == "":
			return nil
		case line == sr.Name:
			return nil
		case later[line]:
			r.breaks[line] = true
			return nil
		default:
			r.out.printf("     %q is not a later step of %s (%s)\n", line, r.test.Name, strings.Join(names, ", "))
		}
	}
}

// console writes to the terminal from several goroutines.
type console struct {
	mu sync.Mutex
	w  io.Writer
}

func (c *console) printf(format string, args ...any) {
	c.mu.Lock()
	fmt.Fprintf(c.w, format, args...)
	c.mu.Unlock()
}

// prompt reads lines of the input in the background, so that waiting for
// one can be cancelled.
type prompt struct {
	lines       chan string
	interactive bool
}

func newPrompt(in io.Reader, interactive bool) *prompt {
	p := &prompt{lines: make(chan string), interactive: interactive}
	if in == nil {
		close(p.lines)
		return p
	}
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			p.lines <- sc.Text()
		}
		close(p.lines)
	}()
	return p
}

// line waits for a line; false at the end of the input or when ctx ends.
func (p *prompt) line(ctx context.Context) (string, bool) {
	select {
	case l, ok := <-p.lines:
		return l, ok
	case <-ctx.Done():
		return "", false
	}
}

// yawmsVersion asks yawms.exe for its version.
func yawmsVersion(exe string) string {
	b, err := exec.Command(exe, "version").Output()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return strings.TrimSpace(string(b))
}

// OpenInBrowser opens the file in the default browser.
func OpenInBrowser(path string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// collectionCounts counts the documents of the collections whose names keep
// says, e.g. for a check that a purge left them alone.
func collectionCounts(ctx context.Context, db *mongo.Database, keep func(string) bool) (map[string]int64, error) {
	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, n := range names {
		if !keep(n) {
			continue
		}
		c, err := db.Collection(n).CountDocuments(ctx, bson.D{})
		if err != nil {
			return nil, err
		}
		out[n] = c
	}
	return out, nil
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// selectWarehouse chooses warehouse and role (any company) for s. All
// warehouses (store.AllWarehouses) can only be chosen while there are more
// than one; with just the first, s works in that.
func selectWarehouse(ctx context.Context, s *Session, warehouse, role string) error {
	err := s.Select(ctx, warehouse, role, store.AnyCompany)
	if err != nil && warehouse == store.AllWarehouses {
		if s.Select(ctx, store.FirstWarehouseCode, role, store.AnyCompany) == nil {
			return nil
		}
	}
	return err
}
