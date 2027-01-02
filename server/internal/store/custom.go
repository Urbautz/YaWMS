package store

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Customizing (docs/DATA_MODEL.md, "Individual collections and properties").
//
// Admins define collections of their own ("ind.<name>") and add properties
// and status values to collections of YaWMS. base.collection has one document
// per customized collection. Customize merges these documents with the schema
// files: the result are ordinary Collection definitions, so validators,
// indexes, history and status rules work for them like for any other.
//
// This file has the documents, their checks and the merge, all without a
// database; customize.go reads, saves and applies them.

// IndividualPrefix starts the names of the collections admins create.
const IndividualPrefix = "ind."

// customFieldPrefix starts the stored names of the properties added to a
// collection of YaWMS, so a field that YaWMS adds later cannot collide.
const customFieldPrefix = "ind_"

// individualVersion is the schema version of individual collections: raise
// it when the fields they all have change. v2: the name is a property
// (NameProperty), no longer a field they all have. v3: workflowRuns, as
// every versioned collection (WorkflowRunsSchema).
const individualVersion = 3

// PropertyType is the data type of an own property.
type PropertyType string

const (
	PropText      PropertyType = "text"
	PropLongText  PropertyType = "longtext"
	PropInt       PropertyType = "int"
	PropNumber    PropertyType = "number"
	PropCurrency  PropertyType = "currency"
	PropDate      PropertyType = "date"
	PropDateTime  PropertyType = "datetime"
	PropBool      PropertyType = "bool"
	PropChoice    PropertyType = "choice"
	PropStatus    PropertyType = "status"
	PropReference PropertyType = "reference"
	// PropSelector names selectors (base.selector), any number, that can
	// be used on the property's collection: references without settings.
	PropSelector PropertyType = "selector"
	PropLink     PropertyType = "link"
	// PropMLText is a Multi Language Text (schema type mltext): a text per
	// language of base.language, each of the property's lengths.
	PropMLText PropertyType = "mltext"
	// PropRows is a small table: up to MaxRows rows, each an object of
	// the property's Columns.
	PropRows PropertyType = "rows"
)

// ColumnTypes are the types a column of a table (PropRows) can have.
var ColumnTypes = []PropertyType{PropText, PropInt, PropNumber, PropCurrency, PropDate, PropBool, PropChoice, PropLink}

// IsReference reports whether values of type t name records of another
// list by their code: references and selectors. They always have an index.
func (t PropertyType) IsReference() bool { return t == PropReference || t == PropSelector }

// Target returns the list whose records the property names: base.selector
// for a selector, RefersTo for a reference, else "".
func (p Property) Target() string {
	switch p.Type {
	case PropReference:
		return p.RefersTo
	case PropSelector:
		return CollSelector
	}
	return ""
}

// CustomCollection is a document of base.collection.
type CustomCollection struct {
	ID         bson.ObjectID `bson:"_id" json:"id"`
	Collection string        `bson:"collection" json:"collection"`
	// Title, Description, Icon, Active and History apply to individual
	// collections only.
	Title       string `bson:"title" json:"title"`
	Description string `bson:"description" json:"description"`
	Icon        string `bson:"icon" json:"icon"`
	// Active false: the collection is disabled. It keeps its records, but
	// nobody can reach them.
	Active bool `bson:"active" json:"active"`
	// History: changes of its records are kept.
	History    bool       `bson:"history" json:"history"`
	Properties []Property `bson:"properties" json:"properties"`
	// Statuses are own values and transitions of the status fields that come
	// with YaWMS.
	Statuses []StatusExtension `bson:"statuses" json:"statuses"`
	Version  int64             `bson:"version" json:"version"`
}

// Property is a field that an admin added. Which settings apply depends on
// Type.
type Property struct {
	Name        string       `bson:"name" json:"name"`
	Title       string       `bson:"title" json:"title"`
	Description string       `bson:"description,omitempty" json:"description,omitempty"`
	Type        PropertyType `bson:"type" json:"type"`
	// Active false: lists and forms do not show it; its values are kept.
	Active bool `bson:"active" json:"active"`
	// Required is checked when a record is saved, not by the validator:
	// records from before stay as they are.
	Required bool `bson:"required" json:"required"`
	// Hidden: not a column until the user adds it.
	Hidden bool `bson:"hidden" json:"hidden"`
	// Index: the values get an index (a reference or selector always has one); Unique:
	// no two records have the same value, which needs the index. Records
	// without a value do not count.
	Index     bool `bson:"index,omitempty" json:"index,omitempty"`
	Unique    bool `bson:"unique,omitempty" json:"unique,omitempty"`
	MinLength int  `bson:"minLength,omitempty" json:"minLength,omitempty"`
	MaxLength int  `bson:"maxLength,omitempty" json:"maxLength,omitempty"`
	// Min and Max of numbers (as decimal text) and dates.
	Min string `bson:"min,omitempty" json:"min,omitempty"`
	Max string `bson:"max,omitempty" json:"max,omitempty"`
	// Decimals a number may have; nil: any.
	Decimals *int   `bson:"decimals,omitempty" json:"decimals,omitempty"`
	Unit     string `bson:"unit,omitempty" json:"unit,omitempty"`
	Currency string `bson:"currency,omitempty" json:"currency,omitempty"`
	// Default is the value a new record starts with: "true" (yes/no) or a
	// value of the choice.
	Default string `bson:"default,omitempty" json:"default,omitempty"`
	// Options are the values of a choice or status.
	Options     []StatusValue `bson:"options,omitempty" json:"options,omitempty"`
	Initial     []string      `bson:"initial,omitempty" json:"initial,omitempty"`
	Transitions []Transition  `bson:"transitions,omitempty" json:"transitions,omitempty"`
	// RefersTo is the list whose records a reference names by their code;
	// Filter, a filter tree of that list as JSON, limits them.
	RefersTo string `bson:"refersTo,omitempty" json:"refersTo,omitempty"`
	Filter   string `bson:"filter,omitempty" json:"filter,omitempty"`
	// Columns are the columns of a table (PropRows), at most maxColumns,
	// each of a type of ColumnTypes; MaxRows bounds its rows. A column is
	// always active and shown, has no index and no default; Required means
	// every row has a value in it (never for yes/no: a row stores only yes).
	Columns []Property `bson:"columns,omitempty" json:"columns,omitempty"`
	MaxRows int        `bson:"maxRows,omitempty" json:"maxRows,omitempty"`
}

// Transition lists the values that From may change to.
type Transition struct {
	From string   `bson:"from" json:"from"`
	To   []string `bson:"to" json:"to"`
}

// StatusExtension adds values to a status field of YaWMS. Transitions
// between two values of YaWMS cannot be changed: they have no effect here.
type StatusExtension struct {
	Field       string        `bson:"field" json:"field"`
	Values      []StatusValue `bson:"values" json:"values"`
	Transitions []Transition  `bson:"transitions" json:"transitions"`
}

// IsIndividual reports whether coll is a collection created by an admin.
func IsIndividual(coll string) bool { return strings.HasPrefix(coll, IndividualPrefix) }

// FieldName returns the name under which the collection coll stores the own
// property name.
func FieldName(coll, name string) string {
	if IsIndividual(coll) {
		return name
	}
	return customFieldPrefix + name
}

// Units are the units of numbers that the browser converts to the user's
// (web/src/grid/prefs.ts). The screen offers the first of each kind: kg, m, l.
var Units = []string{"kg", "m", "l", "mg", "g", "t", "lb", "mm", "cm", "in", "yd", "ml", "m³", "gal", "ft³"}

// Limits of a definition; the schema of base.collection repeats them.
const (
	maxProperties  = 50 // with the 64 indexes a collection can have in mind
	maxOptions     = 200
	maxTitle       = 60
	maxDescription = 500
	maxDecimals    = 10
	maxColumns     = 10
	maxRowsLimit   = 100
	defaultMaxRows = 20
)

// textLimits are the default and the greatest maximum length per text type.
var textLimits = map[PropertyType]struct{ standard, max int }{
	PropText:     {100, 1000},
	PropLongText: {1000, 10000},
	PropLink:     {1000, 2000},
	PropMLText:   {100, 1000},
}

var (
	individualNameRE = regexp.MustCompile(`^ind\.[a-zA-Z][a-zA-Z0-9_-]{0,39}$`)
	// newIndividualRE: the name of a new individual collection is in lower
	// case; older ones may keep capitals.
	newIndividualRE = regexp.MustCompile(`^ind\.[a-z][a-z0-9_-]{0,39}$`)
	propertyNameRE  = regexp.MustCompile(`^[a-z][a-zA-Z0-9]{0,39}$`)
	optionValueRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,39}$`)
	iconRE          = regexp.MustCompile(`^[a-z0-9_]{1,50}$`)
	currencyRE      = regexp.MustCompile(`^[A-Z]{3}$`)
	decimalRE       = regexp.MustCompile(`^-?[0-9]{1,18}(\.[0-9]{1,10})?$`)
	dayRE           = regexp.MustCompile(datePattern)
)

const (
	codePattern = "^[A-Z0-9][A-Z0-9_.-]{0,31}$"
	datePattern = "^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])$"
)

// reservedNames cannot be property names: the fields every record has, and
// the words of the filter language (web/src/grid/filterexpr.ts). An
// individual collection may have a text property "name" (NameProperty).
var reservedNames = []string{
	"id", "code", "name", "createdat", "updatedat", "version",
	"and", "or", "not", "like", "in", "between", "is", "empty", "true", "false", "yes", "no", "null",
}

// Issue is one problem of a definition. Path leads to the setting, e.g.
// "properties.2.maxLength", or names a property that was removed:
// "removed.<name>".
type Issue struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	// Count is the number of records in the way (reason inUse, violated).
	Count int64 `json:"count,omitempty"`
}

// Reasons of an Issue.
const (
	IssueRequired     = "required"
	IssueInvalid      = "invalid"
	IssueTooLong      = "tooLong"
	IssueTooMany      = "tooMany"
	IssueDuplicate    = "duplicate"
	IssueReserved     = "reserved"
	IssueRange        = "outOfRange"   // a number outside its limits, or min > max
	IssueImmutable    = "immutable"    // cannot change after creation
	IssueWithRequired = "withRequired" // hidden or inactive, but required
	IssueNoIndex      = "withoutIndex" // unique, but without an index
	IssueNotUnique    = "notUnique"    // records share a value that is to be unique
	IssueSystem       = "system"       // a value or transition of YaWMS
	IssueInUse        = "inUse"        // records use what would go
	IssueViolated     = "violated"     // records do not fit the new limits
	IssueFilter       = "filter"       // a reference's filter is not valid (any more)
	IssueUnknown      = "unknown"      // no such collection or field
)

// DefinitionError lists what keeps a definition from being saved.
type DefinitionError struct{ Issues []Issue }

func (e *DefinitionError) Error() string {
	parts := make([]string, len(e.Issues))
	for i, x := range e.Issues {
		parts[i] = x.Path + ": " + x.Reason
	}
	return "invalid definition: " + strings.Join(parts, ", ")
}

// Rules returns the status rules of a status property.
func (p Property) Rules() StatusRules {
	r := StatusRules{Values: p.Options, Transitions: map[string][]string{}}
	for _, v := range p.Initial {
		if _, ok := r.Value(v); ok {
			r.Initial = append(r.Initial, v)
		}
	}
	if len(r.Initial) == 0 && len(r.Values) > 0 {
		r.Initial = []string{r.Values[0].Value}
	}
	r.addTransitions(p.Transitions, func(from, to StatusValue) bool { return true })
	return r
}

// addTransitions adds those of ts that are between known values and allowed.
func (r StatusRules) addTransitions(ts []Transition, allowed func(from, to StatusValue) bool) {
	for _, t := range ts {
		from, ok := r.Value(t.From)
		if !ok {
			continue
		}
		for _, x := range t.To {
			to, ok := r.Value(x)
			if ok && x != t.From && allowed(from, to) && !slices.Contains(r.Transitions[t.From], x) {
				r.Transitions[t.From] = append(r.Transitions[t.From], x)
			}
		}
	}
}

// extend returns the rules of a status field of YaWMS with the own values
// and transitions of ext.
func (r StatusRules) extend(ext StatusExtension) StatusRules {
	out := r.clone()
	for _, v := range ext.Values {
		if _, exists := out.Value(v.Value); exists {
			continue // the value of YaWMS wins
		}
		if like, ok := r.Value(v.BehavesLike); !ok || !like.System {
			continue
		}
		v.System = false
		out.Values = append(out.Values, v)
	}
	out.addTransitions(ext.Transitions, func(from, to StatusValue) bool { return !from.System || !to.System })
	return out
}

// schema returns the property's part of the validator; false if the
// definition makes no sense (it is then left out).
func (p Property) schema() (bson.D, bool) {
	text := func(min, max int) bson.D {
		if l := textLimits[p.Type]; max <= 0 {
			max = l.standard
		}
		d := bson.D{e("bsonType", "string")}
		if min > 0 {
			d = append(d, e("minLength", int32(min)))
		}
		return append(d, e("maxLength", int32(max)))
	}
	limits := func(d bson.D, value func(string) any) bson.D {
		if p.Min != "" {
			if v := value(p.Min); v != nil {
				d = append(d, e("minimum", v))
			}
		}
		if p.Max != "" {
			if v := value(p.Max); v != nil {
				d = append(d, e("maximum", v))
			}
		}
		return d
	}
	switch p.Type {
	case PropText, PropLongText, PropLink:
		return text(p.MinLength, p.MaxLength), true
	case PropMLText:
		t := text(max(p.MinLength, 1), p.MaxLength)
		return bson.D{e("bsonType", "array"), e("maxItems", int32(50)), e("items", bson.D{
			e("bsonType", "object"),
			e("required", bson.A{"lang", "text"}),
			e("additionalProperties", false),
			e("properties", bson.D{
				e("lang", bson.D{e("bsonType", "string"), e("pattern", LanguagePattern.String()), e("maxLength", int32(35))}),
				e("text", t),
			}),
		})}, true
	case PropRows:
		// Required columns are checked when a record is saved, like
		// required properties: the validator checks only the shape.
		cols := bson.D{}
		for _, c := range p.Columns {
			if s, ok := c.schema(); ok {
				cols = append(cols, e(c.Name, s))
			}
		}
		if len(cols) == 0 || p.MaxRows < 1 {
			return nil, false
		}
		return bson.D{e("bsonType", "array"), e("maxItems", int32(p.MaxRows)), e("items", bson.D{
			e("bsonType", "object"),
			e("additionalProperties", false),
			e("properties", cols),
		})}, true
	case PropInt:
		return limits(bson.D{e("bsonType", bson.A{"int", "long"})}, func(s string) any {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n
			}
			return nil
		}), true
	case PropNumber, PropCurrency:
		return limits(bson.D{e("bsonType", bson.A{"int", "long", "decimal"})}, func(s string) any {
			if d, err := bson.ParseDecimal128(s); err == nil {
				return d
			}
			return nil
		}), true
	case PropDate:
		return bson.D{e("bsonType", "string"), e("pattern", datePattern)}, true
	case PropDateTime:
		return bson.D{e("bsonType", "date")}, true
	case PropBool:
		return bson.D{e("bsonType", "bool")}, true
	case PropChoice, PropStatus:
		if len(p.Options) == 0 {
			return nil, false
		}
		return bson.D{e("enum", enumOf(p.Rules()))}, true
	case PropReference:
		return bson.D{e("bsonType", "string"), e("pattern", codePattern)}, p.RefersTo != ""
	case PropSelector:
		return bson.D{e("bsonType", "array"), e("uniqueItems", true),
			e("items", bson.D{e("bsonType", "string"), e("pattern", codePattern)})}, true
	}
	return nil, false
}

func enumOf(r StatusRules) bson.A {
	out := bson.A{}
	for _, k := range r.Keys() {
		out = append(out, k)
	}
	return out
}

// WorkflowRunsField is the field of every versioned document that holds the
// codes of the workflow runs its changes started (schema type workflowRuns).
const WorkflowRunsField = "workflowRuns"

// MaxWorkflowRuns bounds the runs a document names (maxItems of the type).
const MaxWorkflowRuns = 1000

// WorkflowRunsSchema returns the schema of WorkflowRunsField: the jsonSchema
// of the type workflowRuns (server/schema/types), which a test keeps equal.
func WorkflowRunsSchema() bson.D {
	return bson.D{
		e("bsonType", "array"),
		e("description", "Codes of the workflow runs (workflow.run) that changes of the document started, oldest first"),
		e("uniqueItems", true),
		e("maxItems", int32(MaxWorkflowRuns)),
		e("items", bson.D{e("bsonType", "string"), e("description", "Code of a workflow run"), e("pattern", codePattern)}),
	}
}

// individualSchema is the validator of an individual collection without its
// own properties.
func individualSchema() bson.D {
	str := func(k ...bson.E) bson.D { return append(bson.D{e("bsonType", "string")}, k...) }
	return bson.D{
		e("bsonType", "object"),
		e("required", bson.A{"_id", "code", "createdAt", "updatedAt", "version"}),
		e("additionalProperties", false),
		e("properties", bson.D{
			e("_id", bson.D{e("bsonType", "objectId")}),
			e("code", str(e("pattern", codePattern))),
			e(WorkflowRunsField, WorkflowRunsSchema()),
			e("createdAt", bson.D{e("bsonType", "date")}),
			e("updatedAt", bson.D{e("bsonType", "date")}),
			e("version", bson.D{e("bsonType", bson.A{"int", "long"}), e("minimum", int64(1))}),
		}),
	}
}

// The names of the indexes of own properties: ref_<field> of a reference,
// idx_<field> of another property, uniq_<field> if it is unique. Another
// name for each kind lets one replace the other: the new one is built, then
// the stale one dropped (dropStaleIndexes).
const (
	refIndexPrefix    = "ref_"
	indexPrefix       = "idx_"
	uniqueIndexPrefix = "uniq_"
)

// UniqueIndexName is the name of the unique index of the stored field.
func UniqueIndexName(field string) string { return uniqueIndexPrefix + field }

// Indexable reports whether a property of type t can have an index, and a
// unique one.
func Indexable(t PropertyType) (index, unique bool) {
	switch t {
	case PropLongText, PropMLText, PropRows:
		return false, false
	case PropBool, PropChoice, PropStatus, PropSelector:
		return true, false
	}
	return true, true
}

// index returns the index of the property stored as field; false if it has none.
func (p Property) index(field string) (mongo.IndexModel, bool) {
	keys := bson.D{e(field, 1)}
	switch {
	case p.Unique:
		return mongo.IndexModel{Keys: keys, Options: options.Index().SetName(UniqueIndexName(field)).SetUnique(true).
			SetPartialFilterExpression(bson.D{e(field, bson.D{e("$exists", true)})})}, true
	case p.Type.IsReference():
		return mongo.IndexModel{Keys: keys, Options: options.Index().SetName(refIndexPrefix + field)}, true
	case p.Index:
		return mongo.IndexModel{Keys: keys, Options: options.Index().SetName(indexPrefix + field)}, true
	}
	return mongo.IndexModel{}, false
}

// Customizable reports whether admins can add to the collection of YaWMS:
// configuration, master data and the locations, but not the collections
// that describe the system itself.
func Customizable(d Collection) bool {
	return (strings.HasPrefix(d.Name, "base.") || strings.HasPrefix(d.Name, "mas.") || strings.HasPrefix(d.Name, "top.")) && d.History && d.HistoryOf == "" &&
		!slices.Contains([]string{CollSchema, CollConfig, CollCustom}, d.Name)
}

// Customize returns the definitions of the schema files with the additions of
// docs. It never fails: what makes no sense in a document is left out, so
// YaWMS starts whatever is in there.
func Customize(files []Collection, docs []CustomCollection) []Collection {
	out := slices.Clone(files)
	seen := map[string]bool{}
	for _, d := range files {
		seen[strings.ToLower(d.Name)] = true
	}
	var history Collection // the template, taken from any history collection
	if i := slices.IndexFunc(files, func(d Collection) bool { return d.HistoryOf != "" }); i >= 0 {
		history = files[i]
	}
	for _, doc := range docs {
		if IsIndividual(doc.Collection) {
			if key := strings.ToLower(doc.Collection); !individualNameRE.MatchString(doc.Collection) || seen[key] {
				continue
			} else {
				seen[key] = true
			}
			d := Collection{
				Name: doc.Collection, Version: individualVersion, Schema: individualSchema(),
				Indexes: []mongo.IndexModel{{Keys: bson.D{e("code", 1)}, Options: options.Index().SetName("code_unique").SetUnique(true)}},
				History: doc.History, Versioned: true, Custom: true,
			}
			out = append(out, doc.extend(d))
			if doc.History {
				h := history
				h.Name, h.HistoryOf, h.FormerName, h.Custom = HistoryOf(d.Name), d.Name, "", true
				h.Upgrade = resumeHistory(d.Name)
				out = append(out, h)
			}
			continue
		}
		i := slices.IndexFunc(out, func(d Collection) bool { return d.Name == doc.Collection })
		if i >= 0 && Customizable(out[i]) && !out[i].Custom {
			out[i] = doc.extend(out[i])
		}
	}
	sortDefinitions(out)
	return out
}

// sortDefinitions orders for EnsureSchema: base.schema first, then by name.
func sortDefinitions(defs []Collection) {
	sort.SliceStable(defs, func(i, j int) bool {
		if defs[i].Name == CollSchema || defs[j].Name == CollSchema {
			return defs[i].Name == CollSchema && defs[j].Name != CollSchema
		}
		return defs[i].Name < defs[j].Name
	})
}

// extend returns d with the properties and status values of c.
func (c CustomCollection) extend(d Collection) Collection {
	copied, _ := expandTypes(d.Schema, nil, nil) // a deep copy: d is shared
	schema := copied.(bson.D)
	pi := slices.IndexFunc(schema, func(x bson.E) bool { return x.Key == "properties" })
	if pi < 0 {
		return d
	}
	props, _ := schema[pi].Value.(bson.D)
	statuses := make(map[string]StatusRules, len(d.Statuses))
	for f, r := range d.Statuses {
		statuses[f] = r
	}
	d.Indexes = slices.Clone(d.Indexes)

	for _, ext := range c.Statuses {
		rules, ok := statuses[ext.Field]
		if !ok {
			continue
		}
		rules = rules.extend(ext)
		statuses[ext.Field] = rules
		for i := range props {
			if prop, ok := props[i].Value.(bson.D); ok && props[i].Key == ext.Field {
				for j := range prop {
					if prop[j].Key == "enum" {
						prop[j].Value = enumOf(rules)
					}
				}
			}
		}
	}
	for _, p := range c.Properties {
		field := FieldName(c.Collection, p.Name)
		ps, ok := p.schema()
		if !ok || !propertyNameRE.MatchString(p.Name) || lookup(props, field) != nil {
			continue
		}
		props = append(props, e(field, ps))
		if p.Type == PropStatus {
			statuses[field] = p.Rules()
		}
		if ix, ok := p.index(field); ok {
			d.Indexes = append(d.Indexes, ix)
		}
	}
	schema[pi].Value = props
	d.Schema, d.Statuses, d.Custom = schema, statuses, true
	return d
}

// normalize trims texts, fills in defaults and drops the settings that the
// type of a property does not have.
func (c *CustomCollection) normalize() {
	trim := func(ss ...*string) {
		for _, s := range ss {
			*s = strings.TrimSpace(*s)
		}
	}
	trim(&c.Collection, &c.Title, &c.Description, &c.Icon)
	if !IsIndividual(c.Collection) {
		c.Title, c.Description, c.Icon, c.Active, c.History = "", "", "", true, true
	} else {
		c.Statuses = nil
		if c.Icon == "" {
			c.Icon = "table_rows"
		}
	}
	values := func(vs []StatusValue, system bool) []StatusValue {
		for i := range vs {
			trim(&vs[i].Value, &vs[i].Title)
			vs[i].System = false
			if !system {
				vs[i].BehavesLike = ""
			}
		}
		return vs
	}
	if c.Properties == nil {
		c.Properties = []Property{}
	}
	if c.Statuses == nil {
		c.Statuses = []StatusExtension{}
	}
	for i := range c.Statuses {
		x := &c.Statuses[i]
		x.Values = values(x.Values, true)
		if x.Values == nil {
			x.Values = []StatusValue{}
		}
		if x.Transitions == nil {
			x.Transitions = []Transition{}
		}
	}
	var property func(p Property, column bool) Property
	property = func(p Property, column bool) Property {
		trim(&p.Name, &p.Title, &p.Description, &p.Min, &p.Max, &p.Unit, &p.Currency, &p.Default)
		n := Property{Name: p.Name, Title: p.Title, Description: p.Description, Type: p.Type,
			Active: p.Active, Required: p.Required, Hidden: p.Hidden, Index: p.Index || p.Type.IsReference(), Unique: p.Unique}
		switch p.Type {
		case PropText, PropLongText, PropLink, PropMLText:
			n.MaxLength = p.MaxLength
			if n.MaxLength == 0 {
				n.MaxLength = textLimits[p.Type].standard
			}
			if p.Type != PropLink {
				n.MinLength = p.MinLength
			}
		case PropInt:
			n.Min, n.Max, n.Unit = p.Min, p.Max, p.Unit
		case PropNumber:
			n.Min, n.Max, n.Unit, n.Decimals = p.Min, p.Max, p.Unit, p.Decimals
		case PropCurrency:
			n.Min, n.Max, n.Currency = p.Min, p.Max, strings.ToUpper(p.Currency)
		case PropDate:
			n.Min, n.Max = p.Min, p.Max
		case PropBool:
			n.Default = p.Default
			if n.Default == "false" {
				n.Default = ""
			}
		case PropChoice:
			n.Options, n.Default = values(p.Options, false), p.Default
		case PropStatus:
			n.Options, n.Initial, n.Transitions = values(p.Options, false), p.Initial, p.Transitions
		case PropReference:
			n.RefersTo, n.Filter = p.RefersTo, p.Filter
		case PropRows:
			n.MaxRows = p.MaxRows
			if n.MaxRows == 0 {
				n.MaxRows = defaultMaxRows
			}
			if !column {
				for _, col := range p.Columns {
					n.Columns = append(n.Columns, property(col, true))
				}
			}
		}
		if column {
			n.Active, n.Hidden, n.Index, n.Unique, n.Default = true, false, false, false, ""
			if n.Type == PropBool {
				n.Required = false // not ticked: no value
			}
		}
		return n
	}
	for i := range c.Properties {
		c.Properties[i] = property(c.Properties[i], false)
	}
}

// check returns what is wrong with the (normalized) definition itself. base
// is the definition of a collection of YaWMS; old the document as it is.
func (c CustomCollection) check(base *Collection, old *CustomCollection) []Issue {
	var out []Issue
	add := func(path, reason string) { out = append(out, Issue{Path: path, Reason: reason}) }
	text := func(path, s string, required bool, max int) {
		if s == "" && required {
			add(path, IssueRequired)
		} else if len([]rune(s)) > max {
			add(path, IssueTooLong)
		}
	}
	switch {
	case old != nil && old.Collection != c.Collection:
		add("collection", IssueImmutable)
	case IsIndividual(c.Collection):
		if !individualNameRE.MatchString(c.Collection) || old == nil && !newIndividualRE.MatchString(c.Collection) {
			add("collection", IssueInvalid)
		}
		text("title", c.Title, true, maxTitle)
		text("description", c.Description, false, maxDescription)
		if !iconRE.MatchString(c.Icon) {
			add("icon", IssueInvalid)
		}
	case base == nil || !Customizable(*base):
		add("collection", IssueUnknown)
		return out
	}

	// Status fields of YaWMS.
	fields := map[string]bool{}
	for i, x := range c.Statuses {
		path := fmt.Sprintf("statuses.%d", i)
		rules, ok := base.Statuses[x.Field]
		if !ok || fields[x.Field] {
			add(path+".field", IssueUnknown)
			continue
		}
		fields[x.Field] = true
		out = append(out, checkValues(path+".values", x.Values, rules.Values)...)
		for j, v := range x.Values {
			if like, ok := rules.Value(v.BehavesLike); !ok || !like.System {
				add(fmt.Sprintf("%s.values.%d.behavesLike", path, j), IssueRequired)
			}
		}
		all := append(slices.Clone(rules.Values), x.Values...)
		out = append(out, checkTransitions(path+".transitions", x.Transitions, all)...)
	}

	// Properties.
	if len(c.Properties) > maxProperties {
		add("properties", IssueTooMany)
	}
	names, titles := map[string]bool{}, map[string]bool{}
	for i, p := range c.Properties {
		path := fmt.Sprintf("properties.%d.", i)
		lower := strings.ToLower(p.Name)
		switch {
		case p.Name == "":
			add(path+"name", IssueRequired)
		case !propertyNameRE.MatchString(p.Name):
			add(path+"name", IssueInvalid)
		case p.Name == NameProperty().Name && IsIndividual(c.Collection):
			if p.Type != PropText {
				add(path+"type", IssueInvalid) // lists and references show it as the record's name
			}
		case slices.Contains(reservedNames, lower):
			add(path+"name", IssueReserved)
		case names[lower]:
			add(path+"name", IssueDuplicate)
		}
		names[lower] = true
		text(path+"title", p.Title, true, maxTitle)
		if t := strings.ToLower(p.Title); t != "" && titles[t] {
			add(path+"title", IssueDuplicate)
		} else {
			titles[t] = true
		}
		text(path+"description", p.Description, false, maxDescription)
		was := old.property(p.Name)
		if was != nil && was.Type != p.Type {
			add(path+"type", IssueImmutable)
		} else if was != nil && was.RefersTo != p.RefersTo {
			add(path+"refersTo", IssueImmutable)
		}
		// The values are stored in the unit, so it stays; a new one is one YaWMS converts.
		if was != nil && was.Type == p.Type && was.Unit != p.Unit {
			add(path+"unit", IssueImmutable)
		} else if (was == nil || was.Unit != p.Unit) && p.Unit != "" && !slices.Contains(Units, p.Unit) {
			add(path+"unit", IssueInvalid)
		}
		// A required property is shown and in use.
		if p.Required && p.Hidden {
			add(path+"hidden", IssueWithRequired)
		}
		if p.Required && !p.Active {
			add(path+"active", IssueWithRequired)
		}
		index, unique := Indexable(p.Type)
		switch {
		case p.Index && !index:
			add(path+"index", IssueInvalid)
		case p.Unique && !unique:
			add(path+"unique", IssueInvalid)
		case p.Unique && !p.Index:
			add(path+"unique", IssueNoIndex)
		}
		out = append(out, p.checkSettings(path)...)
		if p.Type == PropRows {
			out = append(out, p.checkColumns(path, was)...)
		}
	}
	return out
}

// checkColumns checks the columns of the table p (path "properties.<i>."):
// names and titles, their types and settings, and that the type and unit
// of a column that was saved (in was) stay.
func (p Property) checkColumns(path string, was *Property) []Issue {
	var out []Issue
	add := func(field, reason string) { out = append(out, Issue{Path: path + field, Reason: reason}) }
	names, titles := map[string]bool{}, map[string]bool{}
	for j, c := range p.Columns {
		at := fmt.Sprintf("columns.%d.", j)
		lower := strings.ToLower(c.Name)
		switch {
		case c.Name == "":
			add(at+"name", IssueRequired)
		case !propertyNameRE.MatchString(c.Name):
			add(at+"name", IssueInvalid)
		case names[lower]:
			add(at+"name", IssueDuplicate)
		}
		names[lower] = true
		switch t := strings.ToLower(c.Title); {
		case c.Title == "":
			add(at+"title", IssueRequired)
		case len([]rune(c.Title)) > maxTitle:
			add(at+"title", IssueTooLong)
		case titles[t]:
			add(at+"title", IssueDuplicate)
		}
		titles[strings.ToLower(c.Title)] = true
		if len([]rune(c.Description)) > maxDescription {
			add(at+"description", IssueTooLong)
		}
		if !slices.Contains(ColumnTypes, c.Type) {
			add(at+"type", IssueInvalid)
			continue
		}
		var old *Property
		if was != nil {
			if k := slices.IndexFunc(was.Columns, func(x Property) bool { return x.Name == c.Name }); k >= 0 {
				old = &was.Columns[k]
			}
		}
		if old != nil && old.Type != c.Type {
			add(at+"type", IssueImmutable)
		}
		if old != nil && old.Type == c.Type && old.Unit != c.Unit {
			add(at+"unit", IssueImmutable)
		} else if (old == nil || old.Unit != c.Unit) && c.Unit != "" && !slices.Contains(Units, c.Unit) {
			add(at+"unit", IssueInvalid)
		}
		out = append(out, c.checkSettings(path+at)...)
	}
	return out
}

func (c *CustomCollection) property(name string) *Property {
	if c == nil {
		return nil
	}
	for i := range c.Properties {
		if c.Properties[i].Name == name {
			return &c.Properties[i]
		}
	}
	return nil
}

// checkSettings checks what belongs to the property's type.
func (p Property) checkSettings(path string) []Issue {
	var out []Issue
	add := func(field, reason string) { out = append(out, Issue{Path: path + field, Reason: reason}) }
	switch p.Type {
	case PropText, PropLongText, PropLink, PropMLText:
		if p.MaxLength < 1 || p.MaxLength > textLimits[p.Type].max {
			add("maxLength", IssueRange)
		} else if p.MinLength < 0 || p.MinLength > p.MaxLength {
			add("minLength", IssueRange)
		}
	case PropInt, PropNumber, PropCurrency:
		lo, okLo := parseLimit(p.Min, p.Type == PropInt)
		hi, okHi := parseLimit(p.Max, p.Type == PropInt)
		if !okLo {
			add("min", IssueInvalid)
		}
		if !okHi {
			add("max", IssueInvalid)
		}
		if lo != nil && hi != nil && lo.Cmp(hi) > 0 {
			add("max", IssueRange)
		}
		if p.Decimals != nil && (*p.Decimals < 0 || *p.Decimals > maxDecimals) {
			add("decimals", IssueRange)
		}
		if len([]rune(p.Unit)) > 20 {
			add("unit", IssueTooLong)
		}
		if p.Type == PropCurrency && !currencyRE.MatchString(p.Currency) {
			add("currency", IssueRequired)
		}
	case PropDate:
		if p.Min != "" && !dayRE.MatchString(p.Min) {
			add("min", IssueInvalid)
		}
		if p.Max != "" && !dayRE.MatchString(p.Max) {
			add("max", IssueInvalid)
		} else if p.Min != "" && p.Max != "" && p.Min > p.Max {
			add("max", IssueRange)
		}
	case PropBool:
		if p.Default != "" && p.Default != "true" {
			add("default", IssueInvalid)
		}
	case PropChoice, PropStatus:
		if len(p.Options) == 0 {
			add("options", IssueRequired)
		}
		out = append(out, checkValues(path+"options", p.Options, nil)...)
		r := StatusRules{Values: p.Options}
		usable := func(v string) bool { x, ok := r.Value(v); return ok && !x.Inactive }
		if p.Default != "" && !usable(p.Default) {
			add("default", IssueInvalid)
		}
		if p.Type == PropStatus {
			if len(p.Initial) == 0 {
				add("initial", IssueRequired)
			}
			for i, v := range p.Initial {
				if !usable(v) || slices.Contains(p.Initial[:i], v) {
					add("initial", IssueInvalid)
					break
				}
			}
			out = append(out, checkTransitions(path+"transitions", p.Transitions, p.Options)...)
		}
	case PropReference:
		if p.RefersTo == "" {
			add("refersTo", IssueRequired)
		}
		if len(p.Filter) > 10000 {
			add("filter", IssueTooLong)
		}
	case PropRows:
		if p.MaxRows < 1 || p.MaxRows > maxRowsLimit {
			add("maxRows", IssueRange)
		}
		switch {
		case len(p.Columns) == 0:
			add("columns", IssueRequired)
		case len(p.Columns) > maxColumns:
			add("columns", IssueTooMany)
		}
	case PropDateTime, PropSelector:
	default:
		add("type", IssueInvalid)
	}
	return out
}

// checkValues checks own values; system are those of YaWMS beside them.
func checkValues(path string, values, system []StatusValue) []Issue {
	var out []Issue
	if len(values) > maxOptions {
		out = append(out, Issue{Path: path, Reason: IssueTooMany})
	}
	keys, titles := map[string]bool{}, map[string]bool{}
	for _, v := range system {
		keys[v.Value], titles[strings.ToLower(v.Title)] = true, true
	}
	for i, v := range values {
		at := func(field, reason string) {
			out = append(out, Issue{Path: fmt.Sprintf("%s.%d.%s", path, i, field), Reason: reason})
		}
		title := strings.ToLower(v.Title)
		switch {
		case v.Value == "":
			at("value", IssueRequired)
		case !optionValueRE.MatchString(v.Value):
			at("value", IssueInvalid)
		case keys[v.Value]:
			at("value", IssueDuplicate)
		}
		switch {
		case v.Title == "":
			at("title", IssueRequired)
		case len([]rune(v.Title)) > maxTitle:
			at("title", IssueTooLong)
		case titles[title]:
			at("title", IssueDuplicate)
		}
		keys[v.Value], titles[title] = true, true
	}
	return out
}

// checkTransitions refuses unknown values, repetitions, and transitions
// between two values of YaWMS.
func checkTransitions(path string, ts []Transition, values []StatusValue) []Issue {
	r := StatusRules{Values: values}
	seen := map[string]bool{}
	for i, t := range ts {
		at := fmt.Sprintf("%s.%d", path, i)
		from, ok := r.Value(t.From)
		if !ok || seen[t.From] {
			return []Issue{{Path: at, Reason: IssueInvalid}}
		}
		seen[t.From] = true
		for j, x := range t.To {
			to, ok := r.Value(x)
			switch {
			case !ok || x == t.From || slices.Contains(t.To[:j], x):
				return []Issue{{Path: at, Reason: IssueInvalid}}
			case from.System && to.System:
				return []Issue{{Path: at, Reason: IssueSystem}}
			}
		}
	}
	return nil
}

// parseLimit reads a minimum or maximum; nil, true for "".
func parseLimit(s string, whole bool) (*big.Rat, bool) {
	if s == "" {
		return nil, true
	}
	if !decimalRE.MatchString(s) || whole && strings.Contains(s, ".") {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

// NameProperty is the property "name" that a new individual collection
// starts with: lists and references show it beside the code. It can be
// changed and removed like any other.
func NameProperty() Property {
	return Property{Name: "name", Title: "Name", Type: PropText, Active: true, MaxLength: 100}
}

// formerName is the name of the individual collections from before
// base.collection v2, which every record had to have.
func formerName() Property {
	p := NameProperty()
	p.Required, p.MinLength = true, 1
	return p
}

// LoadCustom reads the documents of base.collection. Until Dad has raised it
// to v2 (upgradeCustom), individual collections get their former name as a
// property in front, as the upgrade will store it.
func LoadCustom(ctx context.Context, db *mongo.Database) ([]CustomCollection, error) {
	var docs []CustomCollection
	if err := findAll(ctx, db, CollCustom, bson.D{}, options.Find().SetSort(bson.D{e("collection", 1)}), &docs); err != nil {
		return nil, err
	}
	// A collection that was renamed keeps its additions (until the upgrade
	// of base.collection renames them there too).
	for i := range docs {
		docs[i].Collection = CurrentList(docs[i].Collection)
	}
	versions, err := schemaVersions(ctx, db)
	if err != nil {
		return nil, err
	}
	if versions[CollCustom] < 2 {
		for i := range docs {
			if d := &docs[i]; IsIndividual(d.Collection) && d.property(NameProperty().Name) == nil {
				d.Properties = append([]Property{formerName()}, d.Properties...)
			}
		}
	}
	return docs, nil
}

// upgradeCustom v2: the name of individual collections becomes a property
// (NameProperty), required as it was.
func upgradeCustom(ctx context.Context, s *Store, from int) error {
	if from >= 2 {
		return nil
	}
	var docs []CustomCollection
	if err := findAll(ctx, s.db, CollCustom, bson.D{}, options.Find(), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		if !IsIndividual(d.Collection) || d.property(NameProperty().Name) != nil {
			continue
		}
		props := append([]Property{formerName()}, d.Properties...)
		if _, err := s.UpdateVersioned(ctx, CollCustom, d.ID, d.Version, bson.D{e("properties", props)}, ActorDad); err != nil {
			return fmt.Errorf("%s: %w", d.Collection, err)
		}
	}
	return nil
}
