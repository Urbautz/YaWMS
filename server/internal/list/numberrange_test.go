package list

import (
	"encoding/json"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestRangeFilterValue: a UUID typed with its dashes into the filter of a
// field with the numbers of a range is looked for as stored; other fields
// and other values stay as typed.
func TestRangeFilterValue(t *testing.T) {
	run := &Field{Name: "run", Type: TypeCode, NumberRange: store.WorkflowRunRange}
	code := &Field{Name: "code", Type: TypeCode}
	dashed := json.RawMessage(`"01a2b683-7c00-7abc-8def-0123456789ab"`)
	for _, c := range []struct {
		f    *Field
		raw  json.RawMessage
		want string
	}{
		{run, dashed, "01A2B6837C007ABC8DEF0123456789AB"},
		{run, json.RawMessage(`"WF-202612-A0DF3C"`), "WF-202612-A0DF3C"},
		{code, dashed, "01a2b683-7c00-7abc-8def-0123456789ab"},
	} {
		if v, reason := (*compiler)(nil).parseValue(c.f, c.raw); v != c.want || reason != "" {
			t.Errorf("%s %s: %v %q, want %s", c.f.Name, c.raw, v, reason, c.want)
		}
	}
}
