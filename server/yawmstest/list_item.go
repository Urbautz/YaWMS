package yawmstest

import (
	"errors"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

func init() {
	register("list.items", tbAction(listItems))
}

// Moved from internal/list/item_integration_test.go.

// TestItems (MongoDB): an item of a company by SKU, its tables and texts, the
// checks against other records (company, item type, languages), the
// currency of its values, filter and sort by its texts, and what the
// conditional fields and measures do to the stored document.
func listItems(t *TB) {
	ctx, en, s := testEngine(t)
	cat := testCatalog(t)
	items, _ := cat.Get(store.CollItem)
	companies, _ := cat.Get(store.CollCompany)
	langs, _ := cat.Get(store.CollLanguage)
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }
	save := func(l *list.List, req list.SaveRequest) (list.Row, error) {
		return saveRow(ctx, en, l, req, "user:test")
	}
	change := func(l *list.List, r list.Row, js string) (list.Row, error) {
		return save(l, list.SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: values(t, js)})
	}

	// The seeded languages and the currency of the own company.
	if de := findRow(t, en, langs, "de"); de["name"] != "German" || de["active"] != true {
		t.Errorf("de = %v", de)
	}
	if own := findRow(t, en, companies, store.OwnCompanyCode); own["currency"] != "EUR" {
		t.Errorf("OWN = %v", own)
	}
	acme, err := save(companies, list.SaveRequest{Values: values(t, `{"code":"ACME","name":"Acme","address.street":"Main St","address.locality":"Town","address.countryCode":"US","currency":"USD"}`)})
	if err != nil {
		t.Fatal(err)
	}

	box, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"Box-1","gtin":"4006381333931",
		"description":[{"lang":"de","text":"Kiste"},{"lang":"en","text":"Box"}],
		"otherIds":[{"type":"MPN","value":"A-100"}],"itemType":"LOAD_CARRIER",
		"net.lengthMm":600,"net.widthMm":400,"net.heightMm":300,
		"container":true,"inner.lengthMm":590,"inner.widthMm":390,"inner.heightMm":290,
		"values.purchase":"12.50"}`)})
	if err != nil {
		t.Fatalf("Box-1: %v", err)
	}
	if box["company@currency"] != "EUR" || box["values.purchase"] != "12.50" || box["inner.heightMm"] != int64(290) {
		t.Errorf("Box-1 = %v", box)
	}

	// The SKU is unique per company, the GTIN not.
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"Box-1"}`)}); !refused(err, "sku", list.ReasonDuplicate) {
		t.Errorf("same SKU: %v", err)
	}
	other, err := save(items, list.SaveRequest{Values: values(t, `{"company":"ACME","sku":"Box-1","gtin":"4006381333931",
		"description":[{"lang":"en","text":"Crate"}],"values.sales":7}`)})
	if err != nil || other["company@currency"] != "USD" {
		t.Fatalf("Box-1 of ACME: %v %v", other, err)
	}

	// Item types that can be assigned; languages that exist.
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"X","itemType":"GOODS"}`)}); !refused(err, "itemType", list.ReasonFiltered) {
		t.Errorf("a group as item type: %v", err)
	}
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"X","description":[{"lang":"xx","text":"?"}]}`)}); !refused(err, "description", list.ReasonNoReference) {
		t.Errorf("unknown language: %v", err)
	}
	if got, err := en.Targets(ctx, items, "description.lang", "germ"); err != nil || len(got) != 1 || got[0].Code != "de" {
		t.Errorf("language targets: %v %v", got, err)
	}

	// Filter and sort by the texts, in the request's language.
	res, err := en.Query(ctx, items, list.Query{Filter: node(t, `{"field":"description","op":"like","value":"kiste"}`)})
	if err != nil || len(res.Rows) != 1 || res.Rows[0]["company"] != "OWN" {
		t.Errorf("like kiste: %+v %v", res, err)
	}
	order := func(lang string) []string {
		res, err := en.Query(ctx, items, list.Query{Sort: []list.Sort{{Field: "description"}}, Lang: lang})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range res.Rows {
			out = append(out, r["company"].(string))
		}
		return out
	}
	// de: Kiste (OWN), Crate (ACME, no German text: its first one); en: Box, Crate.
	if got := order("de"); !slices.Equal(got, []string{"ACME", "OWN"}) {
		t.Errorf("sorted in de: %v", got)
	}
	if got := order("en"); !slices.Equal(got, []string{"OWN", "ACME"}) {
		t.Errorf("sorted in en: %v", got)
	}
	if res, err := en.Query(ctx, items, list.Query{Search: "A-100"}); err != nil || len(res.Rows) != 1 {
		t.Errorf("search other ID: %+v %v", res, err)
	}

	// Not a container any more: the inner measures go, as a whole.
	box, err = change(items, box, `{"container":false}`)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Inner map[string]any `bson:"inner"`
		Net   map[string]any `bson:"net"`
	}
	if err := s.DB().Collection(store.CollItem).FindOne(ctx, map[string]any{"sku": "Box-1", "company": "OWN"}).Decode(&doc); err != nil || doc.Inner != nil {
		t.Errorf("inner after container off: %+v %v", doc, err)
	}
	if _, err := change(items, box, `{"net.lengthMm":null}`); !refused(err, "net.lengthMm", list.ReasonRule) {
		t.Errorf("one net measure cleared: %v", err)
	}
	if box, err = change(items, box, `{"net.lengthMm":null,"net.widthMm":null,"net.heightMm":null}`); err != nil {
		t.Fatal(err)
	}
	doc.Net = nil
	if err := s.DB().Collection(store.CollItem).FindOne(ctx, map[string]any{"sku": "Box-1", "company": "OWN"}).Decode(&doc); err != nil || doc.Net != nil {
		t.Errorf("net after clearing: %+v %v", doc, err)
	}

	// The currency of a company stays while its items have values.
	if _, err := change(companies, findRow(t, en, companies, store.OwnCompanyCode), `{"currency":"CHF"}`); !refused(err, "currency", list.ReasonInUse) {
		t.Errorf("currency of OWN: %v", err)
	}
	if _, err := change(items, other, `{"values.sales":null}`); err != nil {
		t.Fatal(err)
	}
	if r, err := change(companies, acme, `{"currency":"CAD"}`); err != nil || r["currency"] != "CAD" {
		t.Errorf("currency of ACME without values: %v %v", r, err)
	}

	// A language in use, and a company or item type with items, are not deleted.
	de := findRow(t, en, langs, "de")
	var inUse *list.InUseError
	if err := en.Delete(ctx, langs, list.DeleteRequest{ID: de["id"].(string), Version: de["version"].(int64)}, "user:test"); !isInUse(err, "Items (Description)") {
		t.Errorf("delete de: %v", err)
	}
	types, _ := cat.Get(store.CollItemType)
	lc := findRow(t, en, types, "LOAD_CARRIER")
	if err := en.Delete(ctx, types, list.DeleteRequest{ID: lc["id"].(string), Version: lc["version"].(int64)}, "user:test"); !errors.As(err, &inUse) {
		t.Errorf("delete LOAD_CARRIER: %v", err)
	}
	// The history shows the currency too.
	h, err := en.History(ctx, items, box["id"].(string))
	if err != nil || len(h.Entries) < 3 || h.Entries[0].Row["company@currency"] != "EUR" {
		t.Errorf("history: %+v %v", h, err)
	}
}
