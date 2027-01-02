// Package list is the server side of the generic object list (the web
// front end's <yawms-grid>, docs/TECH_STACK.md §5.3): which collections can
// be listed, with which fields, and how a list request (filter, quick
// search, sort, grouping, paging, aggregates) becomes a MongoDB aggregation.
//
// A list is defined in Go (registry.go), not by the client: the client can
// only name fields and operators that the definition allows, and arbitrary
// MongoDB queries are never passed through (docs/TECH_STACK.md §4).
//
// The package is split into pure parts, tested without a database
// (filter.go, query.go, save.go, encode.go), and the parts that run them on
// MongoDB (engine.go).
package list

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// FieldType says how a field is stored, shown, filtered and edited.
type FieldType string

const (
	// TypeCode is a business key: uppercase, e.g. FORKLIFT.
	TypeCode FieldType = "code"
	// TypeString is a short single-line text.
	TypeString FieldType = "string"
	// TypeText is a long, possibly multi-line text; not groupable.
	TypeText FieldType = "text"
	// TypeNumber is int, long or decimal (never double, docs/DATA_MODEL.md §1).
	TypeNumber FieldType = "number"
	// TypeInt is int or long.
	TypeInt      FieldType = "int"
	TypeBool     FieldType = "bool"
	TypeDateTime FieldType = "datetime"
	// TypeDate is a calendar day, stored as text "YYYY-MM-DD": no time zone.
	TypeDate FieldType = "date"
	// TypeChoice is one of a fixed set of values (Options). A status field
	// is a choice whose value may only change along Transitions.
	TypeChoice FieldType = "choice"
	// TypeCodes is a list of keys, e.g. the role codes of a user. Each value
	// matches Pattern and MaxLength; with RefersTo each names a document of
	// that list, with Options they are offered (Pattern still decides), and
	// with All the list may be ["*"] instead: all, also those added later.
	// Never "empty": no values is []. In a filter, eq means "contains", ne
	// "does not contain", in "contains one of", notIn "contains none of",
	// like "a value is like"; empty: no values. Not groupable.
	TypeCodes FieldType = "codes"
	// TypeRows is a small table: a list of rows, each an object of the
	// sub-fields (Fields), e.g. the other IDs of an item. Rows whose
	// sub-fields are all empty are dropped. In a filter, like matches a row
	// with a text sub-field like the value; empty: no rows. Not groupable.
	TypeRows FieldType = "rows"
	// TypeMLText is a Multi Language Text (schema type mltext): rows of a
	// language (sub-field lang, a code of base.language) and the text in it
	// (sub-field text), each language once. A list sorts it by the text in
	// the request's language; the filter and the quick search look in all
	// languages. Not groupable.
	TypeMLText FieldType = "mltext"
	// TypeCondition is a condition of a plausibility rule (rules.go): a
	// filter tree as JSON text, of the list that the field ConditionOf names.
	// Not filterable, not groupable.
	TypeCondition FieldType = "condition"
)

// Names of the sub-fields of a Multi Language Text.
const (
	MLTextLang = "lang"
	MLTextText = "text"
)

// isTable reports whether a field of type t holds rows (TypeRows, TypeMLText).
func isTable(t FieldType) bool { return t == TypeRows || t == TypeMLText }

// Filter operators (filter.go).
const (
	OpEq       = "eq"
	OpNe       = "ne"
	OpLike     = "like"
	OpNotLike  = "notLike"
	OpGt       = "gt"
	OpGe       = "ge"
	OpLt       = "lt"
	OpLe       = "le"
	OpBetween  = "between"
	OpIn       = "in"
	OpNotIn    = "notIn"
	OpEmpty    = "empty"
	OpNotEmpty = "notEmpty"
)

// opsByType are the operators a field of each type allows, in the order the
// client offers them.
var opsByType = map[FieldType][]string{
	TypeCode:     {OpEq, OpNe, OpLike, OpNotLike, OpIn, OpNotIn, OpGt, OpGe, OpLt, OpLe, OpBetween, OpEmpty, OpNotEmpty},
	TypeString:   {OpLike, OpNotLike, OpEq, OpNe, OpIn, OpNotIn, OpGt, OpGe, OpLt, OpLe, OpBetween, OpEmpty, OpNotEmpty},
	TypeText:     {OpLike, OpNotLike, OpEq, OpNe, OpEmpty, OpNotEmpty},
	TypeNumber:   {OpEq, OpNe, OpGt, OpGe, OpLt, OpLe, OpBetween, OpIn, OpNotIn, OpEmpty, OpNotEmpty},
	TypeInt:      {OpEq, OpNe, OpGt, OpGe, OpLt, OpLe, OpBetween, OpIn, OpNotIn, OpEmpty, OpNotEmpty},
	TypeBool:     {OpEq, OpNe},
	TypeDateTime: {OpEq, OpNe, OpGt, OpGe, OpLt, OpLe, OpBetween, OpEmpty, OpNotEmpty},
	TypeDate:     {OpEq, OpNe, OpGt, OpGe, OpLt, OpLe, OpBetween, OpIn, OpNotIn, OpEmpty, OpNotEmpty},
	TypeChoice:   {OpEq, OpNe, OpIn, OpNotIn, OpEmpty, OpNotEmpty},
	TypeCodes:    {OpEq, OpNe, OpIn, OpNotIn, OpLike, OpNotLike, OpEmpty, OpNotEmpty},
	TypeRows:     {OpLike, OpNotLike, OpEmpty, OpNotEmpty},
	TypeMLText:   {OpLike, OpNotLike, OpEmpty, OpNotEmpty},
	TypeCondition: {},
}

// Field is one field of a listed collection: a column of the grid, a
// condition field of the filter, and a field of the detail form.
type Field struct {
	// Name is the field in the MongoDB document, also its name in the API.
	Name  string    `json:"name"`
	Title string    `json:"title"`
	Type  FieldType `json:"type"`
	// Unit is shown after numbers, e.g. "kg".
	Unit string `json:"unit,omitempty"`
	// Hidden fields are not shown as columns until the user adds them.
	Hidden bool `json:"hidden,omitempty"`
	// DetailOnly fields are long texts that only the detail panel shows: the
	// rows of a query come without them (a page of them could be too much for
	// one MongoDB document), a single row (Engine.Row) with them. They can be
	// filtered by, but not sorted, grouped or aggregated.
	DetailOnly bool `json:"detailOnly,omitempty"`
	// Mono: the text is technical (JSON, a stack trace): shown in a
	// monospaced font, with its line breaks.
	Mono bool `json:"mono,omitempty"`
	// ReadOnly fields are managed by the store (createdAt, version …) and
	// never written through the list.
	ReadOnly bool `json:"readOnly,omitempty"`
	// Immutable fields are set when a document is created and never changed
	// afterwards, e.g. a code that other documents refer to.
	Immutable bool `json:"immutable,omitempty"`
	Required  bool `json:"required,omitempty"`
	// Pattern, MinLength and MaxLength (in characters) check text values;
	// Positive requires a number > 0. They repeat the collection's
	// $jsonSchema, so the user gets the error at the field (a test keeps
	// them in step).
	Pattern   string `json:"pattern,omitempty"`
	MinLength int    `json:"minLength,omitempty"`
	MaxLength int    `json:"maxLength,omitempty"`
	Positive  bool   `json:"positive,omitempty"`
	// Min and Max limit numbers (decimal text) and dates ("YYYY-MM-DD"),
	// Decimals the decimals of a number (nil: any).
	Min      string `json:"min,omitempty"`
	Max      string `json:"max,omitempty"`
	Decimals *int   `json:"decimals,omitempty"`
	// Currency: the number is an amount in this currency (ISO 4217).
	Currency string `json:"currency,omitempty"`
	// Link: the text is a web address, http or https.
	Link bool `json:"link,omitempty"`
	// Lowercase: a text, or each value of a codes field, is stored in lower
	// case (usernames, language codes); the client lowers what is typed.
	Lowercase bool `json:"lowercase,omitempty"`
	// All: a codes field may be ["*"], meaning all.
	All bool `json:"all,omitempty"`
	// Group is the part of the document the field belongs to, e.g.
	// "Address": the detail form shows it as a heading over its fields.
	Group string `json:"group,omitempty"`
	// Right is a detailed right (auth.Menu) that is enough to change the
	// field, e.g. write.access; write includes it. Without one, changing
	// the field needs write. The client sees the field read-only where the
	// role may not change it.
	Right string `json:"-"`
	// check is a further check of a text value: a reason, or "".
	check func(string) string
	// Default is the value of a new document's field, e.g. active: true.
	Default any `json:"default,omitempty"`
	// Description is a short help text for the detail form, under the
	// input while editing; also the tooltip where there is no Tip.
	Description string `json:"description,omitempty"`
	// Tip is the tooltip of the column title and of the label in the
	// detail panel: what the field means (tips.go).
	Tip string `json:"tip,omitempty"`
	// RefersTo is the list whose documents the field names by their Key,
	// e.g. a device's deviceType names a base.devicetype. A save is refused
	// when no such document exists (ReasonNoReference). The list referred
	// to has a Reference back, so the document is not deleted while in use.
	RefersTo string `json:"refersTo,omitempty"`
	// targetFilter limits the documents a RefersTo field may name; nil: all.
	targetFilter bson.D
	// Options are the values of a choice, in order; of a codes field, the
	// values offered.
	Options []store.StatusValue `json:"options,omitempty"`
	// Initial and Transitions are set for status fields: the values a new
	// document may have, and the values each value may change to. The store
	// enforces them (store.StatusRules).
	Initial     []string            `json:"initial,omitempty"`
	Transitions map[string][]string `json:"transitions,omitempty"`
	// Fields are the sub-fields of the rows of a TypeRows or TypeMLText
	// field (code, string, int or number; Name is the key in the row). The
	// client gets them in MetaField.Fields.
	Fields []Field `json:"-"`
	// MaxRows bounds the rows of a TypeRows or TypeMLText field.
	MaxRows int `json:"maxRows,omitempty"`
	// Join is put between the values of a row where the rows are shown as
	// text, e.g. ":" (MPN:A-100) or " × " (600 × 400 × 300).
	Join string `json:"join,omitempty"`
	// ShownIf names a bool field: the field is used only while that one is
	// true. The form hides it otherwise, and a save removes its value then
	// (Engine.Save). With ShownFor it names a choice field instead: the
	// field is used only while that one has one of these values (e.g. the
	// properties to set only for steps of type systemAction).
	ShownIf  string   `json:"shownIf,omitempty"`
	ShownFor []string `json:"shownFor,omitempty"`
	// Excludes names bool fields that cannot be true while this bool field
	// is: at most one of them is (both ways). The form disables the others
	// while one is ticked; a save that has two refuses them (Engine.verify).
	Excludes []string `json:"excludes,omitempty"`
	// CurrencyOf names a reference field to base.company: the number is an
	// amount in that company's currency (base.company currency), which every
	// row carries under CurrencyKey(CurrencyOf). Without a sum or average:
	// the rows may have different currencies.
	CurrencyOf string `json:"currencyOf,omitempty"`
	// ConditionOf names the field whose value is the list a TypeCondition
	// field is a condition of (base.rule collection).
	ConditionOf string `json:"conditionOf,omitempty"`
	// FieldOf names the field whose value is the list this field names a
	// property of (base.workflowtrigger field): one that can be changed. In
	// a table it is a field of the record, not of the row.
	FieldOf string `json:"fieldOf,omitempty"`
	// ValueFor names the sub-field of the same row whose value is a property
	// (a FieldOf field): this sub-field is a value of that property, as text
	// (base.workflowstep set.value).
	ValueFor string `json:"valueFor,omitempty"`
	// NumberRange names the number range (base.numberrange) whose numbers
	// the field holds, e.g. the code of a workflow run: the client shows a
	// UUID of 32 hex digits with its dashes, and a filter value typed with
	// them is taken without (store.StoredUUID).
	NumberRange string `json:"numberRange,omitempty"`
	// catalogOptions: the Options of a choice come from the catalog, not the
	// schema (e.g. the lists of base.rule collection), so the schema has no enum.
	catalogOptions bool
}

// CurrencyKey is the key of a row under which the currency of the company
// named by the reference field ref comes (Field.CurrencyOf), e.g.
// "company@currency".
func CurrencyKey(ref string) string { return ref + "@currency" }

// textFields are the sub-fields of a table that hold texts: the like filter
// and the quick search look in them.
func (f *Field) textFields() []*Field {
	var out []*Field
	for i := range f.Fields {
		if sf := &f.Fields[i]; isText(sf.Type) && (f.Type != TypeMLText || sf.Name == MLTextText) {
			out = append(out, sf)
		}
	}
	return out
}

// subField returns the sub-field name of a table field.
func (f *Field) subField(name string) (*Field, bool) {
	for i := range f.Fields {
		if f.Fields[i].Name == name {
			return &f.Fields[i], true
		}
	}
	return nil, false
}

// IsStatus reports whether the field is a status field.
func (f *Field) IsStatus() bool { return f.Type == TypeChoice && len(f.Initial) > 0 }

// setStatus makes f a status field with the given rules.
func (f *Field) setStatus(r store.StatusRules) {
	f.Type, f.Options, f.Initial, f.Transitions = TypeChoice, r.Values, r.Initial, r.Transitions
	f.Required, f.Default = true, r.Initial[0]
}

func (f *Field) option(v string) (store.StatusValue, bool) {
	return store.StatusRules{Values: f.Options}.Value(v)
}

// Ops returns the filter operators the field allows: of a table without
// texts (measures) only empty and not empty.
func (f *Field) Ops() []string {
	if f.Type == TypeRows && len(f.textFields()) == 0 {
		return []string{OpEmpty, OpNotEmpty}
	}
	return opsByType[f.Type]
}

// Groupable reports whether the list can be grouped by the field.
func (f *Field) Groupable() bool {
	return !f.DetailOnly && f.Type != TypeText && f.Type != TypeCodes && f.Type != TypeCondition && !isTable(f.Type)
}

// summable reports whether the field's aggregates include a sum: numbers,
// but not amounts in the currencies of their records.
func (f *Field) summable() bool {
	return (f.Type == TypeNumber || f.Type == TypeInt) && f.CurrencyOf == ""
}

func (f *Field) allows(op string) bool { return slices.Contains(f.Ops(), op) }

// Sort is one sort key.
type Sort struct {
	Field string `json:"field"`
	Desc  bool   `json:"desc,omitempty"`
}

// List defines a listable collection.
type List struct {
	// ID is the menu point the list belongs to (server/internal/auth/menu.go),
	// also the permission resource: reading the list needs read on it,
	// saving write, deleting delete, its history and past states history.
	ID         string
	Collection string
	Title      string
	Fields     []Field
	// Key is the field that names a document (its code); Label a second,
	// descriptive one (its name). The detail panel shows "Key · Label".
	Key, Label string
	// KeyFields are the fields that name a document together, where Key
	// alone does not, e.g. the SKU and the HU type of an item HU type; the
	// company (CompanyField) is not one of them. Empty: Key alone.
	KeyFields []string
	// DefaultSort applies when the request names no sort.
	DefaultSort []Sort
	// Search are the fields the quick search looks in.
	Search []string
	// Unique are fields with a unique index: a duplicate-key error on save
	// is reported on the first of them that the document has.
	Unique []string
	// References are the places that refer to a document by its Key: a
	// document still referred to cannot be deleted.
	References []Reference
	// History: changes are kept. Without, there are no past states to ask for.
	History bool
	// Derived: stages compute (some of) the fields. Such a list is read-only;
	// its documents are changed elsewhere.
	Derived bool
	// NoNotes: its records take no comments and documents.
	NoNotes bool
	// ReadOnly: YaWMS writes the documents (the workflow runs); the list
	// shows them, but nothing is created, changed or deleted through it.
	ReadOnly bool
	// NoCreate: YaWMS creates the documents (the location groups); they can
	// be changed through the list, but not created.
	NoCreate bool
	// Opens: opening a row opens the record it names instead (My tasks: the
	// object of the run).
	Opens *Opens
	// scope limits the records ctx may see beyond the companies (scope.go).
	scope *rowScope
	// Locks keep documents from being changed or deleted through the list.
	Locks []Lock
	// Actions are what can be done with one document besides changing and
	// deleting it, e.g. setting a user's password.
	Actions []Action
	// Omitted are properties of the collection that the list never shows
	// or writes, e.g. a user's password hash (TestListsMatchSchema).
	Omitted []string
	// onCreate adds to a new document what the list does not ask for, e.g.
	// a temporary password; secret is shown once to who created it.
	onCreate func() (set bson.D, secret string, err error)
	// onSave adds to the changes ch of a save (create: of a new document)
	// what follows from them, e.g. that a value is no longer calculated.
	onSave func(ch Changes, create bool) Changes
	// inherit adds to a new document (set) values of the records it names,
	// e.g. the warehouse of a ranking from its definition.
	inherit func(ctx context.Context, db *mongo.Database, set bson.D) (bson.D, error)
	// CompanyField names the field (a code of base.company) of the company
	// a record belongs to: the session sees only the records of its
	// companies, and the chosen company presets the filter (scope.go).
	// Lists without one may get it from a property (catalog.go).
	CompanyField string
	// WarehouseField names the field (a code of base.warehouse) of the
	// warehouse a record belongs to: the session sees only the records of the
	// warehouse it works in, or of the user's with "All" (scope.go). Set by
	// the catalog: the one such field of the list, if it has exactly one.
	WarehouseField string
	// guard may refuse a change (set) or, with deleting, the delete of the
	// document id, after the locks are checked: e.g. of the last
	// administrator (users.go).
	guard func(ctx context.Context, db *mongo.Database, id bson.ObjectID, set bson.D, deleting bool) error
	// verify checks a record as it would be after a save (state: the
	// current row with the changes; id is zero for a new record), e.g.
	// fields against each other: reasons by field, none if it is fine. Like
	// the reference checks it runs before the write, not in its transaction.
	verify func(ctx context.Context, db *mongo.Database, id bson.ObjectID, state Row) (map[string]string, error)
	// stages run before the filter; they may add documents.
	stages bson.A
	// verifyIn is verify with the catalog, for checks against other lists
	// (base.rule: its conditions against the list they are for).
	verifyIn func(c *Catalog, state Row) map[string]string
	// verifyWith is verify with the engine, for checks against other
	// records and other lists at once (base.workflowstep: the steps of its
	// workflow).
	verifyWith func(ctx context.Context, en *Engine, id bson.ObjectID, state Row) (map[string]string, error)
}

// Lock keeps the documents whose Field has one of Values from being changed
// (unless DeleteOnly) or deleted through the list, e.g. the ADMIN role.
type Lock struct {
	Field  string `json:"field"`
	Values []any  `json:"values"`
	// DeleteOnly: such documents can still be changed.
	DeleteOnly bool `json:"deleteOnly,omitempty"`
}

// Action is something that can be done with one document of a list, such as
// setting a user's password. It may give a secret, shown once.
type Action struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Icon  string `json:"icon"`
	// Confirm is asked before the action runs; %s is the document's name.
	Confirm string `json:"confirm,omitempty"`
	// Dialog names the dialog of the web front end that asks for the
	// action's parameters, with the data that prepare gives for the document.
	Dialog string `json:"dialog,omitempty"`
	// Multi: the list runs it on each of the selected documents, one after
	// the other, and reports how many it changed. Not with a Dialog.
	Multi bool `json:"multi,omitempty"`
	// Reports: the text that run gives is a report of what it did, shown in
	// the message bar (the answer's report), never a secret.
	Reports bool `json:"reports,omitempty"`
	// Right is the right it needs, e.g. write.password: on the list, or on
	// the menu point RightOn.
	Right   string `json:"-"`
	RightOn string `json:"-"`
	// leaves: the document may leave the list with the action (an approved
	// task leaves My tasks); the answer then has no row.
	leaves bool
	// prepare gives the data of the dialog for the document row.
	prepare func(ctx context.Context, en *Engine, row Row) (any, error)
	// run runs the action on the document id, at version, with the dialog's
	// params (none without a dialog).
	run func(ctx context.Context, en *Engine, id bson.ObjectID, version int64, params json.RawMessage, actor string) (secret string, err error)
}

// Resource is the menu point the action's right is on: RightOn, else the
// list's, list.
func (a *Action) Resource(list string) string {
	if a.RightOn != "" {
		return a.RightOn
	}
	return list
}

// Action returns the action with the given name.
func (l *List) Action(name string) (*Action, bool) {
	for i := range l.Actions {
		if l.Actions[i].Name == name {
			return &l.Actions[i], true
		}
	}
	return nil, false
}

// Reference is a field of another collection that holds the Key of this
// list's documents (a single value or an array of them).
type Reference struct {
	Collection string
	Field      string
	// Title names the referring documents for the user, e.g. "Devices".
	Title string
	// List is the list of the referring collection, if it has one: the
	// detail panel then shows the referring documents (Meta.Related).
	List string
	// With are further fields of the referring documents, each equal to a
	// field of this list's document (referring field → field here), for
	// keys that are unique only together, e.g. the company of an SKU.
	With map[string]string
	// Siblings: the referring documents are the others of the same list
	// with the same value of Field (and of the With fields), not those whose
	// Field is this one's key: e.g. the items of a family. Such documents do
	// not depend on each other: they do not keep one from being deleted,
	// and do not advance each other's workflow runs.
	Siblings bool
}

// match is the filter of the documents that refer by r to the record state
// (encoded) with the key key: their Field is key, their With fields those
// of state.
func (r Reference) match(key any, state Row) bson.D {
	if r.Siblings {
		// Never the record itself.
		d := r.family(state)
		if oid, err := bson.ObjectIDFromHex(fmt.Sprint(state["id"])); err == nil && len(d) > 1 {
			d = slices.Insert(d, 1, bson.E{Key: "_id", Value: bson.D{{Key: "$ne", Value: oid}}})
		}
		return d
	}
	d := bson.D{{Key: r.Field, Value: key}}
	for _, there := range slices.Sorted(maps.Keys(r.With)) {
		d = append(d, bson.E{Key: there, Value: state[r.With[there]]})
	}
	return d
}

// family is the filter of the documents of a siblings reference r of the
// record state, the record itself among them: Field is not the key, they
// have the same value of it as the record. A record without one has none.
func (r Reference) family(state Row) bson.D {
	v := state[r.Field]
	if v == nil {
		return bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: bson.A{}}}}}
	}
	d := bson.D{{Key: r.Field, Value: v}}
	for _, there := range slices.Sorted(maps.Keys(r.With)) {
		d = append(d, bson.E{Key: there, Value: state[r.With[there]]})
	}
	return d
}

// Relation is a list of documents that refer to a document of this list
// (a Reference with a List): the detail panel shows them, filtered to the
// shown document by Field = its Key.
type Relation struct {
	List  string `json:"list"`
	Field string `json:"field"`
	Title string `json:"title"`
	// With: also these fields equal to those of the shown document
	// (Reference.With).
	With map[string]string `json:"with,omitempty"`
	// Siblings: Field equal to the shown document's Field, not its Key, and
	// the shown document itself left out (Reference.Siblings).
	Siblings bool `json:"siblings,omitempty"`
}

// Field returns the field with the given name.
func (l *List) Field(name string) (*Field, bool) {
	for i := range l.Fields {
		if l.Fields[i].Name == name {
			return &l.Fields[i], true
		}
	}
	return nil, false
}

// fieldOrSub returns the field name, or the sub-field "<table>.<sub>" of a
// table field (e.g. description.lang): what a reference may be.
func (l *List) fieldOrSub(name string) (*Field, bool) {
	if f, ok := l.Field(name); ok {
		return f, true
	}
	top, sub, ok := strings.Cut(name, ".")
	if !ok {
		return nil, false
	}
	f, ok := l.Field(top)
	if !ok || !isTable(f.Type) {
		return nil, false
	}
	return f.subField(sub)
}

// MetaField is a field as the client sees it; a table with its sub-fields.
type MetaField struct {
	Field
	Ops       []string    `json:"ops"`
	Groupable bool        `json:"groupable"`
	Fields    []MetaField `json:"fields,omitempty"`
}

// metaField returns f as the client sees it.
func metaField(f Field) MetaField {
	m := MetaField{Field: f, Ops: f.Ops(), Groupable: f.Groupable()}
	for _, sf := range f.Fields {
		m.Fields = append(m.Fields, metaField(sf))
	}
	return m
}

// Meta is the description of a list for the client.
type Meta struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	Key         string      `json:"key"`
	Label       string      `json:"label"`
	Fields      []MetaField `json:"fields"`
	DefaultSort []Sort      `json:"defaultSort"`
	Search      []string    `json:"search"`
	History     bool        `json:"history"`
	Limits      Limits      `json:"limits"`
	// Related are the lists that refer to this one's documents. The API
	// leaves out those the role may not read.
	Related []Relation `json:"related"`
	Locks   []Lock     `json:"locks"`
	// Actions: the API leaves out those the role may not run.
	Actions []Action `json:"actions"`
	// CompanyField is List.CompanyField: the browser presets the filter
	// with the chosen company.
	CompanyField string `json:"companyField,omitempty"`
	// Unique are the fields no two records may share (List.Unique): a new
	// record made from another one starts without them.
	Unique []string `json:"unique"`
	// KeyFields name a record together (List.KeyFields, else Key): the
	// command bar names objects by them.
	KeyFields []string `json:"keyFields"`
	// Opens is List.Opens.
	Opens *Opens `json:"opens,omitempty"`
	// NoNotes is List.NoNotes.
	NoNotes bool `json:"noNotes,omitempty"`
}

// Opens names the fields of a row that name another record: the list, the
// _id (hex) and the key value, shown as its title.
type Opens struct {
	List   string `json:"list"`
	Record string `json:"record"`
	Key    string `json:"key"`
}

// Limits are the request limits, so the client can respect them.
type Limits struct {
	MaxDepth      int `json:"maxDepth"`
	MaxConditions int `json:"maxConditions"`
	MaxValues     int `json:"maxValues"`
	MaxValueLen   int `json:"maxValueLength"`
	MaxGroup      int `json:"maxGroup"`
	MaxLimit      int `json:"maxLimit"`
}

var limits = Limits{
	MaxDepth: maxDepth, MaxConditions: maxConditions, MaxValues: maxValues,
	MaxValueLen: maxValueLen, MaxGroup: maxGroup, MaxLimit: maxLimit,
}

// keyFields are the fields that name a document together: KeyFields, else Key.
func (l *List) keyFields() []string {
	if len(l.KeyFields) > 0 {
		return append([]string{}, l.KeyFields...)
	}
	return []string{l.Key}
}

// Meta returns the list's description for the client.
func (l *List) Meta() Meta {
	m := Meta{ID: l.ID, Title: l.Title, Key: l.Key, Label: l.Label, DefaultSort: l.DefaultSort, Search: l.Search, History: l.History, Limits: limits,
		CompanyField: l.CompanyField, Unique: append([]string{}, l.Unique...), KeyFields: l.keyFields(), Opens: l.Opens, NoNotes: l.NoNotes}
	for _, f := range l.Fields {
		m.Fields = append(m.Fields, metaField(f))
	}
	m.Related = []Relation{}
	m.Locks = append([]Lock{}, l.Locks...)
	m.Actions = append([]Action{}, l.Actions...)
	for _, r := range l.References {
		if r.List != "" {
			m.Related = append(m.Related, Relation{List: r.List, Field: r.Field, Title: r.Title, With: r.With, Siblings: r.Siblings})
		}
	}
	return m
}
