package list

import (
	"fmt"
	"slices"
	"strings"
)

// How many pieces of an item fit on or into a unit of a handling unit type
// (docs/DATA_MODEL.md, mas.itemhut): the most of the ways of placing them,
// limited by the max. load. Pure: measures in mm, weights in mg.
//
// The pieces go in layers. A layer is filled by a guillotine cutting of the
// floor on its raster points (the lengths that sums of the piece's sides can
// make, Herz 1972, Beasley 1985), so its pieces may be turned differently;
// the layers, each with the piece standing on another side, are combined to
// the most pieces within the height (an unbounded knapsack). A foldable item
// is tried with each of its folded measures, a nestable one also as
// columns of pieces nested in each other.

// Reasons of the calculation of a max. quantity.
const (
	// ReasonNoMeasures: the item has no measures to calculate with.
	ReasonNoMeasures = "noMeasures"
	// ReasonDoesNotFit: not one piece fits, or is lighter than the max. load.
	ReasonDoesNotFit = "doesNotFit"
)

// maxRasterStates bounds the states of the guillotine cutting of one layer;
// beyond (pieces that are small against the floor), the layer is filled by
// the better of the plain grids and the splits into two of them, which for
// such pieces loses little.
const maxRasterStates = 20000

// maxPatternLen is the length of the pattern text (schema: pattern).
const maxPatternLen = 500

// box is a cuboid in mm: length, width, height.
type box [3]int64

func (b box) valid() bool { return b[0] > 0 && b[1] > 0 && b[2] > 0 }

func (b box) String() string { return fmt.Sprintf("%d × %d × %d mm", b[0], b[1], b[2]) }

// fitItem is what of an item the calculation uses.
type fitItem struct {
	// Measures: the gross ones, else the net ones; zero: none.
	Measures box
	// Gross: Measures are the gross measures (else the net ones).
	Gross bool
	// Folded are the folded measures of a foldable item.
	Folded []box
	// Nest: the pieces can be nested along their height, each further one
	// adding NestOverheadMm.
	Nest           bool
	NestOverheadMm int64
	// ThisSideUp: a piece may only be turned around its vertical axis.
	ThisSideUp bool
	// WeightMg of a piece: the gross weight, else the net weight; 0: unknown.
	WeightMg int64
}

// fitSpace is the load space of a handling unit type and its max. load.
type fitSpace struct {
	Space     box
	MaxLoadMg int64
}

// fitResult is the best way: the pieces and how they are placed.
type fitResult struct {
	Qty     int64
	Pattern string
	// Reason is set where there is no way: ReasonNoMeasures, ReasonDoesNotFit.
	Reason string
}

// sideNames name the side of a piece that points up: its length, width or
// height.
var sideNames = [3]string{"length up", "width up", "height up"}

// calcMaxQty returns the most pieces of it that fit into sp.
func calcMaxQty(it fitItem, sp fitSpace) fitResult {
	type option struct {
		name string
		b    box
		nest bool
	}
	var opts []option
	if it.Measures.valid() {
		name := "Net"
		if it.Gross {
			name = "Gross"
		}
		opts = append(opts, option{name, it.Measures, it.Nest})
	}
	for i, f := range it.Folded {
		if f.valid() {
			opts = append(opts, option{fmt.Sprintf("Folded %d", i+1), f, false})
		}
	}
	if len(opts) == 0 {
		return fitResult{Reason: ReasonNoMeasures}
	}
	byWeight := int64(-1) // no limit
	if it.WeightMg > 0 {
		byWeight = sp.MaxLoadMg / it.WeightMg
	}
	f := &fitter{space: sp.Space, memo: map[[4]int64]int64{}}
	best := fitResult{Reason: ReasonDoesNotFit}
	for _, o := range opts {
		n, how := f.layers(o.b, it.ThisSideUp)
		if o.nest {
			if m, nhow, ok := f.nested(o.b, it.NestOverheadMm, it.ThisSideUp, byWeight); ok && m > n {
				n, how = m, nhow
			}
		}
		qty, limited := n, false
		if byWeight >= 0 && qty > byWeight {
			qty, limited = byWeight, true
		}
		if qty <= best.Qty {
			continue
		}
		parts := []string{o.name + " " + o.b.String(), how}
		if limited {
			parts = append(parts, fmt.Sprintf("limited by weight (%s → %d)", spaceCount(n), qty))
		}
		best = fitResult{Qty: qty, Pattern: clip(strings.Join(parts, " · "), maxPatternLen)}
	}
	return best
}

// spaceCount is a count of pieces by space, which nesting without overhead
// leaves unlimited.
func spaceCount(n int64) string {
	if n == unlimited {
		return "unlimited"
	}
	return fmt.Sprint(n)
}

// unlimited is the count of pieces nested without overhead: only the weight
// limits it.
const unlimited = int64(1) << 62

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// fitter computes the layers of one space, with the fillings of its floors
// remembered.
type fitter struct {
	space box
	memo  map[[4]int64]int64
}

// ups are the sides of a piece that may point up: all three, or with this
// side up only its height.
func ups(thisSideUp bool) []int {
	if thisSideUp {
		return []int{2}
	}
	return []int{2, 0, 1}
}

// footprint returns the two sides of b that lie on the floor when side up
// points up.
func footprint(b box, up int) (int64, int64) {
	switch up {
	case 0:
		return b[1], b[2]
	case 1:
		return b[0], b[2]
	}
	return b[0], b[1]
}

// layers returns the most pieces of b in the space, in layers, and how.
func (f *fitter) layers(b box, thisSideUp bool) (int64, string) {
	type layer struct {
		up      int
		h, n    int64
		pattern string
	}
	var ls []layer
	for _, up := range ups(thisSideUp) {
		x, y := footprint(b, up)
		if b[up] > f.space[2] {
			continue
		}
		n, how := f.floorPattern(x, y)
		if n > 0 && !slices.ContainsFunc(ls, func(l layer) bool { return l.h == b[up] && l.n >= n }) {
			ls = append(ls, layer{up, b[up], n, how})
		}
	}
	if len(ls) == 0 {
		return 0, ""
	}
	// The most pieces within the height: best[h] with the layer last added.
	H := f.space[2]
	best := make([]int64, H+1)
	last := make([]int, H+1)
	for h := int64(1); h <= H; h++ {
		best[h], last[h] = best[h-1], -1
		for i, l := range ls {
			if l.h <= h && best[h-l.h]+l.n > best[h] {
				best[h], last[h] = best[h-l.h]+l.n, i
			}
		}
	}
	count := make([]int64, len(ls))
	for h := H; h > 0; {
		if last[h] < 0 {
			h--
			continue
		}
		count[last[h]]++
		h -= ls[last[h]].h
	}
	var parts []string
	for i, l := range ls {
		if count[i] == 0 {
			continue
		}
		word := "layers"
		if count[i] == 1 {
			word = "layer"
		}
		parts = append(parts, fmt.Sprintf("%d %s × %d (%s, %s)", count[i], word, l.n, sideNames[l.up], l.pattern))
	}
	return best[H], strings.Join(parts, " + ")
}

// nested returns the most pieces of b in the space as columns of pieces
// nested along their height, each further one adding overhead, and how; ok
// is false where it gives none. Columns stand upright, or, unless this side
// is up, lie along the length or the width of the space. Without overhead a
// column has no end but the weight (byWeight; < 0: none, then no columns).
func (f *fitter) nested(b box, overhead int64, thisSideUp bool, byWeight int64) (int64, string, bool) {
	if overhead == 0 && byWeight < 0 {
		return 0, "", false
	}
	// along: the axis of the space the columns run along (2: upright).
	alongs := []int{2}
	if !thisSideUp {
		alongs = append(alongs, 0, 1)
	}
	names := [3]string{"lying along the length", "lying along the width", "upright"}
	var bestN int64
	var how string
	for _, along := range alongs {
		length := f.space[along]
		if b[2] > length {
			continue
		}
		per := unlimited
		if overhead > 0 {
			per = 1 + (length-b[2])/overhead
		}
		// The cross-section of the space the columns stand on.
		var x, y int64
		switch along {
		case 0:
			x, y = f.space[1], f.space[2]
		case 1:
			x, y = f.space[0], f.space[2]
		default:
			x, y = f.space[0], f.space[1]
		}
		cols, pattern := f.fill(x, y, b[0], b[1])
		if cols == 0 {
			continue
		}
		n := unlimited
		if per != unlimited && cols <= unlimited/per {
			n = cols * per
		}
		if n > bestN {
			perText := spaceCount(per)
			if per == unlimited {
				perText = "any number"
			}
			word := "columns"
			if cols == 1 {
				word = "column"
			}
			bestN, how = n, fmt.Sprintf("nested %s: %d %s of %s (%s)", names[along], cols, word, perText, pattern)
		}
	}
	return bestN, how, bestN > 0
}

// floorPattern is fill on the floor of the space.
func (f *fitter) floorPattern(a, b int64) (int64, string) {
	return f.fill(f.space[0], f.space[1], a, b)
}

// fill returns the most rectangles a × b (turnable) in X × Y, and how: a
// plain grid "n × m", else "mixed".
func (f *fitter) fill(X, Y, a, b int64) (int64, string) {
	n := f.fillCount(X, Y, a, b)
	if n == 0 {
		return 0, ""
	}
	if g, nx, ny := grid(X, Y, a, b); g == n {
		return n, fmt.Sprintf("%d × %d", nx, ny)
	}
	return n, "mixed"
}

func (f *fitter) fillCount(X, Y, a, b int64) int64 {
	if a > b {
		a, b = b, a
	}
	key := [4]int64{X, Y, a, b}
	if n, ok := f.memo[key]; ok {
		return n
	}
	n := pack2D(X, Y, a, b)
	f.memo[key] = n
	return n
}

// grid returns the better plain grid of rectangles a × b in X × Y, all
// turned the same way, with its counts along X and Y.
func grid(X, Y, a, b int64) (n, nx, ny int64) {
	n1, n2 := (X/a)*(Y/b), (X/b)*(Y/a)
	if n2 > n1 {
		return n2, X / b, Y / a
	}
	return n1, X / a, Y / b
}

// pack2D returns the most rectangles a × b, each turned either way, that fit
// in X × Y without overlapping: the best guillotine cutting on the raster
// points, or for too many of them the best of the grids and the splits into
// two grids.
func pack2D(X, Y, a, b int64) int64 {
	if a <= 0 || b <= 0 || X <= 0 || Y <= 0 {
		return 0
	}
	if (a > X || b > Y) && (b > X || a > Y) {
		return 0
	}
	px, py := rasterPoints(X, a, b), rasterPoints(Y, a, b)
	if len(px)*len(py) > maxRasterStates {
		return twoBlocks(X, Y, a, b)
	}
	// down[v]: the index of the largest raster point ≤ v.
	downX, downY := rasterIndex(X, px), rasterIndex(Y, py)
	f := make([][]int64, len(px))
	for i, x := range px {
		f[i] = make([]int64, len(py))
		for j, y := range py {
			n, _, _ := grid(x, y, a, b)
			if ub := (x * y) / (a * b); n < ub {
				// Cuts across X at p, and across Y at q (by symmetry up to the half).
				for ip := 1; ip < i && px[ip] <= x/2; ip++ {
					n = max(n, f[ip][j]+f[downX[x-px[ip]]][j])
				}
				for jq := 1; jq < j && py[jq] <= y/2; jq++ {
					n = max(n, f[i][jq]+f[i][downY[y-py[jq]]])
				}
				n = min(n, ub)
			}
			f[i][j] = n
		}
	}
	return f[len(px)-1][len(py)-1]
}

// rasterPoints are the lengths up to L that are sums of a and b (0 first).
func rasterPoints(L, a, b int64) []int64 {
	reach := make([]bool, L+1)
	reach[0] = true
	var out []int64
	for v := int64(0); v <= L; v++ {
		if !reach[v] {
			continue
		}
		out = append(out, v)
		if v+a <= L {
			reach[v+a] = true
		}
		if v+b <= L {
			reach[v+b] = true
		}
	}
	return out
}

// rasterIndex maps every length up to L to the index of the largest raster
// point of ps not above it.
func rasterIndex(L int64, ps []int64) []int {
	out := make([]int, L+1)
	i := 0
	for v := int64(0); v <= L; v++ {
		for i+1 < len(ps) && ps[i+1] <= v {
			i++
		}
		out[v] = i
	}
	return out
}

// twoBlocks is the best of the grids and the splits of X × Y into two grids
// side by side, along X or along Y, each turned its own way.
func twoBlocks(X, Y, a, b int64) int64 {
	n, _, _ := grid(X, Y, a, b)
	for _, s := range [][2]int64{{a, b}, {b, a}} {
		p, q := s[0], s[1] // the first block's side along the cut axis, and across
		for x := p; x < X; x += p {
			n = max(n, (x/p)*(Y/q)+func() int64 { g, _, _ := grid(X-x, Y, a, b); return g }())
		}
		for y := p; y < Y; y += p {
			n = max(n, (y/p)*(X/q)+func() int64 { g, _, _ := grid(X, Y-y, a, b); return g }())
		}
	}
	return n
}
