package store

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Preferences is base.user preferences: how values are shown to the user and
// entered by the user (the settings in the main menu). The browser formats
// with them (web/src/grid/prefs.ts); the server only stores and checks them.
// A user without preferences gets the browser's conventions.
type Preferences struct {
	DecimalSeparator   string `bson:"decimalSeparator" json:"decimalSeparator"`
	ThousandsSeparator string `bson:"thousandsSeparator" json:"thousandsSeparator"`
	CurrencyPosition   string `bson:"currencyPosition" json:"currencyPosition"`
	CurrencySpace      bool   `bson:"currencySpace" json:"currencySpace"`
	CurrencyDecimals   string `bson:"currencyDecimals" json:"currencyDecimals"`
	CurrencyNegative   string `bson:"currencyNegative" json:"currencyNegative"`
	DateFormat         string `bson:"dateFormat" json:"dateFormat"`
	TimeFormat         string `bson:"timeFormat" json:"timeFormat"`
	ShowSeconds        bool   `bson:"showSeconds" json:"showSeconds"`
	TimeZone           string `bson:"timeZone" json:"timeZone"` // "" = the browser's
	WeightUnit         string `bson:"weightUnit" json:"weightUnit"`
	LengthUnit         string `bson:"lengthUnit" json:"lengthUnit"`
	// VolumeUnit is optional in the schema (added in v13): "" = the browser's
	// convention.
	VolumeUnit string `bson:"volumeUnit,omitempty" json:"volumeUnit"`
	// ContentLanguage is the code of the language (base.language) Multi
	// Language Texts are shown in. Optional in the schema (added in v15): ""
	// = the browser's language. Only its form is checked: a language deleted
	// later falls back like a text that lacks it.
	ContentLanguage string `bson:"contentLanguage,omitempty" json:"contentLanguage"`
	// OpenInSubTab: records opened from a list open in a sub-tab. Optional in
	// the schema (added in v7), so it is left out while false.
	OpenInSubTab bool `bson:"openInSubTab,omitempty" json:"openInSubTab"`
}

// The allowed values, kept equal to schema/collections/base.user.json (a
// test checks it).
var preferenceChoices = map[string][]string{
	"decimalSeparator":   {".", ","},
	"thousandsSeparator": {"", " ", "'", ".", ","},
	"currencyPosition":   {"before", "after"},
	"currencyDecimals":   {"currency", "all"},
	"currencyNegative":   {"leading", "trailing", "parentheses"},
	"dateFormat":         {"YYYY-MM-DD", "DD.MM.YYYY", "DD/MM/YYYY", "MM/DD/YYYY", "DD-MM-YYYY", "YYYY/MM/DD"},
	"timeFormat":         {"24h", "12h"},
	"weightUnit":         {"mg", "g", "kg", "lb"},
	"lengthUnit":         {"mm", "cm", "m", "in", "yd"},
	"volumeUnit":         {"ml", "l", "m³", "gal", "ft³"},
}

// PreferenceChoices returns the values each choice of the preferences
// allows, by field (a copy), e.g. for a test that saves every one of them.
func PreferenceChoices() map[string][]string {
	out := make(map[string][]string, len(preferenceChoices))
	for k, v := range preferenceChoices {
		out[k] = slices.Clone(v)
	}
	return out
}

// LanguagePattern is the form of a language code (base.language code, the
// schema type mltext), kept equal to the schema files (a test checks it).
var LanguagePattern = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})*$`)

// PreferencesError names the preference that is not allowed.
type PreferencesError struct {
	Field string
}

func (e *PreferencesError) Error() string { return "invalid preference " + e.Field }

// Check returns a *PreferencesError for the first value that is not allowed:
// one that is not among the choices, a thousands separator equal to the
// decimal mark, or an unknown time zone.
func (p Preferences) Check() error {
	values := map[string]string{
		"decimalSeparator":   p.DecimalSeparator,
		"thousandsSeparator": p.ThousandsSeparator,
		"currencyPosition":   p.CurrencyPosition,
		"currencyDecimals":   p.CurrencyDecimals,
		"currencyNegative":   p.CurrencyNegative,
		"dateFormat":         p.DateFormat,
		"timeFormat":         p.TimeFormat,
		"weightUnit":         p.WeightUnit,
		"lengthUnit":         p.LengthUnit,
	}
	for _, field := range []string{"decimalSeparator", "thousandsSeparator", "currencyPosition", "currencyDecimals",
		"currencyNegative", "dateFormat", "timeFormat", "weightUnit", "lengthUnit"} {
		if !slices.Contains(preferenceChoices[field], values[field]) {
			return &PreferencesError{Field: field}
		}
	}
	if p.VolumeUnit != "" && !slices.Contains(preferenceChoices["volumeUnit"], p.VolumeUnit) {
		return &PreferencesError{Field: "volumeUnit"}
	}
	if p.ContentLanguage != "" && (len(p.ContentLanguage) > 35 || !LanguagePattern.MatchString(p.ContentLanguage)) {
		return &PreferencesError{Field: "contentLanguage"}
	}
	if p.ThousandsSeparator == p.DecimalSeparator {
		return &PreferencesError{Field: "thousandsSeparator"}
	}
	if p.TimeZone != "" {
		if len(p.TimeZone) > 64 || p.TimeZone == "Local" {
			return &PreferencesError{Field: "timeZone"}
		}
		if _, err := time.LoadLocation(p.TimeZone); err != nil {
			return &PreferencesError{Field: "timeZone"}
		}
	}
	return nil
}

// SavePreferences stores p as the user's preferences (versioned, with
// history), unless they are the same as the stored ones. It returns a
// *PreferencesError if p is not allowed.
func (s *Store) SavePreferences(ctx context.Context, userID bson.ObjectID, p Preferences, actor string) error {
	if err := p.Check(); err != nil {
		return err
	}
	return s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		if u.Preferences != nil && *u.Preferences == p {
			return nil, nil
		}
		return bson.D{e("preferences", p)}, nil
	})
}
