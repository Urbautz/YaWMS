package list

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateSaved(t *testing.T) {
	l := deviceTypes(t)
	for _, c := range []struct {
		kind, state, want string
	}{
		{"filter", `{"filter":{"op":"and","items":[{"field":"code","op":"like","value":"F*"}]},"search":"fork"}`,
			`{"filter":{"op":"and","items":[{"op":"like","field":"code","value":"F*"}]},"search":"fork"}`},
		{"filter", `{}`, `{}`},
		{"view", `{"columns":["code","name"],"sort":[{"field":"name","desc":true}],"group":["active"],` +
			`"widths":{"code":120,"gone":80},"aggregates":{"maxWeightKg":"sum","gone":"sum"},"frozen":1,"panel":420,"autoRefresh":5}`,
			`{"sort":[{"field":"name","desc":true}],"group":["active"],"columns":["code","name"],"widths":{"code":120},` +
				`"aggregates":{"maxWeightKg":"sum"},"frozen":1,"panel":420,"autoRefresh":5}`},
		{"view", `{"widths":{"gone":80}}`, `{}`},
		// "none": the user chose no aggregate for the column; kept, not computed.
		{"view", `{"aggregates":{"code":"none","maxWeightKg":"none","active":"yes"}}`, `{"aggregates":{"active":"yes","code":"none","maxWeightKg":"none"}}`},
		// Coloring rules: unknown columns are dropped, a rule left without any of its columns too.
		{"view", `{"colors":[` +
			`{"filter":{"op":"and","items":[{"field":"maxWeightKg","op":"gt","value":100}]},"color":"red","bold":true,"columns":["name","gone"]},` +
			`{"filter":{"op":"or","items":[{"field":"active","op":"eq","value":false},{"field":"name","op":"ne","valueField":"code"}]},"color":"grey"},` +
			`{"filter":{"op":"and","items":[]},"color":"blue","columns":["gone"]}]}`,
			`{"colors":[` +
				`{"filter":{"op":"and","items":[{"op":"gt","field":"maxWeightKg","value":100}]},"color":"red","bold":true,"columns":["name"]},` +
				`{"filter":{"op":"or","items":[{"op":"eq","field":"active","value":false},{"op":"ne","field":"name","valueField":"code"}]},"color":"grey"}]}`},
		{"view", `{"colors":[{"filter":{"op":"and","items":[]},"color":"blue","columns":["gone"]}]}`, `{}`},
	} {
		got, err := l.ValidateSaved(c.kind, json.RawMessage(c.state))
		if err != nil || got != c.want {
			t.Errorf("ValidateSaved(%s, %s) =\n %s, %v; want\n %s", c.kind, c.state, got, err, c.want)
		}
	}

	stateErr := func(field, reason string) func(error) bool {
		return func(err error) bool {
			var se *StateError
			return errors.As(err, &se) && se.Field == field && se.Reason == reason
		}
	}
	filterErr := func(reason string) func(error) bool {
		return func(err error) bool {
			var fe *FilterError
			return errors.As(err, &fe) && fe.Reason == reason
		}
	}
	for _, c := range []struct {
		kind, state string
		ok          func(error) bool
	}{
		{"filter", `not json`, stateErr("", ReasonMalformed)},
		{"filter", `{"open":"x"}`, stateErr("", ReasonMalformed)}, // the open record is never saved
		{"filter", `{"asOf":"2026-01-01T00:00:00Z"}`, stateErr("", ReasonMalformed)},
		{"filter", `{} {}`, stateErr("", ReasonMalformed)},
		{"filter", `{"columns":["code"]}`, stateErr("columns", ReasonWrongKind)},
		{"filter", `{"sort":[{"field":"code"}]}`, stateErr("sort", ReasonWrongKind)},
		{"filter", `{"search":"` + strings.Repeat("x", 201) + `"}`, stateErr("search", ReasonRange)},
		{"filter", `{"filter":{"op":"and","items":[{"field":"nope","op":"eq","value":1}]}}`, filterErr(ReasonUnknownField)},
		{"view", `{"search":"x"}`, stateErr("filter", ReasonWrongKind)},
		{"view", `{"columns":["code","code"]}`, stateErr("columns", ReasonColumns)},
		{"view", `{"columns":["nope"]}`, stateErr("columns", ReasonColumns)},
		{"view", `{"widths":{"code":5}}`, stateErr("widths", ReasonRange)},
		{"view", `{"frozen":5}`, stateErr("frozen", ReasonRange)},
		{"view", `{"autoRefresh":2}`, stateErr("autoRefresh", ReasonRange)},
		{"view", `{"sort":[{"field":"nope"}]}`, filterErr(ReasonSort)},
		{"view", `{"group":["description"]}`, filterErr(ReasonGroup)}, // texts cannot be grouped
		{"view", `{"aggregates":{"code":"sum"}}`, filterErr(ReasonAggregate)},
		{"filter", `{"colors":[]}`, stateErr("colors", ReasonWrongKind)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[]},"color":"pink"}]}`, stateErr("colors", ReasonMalformed)},
		{"view", `{"colors":[{"color":"red"}]}`, stateErr("colors", ReasonMalformed)},
		{"view", `{"colors":[{"filter":{"field":"code","op":"eq","value":"A"},"color":"red"}]}`, stateErr("colors", ReasonMalformed)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[]},"color":"red","size":3}]}`, stateErr("", ReasonMalformed)},
		{"view", `{"colors":[` + strings.Repeat(`{"filter":{"op":"and","items":[]},"color":"red"},`, 20) +
			`{"filter":{"op":"and","items":[]},"color":"red"}]}`, stateErr("colors", ReasonRange)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[{"field":"nope","op":"eq","value":1}]},"color":"red"}]}`, filterErr(ReasonUnknownField)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[{"field":"maxWeightKg","op":"gt","value":"heavy"}]},"color":"red"}]}`, filterErr(ReasonValue)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[{"field":"maxWeightKg","op":"gt","valueField":"code"}]},"color":"red"}]}`, filterErr(ReasonValue)},
		{"view", `{"colors":[{"filter":{"op":"and","items":[{"op":"count","ref":"base.device:type","cmp":"gt","value":0}]},"color":"red"}]}`, filterErr(ReasonRuleOnly)},
		{"layout", `{}`, stateErr("kind", ReasonMalformed)},
	} {
		if _, err := l.ValidateSaved(c.kind, json.RawMessage(c.state)); !c.ok(err) {
			t.Errorf("ValidateSaved(%s, %.60s): %v", c.kind, c.state, err)
		}
	}
}
