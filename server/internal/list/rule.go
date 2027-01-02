package list

import (
	"errors"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The list of the plausibility rules (docs/DATA_MODEL.md, base.rule): what
// they are and how they are checked is in rules.go.

// listPattern is the ID of a list: a collection of YaWMS or an individual one.
const listPattern = `^(ind\.[a-zA-Z][a-zA-Z0-9_-]{0,39}|(base|mas|sys|top)\.[a-z][a-z0-9]*)$`

// fieldPattern is the name of a field, embedded ones with dots.
const fieldPattern = `^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`

// maxConditionLen bounds the JSON text of a rule condition.
const maxConditionLen = 20000

var severities = []store.StatusValue{
	{Value: store.RuleError, Title: "Error"},
	{Value: store.RuleWarning, Title: "Warning"},
}

func ruleList() *List {
	message := mltextField("message", "Message", 1000, TypeString)
	message.Required = true
	return &List{
		ID:         store.CollRule,
		Collection: store.CollRule,
		Title:      "Plausibility rules",
		Key:        "code",
		Label:      "title",
		Fields: fields(
			[]Field{codeField,
				{Name: "title", Title: "Title", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				descriptionField,
				// The lists come from the catalog (NewCatalog).
				{Name: "collection", Title: "List", Type: TypeChoice, Required: true, Immutable: true, Pattern: listPattern, catalogOptions: true},
				{Name: "severity", Title: "Severity", Type: TypeChoice, Required: true, Default: store.RuleError, Options: severities},
				{Name: "when", Title: "Applies when", Type: TypeCondition, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "collection"},
				{Name: "require", Title: "Must hold", Type: TypeCondition, Required: true, MinLength: 1, MaxLength: maxConditionLen, ConditionOf: "collection"},
				message,
				{Name: "fields", Title: "Show at fields", Type: TypeCodes, Pattern: fieldPattern, MaxLength: 100, Default: []string{}, Hidden: true},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "collection"}, {Field: "code"}},
		Search:      []string{"code", "title", "collection", "description"},
		Unique:      []string{"code"},
		verifyIn:    verifyRule,
	}
}

// verifyRule checks a rule against its list: its conditions fit, and it is
// shown at fields of the list.
func verifyRule(c *Catalog, r Row) map[string]string {
	errs := map[string]string{}
	id, _ := r["collection"].(string)
	l, ok := c.lists[id]
	if !ok || l.Derived || l.ReadOnly {
		errs["collection"] = ReasonInvalid
		return errs
	}
	for _, name := range []string{"when", "require"} {
		text, _ := r[name].(string)
		if text == "" {
			continue
		}
		if err := c.CheckCondition(l, text); err != nil {
			var fe *FilterError
			if errors.As(err, &fe) {
				errs[name] = fe.Reason
			} else {
				errs[name] = ReasonInvalid
			}
		}
	}
	for _, f := range elements(r["fields"]) {
		if name, _ := f.(string); name != "" {
			if _, ok := l.Field(name); !ok {
				errs["fields"] = ReasonInvalid
			}
		}
	}
	return errs
}

// ruleLists are the lists rules can be for: those whose records are saved
// through the list, by title.
func (c *Catalog) ruleLists() []store.StatusValue {
	var out []store.StatusValue
	for id, l := range c.lists {
		if !l.Derived && !l.ReadOnly {
			out = append(out, store.StatusValue{Value: id, Title: l.Title})
		}
	}
	slices.SortFunc(out, func(a, b store.StatusValue) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return out
}
