package list

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// Saved views and filters (store base.view): the part of the web list
// view's state that a user can save under a name. A view is the layout:
// visible columns in order, widths, sort, grouping, aggregates, frozen
// columns, the detail panel's width and the auto-refresh interval. A filter
// is the filter and the quick search. ValidateSaved checks one against the
// list with the same rules as a list request, so a saved one can always be
// opened again (as long as the list keeps its fields).

// SavedState is the state of a saved view or filter, as the client sends it.
type SavedState struct {
	// Filter (kind filter)
	Filter *Node  `json:"filter,omitempty"`
	Search string `json:"search,omitempty"`
	// View (kind view)
	Sort        []Sort             `json:"sort,omitempty"`
	Group       []string           `json:"group,omitempty"`
	Columns     []string           `json:"columns,omitempty"`
	Widths      map[string]float64 `json:"widths,omitempty"`
	Aggregates  map[string]AggFn   `json:"aggregates,omitempty"`
	Frozen      int                `json:"frozen,omitempty"`
	Panel       float64            `json:"panel,omitempty"`
	AutoRefresh int                `json:"autoRefresh,omitempty"`
}

// Limits of a saved view, as the web grid has them.
const (
	maxFrozen      = 4     // frozen columns (grid/aggregate.ts maxFrozen)
	minWidth       = 20    // column width in px
	maxWidth       = 4000  //
	maxPanel       = 10000 // detail panel width in px
	maxSavedSearch = 200   // quick search length, as the list's search
	maxSavedJSON   = 16000 // the stored JSON (store.MaxViewState)
)

// aggNone is a column's aggregate when the user chose none (grid/aggregate.ts):
// kept in a view, but not a function the query computes.
const aggNone AggFn = "none"

// autoRefreshMinutes are the auto-refresh intervals the list view offers.
var autoRefreshMinutes = []int{1, 5, 15}

// StateError is a saved state that is not allowed: Field names the part
// ("columns", "widths" …) and Reason says why.
type StateError struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

func (e *StateError) Error() string {
	return fmt.Sprintf("invalid saved state: %s: %s", e.Field, e.Reason)
}

// Reasons of a StateError.
const (
	ReasonMalformed = "malformed"     // not JSON of a SavedState
	ReasonWrongKind = "wrongKind"     // a part of the other kind (a filter in a view …)
	ReasonStateLong = "tooLong"       // the JSON is longer than store.MaxViewState
	ReasonColumns   = "invalidColumn" // unknown or repeated column
	ReasonRange     = "outOfRange"    // a number outside its limits
)

// ValidateSaved checks the state of a saved view or filter (kind "view" or
// "filter") against the list and returns it as it is stored: compact JSON
// with only the parts of its kind. Widths and aggregates of fields the list
// does not have are dropped (left over from older layouts); every other
// unknown field, operator or value is refused, with a *StateError or a
// *FilterError (filter, sort, grouping and aggregates are checked as a list
// request would be).
func (l *List) ValidateSaved(kind string, state json.RawMessage) (string, error) {
	var st SavedState
	dec := json.NewDecoder(bytes.NewReader(state))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil || dec.More() {
		return "", &StateError{Field: "", Reason: ReasonMalformed}
	}
	wrong := func(field string) error { return &StateError{Field: field, Reason: ReasonWrongKind} }
	var q Query
	switch kind {
	case "filter":
		switch {
		case st.Sort != nil || st.Group != nil:
			return "", wrong("sort")
		case st.Columns != nil || st.Widths != nil || st.Aggregates != nil || st.Frozen != 0:
			return "", wrong("columns")
		case st.Panel != 0 || st.AutoRefresh != 0:
			return "", wrong("panel")
		}
		if len([]rune(st.Search)) > maxSavedSearch {
			return "", &StateError{Field: "search", Reason: ReasonRange}
		}
		q = Query{Filter: st.Filter, Search: st.Search, Aggregate: []string{}}
	case "view":
		if st.Filter != nil || st.Search != "" {
			return "", wrong("filter")
		}
		if err := l.checkLayout(&st); err != nil {
			return "", err
		}
		aggs := []string{}
		for _, name := range slices.Sorted(maps.Keys(st.Aggregates)) {
			if fn := st.Aggregates[name]; fn != aggNone {
				aggs = append(aggs, name+":"+string(fn))
			}
		}
		q = Query{Sort: st.Sort, Group: st.Group, Aggregate: aggs}
	default:
		return "", &StateError{Field: "kind", Reason: ReasonMalformed}
	}
	if _, err := l.Compile(q); err != nil {
		return "", err
	}
	out, err := json.Marshal(st)
	if err != nil {
		return "", &StateError{Field: "", Reason: ReasonMalformed}
	}
	if len(out) > maxSavedJSON {
		return "", &StateError{Field: "", Reason: ReasonStateLong}
	}
	return string(out), nil
}

// checkLayout checks the layout parts of a view and drops widths and
// aggregates of unknown fields.
func (l *List) checkLayout(st *SavedState) error {
	seen := map[string]bool{}
	for _, c := range st.Columns {
		if _, ok := l.Field(c); !ok || seen[c] {
			return &StateError{Field: "columns", Reason: ReasonColumns}
		}
		seen[c] = true
	}
	for name, w := range st.Widths {
		if _, ok := l.Field(name); !ok {
			delete(st.Widths, name)
		} else if w < minWidth || w > maxWidth {
			return &StateError{Field: "widths", Reason: ReasonRange}
		}
	}
	for name := range st.Aggregates {
		if _, ok := l.Field(name); !ok {
			delete(st.Aggregates, name)
		}
	}
	if len(st.Widths) == 0 {
		st.Widths = nil
	}
	if len(st.Aggregates) == 0 {
		st.Aggregates = nil
	}
	switch {
	case st.Frozen < 0 || st.Frozen > maxFrozen:
		return &StateError{Field: "frozen", Reason: ReasonRange}
	case st.Panel < 0 || st.Panel > maxPanel:
		return &StateError{Field: "panel", Reason: ReasonRange}
	case st.AutoRefresh != 0 && !slices.Contains(autoRefreshMinutes, st.AutoRefresh):
		return &StateError{Field: "autoRefresh", Reason: ReasonRange}
	}
	return nil
}
