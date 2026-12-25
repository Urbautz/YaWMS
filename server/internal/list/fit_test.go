package list

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// palletSpace is the load space of an EUR pallet with 1 m load height and a
// max. load of 1,000 kg.
var palletSpace = fitSpace{Space: box{1200, 800, 1000}, MaxLoadMg: 1_000_000_000}

func TestCalcMaxQty(t *testing.T) {
	tests := []struct {
		name    string
		it      fitItem
		sp      fitSpace
		qty     int64
		reason  string
		pattern string // a part of the pattern
	}{
		{name: "grid", it: fitItem{Measures: box{300, 200, 100}, Gross: true, ThisSideUp: true}, sp: palletSpace,
			qty: 160, pattern: "Gross 300 × 200 × 100 mm · 10 layers × 16 (height up, 4 × 4)"},
		{name: "net measures", it: fitItem{Measures: box{300, 200, 100}, ThisSideUp: true}, sp: palletSpace,
			qty: 160, pattern: "Net 300 × 200 × 100 mm"},
		{name: "upright does not fit", it: fitItem{Measures: box{100, 100, 200}, ThisSideUp: true},
			sp: fitSpace{Space: box{1000, 1000, 100}, MaxLoadMg: 1}, reason: ReasonDoesNotFit},
		{name: "lying fits", it: fitItem{Measures: box{100, 100, 200}},
			sp: fitSpace{Space: box{1000, 1000, 100}, MaxLoadMg: 1}, qty: 50, pattern: "1 layer × 50 (length up, 10 × 5)"},
		{name: "folded", it: fitItem{Measures: box{400, 400, 400}, Gross: true, Folded: []box{{400, 400, 50}}, ThisSideUp: true},
			sp: fitSpace{Space: box{1200, 800, 800}, MaxLoadMg: 1}, qty: 96, pattern: "Folded 1 400 × 400 × 50 mm · 16 layers × 6"},
		{name: "unfolded is better", it: fitItem{Measures: box{100, 100, 100}, Gross: true, Folded: []box{{400, 400, 50}}, ThisSideUp: true},
			sp: fitSpace{Space: box{400, 400, 100}, MaxLoadMg: 1}, qty: 16, pattern: "Gross"},
		{name: "nested", it: fitItem{Measures: box{300, 300, 200}, Nest: true, NestOverheadMm: 20, ThisSideUp: true},
			sp: fitSpace{Space: box{600, 600, 400}, MaxLoadMg: 1}, qty: 44, pattern: "nested upright: 4 columns of 11 (2 × 2)"},
		{name: "nested lying", it: fitItem{Measures: box{300, 300, 200}, Nest: true, NestOverheadMm: 20},
			sp: fitSpace{Space: box{1000, 300, 300}, MaxLoadMg: 1}, qty: 41, pattern: "nested lying along the length: 1 column of 41"},
		{name: "nested without overhead", it: fitItem{Measures: box{300, 300, 200}, Nest: true, ThisSideUp: true, WeightMg: 1_000_000},
			sp: fitSpace{Space: box{600, 600, 400}, MaxLoadMg: 50_000_000}, qty: 50, pattern: "limited by weight (unlimited → 50)"},
		{name: "nested without overhead or weight", it: fitItem{Measures: box{300, 300, 200}, Nest: true, ThisSideUp: true},
			sp: fitSpace{Space: box{600, 600, 400}, MaxLoadMg: 1}, qty: 8, pattern: "2 layers × 4"},
		{name: "weight", it: fitItem{Measures: box{300, 200, 100}, ThisSideUp: true, WeightMg: 10_000_000}, sp: palletSpace,
			qty: 100, pattern: "limited by weight (160 → 100)"},
		{name: "too heavy", it: fitItem{Measures: box{300, 200, 100}, WeightMg: 2_000_000_000}, sp: palletSpace, reason: ReasonDoesNotFit},
		{name: "no measures", it: fitItem{WeightMg: 1000}, sp: palletSpace, reason: ReasonNoMeasures},
		{name: "mixed heights", it: fitItem{Measures: box{60, 100, 40}},
			// Layers of 3 (100 high), 2 (60) or 1 (40): alone at most 4 within 160.
			sp: fitSpace{Space: box{100, 100, 160}, MaxLoadMg: 1}, qty: 5, pattern: " + "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calcMaxQty(tt.it, tt.sp)
			if got.Qty != tt.qty || got.Reason != tt.reason || !strings.Contains(got.Pattern, tt.pattern) {
				t.Errorf("got %+v, want qty %d reason %q pattern with %q", got, tt.qty, tt.reason, tt.pattern)
			}
		})
	}
}

// TestPack2D: the guillotine cutting finds layers whose pieces are turned
// differently, never more than the area allows.
func TestPack2D(t *testing.T) {
	tests := []struct {
		X, Y, a, b, want int64
	}{
		{1200, 800, 300, 200, 16},
		{1200, 800, 250, 150, 25}, // grids: 20 and 24
		{40, 25, 7, 3, 46},        // grids: 39 and 40
		{100, 100, 200, 10, 0},
		{100, 100, 100, 100, 1},
		{10, 100, 100, 10, 1},
	}
	for _, tt := range tests {
		if got := pack2D(tt.X, tt.Y, tt.a, tt.b); got != tt.want {
			t.Errorf("pack2D(%d, %d, %d, %d) = %d, want %d", tt.X, tt.Y, tt.a, tt.b, got, tt.want)
		}
		if g, _, _ := grid(tt.X, tt.Y, tt.a, tt.b); pack2D(tt.X, tt.Y, tt.a, tt.b) < g {
			t.Errorf("pack2D(%d, %d, %d, %d) below the grid %d", tt.X, tt.Y, tt.a, tt.b, g)
		}
	}
}

// TestPack2DRaster: the cutting on the raster points finds as many pieces as
// a cutting at every length (Herz 1972), here on small random floors.
func TestPack2DRaster(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		X, Y := r.Int64N(40)+1, r.Int64N(40)+1
		a, b := r.Int64N(12)+1, r.Int64N(12)+1
		if got, want := pack2D(X, Y, a, b), guillotine(X, Y, a, b); got != want {
			t.Errorf("pack2D(%d, %d, %d, %d) = %d, want %d", X, Y, a, b, got, want)
		}
	}
}

// guillotine is the best guillotine cutting of X × Y into a × b, cut at every
// length.
func guillotine(X, Y, a, b int64) int64 {
	f := make([][]int64, X+1)
	for x := range f {
		f[x] = make([]int64, Y+1)
	}
	for x := int64(1); x <= X; x++ {
		for y := int64(1); y <= Y; y++ {
			n := int64(0)
			if a <= x && b <= y || b <= x && a <= y {
				n = 1
			}
			for p := int64(1); p < x; p++ {
				n = max(n, f[p][y]+f[x-p][y])
			}
			for q := int64(1); q < y; q++ {
				n = max(n, f[x][q]+f[x][y-q])
			}
			f[x][y] = n
		}
	}
	return f[X][Y]
}

// TestCalcMaxQtyTiny: small pieces in a large space take the quick way.
func TestCalcMaxQtyTiny(t *testing.T) {
	start := time.Now()
	got := calcMaxQty(fitItem{Measures: box{1, 1, 1}, Folded: []box{{2, 1, 1}, {3, 1, 1}}}, fitSpace{Space: box{1200, 800, 1800}, MaxLoadMg: 1})
	if got.Qty != 1200*800*1800 {
		t.Errorf("got %+v", got)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}
