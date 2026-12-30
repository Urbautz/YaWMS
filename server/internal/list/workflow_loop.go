package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The loops of workflow runs (docs/DATA_MODEL.md, workflows). A loop step
// goes through the records of its list that are related to the run's object
// (of: object) or to the record of a loop it is in (of: that loop's code),
// and does the steps in it (parent) for each, by their sequence:
//
//   - copy: writes the fields of the run's changes (workflow.run changes)
//     that it names, as they were after the change, to the loop's record;
//   - upsert: creates a record of its list, or updates the one that match
//     identifies, with the properties of set;
//   - systemAction: sets the properties of set on the loop's record;
//   - loop: goes through records in turn.
//
// A property of set comes from a value, or from a field of a record
// (from): of the run's object (object:<field>) or of the record of a loop
// the step is in (<loop>:<field>). The writes go through the checks of the
// lists, like those of Update object steps. The first error stops the loop:
// the loop's run step keeps the message and stays active, and the loop
// starts again from its first record when the run is advanced again.
// Records that are done already do not change again.

// wfScopeRecord is a record a step in a loop can take values from.
type wfScopeRecord struct {
	l   *List
	row Row
}

// wfScope are the records of a step in a loop: the run's object (object)
// and the record of each loop it is in, by the loop's code.
type wfScope map[string]wfScopeRecord

// with returns the scope with the record row of l as the one of the loop.
func (s wfScope) with(loop string, l *List, row Row) wfScope {
	out := make(wfScope, len(s)+1)
	for k, v := range s {
		out[k] = v
	}
	out[loop] = wfScopeRecord{l: l, row: row}
	return out
}

// values returns the properties of set as a save sends them, those of from
// taken from the records of s.
func (s wfScope) values(set []assignment) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for _, a := range set {
		if a.from == "" {
			out[a.field] = a.value
			continue
		}
		name, field, _ := strings.Cut(a.from, ":")
		rec, ok := s[name]
		if !ok {
			return nil, &errStep{msg: fmt.Sprintf("%s is not a loop the step is in.", name)}
		}
		out[a.field] = jsonValue(rec.row[field])
	}
	return out, nil
}

// jsonValue returns the value v of a row as a save sends it; nil clears.
func jsonValue(v any) json.RawMessage {
	if v == nil {
		return json.RawMessage("null")
	}
	b, err := json.Marshal(EncodeValue(v))
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// runLoop does the steps in the loop step loop of the run r (cfg: the
// configuration) for each of its records, with the records of scope and
// the answers of the run's approvals (steps whose answer was no are left
// out). It returns how many records it went through and how many there
// are; the first error stops it, as an *errStep that names the record.
func (en *Engine) runLoop(ctx context.Context, r wfRunDoc, cfg *wfConfig, loop wfStep, scope wfScope, answers map[string]bool, call *wfCall, depth int) (int, int, error) {
	if depth >= maxLoopDepth {
		return 0, 0, &errStep{msg: fmt.Sprintf("Loops are in each other more than %d deep.", maxLoopDepth)}
	}
	name := loop.of
	if name == store.ScopeParent {
		name = loop.parent
	}
	of, ok := scope[name]
	if !ok || name == "" {
		return 0, 0, &errStep{msg: fmt.Sprintf("The loop %s is not in a loop.", loop.code)}
	}
	tl, targets, err := en.stepTargets(ctx, of.l, of.row, loop.list, true)
	if err != nil {
		return 0, 0, err
	}
	children := cfg.children[loop.code]
	for i, t := range targets {
		s := scope.with(loop.code, tl, t)
		for _, c := range children {
			if c.onlyIf != "" && !answers[c.onlyIf] {
				continue
			}
			if err := en.runInLoop(ctx, r, cfg, c, s, answers, call, depth); err != nil {
				return i, len(targets), &errStep{msg: fmt.Sprintf("%s %v: %s", tl.Title, t[tl.Key], stepErrText(err))}
			}
			// What the step wrote is what the next one starts from.
			if c.typ == store.StepCopy || c.typ == store.StepSystemAction {
				row, err := en.row(ctx, tl, fmt.Sprint(t["id"]))
				if err != nil {
					return i, len(targets), &errStep{msg: fmt.Sprintf("%s %v: %s", tl.Title, t[tl.Key], stepErrText(err))}
				}
				s[loop.code] = wfScopeRecord{l: tl, row: row}
			}
		}
	}
	return len(targets), len(targets), nil
}

// stepErrText is the text of an error of a step in a loop.
func stepErrText(err error) string {
	var es *errStep
	if errors.As(err, &es) {
		return strings.TrimSuffix(es.msg, ".")
	}
	return err.Error()
}

// runInLoop does the step c, in a loop, with the records of scope.
func (en *Engine) runInLoop(ctx context.Context, r wfRunDoc, cfg *wfConfig, c wfStep, scope wfScope, answers map[string]bool, call *wfCall, depth int) error {
	switch c.typ {
	case store.StepLoop:
		_, _, err := en.runLoop(ctx, r, cfg, c, scope, answers, call, depth+1)
		return err
	case store.StepCopy:
		rec := scope[c.parent]
		values := map[string]json.RawMessage{}
		for _, ch := range r.Changes {
			if slices.Contains(c.fields, ch.Field) {
				values[ch.Field] = jsonValue(ch.After)
			}
		}
		if len(values) == 0 {
			return nil
		}
		return en.applyValues(ctx, rec.l, rec.row, values, r, call)
	case store.StepSystemAction:
		rec := scope[c.parent]
		return en.applyAction(ctx, rec.l, rec.row, c, r, scope, call)
	case store.StepUpsert:
		return en.upsert(ctx, r, c, scope, call)
	}
	return &errStep{msg: fmt.Sprintf("A step of the type %s cannot be in a loop.", c.typ)}
}

// upsert does the upsert step c of the run r with the records of scope: it
// updates the record of its list whose match fields have the values it
// sets, or creates one if there is none (or it matches by no field). An
// update leaves out what identifies the record and what cannot change.
func (en *Engine) upsert(ctx context.Context, r wfRunDoc, c wfStep, scope wfScope, call *wfCall) error {
	l, ok := en.cat.Get(c.list)
	if !ok {
		return &errStep{msg: fmt.Sprintf("The list %s does not exist.", c.list)}
	}
	values, err := scope.values(c.set)
	if err != nil {
		return err
	}
	if len(c.match) > 0 {
		filter := bson.D{}
		for _, name := range c.match {
			var v any
			if err := json.Unmarshal(values[name], &v); err != nil {
				return err
			}
			filter = append(filter, bson.E{Key: name, Value: v})
		}
		var d bson.D
		err := en.s.DB().Collection(l.Collection).FindOne(ctx, filter, options.FindOne().SetProjection(l.projection())).Decode(&d)
		switch {
		case err == nil:
			row := l.encode(d)
			for name := range values {
				if f, ok := l.Field(name); !ok || f.Immutable || slices.Contains(c.match, name) {
					delete(values, name)
				}
			}
			return en.applyValues(ctx, l, row, values, r, call)
		case !errors.Is(err, mongo.ErrNoDocuments):
			return err
		}
	}
	_, _, err = en.create(ctx, l, SaveRequest{Values: values}, ActorWorkflow(r.Workflow), r.Code, call.deeper(), true)
	return err
}
