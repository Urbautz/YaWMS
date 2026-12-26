package list

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// SaveRequest creates a document (no ID) or changes one (ID and the Version
// the client read: optimistic locking, docs/DATA_MODEL.md §3). Values holds
// the fields to set; null or "" clears an optional field. On a change, only
// the fields sent are touched.
type SaveRequest struct {
	ID      string                     `json:"id,omitempty"`
	Version int64                      `json:"version,omitempty"`
	Values  map[string]json.RawMessage `json:"values"`
	// Confirmed are the codes of the warning rules (base.rule) the user
	// saves despite: their warnings do not stop the save (WarningError).
	Confirmed []string `json:"confirmed,omitempty"`
	// Lang is the language (base.language code) the messages of rules are
	// given in, if they have it; TimeZone the one days of datetimes are in
	// (IANA; default UTC).
	Lang     string `json:"lang,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

// ValidationError lists the fields whose values were refused, with a
// reason each (the Reason* constants below). The field "" is the document
// as a whole. Rules are the rules (base.rule) of severity error the record
// breaks: their fields have ReasonRule, unless another reason came first.
type ValidationError struct {
	Fields map[string]string `json:"fields"`
	Rules  []RuleViolation   `json:"rules,omitempty"`
}

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k, v := range e.Fields {
		keys = append(keys, k+": "+v)
	}
	sort.Strings(keys)
	return "invalid values: " + strings.Join(keys, ", ")
}

// Reasons of a ValidationError.
const (
	ReasonRequired    = "required"
	ReasonTooShort    = "tooShort"
	ReasonTooLongText = "tooLong"
	ReasonPattern     = "pattern"
	ReasonNotPositive = "notPositive"
	ReasonInvalid     = "invalid"
	ReasonReadOnly    = "readOnly"
	ReasonImmutable   = "immutable"
	ReasonUnknown     = "unknown"
	ReasonDuplicate   = "duplicate"
	// ReasonNoReference: a RefersTo field names no existing document.
	ReasonNoReference = "noReference"
	// ReasonTransition: a status field may not change to this value from the
	// one the document has; ReasonInitial: a new document may not start
	// with it.
	ReasonTransition = "transition"
	ReasonInitial    = "initial"
	// ReasonFiltered: the document exists, but the field's filter excludes it.
	ReasonFiltered = "filtered"
	// ReasonExcludes: a bool field is true together with one it excludes (Field.Excludes).
	ReasonExcludes = "excludes"
	ReasonDecimals = "decimals"
	ReasonTooSmall = "tooSmall"
	ReasonTooLarge = "tooLarge"
	ReasonLink     = "link"
	// ReasonRejected: the database refused the document (its validator),
	// although the list's own checks passed.
	ReasonRejected = "rejected"
	// ReasonRule: a plausibility rule refuses the value (ValidationError.Rules
	// has its message).
	ReasonRule = "rule"
)

// Changes is a validated save: the fields to set and, on a change, the
// optional fields to remove.
type Changes struct {
	Set   bson.D
	Unset []string
}

// Validate checks the values of a save against the list's fields. For a new
// document (create), required fields must be there and defaults fill in
// missing fields.
func (l *List) Validate(values map[string]json.RawMessage, create bool) (Changes, error) {
	var ch Changes
	errs := map[string]string{}

	// Field order, not map order, so documents and history look the same
	// every time.
	for name := range values {
		if _, ok := l.Field(name); !ok {
			errs[name] = ReasonUnknown
		}
	}
	for i := range l.Fields {
		f := &l.Fields[i]
		raw, sent := values[f.Name]
		if !sent {
			if create && f.Default != nil {
				ch.Set = append(ch.Set, bson.E{Key: f.Name, Value: f.Default})
			} else if create && f.Required && !f.ReadOnly {
				errs[f.Name] = ReasonRequired
			}
			continue
		}
		switch {
		case f.ReadOnly:
			errs[f.Name] = ReasonReadOnly
			continue
		case f.Immutable && !create:
			errs[f.Name] = ReasonImmutable
			continue
		}
		var v any
		var empty bool
		var reason string
		if isTable(f.Type) {
			var sub map[string]string
			v, empty, reason, sub = f.parseRows(raw)
			for k, r := range sub {
				errs[k] = r
			}
			if len(sub) > 0 {
				continue
			}
		} else {
			v, empty, reason = f.parseInput(raw)
		}
		switch {
		case reason != "":
			errs[f.Name] = reason
		case empty && f.Required:
			errs[f.Name] = ReasonRequired
		case create && f.IsStatus() && !slices.Contains(f.Initial, v.(string)):
			errs[f.Name] = ReasonInitial
		case empty && !create:
			ch.Unset = append(ch.Unset, f.Name)
		case empty:
			// not set on a new document
		default:
			ch.Set = append(ch.Set, bson.E{Key: f.Name, Value: v})
		}
	}
	if len(errs) > 0 {
		return Changes{}, &ValidationError{Fields: errs}
	}
	return ch, nil
}

var patterns sync.Map // string → *regexp.Regexp

func compiledPattern(p string) *regexp.Regexp {
	if re, ok := patterns.Load(p); ok {
		return re.(*regexp.Regexp)
	}
	re, _ := patterns.LoadOrStore(p, regexp.MustCompile(p))
	return re.(*regexp.Regexp)
}

// parseInput decodes and checks one value of a save. empty reports "no
// value" (null, or a blank text).
func (f *Field) parseInput(raw json.RawMessage) (v any, empty bool, reason string) {
	if f.Type == TypeCodes {
		return f.parseCodes(raw)
	}
	if isNull(raw) {
		return nil, true, ""
	}
	switch f.Type {
	case TypeCode, TypeString, TypeText, TypeCondition:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false, ReasonInvalid
		}
		if f.Type != TypeText {
			s = strings.TrimSpace(s)
		}
		if f.Lowercase {
			s = strings.ToLower(s)
		}
		if strings.TrimSpace(s) == "" {
			return nil, true, ""
		}
		n := utf8.RuneCountInString(s)
		switch {
		case f.MinLength > 0 && n < f.MinLength:
			return nil, false, ReasonTooShort
		case f.MaxLength > 0 && n > f.MaxLength:
			return nil, false, ReasonTooLongText
		case f.Pattern != "" && !compiledPattern(f.Pattern).MatchString(s):
			return nil, false, ReasonPattern
		case f.Link && !linkRE.MatchString(s):
			return nil, false, ReasonLink
		}
		if f.check != nil {
			if reason := f.check(s); reason != "" {
				return nil, false, reason
			}
		}
		return s, false, ""

	case TypeNumber, TypeInt:
		if s := strings.TrimSpace(string(raw)); s == `""` {
			return nil, true, ""
		}
		v, ok := parseNumber(raw, f.Type == TypeInt)
		if !ok {
			return nil, false, ReasonInvalid
		}
		if f.Positive && !positive(v) {
			return nil, false, ReasonNotPositive
		}
		if reason := f.checkNumber(v); reason != "" {
			return nil, false, reason
		}
		return v, false, ""

	case TypeBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, false, ReasonInvalid
		}
		return b, false, ""

	case TypeChoice:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false, ReasonInvalid
		}
		if s == "" {
			return nil, true, ""
		}
		if o, ok := f.option(s); !ok || o.Inactive {
			return nil, false, ReasonInvalid
		}
		return s, false, ""

	case TypeDate:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false, ReasonInvalid
		}
		if s = strings.TrimSpace(s); s == "" {
			return nil, true, ""
		}
		switch {
		case !validDay(s):
			return nil, false, ReasonInvalid
		case f.Min != "" && s < f.Min:
			return nil, false, ReasonTooSmall
		case f.Max != "" && s > f.Max:
			return nil, false, ReasonTooLarge
		}
		return s, false, ""

	case TypeDateTime:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false, ReasonInvalid
		}
		if strings.TrimSpace(s) == "" {
			return nil, true, ""
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return nil, false, ReasonInvalid
		}
		return t.UTC().Truncate(time.Millisecond), false, ""
	}
	return nil, false, ReasonInvalid
}

// parseCodes decodes the values of a codes field: a JSON array of texts,
// each checked like a code; blanks and repeats are dropped. null is no
// values ([]), never "empty": the field is always there.
func (f *Field) parseCodes(raw json.RawMessage) (v any, empty bool, reason string) {
	var in []string // null: none
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, false, ReasonInvalid
	}
	if len(in) > maxValues {
		return nil, false, ReasonTooLongText
	}
	out := bson.A{}
	for _, s := range in {
		if s = strings.TrimSpace(s); f.Lowercase {
			s = strings.ToLower(s)
		}
		if s == "" || slices.Contains(out, any(s)) {
			continue
		}
		switch {
		case s == store.AccessAll && f.All:
		case f.MaxLength > 0 && utf8.RuneCountInString(s) > f.MaxLength:
			return nil, false, ReasonTooLongText
		case f.Pattern != "" && !compiledPattern(f.Pattern).MatchString(s):
			return nil, false, ReasonPattern
		}
		if f.check != nil {
			if reason := f.check(s); reason != "" {
				return nil, false, reason
			}
		}
		out = append(out, s)
	}
	if len(out) > 1 && slices.Contains(out, any(store.AccessAll)) && f.All {
		return nil, false, ReasonInvalid // "*" stands alone
	}
	return out, false, ""
}

// parseRows decodes the rows of a table field (TypeRows, TypeMLText): a JSON
// array of objects, each value checked by its sub-field. Rows without any
// value are dropped; none left is "empty". Refused values are reported per
// sub-field in sub, keyed "<field>.<row>.<sub-field>" (e.g. otherIds.2.value,
// the row counted among those sent); a Multi Language Text with a language
// twice has the second one refused (ReasonDuplicate).
func (f *Field) parseRows(raw json.RawMessage) (v any, empty bool, reason string, sub map[string]string) {
	var in []map[string]json.RawMessage // null: none
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, false, ReasonInvalid, nil
	}
	sub = map[string]string{}
	out := bson.A{}
	var langs []string
	for i, row := range in {
		at := func(name string) string { return fmt.Sprintf("%s.%d.%s", f.Name, i, name) }
		for k := range row {
			if _, ok := f.subField(k); !ok {
				sub[at(k)] = ReasonUnknown
			}
		}
		d := bson.D{}
		var missing []string
		for j := range f.Fields {
			sf := &f.Fields[j]
			raw, sent := row[sf.Name]
			if !sent {
				raw = json.RawMessage("null")
			}
			v, empty, reason := sf.parseInput(raw)
			switch {
			case reason != "":
				sub[at(sf.Name)] = reason
			case empty && sf.Required:
				missing = append(missing, sf.Name)
			case !empty:
				d = append(d, bson.E{Key: sf.Name, Value: v})
			}
		}
		if len(d) == 0 && !hasPrefix(sub, f.Name+"."+fmt.Sprint(i)+".") {
			continue // an empty row
		}
		for _, m := range missing {
			sub[at(m)] = ReasonRequired
		}
		if f.Type == TypeMLText {
			if lang, ok := lookup(d, MLTextLang).(string); ok {
				if slices.Contains(langs, lang) {
					sub[at(MLTextLang)] = ReasonDuplicate
				}
				langs = append(langs, lang)
			}
		}
		out = append(out, d)
	}
	if len(sub) > 0 {
		return nil, false, "", sub
	}
	if f.MaxRows > 0 && len(out) > f.MaxRows {
		return nil, false, ReasonTooLongText, nil
	}
	return out, len(out) == 0, "", nil
}

// hasPrefix reports whether a key of m starts with prefix.
func hasPrefix(m map[string]string, prefix string) bool {
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// linkRE is what a link field takes: a web address, never another scheme
// (javascript: …), because the client shows it as a link.
var linkRE = regexp.MustCompile(`^(?i:https?)://[^\s]+$`)

// checkNumber checks a number against the field's limits.
func (f *Field) checkNumber(v any) string {
	if f.Min == "" && f.Max == "" && f.Decimals == nil {
		return ""
	}
	r, ok := parseRat(fmt.Sprint(EncodeValue(v)))
	if !ok {
		return ReasonInvalid
	}
	if f.Decimals != nil {
		scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(*f.Decimals)), nil))
		if !new(big.Rat).Mul(r, scale).IsInt() {
			return ReasonDecimals
		}
	}
	if lo, ok := parseRat(f.Min); ok && r.Cmp(lo) < 0 {
		return ReasonTooSmall
	}
	if hi, ok := parseRat(f.Max); ok && r.Cmp(hi) > 0 {
		return ReasonTooLarge
	}
	return ""
}

// validDay reports whether s is a calendar day "YYYY-MM-DD".
func validDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func positive(v any) bool {
	switch x := v.(type) {
	case int64:
		return x > 0
	case bson.Decimal128:
		r, ok := parseRat(x.String())
		return ok && r.Sign() > 0
	}
	return false
}
