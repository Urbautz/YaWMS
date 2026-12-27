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
