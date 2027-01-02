package list

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// verifyStepTree checks how a step goes together with the other steps of
// its workflow (r: the step as it would be saved, id: its _id, zero for a
// new one):
//
//   - its sequence is its own in the workflow (verifyStepSeq);
//   - the loop it is in (parent) is a loop of the workflow, and neither the
//     step itself nor a step in it; copies and upserts are in a loop, client
//     tasks and approvals are not; a step that has steps in it stays a loop;
//   - a loop goes through records related in exactly one way to the run's
//     object (of: object; the lists of the workflow's triggers) or to the
//     records of a loop it is in; a copy and an Update object step in a loop
//     write the records of their loop;
//   - the fields that set takes values from are fields of the run's object
//     or of a loop the step is in;
//   - onlyIf names a question of an approval that comes before;
//   - a system job is only in workflows of cyclic triggers, and other steps
//     are not.
func verifyStepTree(ctx context.Context, en *Engine, id bson.ObjectID, r Row) (map[string]string, error) {
	errs, err := verifyStepSeq(ctx, en.s.DB(), id, r)
	if err != nil {
		return nil, err
	}
	wf, _ := r["workflow"].(string)
	code, _ := r["code"].(string)
	if wf == "" {
		return errs, nil // required: Validate reports it
	}
	db := en.s.DB()
	var docs []wfStepDoc
	cur, err := db.Collection(store.CollWorkflowStep).Find(ctx, bson.D{{Key: "workflow", Value: wf}, {Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}})
	if err != nil {
		return nil, fmt.Errorf("steps of %s: %w", wf, err)
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("steps of %s: %w", wf, err)
	}
	others := map[string]wfStepDoc{}
	for _, d := range docs {
		others[d.Code] = d
	}
	var triggers []struct {
		List  string `bson:"list"`
		Event string `bson:"event"`
	}
	cur, err = db.Collection(store.CollWorkflowTrigger).Find(ctx, bson.D{{Key: "workflow", Value: wf}}, options.Find().SetProjection(bson.D{{Key: "list", Value: 1}, {Key: "event", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("triggers of %s: %w", wf, err)
	}
	if err := cur.All(ctx, &triggers); err != nil {
		return nil, fmt.Errorf("triggers of %s: %w", wf, err)
	}
	var objects []*List
	for _, t := range triggers {
		if l, ok := en.cat.lists[t.List]; ok && !slices.Contains(objects, l) {
			objects = append(objects, l)
		}
	}

	typ, _ := r["type"].(string)
	for _, t := range triggers {
		if t.Event == store.EventCycle && typ != store.StepJob {
			errs["type"] = ReasonInvalid
		}
	}
	if typ == store.StepJob {
		if slices.ContainsFunc(docs, func(d wfStepDoc) bool { return code != "" && d.Parent == code }) {
			errs["type"] = ReasonInUse
		}
		if p, _ := r["parent"].(string); p != "" {
			errs["parent"] = ReasonInvalid // never in a loop
		}
		return errs, nil
	}
	parent, _ := r["parent"].(string)
	list, _ := r["list"].(string)
	seq, _ := r["seq"].(int64)

	// The loops the step is in, the innermost first.
	var loops []wfStepDoc
	for p, depth := parent, 0; p != ""; depth++ {
		d, ok := others[p]
		if !ok || d.Type != store.StepLoop || depth >= maxLoopDepth {
			errs["parent"] = ReasonInvalid
			loops = nil
			break
		}
		loops = append(loops, d)
		p = d.Parent
	}
	switch typ {
	case store.StepCopy, store.StepUpsert:
		if parent == "" {
			errs["parent"] = ReasonRequired
		}
	case store.StepClientTask, store.StepApproval:
		if parent != "" {
			errs["parent"] = ReasonInvalid
		}
	}
	if typ != store.StepLoop && code != "" && slices.ContainsFunc(docs, func(d wfStepDoc) bool { return d.Parent == code }) {
		errs["type"] = ReasonInUse
	}
	// scopeLists returns the lists of the records of the scope name: the
	// run's object, or a loop the step is in.
	scopeLists := func(name string) ([]*List, bool) {
		if name == store.ScopeObject {
			return objects, true
		}
		if name == store.ScopeParent {
			name = parent
		}
		i := slices.IndexFunc(loops, func(d wfStepDoc) bool { return d.Code == name })
		if i < 0 {
			return nil, false
		}
		l, ok := en.cat.lists[loops[i].List]
		if !ok {
			return nil, false
		}
		return []*List{l}, true
	}
	tl, ok := en.cat.lists[list]
	if typ == store.StepLoop && ok {
		of, _ := r["of"].(string)
		ls, ok := scopeLists(of)
		if !ok {
			errs["of"] = ReasonInvalid
		}
		for _, ol := range ls {
			if !relatedOnce(ol, tl) {
				errs["of"] = ReasonInvalid
			}
		}
	}
	if (typ == store.StepCopy || typ == store.StepSystemAction) && len(loops) > 0 && loops[0].List != list {
		errs["list"] = ReasonInvalid
	}
	for i, row := range elements(r["set"]) {
		m, _ := row.(map[string]any)
		from, _ := m["from"].(string)
		if from == "" {
			continue
		}
		name, field, _ := strings.Cut(from, ":")
		ls, ok := scopeLists(name)
		if !ok {
			errs[fmt.Sprintf("set.%d.from", i)] = ReasonInvalid
		}
		for _, l := range ls {
			if _, ok := l.Field(field); !ok {
				errs[fmt.Sprintf("set.%d.from", i)] = ReasonInvalid
			}
		}
	}
	if onlyIf, _ := r["onlyIf"].(string); onlyIf != "" {
		// The approval comes before the step, or before the loops it is in.
		first := seq
		if len(loops) > 0 {
			first = loops[len(loops)-1].Seq
		}
		step, param, _ := strings.Cut(onlyIf, ":")
		d, ok := others[step]
		if !ok || d.Type != store.StepApproval || d.Seq >= first ||
			!slices.ContainsFunc(d.Params, func(p wfParamDoc) bool { return p.Name == param }) {
			errs["onlyIf"] = ReasonInvalid
		}
	}
	return errs, nil
}

// relatedOnce reports whether the records of tl are related to those of ol
// in exactly one way, as a loop goes through them (Engine.stepTargets):
// they refer to them, or are their siblings, or ol names them.
func relatedOnce(ol, tl *List) bool {
	n := 0
	for _, r := range ol.References {
		if r.List == tl.ID && r.Collection == tl.Collection {
			n++
		}
	}
	for _, f := range ol.Fields {
		if f.RefersTo == tl.ID && (f.Type == TypeCode || f.Type == TypeCodes) {
			n++
		}
	}
	return n == 1
}
