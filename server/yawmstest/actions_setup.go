package yawmstest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Actions that prepare a test database: purge it, add properties, change
// workflows, create records from the step's params.

func init() {
	register("purge", purge)
	register("addProperty", addProperty)
	register("configureWorkflow", configureWorkflow)
	register("createRecords", createRecords)
}

// purge deletes every object outside the configuration (store.PurgeObjects)
// and checks that the configuration stayed as it was.
func purge(ctx context.Context, t *T) error {
	kept := func(n string) bool {
		return !store.PurgedByObjects(n) && n != store.CollProcess && n != store.CollSession
	}
	before, err := collectionCounts(ctx, t.DB(), kept)
	if err != nil {
		return err
	}
	deleted, err := store.PurgeObjects(ctx, t.DB())
	if err != nil {
		return err
	}
	var total int64
	for _, n := range deleted {
		total += n
	}
	t.Metric("Documents deleted", total)
	t.Metric("Collections emptied", len(deleted))

	after, err := collectionCounts(ctx, t.DB(), store.PurgedByObjects)
	if err != nil {
		return err
	}
	var left Problems
	for _, n := range sortedKeys(after) {
		if after[n] != 0 {
			left.Add("%s has %d documents", n, after[n])
		}
	}
	left.Check(t, "collections outside base.* are empty", len(after))

	now, err := collectionCounts(ctx, t.DB(), kept)
	if err != nil {
		return err
	}
	var changed Problems
	for _, n := range sortedKeys(before) {
		if now[n] != before[n] {
			changed.Add("%s: %d documents before, %d after", n, before[n], now[n])
		}
	}
	changed.Check(t, "base.* collections unchanged", len(before))

	// What the step's user sees.
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	for _, l := range []string{store.CollItemType, store.CollHUType, store.CollItem} {
		n, err := s.Count(ctx, l, nil)
		if err != nil {
			return err
		}
		t.Check(l+" is empty", 0, n)
	}
	return nil
}

// addProperty adds an own property to a collection of YaWMS (or an
// individual one) through the collections screen's API.
func addProperty(ctx context.Context, t *T) error {
	var p struct {
		Collection string         `json:"collection"`
		Property   store.Property `json:"property"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	infos, err := s.Collections(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(infos, func(c CollectionInfo) bool { return c.Collection == p.Collection })
	if i < 0 {
		return fmt.Errorf("no collection %s", p.Collection)
	}
	def := store.CustomCollection{Collection: p.Collection, Active: true, History: true}
	if c := infos[i].Custom; c != nil {
		def = *c
	}
	def.Properties = append(def.Properties, p.Property)
	saved, err := s.SaveCollection(ctx, def)
	if err != nil {
		return err
	}
	t.Check("property saved", true, slices.ContainsFunc(saved.Properties, func(q store.Property) bool { return q.Name == p.Property.Name }))

	// The list has the field now.
	field := store.FieldName(p.Collection, p.Property.Name)
	meta, err := s.Meta(ctx, p.Collection)
	if err != nil {
		return err
	}
	t.Check("list "+p.Collection+" has the field "+field, true, slices.Contains(meta, field))
	return nil
}

// configureWorkflow assigns client tasks of a workflow to roles and adds
// steps to it.
func configureWorkflow(ctx context.Context, t *T) error {
	var p struct {
		Workflow string                    `json:"workflow"`
		Assign   map[string][]string       `json:"assign"`   // step code: roles
		AddSteps []map[string]any          `json:"addSteps"` // values of base.workflowstep
		Change   map[string]map[string]any `json:"change"`   // step code: values
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	steps, err := s.All(ctx, store.CollWorkflowStep, Is("workflow", "eq", p.Workflow))
	if err != nil {
		return err
	}
	byCode := map[string]Row{}
	for _, r := range steps {
		byCode[Str(r["code"])] = r
	}
	change := map[string]map[string]any{}
	for code, roles := range p.Assign {
		change[code] = map[string]any{"assignTo": roles}
	}
	for code, vals := range p.Change {
		if change[code] == nil {
			change[code] = map[string]any{}
		}
		for k, v := range vals {
			change[code][k] = v
		}
	}
	for _, code := range sortedKeys(change) {
		r, ok := byCode[code]
		if !ok {
			return fmt.Errorf("workflow %s has no step %s", p.Workflow, code)
		}
		rep, err := s.Change(ctx, store.CollWorkflowStep, r, change[code])
		if err != nil {
			return fmt.Errorf("step %s: %w", code, err)
		}
		checkValues(t, "step "+code, change[code], rep.Row)
	}
	for _, vals := range p.AddSteps {
		if _, ok := vals["workflow"]; !ok {
			vals["workflow"] = p.Workflow
		}
		rep, err := s.Create(ctx, store.CollWorkflowStep, vals)
		if err != nil {
			return fmt.Errorf("new step %v: %w", vals["code"], err)
		}
		checkValues(t, "new step "+Str(vals["code"]), vals, rep.Row)
	}
	return nil
}

// createRecords creates records from the params: {"records": [{"list":
// …, "values": {…}}, …]} in that order, and checks each as saved.
func createRecords(ctx context.Context, t *T) error {
	var p struct {
		Records []struct {
			List   string         `json:"list"`
			Values map[string]any `json:"values"`
		} `json:"records"`
	}
	if err := t.Params(&p); err != nil {
		return err
	}
	s, err := t.Session(ctx)
	if err != nil {
		return err
	}
	for _, rec := range p.Records {
		name := rec.List + " " + Str(cmpOrAny(rec.Values["code"], rec.Values["upper"]))
		rep, err := s.Create(ctx, rec.List, rec.Values)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		// Read back: the row as stored, not only as answered.
		row, err := s.Row(ctx, rec.List, Str(rep.Row["id"]))
		if err != nil {
			return err
		}
		checkValues(t, name, rec.Values, row)
	}
	return nil
}

func cmpOrAny(a, b any) any {
	if a != nil {
		return a
	}
	return b
}

// checkValues checks that row has the values, compared as JSON.
func checkValues(t *T, name string, values map[string]any, row Row) bool {
	var bad Problems
	for _, k := range sortedKeys(values) {
		if w, g := canonical(values[k]), canonical(row[k]); w != g {
			bad.Add("%s: want %s, got %s", k, w, g)
		}
	}
	return bad.Check(t, name+" saved as sent", len(values))
}

// canonical is v as JSON, numbers and keys normalised: 5, 5.0 and
// json.Number("5") are the same; an empty list and none too.
func canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		return string(b)
	}
	if l, ok := x.([]any); ok && len(l) == 0 {
		x = nil
	}
	b, _ = json.Marshal(x)
	return string(b)
}
