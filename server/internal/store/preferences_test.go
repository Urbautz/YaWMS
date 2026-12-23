package store

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func validPreferences() Preferences {
	return Preferences{
		DecimalSeparator: ",", ThousandsSeparator: ".", CurrencyPosition: "after", CurrencySpace: true,
		CurrencyDecimals: "currency", CurrencyNegative: "leading", DateFormat: "DD.MM.YYYY", TimeFormat: "24h",
		ShowSeconds: false, TimeZone: "Europe/Berlin", WeightUnit: "kg", LengthUnit: "m",
	}
}

func TestPreferencesCheck(t *testing.T) {
	if err := validPreferences().Check(); err != nil {
		t.Fatalf("valid preferences: %v", err)
	}
	browser := validPreferences()
	browser.TimeZone = ""
	if err := browser.Check(); err != nil {
		t.Errorf("browser time zone: %v", err)
	}
	for _, c := range []struct {
		field  string
		change func(*Preferences)
	}{
		{"decimalSeparator", func(p *Preferences) { p.DecimalSeparator = ";" }},
		{"thousandsSeparator", func(p *Preferences) { p.ThousandsSeparator = "," }}, // equals the decimal mark
		{"thousandsSeparator", func(p *Preferences) { p.ThousandsSeparator = "_" }},
		{"currencyPosition", func(p *Preferences) { p.CurrencyPosition = "" }},
		{"currencyDecimals", func(p *Preferences) { p.CurrencyDecimals = "3" }},
		{"currencyNegative", func(p *Preferences) { p.CurrencyNegative = "red" }},
		{"dateFormat", func(p *Preferences) { p.DateFormat = "YY-M-D" }},
		{"timeFormat", func(p *Preferences) { p.TimeFormat = "24" }},
		{"weightUnit", func(p *Preferences) { p.WeightUnit = "oz" }},
		{"lengthUnit", func(p *Preferences) { p.LengthUnit = "ft" }},
		{"volumeUnit", func(p *Preferences) { p.VolumeUnit = "m3" }},
		{"timeZone", func(p *Preferences) { p.TimeZone = "Mars/Olympus" }},
		{"timeZone", func(p *Preferences) { p.TimeZone = "Local" }},
	} {
		p := validPreferences()
		c.change(&p)
		var pe *PreferencesError
		if err := p.Check(); !errors.As(err, &pe) || pe.Field != c.field {
			t.Errorf("%+v: %v, want an error for %s", p, err, c.field)
		}
	}
}

// TestSavePreferences (MongoDB): the validator accepts every choice, a save
// is versioned, saving the same again writes nothing, and a refused value
// changes nothing.
func TestSavePreferences(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	if _, err := Bootstrap(ctx, s, BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	admin, err := FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	version := func() int64 {
		t.Helper()
		u, err := FindUserByID(ctx, db, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Version
	}

	// Every choice of every field once, so the validator sees them all.
	p := validPreferences()
	for i, d := range preferenceChoices["dateFormat"] {
		p.DateFormat, p.WeightUnit = d, preferenceChoices["weightUnit"][i%4]
		p.LengthUnit = preferenceChoices["lengthUnit"][i%5]
		p.VolumeUnit = preferenceChoices["volumeUnit"][i%5]
		p.CurrencyNegative = preferenceChoices["currencyNegative"][i%3]
		p.ThousandsSeparator = []string{"", " ", "'", "."}[i%4]
		p.TimeFormat, p.CurrencyPosition = preferenceChoices["timeFormat"][i%2], preferenceChoices["currencyPosition"][i%2]
		p.CurrencyDecimals, p.ShowSeconds = preferenceChoices["currencyDecimals"][i%2], i%2 == 0
		p.TimeZone = []string{"", "UTC", "America/New_York"}[i%3]
		p.OpenInSubTab = i%2 == 1
		if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil {
			t.Fatalf("save %+v: %v", p, err)
		}
	}
	p.DecimalSeparator, p.ThousandsSeparator, p.OpenInSubTab = ".", ",", true
	if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil {
		t.Fatalf("save %+v: %v", p, err)
	}
	v := version()
	if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil || version() != v {
		t.Errorf("unchanged save: %v, version %d → %d", err, v, version())
	}
	bad := p
	bad.ThousandsSeparator = "."
	var pe *PreferencesError
	if err := s.SavePreferences(ctx, admin.ID, bad, "user:admin"); !errors.As(err, &pe) || version() != v {
		t.Errorf("refused save: %v, version %d → %d", err, v, version())
	}
	u, err := FindUserByID(ctx, db, admin.ID)
	if err != nil || u.Preferences == nil || *u.Preferences != p {
		t.Errorf("stored %+v, want %+v (%v)", u.Preferences, p, err)
	}
	if last := historyOf(t, ctx, db, CollUser, admin.ID); len(last) == 0 || last[len(last)-1]["changedBy"] != "user:admin" {
		t.Errorf("no history entry by the user: %v", last)
	}
}

// TestPreferencesSchema: the choices in Go are the enums of the schema, and
// the struct has exactly the schema's fields.
func TestPreferencesSchema(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.user.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Preferences struct {
					Required   []string `json:"required"`
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"preferences"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	schema := f.JSONSchema.Properties.Preferences
	for field, choices := range preferenceChoices {
		if got := schema.Properties[field].Enum; !slices.Equal(got, choices) {
			t.Errorf("%s: schema enum %q, Go %q", field, got, choices)
		}
	}
	// Every struct field is in the schema, required unless optional (omitempty).
	var fields, required []string
	typ := reflect.TypeFor[Preferences]()
	for i := range typ.NumField() {
		name := typ.Field(i).Tag.Get("json")
		fields = append(fields, name)
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("%s: not in the schema", name)
		}
		if !strings.HasSuffix(typ.Field(i).Tag.Get("bson"), ",omitempty") {
			required = append(required, name)
		}
	}
	if !slices.Equal(required, schema.Required) || len(schema.Properties) != len(fields) {
		t.Errorf("schema: required %q, %d properties; struct: required %q, fields %q", schema.Required, len(schema.Properties), required, fields)
	}
}
