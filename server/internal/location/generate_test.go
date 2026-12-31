package location

import (
	"maps"
	"slices"
	"testing"
)

func highRack() Definition {
	return Definition{
		Code: "WH1-HR", Warehouse: "WH1", Type: "palletRack", CheckCode: CheckNum3, Active: true,
		Dimensions: []Dimension{
			{Name: "A", Charset: CharsetNumeric, From: "01", To: "10"},
			{Name: "B", Charset: CharsetNumeric, From: "001", To: "050"},
			{Name: "C", Charset: CharsetNumeric, From: "01", To: "10"},
		},
		Format: "ABC", DisplayFormat: "A-B-C",
		Exceptions:    []Exception{{Pattern: "**00109"}, {Pattern: "**00110"}},
		GroupPatterns: []GroupPattern{{GroupType: GroupMeasurements, GroupBy: "AC"}, {GroupType: GroupCosting}},
	}
}

func TestGenerate(t *testing.T) {
	def := highRack()
	if errs := def.Check(); errs != nil {
		t.Fatalf("check: %v", errs)
	}
	locs := def.Generate()
	if len(locs) != 5000-20 {
		t.Fatalf("%d locations", len(locs))
	}
	first, last := locs[0], locs[len(locs)-1]
	if first.Code != "0100101" || first.DisplayCode != "01-001-01" || last.Code != "1005010" {
		t.Errorf("first %+v, last %+v", first, last)
	}
	if first.Groups[GroupMeasurements] != "WH1-HR-M-01-01" || first.Groups[GroupCosting] != "WH1-HR-C" {
		t.Errorf("groups %v", first.Groups)
	}
	if !slices.IsSortedFunc(locs, func(a, b Location) int { return compareStr(a.Code, b.Code) }) {
		t.Error("not in the order of the codes")
	}
	for _, l := range locs {
		if l.Code[2:5] == "001" && (l.Code[5:] == "09" || l.Code[5:] == "10") {
			t.Fatalf("exception %s created", l.Code)
		}
		if len(l.Checksum) != 3 || l.Checksum != Checksum(CheckNum3, "WH1", l.Code) {
			t.Fatalf("checksum %q of %s", l.Checksum, l.Code)
		}
	}
	if Checksum(CheckAlnum6, "WH1", "P1101A") == Checksum(CheckAlnum6, "WH2", "P1101A") {
		t.Error("the checksum does not depend on the warehouse")
	}
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestGenerateAlpha(t *testing.T) {
	def := Definition{Code: "PS", Warehouse: "WH1", CheckCode: CheckAlnum6,
		Dimensions: []Dimension{
			{Name: "P", Charset: CharsetAlpha, From: "P", To: "P"},
			{Name: "C", Charset: CharsetAlpha, From: "AY", To: "BB"},
			{Name: "A", Charset: CharsetNumeric, From: "8", To: "9"},
		},
		// The format need not follow the order of the dimensions; the display adds literals.
		Format: "PAC", DisplayFormat: "P/A.C x",
	}
	if errs := def.Check(); errs != nil {
		t.Fatalf("check: %v", errs)
	}
	var codes []string
	for _, l := range def.Generate() {
		codes = append(codes, l.Code+"="+l.DisplayCode)
		if len(l.Checksum) != 6 {
			t.Errorf("checksum %q", l.Checksum)
		}
	}
	want := []string{"P8AY=P/8.AY x", "P8AZ=P/8.AZ x", "P8BA=P/8.BA x", "P8BB=P/8.BB x",
		"P9AY=P/9.AY x", "P9AZ=P/9.AZ x", "P9BA=P/9.BA x", "P9BB=P/9.BB x"}
	if !slices.Equal(codes, want) {
		t.Errorf("codes %v", codes)
	}
}

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Definition)
		want   map[string]string
	}{
		{"to shorter", func(d *Definition) { d.Dimensions[1].To = "50" }, map[string]string{"dimensions.1.to": ReasonInvalid}},
		{"to below from", func(d *Definition) { d.Dimensions[0].To = "00" }, map[string]string{"dimensions.0.to": ReasonInvalid}},
		{"letters in numeric", func(d *Definition) { d.Dimensions[0].From = "0A" }, map[string]string{"dimensions.0.from": ReasonInvalid}},
		{"name twice", func(d *Definition) { d.Dimensions[2].Name = "A" },
			map[string]string{"dimensions.2.name": ReasonDuplicate, "format": ReasonInvalid, "groupPatterns.0.groupBy": ReasonInvalid}},
		{"format without a dimension", func(d *Definition) { d.Format = "AB" }, map[string]string{"format": ReasonInvalid}},
		{"format letter twice", func(d *Definition) { d.Format = "ABA" }, map[string]string{"format": ReasonDuplicate}},
		{"exception of another length", func(d *Definition) { d.Exceptions[0].Pattern = "**001" }, map[string]string{"exceptions.0.pattern": ReasonInvalid}},
		{"group type twice", func(d *Definition) { d.GroupPatterns[1].GroupType = GroupMeasurements },
			map[string]string{"groupPatterns.1.groupType": ReasonDuplicate}},
		{"group code too long", func(d *Definition) { d.Code = "A-VERY-LONG-DEFINITION-CODE" },
			map[string]string{"groupPatterns.0.groupBy": ReasonTooLarge}},
		{"too many locations", func(d *Definition) {
			d.Dimensions[1].To = "999"
			d.Dimensions[2].From = "00"
			d.Dimensions[2].To = "99"
		},
			map[string]string{"dimensions": ReasonTooLarge}},
	} {
		def := highRack()
		c.change(&def)
		if got := def.Check(); !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRanks(t *testing.T) {
	def := highRack()
	locs := def.Generate()
	in := make([]Ranked, len(locs))
	for i := range locs {
		in[i] = Ranked{Location: &locs[i], Props: map[string]int64{"heightMm": int64(i % 3)}}
	}
	// Levels 01-03 only, by column, then by the code.
	r := def.Ranks(Ranking{Method: MethodSorting, Sorting: []SortKey{{Dimension: "C", Min: "01", Max: "03"}, {Dimension: "B", Desc: true}}}, in)
	if len(r) != 10*50*3 {
		t.Fatalf("%d ranked", len(r))
	}
	if r["0105001"] != 1 || r["0205001"] != 2 || r["1000103"] != 1500 {
		t.Errorf("ranks %d %d %d", r["0105001"], r["0205001"], r["1000103"])
	}
	if _, ok := r["0100104"]; ok {
		t.Error("level 04 ranked")
	}
	// Weighted: level × 10 + column, then by the code.
	w := def.Ranks(Ranking{Method: MethodWeighted, Weighted: []Weight{{Property: "C", Weight: 10}, {Property: "B", Weight: 1}}}, in)
	if len(w) != len(locs) || w["0100101"] != 1 || w["0200101"] != 2 || w["0100201"] != 11 {
		t.Errorf("weighted %d %d %d", w["0100101"], w["0200101"], w["0100201"])
	}
	if errs := def.CheckRanking(Ranking{Method: MethodWeighted, Weighted: []Weight{{Property: "Z", Weight: 1}, {Property: "heightMm", Weight: 1}}}); !maps.Equal(errs, map[string]string{"weighted.0.property": ReasonInvalid}) {
		t.Errorf("check ranking: %v", errs)
	}
}

// walkways are the walkways W of the rows A of highRack: two rows each.
func walkways() []DerivedRange {
	return []DerivedRange{
		{Name: "W", Of: "A", From: "01", To: "02", Value: "01"}, {Name: "W", Of: "A", From: "03", To: "04", Value: "02"},
		{Name: "W", Of: "A", From: "05", To: "06", Value: "03"}, {Name: "W", Of: "A", From: "07", To: "08", Value: "04"},
		{Name: "W", Of: "A", From: "09", To: "10", Value: "05"},
	}
}

func TestDerived(t *testing.T) {
	def := highRack()
	def.Derived = walkways()
	def.DisplayFormat = "W/A-B-C"
	def.GroupPatterns = append(def.GroupPatterns, GroupPattern{GroupType: GroupDeviceExclusive, GroupBy: "W"})
	if errs := def.Check(); errs != nil {
		t.Fatalf("check: %v", errs)
	}
	if got := def.Names(); !slices.Equal(got, []string{"A", "B", "C", "W"}) {
		t.Errorf("names %v", got)
	}
	locs := def.Generate()
	byCode := map[string]Location{}
	for _, l := range locs {
		byCode[l.Code] = l
	}
	for code, want := range map[string]string{"0100101": "01", "0200101": "01", "0300101": "02", "1005010": "05"} {
		l := byCode[code]
		if l.Values[3] != want || l.Groups[GroupDeviceExclusive] != "WH1-HR-D-"+want {
			t.Errorf("%s: W %q, groups %v, want %s", code, l.Values[3], l.Groups, want)
		}
	}
	if l := byCode["0405001"]; l.DisplayCode != "02/04-050-01" || l.Ordinals[3] != 1 {
		t.Errorf("0405001: %q, ordinal %d", l.DisplayCode, l.Ordinals[3])
	}

	bad := func(name string, change func(*Definition), key, reason string) {
		t.Helper()
		d := highRack()
		d.Derived = walkways()
		change(&d)
		if got := d.Check()[key]; got != reason {
			t.Errorf("%s: %s = %q, want %q (%v)", name, key, got, reason, d.Check())
		}
	}
	bad("a dimension's letter", func(d *Definition) { d.Derived[0].Name = "B" }, "derivedDimensions.0.name", ReasonDuplicate)
	bad("no dimension", func(d *Definition) { d.Derived[1].Of = "X" }, "derivedDimensions.1.of", ReasonInvalid)
	bad("two dimensions", func(d *Definition) { d.Derived[1].Of = "C" }, "derivedDimensions.1.of", ReasonInvalid)
	bad("from too short", func(d *Definition) { d.Derived[0].From = "1" }, "derivedDimensions.0.from", ReasonInvalid)
	bad("to below from", func(d *Definition) { d.Derived[0].To = "00" }, "derivedDimensions.0.to", ReasonInvalid)
	bad("values of two lengths", func(d *Definition) { d.Derived[2].Value = "3" }, "derivedDimensions.2.value", ReasonInvalid)
	bad("overlap", func(d *Definition) { d.Derived[1].From = "02" }, "derivedDimensions.1.from", ReasonDuplicate)
	bad("gap", func(d *Definition) { d.Derived = d.Derived[1:] }, "derivedDimensions", ReasonRequired)
	bad("in the code", func(d *Definition) { d.Format = "ABCW" }, "format", ReasonInvalid)
	// Ranges beyond the dimension are fine: it can grow into them.
	bad("beyond", func(d *Definition) { d.Derived[4].To = "12" }, "derivedDimensions", "")
}

// TestRanksSerpentine: by walkway, alternating, then column and row: the
// columns of walkway 01 up, of 02 down, of 03 up again.
func TestRanksSerpentine(t *testing.T) {
	def := highRack()
	def.Derived = walkways()
	r := Ranking{Method: MethodSorting, Sorting: []SortKey{{Dimension: "W", Alternate: true}, {Dimension: "B"}, {Dimension: "A"}, {Dimension: "C"}}}
	if errs := def.CheckRanking(r); errs != nil {
		t.Fatalf("check: %v", errs)
	}
	locs := def.Generate()
	ranked := make([]Ranked, len(locs))
	for i := range locs {
		ranked[i] = Ranked{Location: &locs[i]}
	}
	ranks := def.Ranks(r, ranked)
	// A walkway: 2 rows × (50 columns × 10 levels − 2 exceptions) = 996.
	for code, want := range map[string]int64{
		"0100101": 1, "0100102": 2, "0200101": 9, "0205010": 996,
		"0305001": 997, "0405010": 1016, "0300101": 1977, "0400108": 1992,
		"0500101": 1993, "1005010": 4980,
	} {
		if ranks[code] != want {
			t.Errorf("%s: rank %d, want %d", code, ranks[code], want)
		}
	}
	// Descending: walkway 05 first, its columns up; 04 down.
	r.Sorting[0].Desc = true
	ranks = def.Ranks(r, ranked)
	if ranks["0900101"] != 1 || ranks["0705001"] != 997 {
		t.Errorf("descending: 0900101 %d, 0705001 %d", ranks["0900101"], ranks["0705001"])
	}
	if errs := def.CheckRanking(Ranking{Method: MethodSorting, Sorting: []SortKey{{Dimension: "W", Min: "1"}}}); errs["sorting.0.min"] != ReasonInvalid {
		t.Errorf("min of the wrong length: %v", errs)
	}
	if errs := def.CheckRanking(Ranking{Method: MethodWeighted, Weighted: []Weight{{Property: "W", Weight: 1}}}); errs != nil {
		t.Errorf("weighted by W: %v", errs)
	}
}
