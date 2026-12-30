package yawmstest

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("store.configUpgradeV5", tbAction(storeConfigUpgradeV5))
	register("store.logCleanup", tbAction(storeLogCleanup))
	register("store.cycleTriggers", tbAction(storeCycleTriggers))
	register("store.logObjects", tbAction(storeLogObjects))
	register("store.jobRuns", tbAction(storeJobRuns))
}

// storeConfigUpgradeV5: a base.config of v4 gets the two retention settings
// in one versioned update; the other values stay.
func storeConfigUpgradeV5(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	if _, err := store.Bootstrap(ctx, store.New(db, defs), store.BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	// Turn it back into a v4 config with a changed value.
	if _, err := db.Collection(store.CollConfig).UpdateOne(ctx, bson.D{}, bson.D{
		e("$unset", bson.D{e("logKeepGoodMinutes", ""), e("logKeepErrorMinutes", ""), e("logKeepChangeMinutes", "")}), e("$set", bson.D{e("passwordMinLength", int64(9))}),
	}, options.UpdateOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollConfig, 4, "test"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ensure(t, ctx, db, defs)
		cfg, err := store.LoadSystemConfig(ctx, db)
		if err != nil || cfg.LogKeepGoodMinutes != 30 || cfg.LogKeepErrorMinutes != 9999 || cfg.LogKeepChangeMinutes != 43200 || cfg.PasswordMinLength != 9 || cfg.Version != 2 {
			t.Errorf("after upgrade: %+v, %v", cfg, err)
		}
	}
	if h := historyOf(t, ctx, db, store.CollConfig, store.SystemConfigID); len(h) != 2 {
		t.Errorf("%d history entries, want 2", len(h))
	}

	// A v5 config with a changed time keeps it, and gets only the time for changes.
	if _, err := db.Collection(store.CollConfig).UpdateOne(ctx, bson.D{}, bson.D{
		e("$unset", bson.D{e("logKeepChangeMinutes", "")}), e("$set", bson.D{e("logKeepGoodMinutes", int64(60))}),
	}, options.UpdateOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollConfig, 5, "test"); err != nil {
		t.Fatal(err)
	}
	ensure(t, ctx, db, defs)
	cfg, err := store.LoadSystemConfig(ctx, db)
	if err != nil || cfg.LogKeepGoodMinutes != 60 || cfg.LogKeepChangeMinutes != 43200 || cfg.Version != 3 {
		t.Errorf("after upgrade from v5: %+v, %v", cfg, err)
	}
}

// storeLogObjects: a change names its request in the history, and the
// request names what it changed, but nothing of a write that failed.
func storeLogObjects(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	rec := translog.New(store.LogJob, "J", "req1", 0)
	ctx = translog.With(ctx, rec)
	device := func(code string) bson.D {
		return bson.D{e("code", code), e("name", code), e("deviceType", "FORKLIFT"), e("status", "parked")}
	}
	id, err := s.InsertVersioned(ctx, store.CollDevice, device("FL-1"), "test")
	if err != nil {
		t.Fatal(err)
	}
	insert := store.VersionedOp{Coll: store.CollDevice, Insert: device("FL-2")}
	change := store.VersionedOp{Coll: store.CollDevice, ID: id, Version: 1, Set: bson.D{e("name", "Forklift")}}
	stale := change
	stale.Version = 9
	if err := s.WriteVersioned(ctx, []store.VersionedOp{insert, stale}, "test"); err == nil {
		t.Error("a stale version is written")
	}
	if err := s.WriteVersioned(ctx, []store.VersionedOp{insert, change}, "test"); err != nil {
		t.Fatal(err)
	}
	ref := store.RecordRef{List: store.CollDevice, Collection: store.CollDevice, ID: id.(bson.ObjectID)}
	if _, err := s.AddComment(ctx, ref, "hello", "anna", "user:anna"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRecord(ctx, ref, 2, "test"); err != nil {
		t.Fatal(err)
	}
	l := rec.Finish()
	var got []string
	for _, o := range l.Objects {
		if o.List != store.CollDevice || o.Record == "" {
			t.Errorf("object %+v", o)
		}
		got = append(got, fmt.Sprintf("%s %s %d", o.Key, o.Op, o.Version))
	}
	if want := []string{"FL-1 create 1", "FL-2 create 1", "FL-1 update 2", " note 0", "FL-1 delete 3"}; !slices.Equal(got, want) || l.Changes != 5 {
		t.Errorf("%d changes, objects %q; want %q", l.Changes, got, want)
	}
	for _, h := range historyOf(t, ctx, db, store.CollDevice, id) {
		if h[store.HistoryRequestID] != "req1" {
			t.Errorf("history entry without its request: %v", h)
		}
	}
	notes, _, err := s.NoteHistory(ctx, ref)
	if err != nil || len(notes) != 2 || notes[0].RequestID != "req1" || notes[1].RequestID != "req1" {
		t.Errorf("history of the comments: %+v, %v", notes, err)
	}
	// The comments deleted with the record are not named again.
	// What the store found is what the validator accepts.
	if lost, err := store.InsertLogs(ctx, db, []store.LogEntry{l}); lost != 0 || err != nil {
		t.Errorf("the entry is refused: %v", err)
	}
}

// storeLogCleanup: exactly the entries past the limit of their result go.
func storeLogCleanup(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	if _, err := store.Bootstrap(ctx, store.New(db, defs), store.BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	now := nowMillis()
	entry := func(result string, age time.Duration) store.LogEntry {
		return store.LogEntry{ID: bson.NewObjectID(), At: now.Add(-age), Result: result, Kind: store.LogRequest, Action: fmt.Sprintf("%s %s", result, age)}
	}
	good, failed, change := 30*time.Minute, 9999*time.Minute, 30*24*time.Hour
	changed := func(result string, age time.Duration) store.LogEntry {
		l := entry(result, age)
		l.Changes, l.Objects = 1, []store.LogObject{{List: store.CollDevice, Record: "x", Key: "FL-1", Op: "update", Version: 2}}
		return l
	}
	if lost, err := store.InsertLogs(ctx, db, []store.LogEntry{
		entry(store.LogOK, 0), entry(store.LogOK, good), entry(store.LogOK, good+time.Second), entry(store.LogOK, failed+time.Hour),
		entry(store.LogError, good+time.Hour), entry(store.LogError, failed), entry(store.LogError, failed+time.Second),
		changed(store.LogOK, failed+time.Minute), changed(store.LogError, change), changed(store.LogOK, change+time.Second),
	}); err != nil || lost != 0 {
		t.Fatalf("insert: %d lost, %v", lost, err)
	}
	if n, err := store.CleanupLogs(ctx, db, now); err != nil || n != (store.LogCleanup{Good: 2, Failed: 1, Changed: 1}) {
		t.Errorf("deleted %+v, %v; want 2 good, 1 failed, 1 with changes", n, err)
	}
	var left []store.LogEntry
	cur, err := db.Collection(store.CollLogs).Find(ctx, bson.D{}, options.Find().SetSort(bson.D{e("at", 1)}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.All(ctx, &left); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range left {
		got = append(got, l.Action)
	}
	want := []string{"error " + change.String(), "ok " + (failed + time.Minute).String(), "error " + failed.String(), "error " + (good + time.Hour).String(), "ok " + good.String(), "ok 0s"}
	if !slices.Equal(got, want) {
		t.Errorf("left: %v, want %v", got, want)
	}

	// An entry the validator refuses does not keep the others out; a large one is stored.
	bad := entry(store.LogOK, 0)
	bad.Kind = "nonsense"
	large := entry(store.LogOK, 0)
	large.Debug = strings.Repeat("x", 15<<20)
	if lost, err := store.InsertLogs(ctx, db, []store.LogEntry{bad, large, entry(store.LogOK, 0)}); err == nil || lost != 1 {
		t.Errorf("with a bad entry: %d lost, %v; want 1 and an error", lost, err)
	}
}

// storeJobRuns: a run of a cyclic trigger is recorded step by step, also if
// it fails or Dad dies.
func storeJobRuns(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	const trigger = "LOG_CLEANUP_CYCLE"
	// Two more steps.
	for i, code := range []string{"SECOND", "THIRD"} {
		if _, err := s.InsertVersioned(ctx, store.CollWorkflowStep, bson.D{e("code", code), e("workflow", store.LogCleanupWorkflow), e("seq", int64(900+i)),
			e("title", code), e("type", store.StepJob), e("job", store.JobCleanupLogs), e("cancel", store.CancelAllowed), e("active", true)}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	start := func() string {
		t.Helper()
		code, err := store.StartJobRun(ctx, s, trigger)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	// is checks the run code and its steps: the status, and result and message.
	is := func(code, want string) {
		t.Helper()
		type doc struct {
			Status  string `bson:"status"`
			Result  string `bson:"result"`
			Message string `bson:"message"`
		}
		var r doc
		if err := db.Collection(store.CollWorkflowRun).FindOne(ctx, bson.D{e("code", code)}).Decode(&r); err != nil {
			t.Fatal(err)
		}
		cur, err := db.Collection(store.CollWorkflowRunStep).Find(ctx, bson.D{e("run", code)}, options.Find().SetSort(bson.D{e("seq", 1)}))
		if err != nil {
			t.Fatal(err)
		}
		var steps []doc
		if err := cur.All(ctx, &steps); err != nil {
			t.Fatal(err)
		}
		got := r.Status + "/" + r.Message
		for _, st := range steps {
			got += " " + st.Status + "/" + st.Result + "/" + st.Message
		}
		if got != want {
			t.Errorf("run %s: %q, want %q", code, got, want)
		}
	}
	good := start()
	is(good, "active/ active// waiting// waiting//")
	for _, result := range []string{"one", "", "three"} {
		if err := store.JobStepDone(ctx, s, good, result); err != nil {
			t.Fatal(err)
		}
	}
	is(good, "done/ done/one/ done// done/three/")
	if err := store.JobStepDone(ctx, s, good, "x"); err == nil {
		t.Error("a step of a run that is done is done again")
	}

	bad := start()
	if err := store.JobStepDone(ctx, s, bad, "one"); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"broken", "again"} { // the Child's reason stays
		if err := store.FailJobRun(ctx, s, bad, "half", reason); err != nil {
			t.Fatal(err)
		}
	}
	is(bad, "failed/broken done/one/ failed/half/broken cancelled//")

	open := start()
	if n, err := store.FailOpenJobRuns(ctx, s, "died"); err != nil || n != 1 {
		t.Errorf("%d open runs ended, %v; want 1", n, err)
	}
	is(open, "failed/died failed//died cancelled// cancelled//")
	is(good, "done/ done/one/ done// done/three/")
	if _, err := store.StartJobRun(ctx, s, "NONE"); err != store.ErrNotFound {
		t.Errorf("a run of no trigger: %v", err)
	}
}

// storeCycleTriggers: a database from before the cycles gets the cleanup
// workflow once, and its trigger is found, scheduled and has its job.
func storeCycleTriggers(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	for range 2 {
		if err := upgradeWorkflowTrigger(ctx, s, 2); err != nil {
			t.Fatal(err)
		}
	}
	ts, err := store.CycleTriggers(ctx, db)
	if err != nil || len(ts) != 1 || ts[0].Workflow != store.LogCleanupWorkflow || ts[0].EveryMinutes != 10 {
		t.Fatalf("triggers: %+v, %v", ts, err)
	}
	steps, err := store.JobSteps(ctx, db, ts[0].Code)
	if err != nil || len(steps) != 1 || steps[0].Job != store.JobCleanupLogs {
		t.Errorf("steps: %+v, %v", steps, err)
	}
	now := nowMillis()
	if err := store.ScheduleStarted(ctx, db, ts[0], now, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.ScheduleEnded(ctx, db, ts[0].Code, now.Add(time.Second), false); err != nil {
		t.Fatal(err)
	}
	ss, err := store.Schedules(ctx, db)
	if at := ts[0].DueAt(ss[ts[0].Code]); err != nil || !at.Equal(now.Add(10*time.Minute)) {
		t.Errorf("due at %s, %v", at, err)
	}
	// Switched off: gone.
	if _, err := db.Collection(store.CollWorkflow).UpdateOne(ctx, bson.D{e("code", store.LogCleanupWorkflow)}, bson.D{e("$set", bson.D{e("active", false)})}); err != nil {
		t.Fatal(err)
	}
	if ts, err := store.CycleTriggers(ctx, db); err != nil || len(ts) != 0 {
		t.Errorf("triggers of an inactive workflow: %+v, %v", ts, err)
	}
}
