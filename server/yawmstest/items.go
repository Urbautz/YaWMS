package yawmstest

import (
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The items of a test, generated from a seed: three cases of master data,
// spread over the nesting situations.

// Cases of the generated items.
const (
	CaseFull       = "full"       // all master data, handling unit types assigned
	CaseNoMeasures = "noMeasures" // an item type, no measures and weights
	CaseNoHU       = "noHU"       // measures, but no handling unit types
)

// Nesting situations of the generated items.
var nestings = []string{"plain", "thisSideUp", "nestedOverhead", "nestedNoOverhead", "container", "foldable"}

// genItem is a generated item and what is expected of it.
type genItem struct {
	SKU, Case, Nesting string
	Small              bool           // fits the boxes, not only the pallet
	Values             map[string]any // saved at creation
	Measures           map[string]any // measures and weights: at creation, or (noMeasures) by the client task
	HUTs               []string       // handling unit types it gets
	ID                 string         // after creation
}

// itemParams are the params of seedItems.
type itemParams struct {
	Company    string   `json:"company"`
	SKUPrefix  string   `json:"skuPrefix"`
	Full       int      `json:"full"`
	NoMeasures int      `json:"noMeasures"`
	NoHU       int      `json:"noHU"`
	Seed       uint64   `json:"seed"`
	Workers    int      `json:"workers"`
	Property   string   `json:"property"`   // own property that records case/nesting; "": none
	Pallet     string   `json:"pallet"`     // HU type every item gets
	SmallHUTs  []string `json:"smallHUTs"`  // HU types the small items get too
	SmallShare float64  `json:"smallShare"` // share of small items (0–1)
}

func defaultItemParams() itemParams {
	return itemParams{Company: store.OwnCompanyCode, SKUPrefix: "T1-", Full: 800, NoMeasures: 100, NoHU: 100, Seed: 1,
		Workers: 4, Pallet: store.EURPalletCode, SmallShare: 0.6}
}

// generateItems makes the items of p, the same for the same params.
func generateItems(p itemParams, itemTypes []string) []*genItem {
	rng := rand.New(rand.NewPCG(p.Seed, 0x7961776d73))
	n := p.Full + p.NoMeasures + p.NoHU
	cases := make([]string, 0, n)
	for range p.Full {
		cases = append(cases, CaseFull)
	}
	for range p.NoMeasures {
		cases = append(cases, CaseNoMeasures)
	}
	for range p.NoHU {
		cases = append(cases, CaseNoHU)
	}
	rng.Shuffle(len(cases), func(i, j int) { cases[i], cases[j] = cases[j], cases[i] })
	in := func(lo, hi int64) int64 { return lo + rng.Int64N(hi-lo+1) }

	perCase := map[string]int{}
	items := make([]*genItem, n)
	for i, c := range cases {
		nesting := nestings[perCase[c]%len(nestings)] // every case has every situation
		perCase[c]++
		g := &genItem{SKU: fmt.Sprintf("%s%04d", p.SKUPrefix, i+1), Case: c, Nesting: nesting, Small: rng.Float64() < p.SmallShare}
		g.Values = map[string]any{
			"company":  p.Company,
			"sku":      g.SKU,
			"itemType": itemTypes[rng.IntN(len(itemTypes))],
			"description": []map[string]any{
				{"lang": "en", "text": fmt.Sprintf("Test item %04d (%s, %s)", i+1, c, nesting)},
				{"lang": "de", "text": fmt.Sprintf("Testartikel %04d", i+1)},
			},
		}
		if p.Property != "" {
			g.Values[store.FieldName(store.CollItem, p.Property)] = c + "/" + nesting
		}

		// Net measures: small ones fit the boxes even as gross measures
		// (≤ 280 mm), large ones the pallet (≤ 1000 × 750 mm).
		var l, w, h, wt int64
		if g.Small {
			l, w, h, wt = in(50, 270), 0, in(20, 260), in(50_000, 4_000_000)
			w = in(40, l)
		} else {
			l, w, h, wt = in(300, 990), 0, in(100, 990), in(2_000_000, 45_000_000)
			w = in(200, min(l, 740))
		}
		pad := in(2, 10)
		m := map[string]any{
			"net.lengthMm": l, "net.widthMm": w, "net.heightMm": h,
			"gross.lengthMm": l + pad, "gross.widthMm": w + pad, "gross.heightMm": h + pad,
			"netWeightMg": wt, "grossWeightMg": wt + wt/20 + in(0, 50_000),
		}
		switch nesting {
		case "thisSideUp":
			g.Values["thisSideUp"] = true
		case "nestedOverhead":
			g.Values["nestable"], g.Values["nestOverheadMm"] = true, in(3, 30)
		case "nestedNoOverhead":
			g.Values["nestable"] = true
		case "container":
			g.Values["container"] = true
			wall := in(1, 8)
			m["inner.lengthMm"], m["inner.widthMm"], m["inner.heightMm"] = max(l-2*wall, 1), max(w-2*wall, 1), max(h-wall, 1)
		case "foldable":
			g.Values["foldable"] = true
			folded := []map[string]any{{"lengthMm": l, "widthMm": w, "heightMm": max(h/10, 5)}}
			if rng.IntN(2) == 0 {
				folded = append(folded, map[string]any{"lengthMm": max(l/2, 10), "widthMm": w, "heightMm": max(h/5, 5)})
			}
			m["folded"] = folded
		}
		g.Measures = m
		if c != CaseNoMeasures {
			for k, v := range m {
				g.Values[k] = v
			}
		}
		g.HUTs = []string{p.Pallet}
		if g.Small {
			g.HUTs = append(g.HUTs, p.SmallHUTs...)
		}
		items[i] = g
	}
	return items
}

// assignableItemTypes are the item types items get: those of the starting
// tree that can be assigned, but not UNKNOWN.
func assignableItemTypes() []string {
	var out []string
	for _, it := range store.SeedItemTypeList() {
		if it.Assignable && it.Code != "UNKNOWN" {
			out = append(out, it.Code)
		}
	}
	return out
}

// itemsOf returns the generated items of the test (seedItems).
func itemsOf(t *T) ([]*genItem, error) {
	items, ok := t.State()["items"].([]*genItem)
	if !ok {
		return nil, fmt.Errorf("no items generated: this step needs a step with action seedItems before it")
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
