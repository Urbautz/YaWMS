package yawmstest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The items of a test, read from item files: three cases of master data,
// spread over the nesting situations, the companies and the warehouses.

// Cases of the items.
const (
	CaseFull       = "full"       // all master data, handling unit types assigned
	CaseNoMeasures = "noMeasures" // an item type, no measures and weights
	CaseNoHU       = "noHU"       // measures, but no handling unit types
)

// Nesting situations of the items.
var nestings = []string{"plain", "thisSideUp", "nestedOverhead", "nestedNoOverhead", "container", "foldable"}

// itemFile is a file of items, created by one seeder: its user, in its
// role, in the warehouse the user works in.
type itemFile struct {
	User  string     `json:"user"`
	Role  string     `json:"role"`
	Items []fileItem `json:"items"`
}

// fileItem is an item of an item file and what is expected of it.
type fileItem struct {
	Case    string         `json:"case"`
	Nesting string         `json:"nesting"`
	HUTs    []string       `json:"huts"`     // handling unit types it gets
	Values  map[string]any `json:"values"`   // saved at creation
	Measure map[string]any `json:"measures"` // at creation, or (noMeasures) by the client task
}

// genItem is an item of the test and what is expected of it.
type genItem struct {
	SKU, Company, Case, Nesting string
	File, User                  string         // the item file and the user who creates it
	Values                      map[string]any // saved at creation
	Measures                    map[string]any // measures and weights: at creation, or (noMeasures) by the client task
	HUTs                        []string       // handling unit types it gets
	ID                          string         // after creation
}

// key identifies an item: company and SKU.
func (g *genItem) key() string { return g.Company + "/" + g.SKU }

func rowKey(r Row) string { return Str(r["company"]) + "/" + Str(r["sku"]) }

// loadItemFiles reads the item files, named relative to the folder of the
// test file.
func loadItemFiles(dir string, names []string) (map[string]*itemFile, []*genItem, error) {
	files := map[string]*itemFile{}
	var items []*genItem
	seen := map[string]string{}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, nil, err
		}
		var f itemFile
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		dec.UseNumber()
		if err := dec.Decode(&f); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		if f.User == "" || f.Role == "" {
			return nil, nil, fmt.Errorf("%s: user and role are required", name)
		}
		files[name] = &f
		for i, it := range f.Items {
			g := &genItem{SKU: Str(it.Values["sku"]), Company: Str(it.Values["company"]), Case: it.Case, Nesting: it.Nesting,
				File: name, User: f.User, Measures: it.Measure, HUTs: it.HUTs, Values: map[string]any{}}
			if g.SKU == "" || g.Company == "" {
				return nil, nil, fmt.Errorf("%s: item %d has no company or sku", name, i+1)
			}
			if !slices.Contains([]string{CaseFull, CaseNoMeasures, CaseNoHU}, g.Case) || !slices.Contains(nestings, g.Nesting) {
				return nil, nil, fmt.Errorf("%s: %s: case %q, nesting %q", name, g.SKU, g.Case, g.Nesting)
			}
			if other, ok := seen[g.key()]; ok {
				return nil, nil, fmt.Errorf("%s: %s is also in %s", name, g.key(), other)
			}
			seen[g.key()] = name
			for k, v := range it.Values {
				g.Values[k] = v
			}
			if g.Case != CaseNoMeasures {
				for k, v := range it.Measure {
					g.Values[k] = v
				}
			}
			items = append(items, g)
		}
	}
	return files, items, nil
}

// itemsOf returns the items of the test (seedItems).
func itemsOf(t *T) ([]*genItem, error) {
	items, ok := t.State()["items"].([]*genItem)
	if !ok {
		return nil, fmt.Errorf("no items: this step needs a step with action seedItems before it")
	}
	return items, nil
}

// countCases counts the items per case.
func countCases(items []*genItem) map[string]int {
	out := map[string]int{}
	for _, g := range items {
		out[g.Case]++
	}
	return out
}

// assignParams are the params of "Assign handling unit types" for g: every
// type calculated.
func assignParams(g *genItem) map[string]any {
	rows := []map[string]any{}
	for _, h := range g.HUTs {
		rows = append(rows, map[string]any{"hut": h, "calculate": true})
	}
	return map[string]any{"rows": rows, "removed": []any{}}
}

func completedStep(cs []Completed, step string) bool {
	return slices.ContainsFunc(cs, func(c Completed) bool { return c.Step == step })
}
