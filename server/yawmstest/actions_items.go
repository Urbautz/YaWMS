package yawmstest

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Actions of the item master data: the item type tree, items with their
// handling unit types, and the workflow that maintains them.

func init() {
	register("seedItemTypes", seedItemTypes)
	register("seedItems", seedItems)
	register("checkItems", checkItems)
	register("checkWorkflows", checkWorkflows)
	register("completeMeasures", completeMeasures)
	register("assignHUTypes", assignHUTypesTasks)
	register("checkWorkflowsDone", checkWorkflowsDone)
	register("waitAutomatic", waitAutomatic)
}

// seedItemTypes creates the starting tree of the item types through the
// list, parents first, and checks it.
func seedItemTypes(ctx context.Context, t *T) error {
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	tree := store.SeedItemTypeList()
	for _, it := range tree {
		vals := map[string]any{"code": it.Code, "description": it.Description, "assignable": it.Assignable}
		if it.Parent != "" {
			vals["parent"] = it.Parent
		}
		if len(it.StoreInSelector) > 0 {
			vals["storeInSelector"] = it.StoreInSelector
		}
		if _, err := s.Create(ctx, store.CollItemType, vals); err != nil {
			return fmt.Errorf("item type %s: %w", it.Code, err)
		}
	}
	rows, err := s.All(ctx, store.CollItemType, nil)
	if err != nil {
		return err
	}
	t.Check("item types", len(tree), len(rows))
	byCode := map[string]Row{}
	for _, r := range rows {
		byCode[Str(r["code"])] = r
	}
	var bad Problems
	for _, it := range tree {
		r, ok := byCode[it.Code]
		switch {
		case !ok:
			bad.Add("%s missing", it.Code)
		case Str(r["parent"]) != it.Parent, Bool(r["assignable"]) != it.Assignable,
			canonical(r["storeInSelector"]) != canonical(it.StoreInSelector), Str(r["description"]) != it.Description:
			bad.Add("%s: parent %v, assignable %v, selectors %v, description %v", it.Code, r["parent"], r["assignable"], r["storeInSelector"], r["description"])
		}
	}
	bad.Check(t, "item types as in the starting tree", len(tree))
	return nil
}

// seedParams are the params of seedItems.
type seedParams struct {
	Files    []string `json:"files"`    // item files, relative to the test file: one seeder each
	Workers  int      `json:"workers"`  // sessions of each seeder
	Property string   `json:"property"` // own property that records case/nesting; "": none
}

// seedItems creates the items of the item files and assigns the handling
// unit types of the full ones. Every file has a seeder of its own, with
// sessions of its own; all seeders start at the same moment.
func seedItems(ctx context.Context, t *T) error {
	p := seedParams{Workers: 2}
	if err := t.Params(&p); err != nil {
		return err
	}
	if len(p.Files) == 0 {
		return fmt.Errorf("params: files: no item files")
	}
	files, items, err := loadItemFiles(t.TestDir(), p.Files)
	if err != nil {
		return err
	}
	t.State()["items"] = items
	t.State()["seedParams"] = p
	cases := countCases(items)
	t.Logf("%d items in %d files: %d %s, %d %s, %d %s", len(items), len(files), cases[CaseFull], CaseFull,
		cases[CaseNoMeasures], CaseNoMeasures, cases[CaseNoHU], CaseNoHU)

	// The sessions: each seeder gets Workers of its own, also where two
	// files have the same user.
	workers := max(p.Workers, 1)
	perUser := map[string]int{}
	for _, name := range p.Files {
		perUser[files[name].User+"\x00"+files[name].Role]++
	}
	pool := map[string][]*Session{}
	for _, k := range sortedKeys(perUser) {
		user, role, _ := strings.Cut(k, "\x00")
		ss, err := t.Sessions(ctx, user, role, perUser[k]*workers)
		if err != nil {
			return err
		}
		pool[k] = ss
	}
	type seeder struct {
		file    string
		items   []*genItem
		ss      []*Session
		elapsed time.Duration
		err     error
	}
	var seeders []*seeder
	for _, name := range p.Files {
		f := files[name]
		k := f.User + "\x00" + f.Role
		sd := &seeder{file: name, ss: pool[k][:workers]}
		pool[k] = pool[k][workers:]
		for _, g := range items {
			if g.File == name {
				sd.items = append(sd.items, g)
			}
		}
		seeders = append(seeders, sd)
	}

	var typeDone, measuresDone, huDone, runsDone atomic.Int64
	work := func(ctx context.Context, g *genItem, s *Session) error {
		rep, err := s.Create(ctx, store.CollItem, g.Values)
		if err != nil {
			return fmt.Errorf("item %s: %w", g.key(), err)
		}
		g.ID = Str(rep.Row["id"])
		if completedStep(rep.Completed, "ITEM_TYPE") {
			typeDone.Add(1)
		}
		if completedStep(rep.Completed, "ITEM_MEASURES") {
			measuresDone.Add(1)
		}
		if g.Case != CaseFull {
			return nil
		}
		rep, err = s.Action(ctx, store.CollItem, "assignHUTypes", rep.Row, assignParams(g))
		if err != nil {
			return fmt.Errorf("item %s, assign handling unit types %v: %w", g.key(), g.HUTs, err)
		}
		if completedStep(rep.Completed, "ITEM_HU_TYPES") {
			huDone.Add(1)
		}
		if slices.ContainsFunc(rep.Completed, func(c Completed) bool { return c.RunDone }) {
			runsDone.Add(1)
		}
		return nil
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, sd := range seeders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			t0 := time.Now()
			sd.err = Parallel(ctx, sd.ss, len(sd.items), func(ctx context.Context, i int, s *Session) error {
				return work(ctx, sd.items[i], s)
			})
			sd.elapsed = time.Since(t0)
		}()
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	elapsed := time.Since(t0)

	t.Metric("Items created", len(items))
	t.Metric("Items per second", fmt.Sprintf("%.1f", float64(len(items))/max(elapsed.Seconds(), 0.001)))
	t.Metric("Seeders in parallel", len(seeders))
	t.Metric("Sessions", len(seeders)*workers)
	var errs []error
	for _, sd := range seeders {
		f := files[sd.file]
		t.Metric("Seeder "+sd.file, fmt.Sprintf("%s as %s: %d items in %s (%.1f/s)", f.User, f.Role, len(sd.items),
			fmtDuration(sd.elapsed), float64(len(sd.items))/max(sd.elapsed.Seconds(), 0.001)))
		if sd.err != nil {
			errs = append(errs, fmt.Errorf("seeder %s: %w", sd.file, sd.err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	withMeasures := cases[CaseFull] + cases[CaseNoHU]
	t.Check("saves that completed ITEM_TYPE", len(items), typeDone.Load())
	t.Check("saves that completed ITEM_MEASURES", withMeasures, measuresDone.Load())
	t.Check("assignments that completed ITEM_HU_TYPES", cases[CaseFull], huDone.Load())
	t.Check("assignments that completed the run", cases[CaseFull], runsDone.Load())
	return nil
}

// checkItems compares the stored items with those of the item files: all
// of them as the step's user sees them, and those of each seeder's user.
func checkItems(ctx context.Context, t *T) error {
	items, err := itemsOf(t)
	if err != nil {
		return err
	}
	p := t.State()["seedParams"].(seedParams)
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	rows, err := s.All(ctx, store.CollItem, nil)
	if err != nil {
		return err
	}
	byKey := map[string]Row{}
	for _, r := range rows {
		byKey[rowKey(r)] = r
	}
	t.Check("items", len(items), len(rows))
	perCompany := map[string]int{}
	for _, g := range items {
		perCompany[g.Company]++
	}
	for _, c := range sortedKeys(perCompany) {
		n, err := s.Count(ctx, store.CollItem, Is("company", "eq", c))
		if err != nil {
			return err
		}
		t.Check("items of "+c, perCompany[c], n)
	}
	// Each seeding user sees the items of the companies it may work for.
	files, _, err := loadItemFiles(t.TestDir(), p.Files)
	if err != nil {
		return err
	}
	roleOf := map[string]string{}
	for _, f := range files {
		roleOf[f.User] = f.Role
	}
	for _, u := range sortedKeys(roleOf) {
		def, ok := t.run.test.user(u)
		if !ok {
			return fmt.Errorf("item files: user %s is not among the test's users", u)
		}
		want := 0
		for _, g := range items {
			if len(def.Companies) == 0 || slices.Contains(def.Companies, "*") || slices.Contains(def.Companies, g.Company) {
				want++
			}
		}
		us, err := t.SessionAs(ctx, u, roleOf[u])
		if err != nil {
			return err
		}
		n, err := us.Count(ctx, store.CollItem, nil)
		if err != nil {
			return err
		}
		t.Check("items "+u+" sees (companies "+strings.Join(def.Companies, ", ")+")", want, n)
	}

	// Per case, through the own property, as a user would filter.
	cases := countCases(items)
	if p.Property != "" {
		field := store.FieldName(store.CollItem, p.Property)
		for _, c := range []string{CaseFull, CaseNoMeasures, CaseNoHU} {
			n, err := s.Count(ctx, store.CollItem, Is(field, "like", c+"/*"))
			if err != nil {
				return err
			}
			t.Check("items with "+field+" "+c+"/…", cases[c], n)
		}
		for _, nest := range nestings {
			n, err := s.Count(ctx, store.CollItem, Is(field, "like", "*/"+nest))
			if err != nil {
				return err
			}
			want := 0
			for _, g := range items {
				if g.Nesting == nest {
					want++
				}
			}
			t.Check("items with nesting "+nest, want, n)
		}
	}

	var bad, gone Problems
	for _, g := range items {
		r, ok := byKey[g.key()]
		if !ok {
			bad.Add("%s missing", g.key())
			continue
		}
		for _, k := range sortedKeys(g.Values) {
			if w, got := canonical(g.Values[k]), canonical(r[k]); w != got {
				bad.Add("%s %s: want %s, got %s", g.SKU, k, w, got)
			}
		}
		if g.Case == CaseNoMeasures {
			for _, k := range sortedKeys(g.Measures) {
				if r[k] != nil {
					gone.Add("%s has %s %v", g.SKU, k, r[k])
				}
			}
		}
	}
	bad.Check(t, "items saved as in the item files", len(items))
	gone.Check(t, "items without measures have none", cases[CaseNoMeasures])

	// The handling unit types of the full items, calculated.
	entries, err := s.All(ctx, store.CollItemHUT, nil)
	if err != nil {
		return err
	}
	huts := map[string][]string{}
	var calc Problems
	for _, e := range entries {
		sku := rowKey(e)
		huts[sku] = append(huts[sku], Str(e["hut"]))
		if !Bool(e["calculated"]) || Int(e["maxQty"]) < 1 || Str(e["pattern"]) == "" {
			calc.Add("%s %s: calculated %v, max. quantity %v, pattern %q", sku, e["hut"], e["calculated"], e["maxQty"], Str(e["pattern"]))
		}
	}
	var hu Problems
	for _, g := range items {
		got := huts[g.key()]
		slices.Sort(got)
		want := []string{}
		if g.Case == CaseFull {
			want = slices.Sorted(slices.Values(g.HUTs))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			hu.Add("%s (%s): want %v, got %v", g.SKU, g.Case, want, got)
		}
	}
	hu.Check(t, "handling unit types of the items", len(items))
	calc.Check(t, "handling unit types calculated", len(entries))
	t.Metric("Item HU types", len(entries))
	return nil
}

// runStepsOf reads the runs of workflow and their steps. It returns the
// runs by code, and the steps of each run by step code.
func runStepsOf(ctx context.Context, s *Session, workflow string) (map[string]Row, map[string]map[string]Row, error) {
	runs, err := s.All(ctx, store.CollWorkflowRun, Is("workflow", "eq", workflow))
	if err != nil {
		return nil, nil, err
	}
	steps, err := s.All(ctx, store.CollWorkflowRunStep, Is("workflow", "eq", workflow))
	if err != nil {
		return nil, nil, err
	}
	byCode := map[string]Row{}
	for _, r := range runs {
		byCode[Str(r["code"])] = r
	}
	stepsOf := map[string]map[string]Row{}
	for _, st := range steps {
		run := Str(st["run"])
		if stepsOf[run] == nil {
			stepsOf[run] = map[string]Row{}
		}
		stepsOf[run][Str(st["step"])] = st
	}
	return byCode, stepsOf, nil
}

// workflowParams name the workflow and what each case expects of it.
type workflowParams struct {
	Workflow string `json:"workflow"`
	// Expect: per case, the status of the run and of each of its steps.
	Expect map[string]struct {
		Run        string            `json:"run"`
		Steps      map[string]string `json:"steps"`
		DataStatus string            `json:"dataStatus"`
	} `json:"expect"`
}

// checkWorkflows checks the run of each generated item: one run per item,
// with the statuses its case expects.
func checkWorkflows(ctx context.Context, t *T) error {
	var p workflowParams
	if err := t.Params(&p); err != nil {
		return err
	}
	return checkRuns(ctx, t, p)
}

func checkRuns(ctx context.Context, t *T, p workflowParams) error {
	items, err := itemsOf(t)
	if err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	runs, stepsOf, err := runStepsOf(ctx, s, p.Workflow)
	if err != nil {
		return err
	}
	t.Check("runs of "+p.Workflow, len(items), len(runs))
	rows, err := s.All(ctx, store.CollItem, nil)
	if err != nil {
		return err
	}
	byKey := map[string]Row{}
	for _, r := range rows {
		byKey[rowKey(r)] = r
	}

	var one, status, steps, data Problems
	var messages Problems
	for _, g := range items {
		exp, ok := p.Expect[g.Case]
		if !ok {
			return fmt.Errorf("params: expect has no case %s", g.Case)
		}
		r := byKey[g.key()]
		codes, _ := r[store.WorkflowRunsField].([]any)
		if len(codes) != 1 {
			one.Add("%s: workflowRuns %v", g.SKU, r[store.WorkflowRunsField])
			continue
		}
		code := Str(codes[0])
		run, ok := runs[code]
		if !ok || Str(run["key"]) != g.SKU || Str(run["list"]) != store.CollItem {
			one.Add("%s: run %s is %v", g.SKU, code, run)
			continue
		}
		if Str(run["status"]) != exp.Run {
			status.Add("%s (%s): run %s is %v", g.SKU, g.Case, code, run["status"])
		}
		for _, sc := range sortedKeys(exp.Steps) {
			st := stepsOf[code][sc]
			if Str(st["status"]) != exp.Steps[sc] {
				steps.Add("%s (%s): step %s is %v, not %s", g.SKU, g.Case, sc, st["status"], exp.Steps[sc])
			}
			if m := Str(st["message"]); m != "" {
				messages.Add("%s step %s: %s", g.SKU, sc, m)
			}
		}
		if len(stepsOf[code]) != len(exp.Steps) {
			steps.Add("%s: run %s has the steps %v", g.SKU, code, sortedKeys(stepsOf[code]))
		}
		if exp.DataStatus != "" && Str(r["dataStatus"]) != exp.DataStatus {
			data.Add("%s (%s): data check status %v", g.SKU, g.Case, r["dataStatus"])
		}
	}
	one.Check(t, "one run per item", len(items))
	status.Check(t, "status of the runs", len(items))
	steps.Check(t, "status of the run steps", len(items))
	messages.Check(t, "run steps without a message", len(items))
	data.Check(t, "data check status of the items", len(items))
	return nil
}

// taskParams name the client task to work through, the step it is, and
// who works on it.
type taskParams struct {
	Title   string   `json:"title"`   // the task's title in My tasks
	Step    string   `json:"step"`    // its step code
	Count   *int     `json:"count"`   // tasks expected; missing: the items of the cases that have it
	Users   []string `json:"users"`   // users who work in parallel, in the step's role; missing: the step's user
	Workers int      `json:"workers"` // sessions of each user
	Window  int      `json:"window"`  // a user picks at random among this many next open tasks; missing: 20
}

// myTasks reads the tasks titled title of the session's My tasks.
func myTasks(ctx context.Context, s *Session, title string) ([]Row, error) {
	return s.All(ctx, "workflow.mytask", Is("title", "eq", title))
}

// workTasks works through the tasks titled p.Title: do saves a task's item
// and returns the steps the answer completed. The users all work at once
// on the same list, as people who share a task list do: each session picks
// at random one of the next p.Window open tasks its user has not tried yet,
// so the users sometimes race for a task: a task another user has done is
// skipped, and a save that loses the race is no error. Each task must be
// completed exactly once.
func workTasks(ctx context.Context, t *T, p taskParams, want int, do func(ctx context.Context, s *Session, g *genItem, item Row) ([]Completed, error)) error {
	items, err := itemsOf(t)
	if err != nil {
		return err
	}
	byID := map[string]*genItem{}
	for _, g := range items {
		byID[g.ID] = g
	}
	users := p.Users
	if len(users) == 0 {
		users = []string{t.Step().User}
	}
	workers := max(p.Workers, 1)
	role := t.Step().Role
	sessions := map[string][]*Session{}
	for _, u := range users {
		ss, err := t.Sessions(ctx, u, role, workers)
		if err != nil {
			return err
		}
		sessions[u] = ss
	}
	tasks, err := myTasks(ctx, sessions[users[0]][0], p.Title)
	if err != nil {
		return err
	}
	if p.Count != nil {
		want = *p.Count
	}
	t.Check("tasks \""+p.Title+"\" in My tasks of "+role, want, len(tasks))
	for _, task := range tasks {
		if Str(task["list"]) != store.CollItem {
			return fmt.Errorf("task %v is about %v", task["run"], task["list"])
		}
		if _, ok := byID[Str(task["record"])]; !ok {
			return fmt.Errorf("task %v: record %v is no item of the test", task["run"], task["record"])
		}
	}

	type tally struct{ done, skipped, conflicts, late atomic.Int64 }
	tallies := map[string]*tally{}
	for _, u := range users {
		tallies[u] = &tally{}
	}
	var mu sync.Mutex
	completions := map[string][]string{} // item id → the users whose save completed the step
	window := p.Window
	if window <= 0 {
		window = 20
	}
	closed := map[string]bool{}      // item id → its task is done, as far as the users have seen
	untried := map[string][]string{} // user → the item ids of the tasks the user has not tried, in list order
	for _, u := range users {
		for _, task := range tasks {
			untried[u] = append(untried[u], Str(task["record"]))
		}
	}
	// pick takes for u one of the next window open tasks u has not tried,
	// at random; "" when there is none.
	pick := func(u string) string {
		mu.Lock()
		defer mu.Unlock()
		ids := slices.DeleteFunc(untried[u], func(id string) bool { return closed[id] })
		if len(ids) == 0 {
			untried[u] = ids
			return ""
		}
		k := rand.IntN(min(window, len(ids)))
		id := ids[k]
		untried[u] = slices.Delete(ids, k, k+1)
		return id
	}
	markClosed := func(id string) {
		mu.Lock()
		closed[id] = true
		mu.Unlock()
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, len(users))
	for k, u := range users {
		tl := tallies[u]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[k] = Parallel(ctx, sessions[u], len(tasks), func(ctx context.Context, _ int, s *Session) error {
				id := pick(u)
				if id == "" {
					return nil
				}
				g := byID[id]
				open, err := s.Count(ctx, "workflow.mytask", And(Is("title", "eq", p.Title), Is("record", "eq", g.ID)))
				if err != nil {
					return fmt.Errorf("%s, item %s: %w", u, g.key(), err)
				}
				if open == 0 {
					markClosed(g.ID)
					tl.skipped.Add(1)
					return nil
				}
				item, err := s.Row(ctx, store.CollItem, g.ID)
				if err != nil {
					return fmt.Errorf("%s, item %s: %w", u, g.key(), err)
				}
				completed, err := do(ctx, s, g, item)
				if IsAPIError(err, "versionConflict") {
					tl.conflicts.Add(1)
					return nil
				}
				if err != nil {
					return fmt.Errorf("%s, item %s: %w", u, g.key(), err)
				}
				if !completedStep(completed, p.Step) {
					tl.late.Add(1) // another user completed it in between
					return nil
				}
				tl.done.Add(1)
				mu.Lock()
				closed[g.ID] = true
				completions[g.ID] = append(completions[g.ID], u)
				mu.Unlock()
				return nil
			})
		}()
	}
	t0 := time.Now()
	close(start)
	wg.Wait()
	elapsed := time.Since(t0)
	if err := errors.Join(errs...); err != nil {
		return err
	}
	var total int64
	for _, u := range users {
		tl := tallies[u]
		total += tl.done.Load()
		t.Metric("Tasks done by "+u, fmt.Sprintf("%d; skipped (done by another) %d, lost race: version conflict %d, completed meanwhile %d",
			tl.done.Load(), tl.skipped.Load(), tl.conflicts.Load(), tl.late.Load()))
	}
	t.Metric("Users in parallel", fmt.Sprintf("%d, %d sessions each", len(users), workers))
	t.Metric("Tasks per second", fmt.Sprintf("%.1f", float64(len(tasks))/max(elapsed.Seconds(), 0.001)))
	var once Problems
	for _, task := range tasks {
		g := byID[Str(task["record"])]
		if by := completions[g.ID]; len(by) != 1 {
			once.Add("%s: completed by %v", g.key(), by)
		}
	}
	once.Check(t, "tasks completed exactly once", len(tasks))
	t.Check("saves that completed "+p.Step, len(tasks), total)
	left, err := myTasks(ctx, sessions[users[0]][0], p.Title)
	if err != nil {
		return err
	}
	t.Check("tasks \""+p.Title+"\" left", 0, len(left))
	return nil
}

// completeMeasures does the client task of the measures: the items without
// measures get theirs.
func completeMeasures(ctx context.Context, t *T) error {
	p := taskParams{Title: "Set measures", Step: "ITEM_MEASURES"}
	if err := t.Params(&p); err != nil {
		return err
	}
	items, err := itemsOf(t)
	if err != nil {
		return err
	}
	return workTasks(ctx, t, p, countCases(items)[CaseNoMeasures], func(ctx context.Context, s *Session, g *genItem, item Row) ([]Completed, error) {
		rep, err := s.Change(ctx, store.CollItem, item, g.Measures)
		return rep.Completed, err
	})
}

// assignHUTypesTasks does the client task of the handling unit types: the
// items that have none get theirs, calculated.
func assignHUTypesTasks(ctx context.Context, t *T) error {
	p := taskParams{Title: "Assign Handling Unit types", Step: "ITEM_HU_TYPES"}
	if err := t.Params(&p); err != nil {
		return err
	}
	items, err := itemsOf(t)
	if err != nil {
		return err
	}
	c := countCases(items)
	return workTasks(ctx, t, p, c[CaseNoMeasures]+c[CaseNoHU], func(ctx context.Context, s *Session, g *genItem, item Row) ([]Completed, error) {
		rep, err := s.Action(ctx, store.CollItem, "assignHUTypes", item, assignParams(g))
		return rep.Completed, err
	})
}

// checkWorkflowsDone checks that every run and run step is done, and that
// the roles have no tasks left.
func checkWorkflowsDone(ctx context.Context, t *T) error {
	var p struct {
		workflowParams
		NoTasks []struct {
			User string `json:"user"`
			Role string `json:"role"`
		} `json:"noTasks"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	if err := checkRuns(ctx, t, p.workflowParams); err != nil {
		return err
	}
	for _, who := range p.NoTasks {
		s, err := t.SessionAs(ctx, who.User, who.Role)
		if err != nil {
			return err
		}
		n, err := s.Count(ctx, "workflow.mytask", nil)
		if err != nil {
			return err
		}
		t.Check("My tasks of "+who.User+" as "+who.Role, 0, n)
	}
	return nil
}

// waitAutomatic waits until no automatic step (Update object) of the
// workflow is waiting or active, then checks the runs as checkWorkflows.
func waitAutomatic(ctx context.Context, t *T) error {
	var p struct {
		workflowParams
		Timeout string `json:"timeout"`
	}
	p.Timeout = "2m"
	if err := t.Params(&p); err != nil {
		return err
	}
	timeout, err := time.ParseDuration(p.Timeout)
	if err != nil {
		return fmt.Errorf("params: timeout: %w", err)
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	open := And(Is("workflow", "eq", p.Workflow), Is("type", "eq", store.StepSystemAction),
		In("status", store.RunStepWaiting, store.RunActive, store.RunStepWIP))
	start := time.Now()
	deadline := start.Add(timeout)
	for {
		n, err := s.Count(ctx, store.CollWorkflowRunStep, open)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Check("automatic steps open after "+p.Timeout, 0, n)
			return nil
		}
		t.Logf("%d automatic steps open", n)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	t.Metric("Waited", fmtDuration(time.Since(start)))
	done, err := s.Count(ctx, store.CollWorkflowRunStep, And(Is("workflow", "eq", p.Workflow),
		Is("type", "eq", store.StepSystemAction), Is("status", "eq", store.RunDone)))
	if err != nil {
		return err
	}
	t.Metric("Automatic steps done", done)
	return checkRuns(ctx, t, p.workflowParams)
}
