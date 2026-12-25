package list

import (
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The list of the languages (docs/DATA_MODEL.md, base.language) and the
// field type of texts in several of them: a Multi Language Text names its
// languages by their code. The languages of ISO 639-1 are part of the
// initial data; admins add others and deactivate those not used.

// langPattern is the form of a language code (store.LanguagePattern).
const langPattern = "^[a-z]{2,3}(-[a-z0-9]{2,8})*$"

// langField is a language code: lower case, up to 35 characters.
var langField = Field{Name: "code", Title: "Code", Type: TypeCode, Required: true, Immutable: true, Lowercase: true,
	Pattern: langPattern, MaxLength: 35}

func languageList() *List {
	return &List{
		ID:         store.CollLanguage,
		Collection: store.CollLanguage,
		Title:      "Languages",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{langField,
				{Name: "name", Title: "Name", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				{Name: "nativeName", Title: "Native name", Type: TypeString, MinLength: 1, MaxLength: 100},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "nativeName"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollCountry, Field: "languages", Title: "Countries", List: store.CollCountry},
		},
		// The Multi Language Texts in it: Catalog.addLanguageReferences.
	}
}

// mltextField is a Multi Language Text (schema type mltext) of texts of
// at most maxLength characters; textType is TypeString for one line,
// TypeText for several.
func mltextField(name, title string, maxLength int, textType FieldType) Field {
	return Field{Name: name, Title: title, Type: TypeMLText, MaxRows: 50, Join: ": ",
		Fields: []Field{
			{Name: MLTextLang, Title: "Language", Type: TypeCode, Required: true, Lowercase: true, Pattern: langPattern, MaxLength: 35,
				RefersTo: store.CollLanguage},
			{Name: MLTextText, Title: "Text", Type: textType, Required: true, MinLength: 1, MaxLength: maxLength},
		}}
}
