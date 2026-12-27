package yawmstest

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.countries", tbAction(listCountries))
}

// Moved from internal/list/country_integration_test.go.

// TestCountries (MongoDB): the seeded countries, their languages and customs
// unions, user-assigned codes, and the references of addresses and items.
func listCountries(t *TB) {
	ctx, en, s := testEngine(t)
	cat := testCatalog(t)
	countries, _ := cat.Get(store.CollCountry)
	companies, _ := cat.Get(store.CollCompany)
	languages, _ := cat.Get(store.CollLanguage)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }
	save := func(l *list.List, req list.SaveRequest) (list.Row, error) {
		return saveRow(ctx, en, l, req, "user:test")
	}
	change := func(l *list.List, r list.Row, js string) (list.Row, error) {
		return save(l, list.SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: vals(js)})
	}
	del := func(l *list.List, r list.Row) error {
		return en.Delete(ctx, l, list.DeleteRequest{ID: r["id"].(string), Version: r["version"].(int64)}, "user:test")
	}

	// The countries of ISO 3166-1.
	if n, err := s.DB().Collection(store.CollCountry).CountDocuments(ctx, bson.D{}); err != nil || n != 249 {
		t.Errorf("seeded countries: %d, %v", n, err)
	}
	for code, want := range map[string]struct {
		alpha3, numeric, name, union string
		langs                        []string
	}{
		"DE": {"DEU", "276", "Germany", store.CustomsUnionEU, []string{"de"}},
		"CH": {"CHE", "756", "Switzerland", store.CustomsUnionCHLI, []string{"de", "fr", "it", "rm"}},
		"AF": {"AFG", "004", "Afghanistan", "", []string{"ps", "fa"}},
		"KZ": {"KAZ", "398", "Kazakhstan", store.CustomsUnionEAEU, []string{"kk", "ru"}},
		"QA": {"QAT", "634", "Qatar", store.CustomsUnionGCC, []string{"ar"}},
		"NA": {"NAM", "516", "Namibia", store.CustomsUnionSACU, []string{"en"}},
		"MC": {"MCO", "492", "Monaco", store.CustomsUnionEU, []string{"fr"}},
		"GB": {"GBR", "826", "United Kingdom", "", []string{"en"}},
		"AQ": {"ATA", "010", "Antarctica", "", nil},
	} {
		r := findRow(t, en, countries, code)
		union, _ := r["customsUnion"].(string)
		if r["alpha3"] != want.alpha3 || r["numericCode"] != want.numeric || r["name"] != want.name || union != want.union ||
			!slices.Equal(rowCodes(r["languages"]), want.langs) || r["active"] != true {
			t.Errorf("%s = %v", code, r)
		}
	}
	n := map[string]int64{}
	for _, u := range fieldOptions(t, countries, "customsUnion") {
		c, err := s.DB().Collection(store.CollCountry).CountDocuments(ctx, bson.D{{Key: "customsUnion", Value: u.Value}})
		if err != nil {
			t.Fatal(err)
		}
		n[u.Value] = c
	}
	if want := map[string]int64{"EU": 35, "EAEU": 5, "CH_LI": 2, "GCC": 6, "SACU": 5}; !maps.Equal(n, want) {
		t.Errorf("countries by customs union: %v, want %v", n, want)
	}

	// -init gives a changed country its seeded values back, but it stays
	// inactive; one outside the customs unions loses the union it was given.
	ch, err := change(countries, findRow(t, en, countries, "CH"), `{"name":"Schweiz","languages":["de"],"customsUnion":null,"active":false}`)
	if err != nil {
		t.Fatalf("change CH: %v", err)
	}
	gb := findRow(t, en, countries, "GB")
	if _, err := change(countries, gb, `{"customsUnion":"EU"}`); err != nil {
		t.Fatalf("change GB: %v", err)
	}
	if res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil || len(res.Created) != 0 ||
		!slices.Equal(res.Updated, []string{"base.country CH", "base.country GB"}) {
		t.Errorf("second bootstrap: %+v, %v", res, err)
	}
	if r := findRow(t, en, countries, "CH"); r["name"] != "Switzerland" || r["customsUnion"] != store.CustomsUnionCHLI ||
		!slices.Equal(rowCodes(r["languages"]), []string{"de", "fr", "it", "rm"}) || r["active"] != false || r["version"].(int64) != ch["version"].(int64)+1 {
		t.Errorf("CH after bootstrap = %v", r)
	}
	if r := findRow(t, en, countries, "GB"); r["customsUnion"] != nil {
		t.Errorf("GB after bootstrap = %v", r)
	}

	// A user-assigned code without a numeric one; languages are codes of
	// base.language, stored in lower case.
	xk, err := save(countries, list.SaveRequest{Values: vals(`{"code":"XK","name":"Kosovo","alpha3":"XKX","languages":["SQ","sr"]}`)})
	if err != nil || xk["numericCode"] != nil || !slices.Equal(rowCodes(xk["languages"]), []string{"sq", "sr"}) || xk["active"] != true {
		t.Fatalf("XK: %v %v", xk, err)
	}
	if _, err := save(countries, list.SaveRequest{Values: vals(`{"code":"XA","name":"Test","alpha3":"XAA"}`)}); err != nil {
		t.Errorf("a second country without a numeric code: %v", err)
	}
	for js, field := range map[string]string{
		`{"code":"XB","name":"Test","alpha3":"DEU"}`:                     "alpha3",
		`{"code":"XB","name":"Test","alpha3":"XBB","numericCode":"276"}`: "numericCode",
		`{"code":"DE","name":"Test","alpha3":"XBB"}`:                     "code",
	} {
		if _, err := save(countries, list.SaveRequest{Values: vals(js)}); !refused(err, field, list.ReasonDuplicate) {
			t.Errorf("%s: %v", js, err)
		}
	}
	if _, err := save(countries, list.SaveRequest{Values: vals(`{"code":"XB","name":"Test","alpha3":"XBB","languages":["xx"]}`)}); !refused(err, "languages", list.ReasonNoReference) {
		t.Errorf("unknown language: %v", err)
	}
	if _, err := save(countries, list.SaveRequest{Values: vals(`{"code":"XB","name":"Test","alpha3":"XBB","customsUnion":"NAFTA"}`)}); !refused(err, "customsUnion", list.ReasonInvalid) {
		t.Errorf("unknown customs union: %v", err)
	}
	if _, err := save(countries, list.SaveRequest{Values: vals(`{"code":"XBB","name":"Test","alpha3":"XBB"}`)}); !refused(err, "code", list.ReasonTooLongText) {
		t.Errorf("three letters as alpha-2: %v", err)
	}
	if err := del(languages, findRow(t, en, languages, "rm")); !isInUse(err, "Countries") {
		t.Errorf("delete rm, a language of CH: %v", err)
	}

	// Addresses and the country of origin name a country.
	acme, err := save(companies, list.SaveRequest{Values: vals(`{"code":"ACME","name":"Acme","address.street":"Main St","address.locality":"Town","address.countryCode":"XX","currency":"USD"}`)})
	if !refused(err, "address.countryCode", list.ReasonNoReference) {
		t.Errorf("unknown country: %v %v", acme, err)
	}
	if acme, err = save(companies, list.SaveRequest{Values: vals(`{"code":"ACME","name":"Acme","address.street":"Main St","address.locality":"Town","address.countryCode":"XK","currency":"EUR"}`)}); err != nil {
		t.Fatalf("ACME: %v", err)
	}
	// The own company still has the placeholder address: changing something else is fine.
	own := findRow(t, en, companies, store.OwnCompanyCode)
	if own["address.countryCode"] != store.PlaceholderCountry {
		t.Fatalf("own company = %v", own)
	}
	if _, err := change(companies, own, `{"name":"Own Company Ltd."}`); err != nil {
		t.Errorf("rename the own company: %v", err)
	}
	items, _ := cat.Get(store.CollItem)
	if _, err := save(items, list.SaveRequest{Values: vals(`{"company":"ACME","sku":"A-1","description":[{"lang":"en","text":"Widget"}],"customs.originCountry":"YY"}`)}); !refused(err, "customs.originCountry", list.ReasonNoReference) {
		t.Errorf("unknown country of origin: %v", err)
	}
	if _, err := save(items, list.SaveRequest{Values: vals(`{"company":"ACME","sku":"A-1","description":[{"lang":"en","text":"Widget"}],"customs.originCountry":"DE"}`)}); err != nil {
		t.Fatalf("item A-1: %v", err)
	}
	if err := del(countries, findRow(t, en, countries, "XK")); !isInUse(err, "Companies") {
		t.Errorf("delete XK: %v", err)
	}
	if err := del(countries, findRow(t, en, countries, "DE")); !isInUse(err, "Items") {
		t.Errorf("delete DE: %v", err)
	}
	if err := del(countries, findRow(t, en, countries, "XA")); err != nil {
		t.Errorf("delete XA, not used: %v", err)
	}
	// Inactive countries are not offered.
	if ts, err := en.Targets(ctx, companies, "address.countryCode", "switz"); err != nil || len(ts) != 0 {
		t.Errorf("inactive CH offered: %v %v", ts, err)
	}
	if ts, err := en.Targets(ctx, companies, "address.countryCode", "germ"); err != nil || len(ts) != 1 || ts[0].Code != "DE" || ts[0].Name != "Germany" {
		t.Errorf("Germany offered: %v %v", ts, err)
	}
}
