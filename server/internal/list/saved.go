package list

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// Saved views and filters (store sys.view): the part of the web list
// view's state that a user can save under a name. A view is the layout:
// visible columns in order, widths, sort, grouping, aggregates, frozen
// columns, the coloring rules, the detail panel's width and the auto-refresh
// interval. A filter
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
	Colors      []ColorRule        `json:"colors,omitempty"`
	Panel       float64            `json:"panel,omitempty"`
	AutoRefresh int                `json:"autoRefresh,omitempty"`
}

// ColorRule is a coloring rule of a view (grid/types.ts ColorRule): the rows
// where Filter holds are shown in Color, on the whole row or on Columns
// only. The client evaluates it on the rows it has loaded, so the filter
// may compare with fields of the list (as rule conditions do) but has no
// paths and no counts.
type ColorRule struct {
	Filter  *Node    `json:"filter"`
	Color   string   `json:"color"`
	Bold    bool     `json:"bold,omitempty"`
	Columns []string `json:"columns,omitempty"`
}

// colorNames are the colors of coloring rules (grid/types.ts colorNames).
var colorNames = []string{"red", "orange", "yellow", "green", "blue", "purple", "grey"}

// Limits of a saved view, as the web grid has them.
const (
	maxFrozen      = 4     // frozen columns (grid/aggregate.ts maxFrozen)
	minWidth       = 20    // column width in px
	maxWidth       = 4000  //
	maxPanel       = 10000 // detail panel width in px
	maxColors      = 20    // coloring rules (grid/types.ts maxColorRules)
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
		case st.Colors != nil:
			return "", wrong("colors")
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
	if err := l.checkColors(st); err != nil {
		return err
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

// checkColors checks the coloring rules of a view. Columns of fields the
// list does not have are dropped, and so is a rule left without any of its
// columns; a bad color or filter is refused.
func (l *List) checkColors(st *SavedState) error {
	if len(st.Colors) > maxColors {
		return &StateError{Field: "colors", Reason: ReasonRange}
	}
	kept := st.Colors[:0]
	for i := range st.Colors {
		r := st.Colors[i]
		if !slices.Contains(colorNames, r.Color) || r.Filter == nil || !r.Filter.IsGroup() {
			return &StateError{Field: "colors", Reason: ReasonMalformed}
		}
		rc := ruleChecker{local: true}
		if err := rc.node(l, r.Filter, nil, 0); err != nil {
			return err
		}
		if len(r.Columns) > 0 {
			cols := []string{}
			for _, c := range r.Columns {
				if _, ok := l.Field(c); ok && !slices.Contains(cols, c) {
					cols = append(cols, c)
				}
			}
			if len(cols) == 0 {
				continue
			}
			r.Columns = cols
		}
		kept = append(kept, r)
	}
	st.Colors = kept
	if len(st.Colors) == 0 {
		st.Colors = nil
	}
	return nil
}
