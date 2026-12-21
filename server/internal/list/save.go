package list

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SaveRequest creates a document (no ID) or changes one (ID and the Version
// the client read: optimistic locking, docs/DATA_MODEL.md §3). Values holds
// the fields to set; null or "" clears an optional field. On a change, only
// the fields sent are touched.
type SaveRequest struct {
	ID      string                     `json:"id,omitempty"`
	Version int64                      `json:"version,omitempty"`
	Values  map[string]json.RawMessage `json:"values"`
}

// ValidationError lists the fields whose values were refused, with a
// reason each (the Reason* constants below). The field "" is the document
// as a whole.
type ValidationError struct {
	Fields map[string]string `json:"fields"`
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
	// ReasonRejected: the database refused the document (its validator),
	// although the list's own checks passed.
	ReasonRejected = "rejected"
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
		v, empty, reason := f.parseInput(raw)
		switch {
		case reason != "":
			errs[f.Name] = reason
		case empty && f.Required:
			errs[f.Name] = ReasonRequired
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

var patterns = map[string]*regexp.Regexp{}

func compiledPattern(p string) *regexp.Regexp {
	re, ok := patterns[p]
	if !ok {
		re = regexp.MustCompile(p)
		patterns[p] = re
	}
	return re
}

func init() {
	// Compile every pattern once at start: a broken one fails at once, and
	// the map is only read afterwards (no locking needed).
	for _, l := range lists {
		for _, f := range l.Fields {
			if f.Pattern != "" {
				compiledPattern(f.Pattern)
			}
		}
	}
}

// parseInput decodes and checks one value of a save. empty reports "no
// value" (null, or a blank text).
func (f *Field) parseInput(raw json.RawMessage) (v any, empty bool, reason string) {
	if isNull(raw) {
		return nil, true, ""
	}
	switch f.Type {
	case TypeCode, TypeString, TypeText:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false, ReasonInvalid
		}
		if f.Type != TypeText {
			s = strings.TrimSpace(s)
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
		return v, false, ""

	case TypeBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, false, ReasonInvalid
		}
		return b, false, ""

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
