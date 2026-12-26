package list

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The companies a session may see. A user works for some companies
// (base.user companies) or for all ("*"). Records of a company the user may
// not work for are not there for the session: not in a list, its values, a
// row, its history, the records a reference may name, and they cannot be
// changed, deleted or chosen. It applies to
//
//   - base.company itself, by its code;
//   - every list with a CompanyField: the company a record belongs to.
//     Records without a company are there for everyone.
//
// The company chosen in the session (or "Any") only presets the filter of
// such lists, in the browser (meta companyField); it is not a limit.

type companiesKey struct{}

// WithCompanies returns ctx limited to the companies (codes) a user may work
// for, base.user companies: ["*"] leaves ctx unlimited, nil or [] allow
// none. A ctx without it is unlimited.
func WithCompanies(ctx context.Context, companies []string) context.Context {
	if slices.Equal(companies, []string{store.AccessAll}) {
		return ctx
	}
	return context.WithValue(ctx, companiesKey{}, append([]string{}, companies...))
}

// Visible returns store.ErrNotFound if ctx may not see the document id of l,
// as it is now or, deleted, as it was last; e.g. before its comments are
// shown.
func (en *Engine) Visible(ctx context.Context, l *List, id string) error {
	if _, limited := companiesOf(ctx); !limited || l.scopeField() == "" {
		return nil
	}
	row, err := en.row(ctx, l, id)
	switch {
	case err == nil && !l.inScope(ctx, row):
		return store.ErrNotFound
	case err == nil || !errors.Is(err, store.ErrNotFound):
		return err
	case !l.History:
		return store.ErrNotFound
	}
	_, err = en.History(ctx, l, id) // ErrNotFound if not ctx's
	return err
}

// allCompanies returns ctx unlimited: for the workflows, which work on
// records whatever companies the user who made the change may see.
func allCompanies(ctx context.Context) context.Context {
	if _, limited := companiesOf(ctx); !limited {
		return ctx
	}
	return context.WithValue(ctx, companiesKey{}, unlimitedCompanies{})
}

// unlimitedCompanies marks a ctx that allCompanies unlimited.
type unlimitedCompanies struct{}

// companiesOf returns the companies of ctx, and false if it is unlimited.
func companiesOf(ctx context.Context) ([]string, bool) {
	c, ok := ctx.Value(companiesKey{}).([]string)
	return c, ok
}

// scopeField is the field that names the company of l's records: the code
// of base.company, else CompanyField; "": l is not limited by company.
func (l *List) scopeField() string {
	if l.Collection == store.CollCompany {
		return l.Key
	}
	return l.CompanyField
}

// scopeFilter is the filter of the records of l that ctx may see; nil: all.
func (l *List) scopeFilter(ctx context.Context) bson.D {
	field := l.scopeField()
	companies, limited := companiesOf(ctx)
	if field == "" || !limited {
		return nil
	}
	in := bson.A{}
	for _, c := range companies {
		in = append(in, c)
	}
	if field != l.Key {
		in = append(in, nil) // no company: everyone's (null matches a missing field too)
	}
	return bson.D{{Key: field, Value: bson.D{{Key: "$in", Value: in}}}}
}

// inScope reports whether ctx may see the record row of l.
func (l *List) inScope(ctx context.Context, row Row) bool {
	field := l.scopeField()
	companies, limited := companiesOf(ctx)
	if field == "" || !limited || row == nil {
		return true
	}
	code, _ := row[field].(string)
	return code == "" && field != l.Key || slices.Contains(companies, code)
}

// mayAll reports whether ctx may name all records of l at once ("*" in a
// codes field, e.g. a user's companies): only if it may see all of them.
func (l *List) mayAll(ctx context.Context) bool {
	_, limited := companiesOf(ctx)
	return l.scopeField() == "" || !limited
}
