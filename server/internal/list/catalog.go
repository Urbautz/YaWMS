package list

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Catalog holds the lists of an installation: the system lists (registry.go)
// with the properties and status values that admins added, and a list for
// every individual collection (store custom.go). It never changes: after a
// change of the definitions there is a new one.
type Catalog struct {
	lists map[string]*List
	// disabled are individual collections nobody can reach. Their documents
	// still count as references.
	disabled map[string]bool
	custom   []store.CustomCollection
	// collections is the list of base.collection. It is not in lists: no
	// property can refer to it, and nobody can add properties to it.
	collections *List
	// broken are the references whose filter does not fit their target.
	broken []store.Issue
}

// NewCatalog builds the lists from the collection definitions and the
// documents of base.collection they were made with.
func NewCatalog(defs []store.Collection, custom []store.CustomCollection) *Catalog {
	c := &Catalog{lists: make(map[string]*List, len(systemLists)+len(custom)), disabled: map[string]bool{}, custom: custom}
	for id, l := range systemLists {
		copied := *l
		copied.Fields = slices.Clone(l.Fields)
		copied.References = slices.Clone(l.References)
		copied.Search = slices.Clone(l.Search)
		c.lists[id] = &copied
	}
	byName := make(map[string]store.Collection, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
	}
	for _, doc := range custom {
		if !store.IsIndividual(doc.Collection) || c.lists[doc.Collection] != nil || byName[doc.Collection].Name == "" {
			continue
		}
		c.lists[doc.Collection] = &List{
			ID: doc.Collection, Collection: doc.Collection, Title: doc.Title, Key: "code", Label: "name",
			Fields: []Field{
				{Name: "code", Title: "Code", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32},
				createdAtField, updatedAtField, versionField,
			},
			DefaultSort: []Sort{{Field: "code"}},
			Search:      []string{"code"}, // and the own texts, among them the name (store.NameProperty), and the indexed properties
			Unique:      []string{"code"},
		}
		c.disabled[doc.Collection] = !doc.Active
	}
	for id, l := range c.lists {
		l.History = byName[id].History
	}
	for _, doc := range custom {
		if l, ok := c.lists[doc.Collection]; ok {
			l.addProperties(doc, byName[doc.Collection])
		}
	}
	for _, l := range c.lists {
		for name, rules := range byName[l.Collection].Statuses {
			if f, ok := l.Field(name); ok {
				f.setStatus(rules)
			}
		}
	}
	for _, l := range c.lists {
		if byName[l.Collection].History || byName[l.Collection].Versioned {
			l.addWorkflowRuns()
		}
	}
	c.addReferences()
	c.addLanguageReferences()
	for _, l := range c.lists {
		l.addTips(byName[l.Collection].Schema)
	}
	for _, l := range c.lists {
		l.findCompanyField()
		l.findWarehouseField()
	}
	c.collections = collectionsList()
	if f, ok := c.lists[store.CollRole].Field("permissions"); ok {
		f.Options = permissionOptions(slices.Concat(auth.Menu, c.Menu()))
	}
	if f, ok := c.lists[store.CollSelector].Field("usableOn"); ok {
		f.Options = c.useOptions()
	}
	lists := c.ruleLists()
	if f, ok := c.lists[store.CollRule].Field("collection"); ok {
		f.Options = lists
	}
	for _, id := range []string{store.CollWorkflowTrigger, store.CollWorkflowStep, store.CollWorkflowRun, store.CollWorkflowRunStep, ListMyTasks} {
		if f, ok := c.lists[id].Field("list"); ok {
			f.Options = lists
		}
	}
	return c
}

// addProperties adds the active properties of doc that d, the merged
// definition, has, before the fields managed by the store (createdAt …).
func (l *List) addProperties(doc store.CustomCollection, d store.Collection) {
	at := slices.IndexFunc(l.Fields, func(f Field) bool { return f.Name == createdAtField.Name })
	if at < 0 {
		at = len(l.Fields)
	}
	props, _ := lookup(d.Schema, "properties").(bson.D)
	for _, p := range doc.Properties {
		name := store.FieldName(doc.Collection, p.Name)
		if _, exists := l.Field(name); exists || !p.Active || lookup(props, name) == nil {
			continue
		}
		l.Fields = slices.Insert(l.Fields, at, propertyField(name, p))
		at++
		if p.Unique {
			l.Unique = append(l.Unique, name)
		}
		// Texts (a table: if it has text columns), and what has an index
		// (a reference or selector always has one), but yes/no and times.
		f := l.Fields[at-1]
		if t := f.Type; t == TypeString || t == TypeText || t == TypeMLText || t == TypeRows && len(f.textFields()) > 0 ||
			(p.Index || p.Type.IsReference()) && t != TypeBool && t != TypeDateTime {
			l.Search = append(l.Search, name)
		}
	}
}

// workflowRunsField is the field of every list with the workflow runs that
// changes of the record started (store.WorkflowRunsField); only the engine
// writes it (workflow_engine.go).
var workflowRunsField = Field{Name: store.WorkflowRunsField, Title: "Workflow runs", Type: TypeCodes, ReadOnly: true, Hidden: true,
	Pattern: codePattern, MaxLength: 32, NumberRange: store.WorkflowRunRange}

// addWorkflowRuns adds workflowRunsField before the fields managed by the
// store (createdAt …), as every versioned collection has it (the logs are
// not versioned: no record of theirs starts a run).
func (l *List) addWorkflowRuns() {
	if _, ok := l.Field(workflowRunsField.Name); ok {
		return
	}
	at := slices.IndexFunc(l.Fields, func(f Field) bool { return f.Name == createdAtField.Name })
	if at < 0 {
		at = len(l.Fields)
	}
	l.Fields = slices.Insert(l.Fields, at, workflowRunsField)
}

// findCompanyField makes the reference to base.company the CompanyField of a
// list that has none and exactly one such field (an own property): the
// company its records belong to. With two or more it is not clear which.
func (l *List) findCompanyField() {
	if l.CompanyField != "" || l.Collection == store.CollCompany {
		return
	}
	var found []string
	for _, f := range l.Fields {
		if f.RefersTo == store.CollCompany && f.Type == TypeCode {
			found = append(found, f.Name)
		}
	}
	if len(found) == 1 {
		l.CompanyField = found[0]
	}
}

// findWarehouseField makes the one reference to base.warehouse of a list
// (its own field or an own property) its WarehouseField: the warehouse its
// records belong to. With two or more it is not clear which.
func (l *List) findWarehouseField() {
	if l.WarehouseField != "" || l.Collection == store.CollWarehouse {
		return
	}
	var found []string
	for _, f := range l.Fields {
		if f.RefersTo == store.CollWarehouse && f.Type == TypeCode {
			found = append(found, f.Name)
		}
	}
	if len(found) == 1 {
		l.WarehouseField = found[0]
	}
}

// propertyField returns the list field of an own property.
func propertyField(name string, p store.Property) Field {
	f := Field{Name: name, Title: p.Title, Description: p.Description, Required: p.Required, Hidden: p.Hidden,
		MinLength: p.MinLength, MaxLength: p.MaxLength, Min: p.Min, Max: p.Max,
		Decimals: p.Decimals, Unit: p.Unit, Currency: p.Currency}
	switch p.Type {
	case store.PropText:
		f.Type = TypeString
	case store.PropLongText:
		f.Type = TypeText
	case store.PropMLText:
		ml := mltextField(name, p.Title, p.MaxLength, TypeString)
		ml.Fields[1].MinLength = max(p.MinLength, 1)
		f.Type, f.Fields, f.MaxRows, f.Join, f.MinLength, f.MaxLength = ml.Type, ml.Fields, ml.MaxRows, ml.Join, 0, 0
	case store.PropLink:
		f.Type, f.Link = TypeString, true
	case store.PropInt:
		f.Type = TypeInt
	case store.PropNumber, store.PropCurrency:
		f.Type = TypeNumber
	case store.PropDate:
		f.Type = TypeDate
	case store.PropDateTime:
		f.Type = TypeDateTime
	case store.PropBool:
		f.Type = TypeBool
		if p.Default != "" || p.Required {
			f.Default = p.Default == "true"
		}
	case store.PropChoice, store.PropStatus: // the rules of a status: setStatus
		f.Type, f.Options = TypeChoice, p.Options
		if p.Default != "" {
			f.Default = p.Default
		}
	case store.PropReference: // the filter: addReferences
		f.Type, f.RefersTo, f.Pattern, f.MaxLength = TypeCode, p.RefersTo, codePattern, 32
	case store.PropSelector: // the filter: addReferences
		f.Type, f.RefersTo, f.Pattern, f.MaxLength = TypeCodes, store.CollSelector, codePattern, 32
	case store.PropRows:
		f.Type, f.MaxRows, f.Join = TypeRows, p.MaxRows, " · "
		for _, c := range p.Columns {
			f.Fields = append(f.Fields, propertyField(c.Name, c))
		}
	}
	return f
}

// addReferences enters the reference and selector properties at the lists
// they refer to, and compiles their filters: a selector names those that can
// be used on it.
func (c *Catalog) addReferences() {
	for _, doc := range c.custom {
		from, ok := c.lists[doc.Collection]
		if !ok {
			continue
		}
		for i, p := range doc.Properties {
			target, ok := c.lists[p.Target()]
			if !p.Type.IsReference() || !ok {
				continue
			}
			ref := Reference{Collection: from.Collection, Field: store.FieldName(doc.Collection, p.Name), Title: from.Title}
			if slices.ContainsFunc(target.References, func(r Reference) bool { return r.Title == ref.Title }) {
				ref.Title += " (" + p.Title + ")"
			}
			if p.Active && !c.disabled[from.ID] {
				ref.List = from.ID
			}
			target.References = append(target.References, ref)

			filter, err := selectorFilter(from.Collection, ref.Field), error(nil)
			if p.Type == store.PropReference {
				filter, err = target.compileTargetFilter(p.Filter)
			}
			if err != nil {
				c.broken = append(c.broken, store.Issue{Path: fmt.Sprintf("%s.properties.%d.filter", doc.Collection, i), Reason: store.IssueFilter})
				filter = bson.D{{Key: "_id", Value: bson.D{{Key: "$exists", Value: false}}}} // nothing
			}
			if f, ok := from.Field(ref.Field); ok {
				f.targetFilter = filter
			}
		}
	}
}

// addLanguageReferences enters every Multi Language Text of the lists at the
// languages, so that a language in use is not deleted: "<list> (<field>)".
func (c *Catalog) addLanguageReferences() {
	langs, ok := c.lists[store.CollLanguage]
	if !ok {
		return
	}
	ids := slices.Sorted(maps.Keys(c.lists))
	for _, id := range ids {
		l := c.lists[id]
		for _, f := range l.Fields {
			if f.Type == TypeMLText {
				langs.References = append(langs.References,
					Reference{Collection: l.Collection, Field: f.Name + "." + MLTextLang, Title: l.Title + " (" + f.Title + ")"})
			}
		}
	}
}

// compileTargetFilter compiles the filter of a reference to l, JSON of a Node.
func (l *List) compileTargetFilter(filter string) (bson.D, error) {
	if filter == "" {
		return nil, nil
	}
	var n Node
	if err := json.Unmarshal([]byte(filter), &n); err != nil {
		return nil, err
	}
	c := &compiler{l: l, loc: time.UTC}
	return c.compileFilter(&n)
}

// Get returns the list of the menu point id; not those of disabled collections.
func (c *Catalog) Get(id string) (*List, bool) {
	if id == c.collections.ID {
		return c.collections, true
	}
	l, ok := c.lists[id]
	return l, ok && !c.disabled[id]
}

// Custom returns the documents of base.collection.
func (c *Catalog) Custom() []store.CustomCollection { return c.custom }

// System returns the lists of YaWMS that admins can add properties to, by
// title: not those YaWMS writes itself (List.ReadOnly).
func (c *Catalog) System() []*List {
	var out []*List
	for id, l := range systemLists {
		if !l.ReadOnly {
			out = append(out, c.lists[id])
		}
	}
	slices.SortFunc(out, func(a, b *List) int { return strings.Compare(a.Title, b.Title) })
	return out
}

// Menu returns the menu areas beside auth.Menu: "Individual" with a menu
// point for every individual collection that is not disabled; none if there
// is no such collection (an area without menu points would show as planned).
func (c *Catalog) Menu() []auth.Area {
	area := auth.Area{ID: "ind", Title: "Individual", Icon: "extension"}
	for _, doc := range c.custom {
		if l, ok := c.Get(doc.Collection); ok && store.IsIndividual(doc.Collection) {
			area.Items = append(area.Items, auth.Item{ID: l.ID, Title: l.Title, Icon: doc.Icon})
		}
	}
	if len(area.Items) == 0 {
		return nil
	}
	slices.SortStableFunc(area.Items, func(a, b auth.Item) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return []auth.Area{area}
}

// Check returns the problems that the definition of coll has or makes: a
// collection without a list, references to unknown lists, and filters that
// do not (or no longer) fit. Filters of other collections have the path
// "used.<collection>.<property>".
func (c *Catalog) Check(coll string) []store.Issue {
	var out []store.Issue
	l, ok := c.lists[coll]
	if !ok {
		return []store.Issue{{Path: "collection", Reason: store.IssueUnknown}}
	}
	titles := map[string]string{} // stored names of the system fields, by title
	for _, f := range l.Fields {
		if s, ok := systemLists[coll]; !ok && f.Name != "code" && !f.ReadOnly {
			continue
		} else if ok {
			if _, own := s.Field(f.Name); !own {
				continue
			}
		}
		titles[strings.ToLower(f.Title)] = f.Name
	}
	for _, doc := range c.custom {
		for i, p := range doc.Properties {
			path := fmt.Sprintf("properties.%d.", i)
			if doc.Collection == coll {
				if titles[strings.ToLower(p.Title)] != "" {
					out = append(out, store.Issue{Path: path + "title", Reason: store.IssueDuplicate})
				}
				if p.Type == store.PropReference && c.lists[p.RefersTo] == nil {
					out = append(out, store.Issue{Path: path + "refersTo", Reason: store.IssueUnknown})
				}
			}
			if !slices.ContainsFunc(c.broken, func(b store.Issue) bool { return b.Path == doc.Collection+"."+path+"filter" }) {
				continue
			}
			if doc.Collection == coll {
				out = append(out, store.Issue{Path: path + "filter", Reason: store.IssueFilter})
			} else if p.RefersTo == coll {
				out = append(out, store.Issue{Path: "used." + doc.Collection + "." + p.Name, Reason: store.IssueFilter})
			}
		}
	}
	return out
}
