// Package location creates and updates the locations of a warehouse from
// their definitions (docs/DATA_MODEL.md, base.locationdefinition): it expands
// the dimensions of a definition into its locations, puts them into the
// groups of its group patterns, ranks them by the rankings of the definition,
// and writes what changed (upsert.go). Locations that a definition no longer
// creates are never deleted, only set inactive.
//
// generate.go is the pure part: what a definition creates.
package location

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
)

// Charsets of a dimension: the characters of its values.
const (
	CharsetNumeric = "numeric" // 0-9
	CharsetAlpha   = "alpha"   // A-Z
)

// Check codes of the locations of a definition.
const (
	CheckNum3   = "num3"   // 3 digits
	CheckAlnum6 = "alnum6" // 6 letters and digits
)

// Group types of a group pattern (mas.locationgroup groupType).
const (
	GroupMeasurements    = "measurements"
	GroupDynamicWidth    = "dynamicWidth"
	GroupWeightLimit     = "weightLimit"
	GroupDeviceExclusive = "deviceExclusive"
	GroupOrganisational  = "organisational"
	GroupCosting         = "costing"
)

// GroupTypes are the group types, in order.
var GroupTypes = []string{GroupMeasurements, GroupDynamicWidth, GroupWeightLimit, GroupDeviceExclusive, GroupOrganisational, GroupCosting}

// groupLetters are the letters of the group types in the codes of the groups.
var groupLetters = map[string]string{
	GroupMeasurements: "M", GroupDynamicWidth: "W", GroupWeightLimit: "L",
	GroupDeviceExclusive: "D", GroupOrganisational: "O", GroupCosting: "C",
}

// GroupProperties are the properties of a group of each type, which its
// locations get.
var GroupProperties = map[string][]string{
	GroupMeasurements:    {"lengthMm", "widthMm", "heightMm"},
	GroupDynamicWidth:    {"groupWidthMm"},
	GroupWeightLimit:     {"maxWeightMg"},
	GroupDeviceExclusive: {"maxDevices"},
	GroupOrganisational:  {"responsibleUser"},
	GroupCosting:         {"costCenter", "costValue"},
}

// NumericProperties are the numeric properties of a location that a
// weighted ranking can use.
var NumericProperties = []string{"lengthMm", "widthMm", "heightMm", "groupWidthMm", "maxWeightMg", "maxDevices"}

// Ranking types and methods (base.locationranking).
const (
	RankABCA      = "abcA"
	RankABCB      = "abcB"
	RankABCC      = "abcC"
	RankInventory = "inventory"
	RankPick      = "pick"

	MethodSorting  = "sorting"
	MethodWeighted = "weighted"
)

// RankingTypes are the ranking types, in order.
var RankingTypes = []string{RankABCA, RankABCB, RankABCC, RankInventory, RankPick}

// Limits of a definition.
const (
	MaxDimensions = 8
	// MaxDerived is the most derived dimensions of a definition.
	MaxDerived    = 4
	MaxCodeLength = 32
	// MaxLocations is the most locations one definition creates.
	MaxLocations = 100_000
)

// Reasons of the checks of a definition; the same as those of the lists.
const (
	ReasonRequired  = "required"
	ReasonInvalid   = "invalid"
	ReasonDuplicate = "duplicate"
	ReasonTooLarge  = "tooLarge"
)

// Dimension is a dimension of a definition: its values run from From to To.
type Dimension struct {
	Name    string `bson:"name"`
	Charset string `bson:"charset"`
	From    string `bson:"from"`
	To      string `bson:"to"`
}

// DerivedRange gives the values From…To of the dimension Of the value Value
// of the derived dimension Name: e.g. the rows A 01–02 the walkway W 01. A
// derived dimension is not part of the code; display formats, group patterns
// and rankings use it like a dimension. Its ranges cover every value of Of,
// without overlaps; its values are equally long.
type DerivedRange struct {
	Name  string `bson:"name"`
	Of    string `bson:"of"`
	From  string `bson:"from"`
	To    string `bson:"to"`
	Value string `bson:"value"`
}

// derived is a derived dimension: its ranges, the dimension they are of,
// and its values, lowest first.
type derived struct {
	name   string
	of     int
	ranges []DerivedRange
	values []string
}

// GroupPattern makes the groups of a type: one per combination of the
// values of the (derived) dimensions GroupBy (none: one group).
type GroupPattern struct {
	GroupType string `bson:"groupType"`
	GroupBy   string `bson:"groupBy"`
}

// Exception is a pattern of codes that are not created.
type Exception struct {
	Pattern string `bson:"pattern"`
}

// Definition is a location definition (base.locationdefinition).
type Definition struct {
	Code            string         `bson:"code"`
	Warehouse       string         `bson:"warehouse"`
	Type            string         `bson:"type"`
	Dimensions      []Dimension    `bson:"dimensions"`
	Format          string         `bson:"format"`
	DisplayFormat   string         `bson:"displayFormat"`
	StoreInSelector []string       `bson:"storeInSelector"`
	CheckCode       string         `bson:"checkCode"`
	Exceptions      []Exception    `bson:"exceptions"`
	Derived         []DerivedRange `bson:"derivedDimensions"`
	GroupPatterns   []GroupPattern `bson:"groupPatterns"`
	Active          bool           `bson:"active"`
}

// SortKey is a key of a sorting ranking. With Alternate, the next key
// changes its direction with each value of it (a serpentine path: the
// columns of the first walkway up, of the second down …).
type SortKey struct {
	Dimension string `bson:"dimension"`
	Min       string `bson:"min"`
	Max       string `bson:"max"`
	Desc      bool   `bson:"desc"`
	Alternate bool   `bson:"alternate"`
}

// Weight is a weight of a weighted ranking.
type Weight struct {
	Property string `bson:"property"`
	Weight   int64  `bson:"weight"`
}

// Ranking is a location ranking (base.locationranking).
type Ranking struct {
	Definition  string    `bson:"definition"`
	RankingType string    `bson:"rankingType"`
	Method      string    `bson:"method"`
	Sorting     []SortKey `bson:"sorting"`
	Weighted    []Weight  `bson:"weighted"`
	Active      bool      `bson:"active"`
}

// Location is a location as its definition creates it, without what comes
// from the groups.
type Location struct {
	Code        string
	DisplayCode string
	Checksum    string
	// Values are the values of the dimensions, in the order of the
	// definition, then those of the derived dimensions (Definition.Names).
	Values []string
	// Ordinals are the positions of the values in their ranges, 0 first; of
	// a derived dimension, among its values.
	Ordinals []int64
	// Groups are the codes of its groups, by group type.
	Groups map[string]string
}

// digits are the characters of the values of each charset, lowest first.
var digits = map[string]string{CharsetNumeric: "0123456789", CharsetAlpha: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}

// safeDigits are the characters of an alphanumeric check code: those of the
// safe counter of the number ranges (without I, L, O, Q).
const safeDigits = "0123456789ABCDEFGHJKMNPRSTUVWXYZ"

// ordinal returns the position of v among the values of its charset and
// length, and whether v has only characters of the charset.
func ordinal(charset, v string) (int64, bool) {
	ds := digits[charset]
	if ds == "" || v == "" {
		return 0, false
	}
	base := int64(len(ds))
	var n int64
	for _, c := range v {
		i := strings.IndexRune(ds, c)
		if i < 0 {
			return 0, false
		}
		n = n*base + int64(i)
	}
	return n, true
}

// count is the number of values of d, 0 if d is not valid.
func (d Dimension) count() int64 {
	if len(d.From) != len(d.To) {
		return 0
	}
	lo, ok1 := ordinal(d.Charset, d.From)
	hi, ok2 := ordinal(d.Charset, d.To)
	if !ok1 || !ok2 || hi < lo {
		return 0
	}
	return hi - lo + 1
}

// values are the values of d, From first.
func (d Dimension) values() []string {
	lo, _ := ordinal(d.Charset, d.From)
	n := d.count()
	ds := digits[d.Charset]
	base := int64(len(ds))
	out := make([]string, n)
	buf := make([]byte, len(d.From))
	for i := range n {
		v := lo + i
		for j := len(buf) - 1; j >= 0; j-- {
			buf[j] = ds[v%base]
			v /= base
		}
		out[i] = string(buf)
	}
	return out
}

// index returns the position of the dimension named name, or -1.
func (def *Definition) index(name string) int {
	return slices.IndexFunc(def.Dimensions, func(d Dimension) bool { return d.Name == name })
}

// derived returns the derived dimensions of def, in the order they first
// appear; ranges of a dimension def does not have are left out.
func (def *Definition) derived() []derived {
	var out []derived
	for _, r := range def.Derived {
		i := slices.IndexFunc(out, func(d derived) bool { return d.name == r.Name })
		if i < 0 {
			k := def.index(r.Of)
			if k < 0 {
				continue
			}
			out = append(out, derived{name: r.Name, of: k})
			i = len(out) - 1
		}
		out[i].ranges = append(out[i].ranges, r)
		if !slices.Contains(out[i].values, r.Value) {
			out[i].values = append(out[i].values, r.Value)
		}
	}
	for i := range out {
		slices.Sort(out[i].values)
	}
	return out
}

// Names are the names of the dimensions of def, then of its derived ones:
// those of Location.Values.
func (def *Definition) Names() []string {
	names := make([]string, 0, len(def.Dimensions))
	for _, d := range def.Dimensions {
		names = append(names, d.Name)
	}
	for _, d := range def.derived() {
		names = append(names, d.name)
	}
	return names
}

// dim returns the position of the (derived) dimension named name among
// Names, or -1.
func (def *Definition) dim(name string) int {
	if len(name) != 1 {
		return -1
	}
	return slices.Index(def.Names(), name)
}

// valueLen is the length of the values of the (derived) dimension at
// position k of Names.
func (def *Definition) valueLen(k int) int {
	if k < len(def.Dimensions) {
		return len(def.Dimensions[k].From)
	}
	if vs := def.derived()[k-len(def.Dimensions)].values; len(vs) > 0 {
		return len(vs[0])
	}
	return 0
}

// Check checks a definition: the reasons by field, keyed as the list keys
// them (dimensions.1.to, format …); none if it is fine.
func (def *Definition) Check() map[string]string {
	errs := map[string]string{}
	if len(def.Dimensions) == 0 {
		errs["dimensions"] = ReasonRequired
		return errs
	}
	if len(def.Dimensions) > MaxDimensions {
		errs["dimensions"] = ReasonTooLarge
		return errs
	}
	total := int64(1)
	for i, d := range def.Dimensions {
		at := func(f string) string { return fmt.Sprintf("dimensions.%d.%s", i, f) }
		if len(d.Name) != 1 || d.Name[0] < 'A' || d.Name[0] > 'Z' {
			errs[at("name")] = ReasonInvalid
		} else if def.index(d.Name) != i {
			errs[at("name")] = ReasonDuplicate
		}
		_, fromOK := ordinal(d.Charset, d.From)
		if !fromOK {
			errs[at("from")] = ReasonInvalid
		}
		if _, ok := ordinal(d.Charset, d.To); !ok || len(d.To) != len(d.From) {
			errs[at("to")] = ReasonInvalid
		} else if fromOK && d.count() == 0 {
			errs[at("to")] = ReasonInvalid // below from
		}
		if n := d.count(); n > 0 {
			total *= n
			if total > MaxLocations {
				errs["dimensions"] = ReasonTooLarge
				total = MaxLocations + 1 // no overflow
			}
		}
	}
	codeLen := 0
	for i, c := range def.Format {
		k := def.index(string(c))
		switch {
		case k < 0:
			errs["format"] = ReasonInvalid
		case strings.IndexRune(def.Format, c) != i:
			errs["format"] = ReasonDuplicate
		default:
			codeLen += len(def.Dimensions[k].From)
		}
	}
	if def.Format == "" {
		errs["format"] = ReasonRequired
	} else if errs["format"] == "" && len(def.Format) != len(def.Dimensions) {
		errs["format"] = ReasonInvalid // every dimension is part of the code
	} else if codeLen > MaxCodeLength {
		errs["format"] = ReasonTooLarge
	}
	if def.DisplayFormat == "" {
		errs["displayFormat"] = ReasonRequired
	}
	def.checkDerived(errs)
	for i, x := range def.Exceptions {
		if x.Pattern == "" || strings.Trim(x.Pattern, "*ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" || errs["format"] == "" && len(x.Pattern) != codeLen {
			errs[fmt.Sprintf("exceptions.%d.pattern", i)] = ReasonInvalid
		}
	}
	types := map[string]bool{}
	for i, p := range def.GroupPatterns {
		at := func(f string) string { return fmt.Sprintf("groupPatterns.%d.%s", i, f) }
		if _, ok := groupLetters[p.GroupType]; !ok {
			errs[at("groupType")] = ReasonInvalid
		} else if types[p.GroupType] {
			errs[at("groupType")] = ReasonDuplicate // one group of each type per location
		}
		types[p.GroupType] = true
		n := len(def.Code) + 2
		for j, c := range p.GroupBy {
			k := def.dim(string(c))
			switch {
			case k < 0:
				errs[at("groupBy")] = ReasonInvalid
			case strings.IndexRune(p.GroupBy, c) != j:
				errs[at("groupBy")] = ReasonDuplicate
			default:
				n += 1 + def.valueLen(k)
			}
		}
		if n > MaxCodeLength && errs[at("groupBy")] == "" {
			errs[at("groupBy")] = ReasonTooLarge // the group's code would be too long
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

// checkDerived checks the derived dimensions of def into errs: a new
// letter, of a dimension, ranges of its values that cover them all without
// overlaps, values of one length.
func (def *Definition) checkDerived(errs map[string]string) {
	first := map[string]DerivedRange{} // the first range of each name
	bad := len(errs)
	for i, r := range def.Derived {
		at := func(f string) string { return fmt.Sprintf("derivedDimensions.%d.%s", i, f) }
		f, seen := first[r.Name]
		if !seen {
			first[r.Name], f = r, r
		}
		switch {
		case len(r.Name) != 1 || r.Name[0] < 'A' || r.Name[0] > 'Z':
			errs[at("name")] = ReasonInvalid
		case def.index(r.Name) >= 0:
			errs[at("name")] = ReasonDuplicate // a dimension has the letter
		}
		k := def.index(r.Of)
		if k < 0 || r.Of != f.Of {
			errs[at("of")] = ReasonInvalid // one dimension for all ranges of a name
			continue
		}
		d := def.Dimensions[k]
		lo, okLo := ordinal(d.Charset, r.From)
		if !okLo || len(r.From) != len(d.From) {
			errs[at("from")] = ReasonInvalid
		}
		hi, okHi := ordinal(d.Charset, r.To)
		if !okHi || len(r.To) != len(d.From) || okLo && hi < lo {
			errs[at("to")] = ReasonInvalid
		}
		if r.Value == "" || strings.Trim(r.Value, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" || len(r.Value) != len(f.Value) {
			errs[at("value")] = ReasonInvalid
		}
	}
	if len(first) > MaxDerived {
		errs["derivedDimensions"] = ReasonTooLarge
	}
	if len(errs) > bad {
		return
	}
	// Every value of the dimension in exactly one range.
	for _, dd := range def.derived() {
		d := def.Dimensions[dd.of]
		lo, _ := ordinal(d.Charset, d.From)
		covered := make([]int, d.count())
		for _, r := range dd.ranges {
			a, _ := ordinal(d.Charset, r.From)
			b, _ := ordinal(d.Charset, r.To)
			for v := max(a, lo); v <= b && v-lo < int64(len(covered)); v++ {
				covered[v-lo]++
			}
		}
		for i, r := range def.Derived {
			if r.Name != dd.name {
				continue
			}
			a, _ := ordinal(d.Charset, r.From)
			b, _ := ordinal(d.Charset, r.To)
			for v := max(a, lo); v <= b && v-lo < int64(len(covered)); v++ {
				if covered[v-lo] > 1 {
					errs[fmt.Sprintf("derivedDimensions.%d.from", i)] = ReasonDuplicate // overlaps another range
					break
				}
			}
		}
		if slices.Contains(covered, 0) {
			errs["derivedDimensions"] = ReasonRequired // a value of the dimension is in no range
		}
	}
}

// GroupCode is the code of the group of type groupType with the values
// values (of the dimensions of its pattern, in its order) of definition def.
func GroupCode(def, groupType string, values ...string) string {
	return strings.Join(append([]string{def, groupLetters[groupType]}, values...), "-")
}

// Checksum is the check code of the location code of warehouse, by the
// algorithm alg: always the same for the same location.
func Checksum(alg, warehouse, code string) string {
	h := sha256.Sum256([]byte(warehouse + "/" + code))
	n := binary.BigEndian.Uint64(h[:8])
	if alg == CheckAlnum6 {
		out := make([]byte, 6)
		for i := range out {
			out[i] = safeDigits[n%uint64(len(safeDigits))]
			n /= uint64(len(safeDigits))
		}
		return string(out)
	}
	return fmt.Sprintf("%03d", n%1000)
}

// matches reports whether code matches the exception pattern p.
func matches(p, code string) bool {
	if len(p) != len(code) {
		return false
	}
	for i := range len(p) {
		if p[i] != '*' && p[i] != code[i] {
			return false
		}
	}
	return true
}

// Generate returns the locations of def, in the order of their codes: every
// combination of the values of its dimensions, but the exceptions. It
// assumes that def.Check found nothing.
func (def *Definition) Generate() []Location {
	n := len(def.Dimensions)
	vals := make([][]string, n)
	for i, d := range def.Dimensions {
		vals[i] = d.values()
	}
	// The value of each derived dimension, and its position, by the
	// position of the value of the dimension it is of.
	type lookup struct {
		of       int
		values   []string
		ordinals []int64
	}
	var lookups []lookup
	for _, dd := range def.derived() {
		d := def.Dimensions[dd.of]
		lo, _ := ordinal(d.Charset, d.From)
		lk := lookup{of: dd.of, values: make([]string, len(vals[dd.of])), ordinals: make([]int64, len(vals[dd.of]))}
		for _, r := range dd.ranges {
			a, _ := ordinal(d.Charset, r.From)
			b, _ := ordinal(d.Charset, r.To)
			for v := max(a, lo); v <= b && v-lo < int64(len(lk.values)); v++ {
				lk.values[v-lo] = r.Value
				lk.ordinals[v-lo] = int64(slices.Index(dd.values, r.Value))
			}
		}
		lookups = append(lookups, lk)
	}
	names := def.Names()
	all := len(names)
	at := map[rune]int{} // position in Values of each letter of the display format
	for i, name := range names {
		at[rune(name[0])] = i
	}
	order := make([]int, len(def.Format)) // dimension of each place of the code
	for i, c := range def.Format {
		order[i] = def.index(string(c))
	}
	type pattern struct {
		typ  string
		dims []int
	}
	patterns := make([]pattern, len(def.GroupPatterns))
	for i, p := range def.GroupPatterns {
		patterns[i].typ = p.GroupType
		for _, c := range p.GroupBy {
			patterns[i].dims = append(patterns[i].dims, def.dim(string(c)))
		}
	}
	var out []Location
	pos := make([]int, n) // the odometer, by the places of the code
	var code, display strings.Builder
	for {
		loc := Location{Values: make([]string, all), Ordinals: make([]int64, all)}
		code.Reset()
		for place, k := range order {
			v := vals[k][pos[place]]
			loc.Values[k], loc.Ordinals[k] = v, int64(pos[place])
			code.WriteString(v)
		}
		for j, lk := range lookups {
			p := loc.Ordinals[lk.of]
			loc.Values[n+j], loc.Ordinals[n+j] = lk.values[p], lk.ordinals[p]
		}
		loc.Code = code.String()
		excluded := slices.ContainsFunc(def.Exceptions, func(x Exception) bool { return matches(x.Pattern, loc.Code) })
		if !excluded {
			display.Reset()
			for _, c := range def.DisplayFormat {
				if k, ok := at[c]; ok {
					display.WriteString(loc.Values[k])
				} else {
					display.WriteRune(c)
				}
			}
			loc.DisplayCode = display.String()
			loc.Checksum = Checksum(def.CheckCode, def.Warehouse, loc.Code)
			if len(patterns) > 0 {
				loc.Groups = make(map[string]string, len(patterns))
				for _, p := range patterns {
					gv := make([]string, len(p.dims))
					for j, k := range p.dims {
						gv[j] = loc.Values[k]
					}
					loc.Groups[p.typ] = GroupCode(def.Code, p.typ, gv...)
				}
			}
			out = append(out, loc)
		}
		// The next combination: the last place of the code counts fastest.
		place := len(order) - 1
		for ; place >= 0; place-- {
			pos[place]++
			if pos[place] < len(vals[order[place]]) {
				break
			}
			pos[place] = 0
		}
		if place < 0 {
			return out
		}
	}
}

// Ranked is what a ranking needs of a location: its values and its numeric
// properties (from its groups).
type Ranked struct {
	*Location
	Props map[string]int64
}

// Ranks returns the ranks of the locations by the ranking r of def: 1 for
// the first, by code; the locations it does not rank are missing.
func (def *Definition) Ranks(r Ranking, locs []Ranked) map[string]int64 {
	type keyed struct {
		loc   Ranked
		score int64
	}
	var in []keyed
	switch r.Method {
	case MethodSorting:
		keys := make([]int, len(r.Sorting))
		for i, k := range r.Sorting {
			keys[i] = def.dim(k.Dimension)
		}
	next:
		for _, l := range locs {
			for i, k := range r.Sorting {
				if keys[i] < 0 {
					continue
				}
				v := l.Values[keys[i]]
				if k.Min != "" && v < k.Min || k.Max != "" && v > k.Max {
					continue next
				}
			}
			in = append(in, keyed{loc: l})
		}
		// The place of each value of an alternating key among its values
		// ranked, in its direction: an odd one turns the next key.
		turn := make([]map[string]bool, len(r.Sorting))
		for i, k := range r.Sorting {
			if !k.Alternate || keys[i] < 0 {
				continue
			}
			var vs []string
			for _, l := range in {
				vs = append(vs, l.loc.Values[keys[i]])
			}
			slices.Sort(vs)
			vs = slices.Compact(vs)
			if k.Desc {
				slices.Reverse(vs)
			}
			turn[i] = make(map[string]bool, len(vs))
			for j, v := range vs {
				turn[i][v] = j%2 == 1
			}
		}
		slices.SortStableFunc(in, func(a, b keyed) int {
			turned := false // the direction of this key
			for i, k := range r.Sorting {
				if keys[i] < 0 {
					continue
				}
				va := a.loc.Values[keys[i]]
				c := strings.Compare(va, b.loc.Values[keys[i]])
				if k.Desc != turned {
					c = -c
				}
				if c != 0 {
					return c
				}
				turned = turn[i] != nil && turn[i][va]
			}
			return strings.Compare(a.loc.Code, b.loc.Code)
		})
	case MethodWeighted:
		for _, l := range locs {
			var score int64
			for _, w := range r.Weighted {
				if k := def.dim(w.Property); k >= 0 {
					score += w.Weight * l.Ordinals[k]
				} else {
					score += w.Weight * l.Props[w.Property]
				}
			}
			in = append(in, keyed{loc: l, score: score})
		}
		slices.SortStableFunc(in, func(a, b keyed) int {
			return cmp.Or(cmp.Compare(a.score, b.score), strings.Compare(a.loc.Code, b.loc.Code))
		})
	default:
		return nil
	}
	out := make(map[string]int64, len(in))
	for i, k := range in {
		out[k.loc.Code] = int64(i + 1)
	}
	return out
}

// CheckRanking checks a ranking against its definition: the reasons by
// field, as Check; none if it is fine.
func (def *Definition) CheckRanking(r Ranking) map[string]string {
	errs := map[string]string{}
	switch r.Method {
	case MethodSorting:
		if len(r.Sorting) == 0 {
			errs["sorting"] = ReasonRequired
		}
		for i, k := range r.Sorting {
			at := func(f string) string { return fmt.Sprintf("sorting.%d.%s", i, f) }
			d := def.dim(k.Dimension)
			if d < 0 {
				errs[at("dimension")] = ReasonInvalid
				continue
			}
			for f, v := range map[string]string{"min": k.Min, "max": k.Max} {
				ok := len(v) == def.valueLen(d)
				if d < len(def.Dimensions) {
					_, valid := ordinal(def.Dimensions[d].Charset, v)
					ok = ok && valid
				} else {
					ok = ok && strings.Trim(v, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == ""
				}
				if v != "" && !ok {
					errs[at(f)] = ReasonInvalid
				}
			}
			if k.Min != "" && k.Max != "" && k.Min > k.Max && errs[at("max")] == "" {
				errs[at("max")] = ReasonInvalid
			}
		}
	case MethodWeighted:
		if len(r.Weighted) == 0 {
			errs["weighted"] = ReasonRequired
		}
		for i, w := range r.Weighted {
			dim := def.dim(w.Property) >= 0
			if !dim && !slices.Contains(NumericProperties, w.Property) {
				errs[fmt.Sprintf("weighted.%d.property", i)] = ReasonInvalid
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}
