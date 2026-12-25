package list

import (
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The list of the countries (docs/DATA_MODEL.md, base.country). The
// countries of ISO 3166-1 are part of the initial data; addresses and the
// country of origin of items name them by their alpha-2 code.

// countryPattern is the form of an ISO 3166-1 alpha-2 code.
const countryPattern = "^[A-Z]{2}$"

// customsUnions are the values of base.country customsUnion.
var customsUnions = []store.StatusValue{
	{Value: store.CustomsUnionEU, Title: "European Union"},
	{Value: store.CustomsUnionEAEU, Title: "Eurasian Economic Union"},
	{Value: store.CustomsUnionCHLI, Title: "Switzerland and Liechtenstein"},
	{Value: store.CustomsUnionGCC, Title: "Gulf Cooperation Council"},
	{Value: store.CustomsUnionSACU, Title: "Southern African Customs Union"},
}

func countryList() *List {
	return &List{
		ID:         store.CollCountry,
		Collection: store.CollCountry,
		Title:      "Countries",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{
				{Name: "code", Title: "ISO code (2 letters)", Type: TypeCode, Required: true, Immutable: true, Pattern: countryPattern, MaxLength: 2,
					Description: "e.g. DE"},
				{Name: "name", Title: "Country", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				{Name: "alpha3", Title: "ISO code (3 letters)", Type: TypeCode, Required: true, Pattern: "^[A-Z]{3}$", MaxLength: 3,
					Description: "e.g. DEU"},
				{Name: "numericCode", Title: "Numeric code", Type: TypeString, Pattern: "^[0-9]{3}$", MaxLength: 3, Description: "e.g. 276"},
				{Name: "languages", Title: "Default languages", Type: TypeCodes, RefersTo: store.CollLanguage, Lowercase: true,
					Pattern: langPattern, MaxLength: 35, Default: []string{}},
				{Name: "customsUnion", Title: "Customs union", Type: TypeChoice, Options: customsUnions},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "name"}},
		Search:      []string{"code", "name", "alpha3", "numericCode"},
		// With numericCode: index numericCode_unique, only where there is one.
		Unique: []string{"code", "alpha3", "numericCode"},
		References: []Reference{
			{Collection: store.CollCompany, Field: "address.countryCode", Title: "Companies", List: store.CollCompany},
			{Collection: store.CollWarehouse, Field: "address.countryCode", Title: "Warehouses", List: store.CollWarehouse},
			{Collection: store.CollItem, Field: "customs.originCountry", Title: "Items", List: store.CollItem},
		},
	}
}
