package yawmstest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/location"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Actions of the test Locations: the locations of the location definitions,
// as the workflow MAINTAIN_LOCATIONS and the function "Create and update
// locations" create and update them.

func init() {
	register("locations.wait", locationsWait)
	register("locations.check", locationsCheck)
	register("locations.function", locationsFunction)
	register("locations.change", locationsChange)
	register("locations.changeGroups", locationsChangeGroups)
}

// locationsWait waits until the job steps of the workflow are done, and
// checks the number of its runs that are done. A job step that failed (back
// active with a message other than that of a queue) ends the wait at once.
func locationsWait(ctx context.Context, t *T) error {
	p := struct {
		Workflow string `json:"workflow"`
		Timeout  string `json:"timeout"`
		Runs     int64  `json:"runs"`
	}{Workflow: store.MaintainLocationsWorkflow, Timeout: "5m"}
	if err := t.Params(&p); err != nil {
		return err
	}
	timeout, err := time.ParseDuration(p.Timeout)
	if err != nil {
		return fmt.Errorf("params: timeout: %w", err)
	}
	steps := t.DB().Collection(store.CollWorkflowRunStep)
	open := bson.D{e("workflow", p.Workflow), e("type", store.StepJob),
		e("status", bson.D{e("$in", bson.A{store.RunStepWaiting, store.RunActive, store.RunStepWIP})})}
	start := time.Now()
	deadline := start.Add(timeout)
	for {
		var failed []struct {
			Run     string `bson:"run"`
			Message string `bson:"message"`
		}
		// A queued run waits with a message too ("Waits for run …").
		cur, err := steps.Find(ctx, bson.D{e("workflow", p.Workflow), e("type", store.StepJob), e("status", store.RunActive),
			e("message", bson.D{e("$exists", true), e("$not", bson.Regex{Pattern: "^Waits for run "})})})
		if err != nil {
			return err
		}
		if err := cur.All(ctx, &failed); err != nil {
			return err
		}
		if len(failed) > 0 {
			for _, f := range failed {
				t.Logf("run %s: %s", f.Run, f.Message)
			}
			t.Check("job steps that failed", 0, len(failed))
			return nil
		}
		n, err := steps.CountDocuments(ctx, open)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Check("job steps open after "+p.Timeout, 0, n)
			return nil
		}
		t.Logf("%d job steps open", n)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	t.Metric("Waited", fmtDuration(time.Since(start)))
	runs := t.DB().Collection(store.CollWorkflowRun)
	done, err := runs.CountDocuments(ctx, bson.D{e("workflow", p.Workflow), e("status", store.RunDone)})
	if err != nil {
		return err
	}
	t.Check("runs of "+p.Workflow+" done", p.Runs, done)
	active, err := runs.CountDocuments(ctx, bson.D{e("workflow", p.Workflow), e("status", store.RunActive)})
	if err != nil {
		return err
	}
	t.Check("runs of "+p.Workflow+" active", 0, active)
	return nil
}

// definitionExpect is what a location definition is expected to have.
type definitionExpect struct {
	Active   int64 `json:"active"`
	Inactive int64 `json:"inactive"`
	// Groups are the numbers of active groups by group type.
	Groups         map[string]int64 `json:"groups"`
	InactiveGroups int64            `json:"inactiveGroups"`
	// Ranks are the numbers of active locations with a rank, by ranking type.
	Ranks   map[string]int64 `json:"ranks"`
	Samples []locationSample `json:"samples"`
	// Copied are values of groups expected on the active locations of the groups.
	Copied []copiedValue `json:"copied"`
	// Fields are the fields every active location has, above 0 (e.g. its
	// measurements, from its groups).
	Fields []string `json:"fields"`
}

// locationSample is a location: its display code and its ranks; or that it
// does not exist, or is inactive.
type locationSample struct {
	Code     string           `json:"code"`
	Display  string           `json:"display"`
	Missing  bool             `json:"missing"`
	Inactive bool             `json:"inactive"`
	Ranks    map[string]int64 `json:"ranks"`
}

// copiedValue: the group has field set to value, and so have its active
// locations, Locations of them; no other location of the definition has it.
type copiedValue struct {
	Group     string `json:"group"`
	Field     string `json:"field"`
	Value     int64  `json:"value"`
	Locations int64  `json:"locations"`
}

// storedLocation is a document of top.location, as the test checks it.
type storedLocation struct {
	Warehouse       string           `bson:"warehouse"`
	Code            string           `bson:"code"`
	DisplayCode     string           `bson:"displayCode"`
	Checksum        string           `bson:"checksum"`
	Definition      string           `bson:"definition"`
	Type            string           `bson:"type"`
	StoreInSelector []string         `bson:"storeInSelector"`
	Groups          []storedGroupRef `bson:"groups"`
	Ranks           map[string]int64 `bson:"ranks"`
	Active          bool             `bson:"active"`
	Doc             bson.Raw         `bson:"-"`
}

type storedGroupRef struct {
	GroupType string `bson:"groupType"`
	Group     string `bson:"group"`
}

// locationsCheck checks the locations and groups of each definition: the
// numbers, that the active locations are exactly those the definition
// creates, with their display codes, check codes and groups, the ranks
// 1…n of each ranking, the samples and the copied group values. As the step's
// user it also counts the locations through the list.
func locationsCheck(ctx context.Context, t *T) error {
	var p struct {
		Definitions map[string]definitionExpect `json:"definitions"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	if len(p.Definitions) == 0 {
		return errors.New("params: no definitions")
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	for _, code := range sortedKeys(p.Definitions) {
		if err := checkDefinition(ctx, t, s, code, p.Definitions[code]); err != nil {
			return fmt.Errorf("%s: %w", code, err)
		}
	}
	return nil
}

func checkDefinition(ctx context.Context, t *T, s *Session, code string, want definitionExpect) error {
	db := t.DB()
	def, err := location.LoadDefinition(ctx, db, code)
	if err != nil {
		return err
	}
	var locs []storedLocation
	cur, err := db.Collection(store.CollLocation).Find(ctx, bson.D{e("definition", code)})
	if err != nil {
		return err
	}
	for cur.Next(ctx) {
		var l storedLocation
		if err := cur.Decode(&l); err != nil {
			return err
		}
		l.Doc = slices.Clone(cur.Current)
		locs = append(locs, l)
	}
	if err := cur.Err(); err != nil {
		return err
	}
	var groups []struct {
		Code      string `bson:"code"`
		GroupType string `bson:"groupType"`
		Warehouse string `bson:"warehouse"`
		Active    bool   `bson:"active"`
	}
	cur, err = db.Collection(store.CollLocationGroup).Find(ctx, bson.D{e("definition", code)})
	if err != nil {
		return err
	}
	if err := cur.All(ctx, &groups); err != nil {
		return err
	}

	// Numbers.
	var active, inactive int64
	byCode := map[string]*storedLocation{}
	for i := range locs {
		l := &locs[i]
		byCode[l.Code] = l
		if l.Active {
			active++
		} else {
			inactive++
		}
	}
	t.Check(code+": active locations", want.Active, active)
	t.Check(code+": inactive locations", want.Inactive, inactive)
	n, err := s.Count(ctx, store.CollLocation, Is("definition", "eq", code))
	if err != nil {
		return err
	}
	t.Check(code+": locations in the list, as "+s.User, active+inactive, n)

	groupType := map[string]string{}
	groupActive := map[string]bool{}
	activeGroups := map[string]int64{}
	var inactiveGroups int64
	for _, g := range groups {
		groupType[g.Code], groupActive[g.Code] = g.GroupType, g.Active
		if g.Active {
			activeGroups[g.GroupType]++
		} else {
			inactiveGroups++
		}
	}
	for _, typ := range sortedKeys(want.Groups) {
		t.Check(code+": active groups "+typ, want.Groups[typ], activeGroups[typ])
	}
	for _, typ := range sortedKeys(activeGroups) {
		if _, ok := want.Groups[typ]; !ok {
			t.Check(code+": active groups "+typ, 0, activeGroups[typ])
		}
	}
	t.Check(code+": inactive groups", want.InactiveGroups, inactiveGroups)

	// The active locations are exactly those the definition creates.
	gen := def.Generate()
	var exact Problems
	created := map[string]bool{}
	for _, g := range gen {
		created[g.Code] = true
		l, ok := byCode[g.Code]
		switch {
		case !ok:
			exact.Add("%s is missing", g.Code)
		case !l.Active:
			exact.Add("%s is inactive", g.Code)
		case l.DisplayCode != g.DisplayCode:
			exact.Add("%s: display code %q, want %q", g.Code, l.DisplayCode, g.DisplayCode)
		case l.Warehouse != def.Warehouse || l.Type != def.Type || !slices.Equal(l.StoreInSelector, def.StoreInSelector):
			exact.Add("%s: warehouse %s, type %s, storeInSelector %v", g.Code, l.Warehouse, l.Type, l.StoreInSelector)
		}
	}
	for _, l := range locs {
		if l.Active && !created[l.Code] {
			exact.Add("%s is active, but the definition does not create it", l.Code)
		}
	}
	exact.Check(t, code+": the active locations are those of the definition", len(gen))

	// Check codes and groups of every location.
	var sums, refs Problems
	for _, l := range locs {
		if w := location.Checksum(def.CheckCode, l.Warehouse, l.Code); l.Checksum != w {
			sums.Add("%s: check code %s, want %s", l.Code, l.Checksum, w)
		}
		if !l.Active {
			continue
		}
		if len(l.Groups) != len(def.GroupPatterns) {
			refs.Add("%s: %d groups, want %d", l.Code, len(l.Groups), len(def.GroupPatterns))
		}
		for _, g := range l.Groups {
			if groupType[g.Group] != g.GroupType || !groupActive[g.Group] {
				refs.Add("%s: group %s (%s) is not an active group of the type", l.Code, g.Group, g.GroupType)
			}
		}
	}
	sums.Check(t, code+": check codes", len(locs))
	refs.Check(t, code+": groups of the active locations", int(active))
	if len(want.Fields) > 0 {
		var missing Problems
		for _, l := range locs {
			if !l.Active {
				continue
			}
			for _, f := range want.Fields {
				v, err := l.Doc.LookupErr(f)
				if err != nil || toInt64(rawValue(v)) <= 0 {
					missing.Add("%s has no %s", l.Code, f)
				}
			}
		}
		missing.Check(t, code+": active locations with "+strings.Join(want.Fields, ", "), int(active))
	}

	// The rankings have the warehouse of the definition.
	other, err := db.Collection(store.CollLocationRanking).CountDocuments(ctx, bson.D{e("definition", code), e("warehouse", bson.D{e("$ne", def.Warehouse)})})
	if err != nil {
		return err
	}
	t.Check(code+": rankings of another warehouse", int64(0), other)

	// Ranks: 1…n of each ranking type, only on active locations.
	for _, typ := range location.RankingTypes {
		var ranks []int64
		var bad Problems
		for _, l := range locs {
			r, ok := l.Ranks[typ]
			if !ok {
				continue
			}
			if !l.Active {
				bad.Add("%s is inactive but has the rank %d", l.Code, r)
			}
			ranks = append(ranks, r)
		}
		slices.Sort(ranks)
		for i, r := range ranks {
			if r != int64(i+1) {
				bad.Add("the %d. rank is %d", i+1, r)
				break
			}
		}
		if w, ok := want.Ranks[typ]; ok || len(ranks) > 0 {
			t.Check(code+": locations ranked "+typ, w, len(ranks))
			bad.Check(t, code+": ranks "+typ+" are 1…n", len(ranks))
		}
	}

	// Samples.
	var samples Problems
	for _, sm := range want.Samples {
		l, ok := byCode[sm.Code]
		switch {
		case sm.Missing:
			if ok {
				samples.Add("%s exists", sm.Code)
			}
			continue
		case !ok:
			samples.Add("%s is missing", sm.Code)
			continue
		case l.Active == sm.Inactive:
			samples.Add("%s: active %v", sm.Code, l.Active)
		case sm.Display != "" && l.DisplayCode != sm.Display:
			samples.Add("%s: display code %q, want %q", sm.Code, l.DisplayCode, sm.Display)
		}
		for _, typ := range sortedKeys(sm.Ranks) {
			if l.Ranks[typ] != sm.Ranks[typ] {
				samples.Add("%s: rank %s %d, want %d", sm.Code, typ, l.Ranks[typ], sm.Ranks[typ])
			}
		}
	}
	if len(want.Samples) > 0 {
		samples.Check(t, code+": samples", len(want.Samples))
	}

	// Copied group values.
	for _, c := range want.Copied {
		var g bson.M
		if err := db.Collection(store.CollLocationGroup).FindOne(ctx, bson.D{e("code", c.Group)}).Decode(&g); err != nil {
			return fmt.Errorf("group %s: %w", c.Group, err)
		}
		t.Check(c.Group+": "+c.Field, c.Value, toInt64(g[c.Field]))
		var with, inGroup int64
		var other Problems
		for _, l := range locs {
			if !l.Active {
				continue
			}
			member := slices.ContainsFunc(l.Groups, func(r storedGroupRef) bool { return r.Group == c.Group })
			v, err := l.Doc.LookupErr(c.Field)
			has := err == nil
			if member {
				inGroup++
				if has && toInt64(rawValue(v)) == c.Value {
					with++
				}
			} else if has && toInt64(rawValue(v)) == c.Value {
				other.Add("%s is not in %s but has %s %d", l.Code, c.Group, c.Field, c.Value)
			}
		}
		t.Check(c.Group+": active locations", c.Locations, inGroup)
		t.Check(c.Group+": active locations with "+c.Field, c.Locations, with)
		other.Check(t, c.Group+": other locations without the "+c.Field, int(active-inGroup))
	}
	return nil
}

// rawValue is the Go value of v (a whole number as int64).
func rawValue(v bson.RawValue) any {
	switch v.Type {
	case bson.TypeInt32:
		return int64(v.Int32())
	case bson.TypeInt64:
		return v.Int64()
	case bson.TypeDouble:
		return v.Double()
	}
	return nil
}

// locationsFunction runs "Create and update locations" on the definitions,
// as the step's user, and checks the report of each.
func locationsFunction(ctx context.Context, t *T) error {
	var p struct {
		Definitions []string `json:"definitions"`
		Report      string   `json:"report"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	for _, code := range p.Definitions {
		rows, err := s.All(ctx, store.CollLocationDefinition, Is("code", "eq", code))
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return fmt.Errorf("location definition %s: %d rows", code, len(rows))
		}
		rep, err := s.Action(ctx, store.CollLocationDefinition, "upsertLocations", rows[0], nil)
		if err != nil {
			return fmt.Errorf("%s: %w", code, err)
		}
		t.Logf("%s: %s", code, rep.Report)
		t.Checkf(code+": report", strings.HasPrefix(rep.Report, p.Report), p.Report+"…", rep.Report)
	}
	t.Metric("Took", fmtDuration(time.Since(start)))
	return nil
}

// locationsChange changes a record, found by its field values, as the step's
// user.
func locationsChange(ctx context.Context, t *T) error {
	var p struct {
		List   string         `json:"list"`
		Find   map[string]any `json:"find"`
		Values map[string]any `json:"values"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	if p.List == "" || len(p.Find) == 0 || len(p.Values) == 0 {
		return errors.New("params: list, find and values are required")
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	var conds []any
	for _, k := range sortedKeys(p.Find) {
		conds = append(conds, Is(k, "eq", p.Find[k]))
	}
	rows, err := s.All(ctx, p.List, And(conds...))
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("%s %v: %d rows", p.List, p.Find, len(rows))
	}
	rep, err := s.Change(ctx, p.List, rows[0], p.Values)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Fields() != nil {
			return fmt.Errorf("%w (fields %v)", err, ae.Fields())
		}
		return err
	}
	row, err := s.Row(ctx, p.List, Str(rep.Row["id"]))
	if err != nil {
		return err
	}
	checkValues(t, fmt.Sprintf("%s %v", p.List, p.Find), p.Values, row)
	return nil
}

// locationsChangeGroups sets values on all groups of a type of the
// definitions, as the step's user: values on each, and bySuffix by the end of
// the group code after "<definition>-<letter>-", e.g. the level "01" of a
// group by level. Every group must have its suffix in bySuffix, if it is given.
func locationsChangeGroups(ctx context.Context, t *T) error {
	var p struct {
		Definitions []string                  `json:"definitions"`
		GroupType   string                    `json:"groupType"`
		Values      map[string]any            `json:"values"`
		BySuffix    map[string]map[string]any `json:"bySuffix"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	if len(p.Definitions) == 0 || p.GroupType == "" || len(p.Values)+len(p.BySuffix) == 0 {
		return errors.New("params: definitions, groupType and values or bySuffix are required")
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	var bad Problems
	n := 0
	for _, def := range p.Definitions {
		rows, err := s.All(ctx, store.CollLocationGroup, And(Is("definition", "eq", def), Is("groupType", "eq", p.GroupType)))
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return fmt.Errorf("%s has no groups of the type %s", def, p.GroupType)
		}
		for _, r := range rows {
			code := Str(r["code"])
			values := map[string]any{}
			for k, v := range p.Values {
				values[k] = v
			}
			if p.BySuffix != nil {
				_, suffix, _ := strings.Cut(strings.TrimPrefix(code, def+"-"), "-")
				more, ok := p.BySuffix[suffix]
				if !ok {
					return fmt.Errorf("params: bySuffix has no %q (group %s)", suffix, code)
				}
				for k, v := range more {
					values[k] = v
				}
			}
			rep, err := s.Change(ctx, store.CollLocationGroup, r, values)
			if err != nil {
				bad.Add("%s: %v", code, err)
				continue
			}
			row, err := s.Row(ctx, store.CollLocationGroup, Str(rep.Row["id"]))
			if err != nil {
				return err
			}
			for _, k := range sortedKeys(values) {
				if canonical(values[k]) != canonical(row[k]) {
					bad.Add("%s: %s is %v, want %v", code, k, row[k], values[k])
				}
			}
			n++
		}
	}
	bad.Check(t, "groups changed", n+bad.Len())
	t.Metric("Groups changed", n)
	t.Metric("Took", fmtDuration(time.Since(start)))
	return nil
}
