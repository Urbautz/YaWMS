package store

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The languages created at the first start (Bootstrap): the languages of
// ISO 639-1, with their English names. Texts of the type Multi Language Text
// (schema type mltext) name them by their code. Admins add further ones
// (ISO 639-2/3 codes, BCP 47 tags such as de-ch) and deactivate those not
// used; a seeded language keeps being active or not across -init.

// EnglishLanguage is the language Multi Language Texts fall back to when the
// user's content language has none (web/src/grid/format.ts).
const EnglishLanguage = "en"

// seedLanguages are code and English name of the ISO 639-1 languages.
var seedLanguages = [][2]string{
	{"aa", "Afar"}, {"ab", "Abkhazian"}, {"ae", "Avestan"}, {"af", "Afrikaans"}, {"ak", "Akan"}, {"am", "Amharic"},
	{"an", "Aragonese"}, {"ar", "Arabic"}, {"as", "Assamese"}, {"av", "Avaric"}, {"ay", "Aymara"}, {"az", "Azerbaijani"},
	{"ba", "Bashkir"}, {"be", "Belarusian"}, {"bg", "Bulgarian"}, {"bi", "Bislama"}, {"bm", "Bambara"}, {"bn", "Bengali"},
	{"bo", "Tibetan"}, {"br", "Breton"}, {"bs", "Bosnian"},
	{"ca", "Catalan"}, {"ce", "Chechen"}, {"ch", "Chamorro"}, {"co", "Corsican"}, {"cr", "Cree"}, {"cs", "Czech"},
	{"cu", "Church Slavic"}, {"cv", "Chuvash"}, {"cy", "Welsh"},
	{"da", "Danish"}, {"de", "German"}, {"dv", "Divehi"}, {"dz", "Dzongkha"},
	{"ee", "Ewe"}, {"el", "Greek"}, {"en", "English"}, {"eo", "Esperanto"}, {"es", "Spanish"}, {"et", "Estonian"}, {"eu", "Basque"},
	{"fa", "Persian"}, {"ff", "Fulah"}, {"fi", "Finnish"}, {"fj", "Fijian"}, {"fo", "Faroese"}, {"fr", "French"}, {"fy", "Western Frisian"},
	{"ga", "Irish"}, {"gd", "Scottish Gaelic"}, {"gl", "Galician"}, {"gn", "Guarani"}, {"gu", "Gujarati"}, {"gv", "Manx"},
	{"ha", "Hausa"}, {"he", "Hebrew"}, {"hi", "Hindi"}, {"ho", "Hiri Motu"}, {"hr", "Croatian"}, {"ht", "Haitian Creole"},
	{"hu", "Hungarian"}, {"hy", "Armenian"}, {"hz", "Herero"},
	{"ia", "Interlingua"}, {"id", "Indonesian"}, {"ie", "Interlingue"}, {"ig", "Igbo"}, {"ii", "Sichuan Yi"}, {"ik", "Inupiaq"},
	{"io", "Ido"}, {"is", "Icelandic"}, {"it", "Italian"}, {"iu", "Inuktitut"},
	{"ja", "Japanese"}, {"jv", "Javanese"},
	{"ka", "Georgian"}, {"kg", "Kongo"}, {"ki", "Kikuyu"}, {"kj", "Kuanyama"}, {"kk", "Kazakh"}, {"kl", "Kalaallisut"},
	{"km", "Khmer"}, {"kn", "Kannada"}, {"ko", "Korean"}, {"kr", "Kanuri"}, {"ks", "Kashmiri"}, {"ku", "Kurdish"},
	{"kv", "Komi"}, {"kw", "Cornish"}, {"ky", "Kyrgyz"},
	{"la", "Latin"}, {"lb", "Luxembourgish"}, {"lg", "Ganda"}, {"li", "Limburgish"}, {"ln", "Lingala"}, {"lo", "Lao"},
	{"lt", "Lithuanian"}, {"lu", "Luba-Katanga"}, {"lv", "Latvian"},
	{"mg", "Malagasy"}, {"mh", "Marshallese"}, {"mi", "Maori"}, {"mk", "Macedonian"}, {"ml", "Malayalam"}, {"mn", "Mongolian"},
	{"mr", "Marathi"}, {"ms", "Malay"}, {"mt", "Maltese"}, {"my", "Burmese"},
	{"na", "Nauru"}, {"nb", "Norwegian Bokmål"}, {"nd", "North Ndebele"}, {"ne", "Nepali"}, {"ng", "Ndonga"}, {"nl", "Dutch"},
	{"nn", "Norwegian Nynorsk"}, {"no", "Norwegian"}, {"nr", "South Ndebele"}, {"nv", "Navajo"}, {"ny", "Chichewa"},
	{"oc", "Occitan"}, {"oj", "Ojibwa"}, {"om", "Oromo"}, {"or", "Odia"}, {"os", "Ossetian"},
	{"pa", "Punjabi"}, {"pi", "Pali"}, {"pl", "Polish"}, {"ps", "Pashto"}, {"pt", "Portuguese"},
	{"qu", "Quechua"},
	{"rm", "Romansh"}, {"rn", "Rundi"}, {"ro", "Romanian"}, {"ru", "Russian"}, {"rw", "Kinyarwanda"},
	{"sa", "Sanskrit"}, {"sc", "Sardinian"}, {"sd", "Sindhi"}, {"se", "Northern Sami"}, {"sg", "Sango"}, {"si", "Sinhala"},
	{"sk", "Slovak"}, {"sl", "Slovenian"}, {"sm", "Samoan"}, {"sn", "Shona"}, {"so", "Somali"}, {"sq", "Albanian"},
	{"sr", "Serbian"}, {"ss", "Swati"}, {"st", "Southern Sotho"}, {"su", "Sundanese"}, {"sv", "Swedish"}, {"sw", "Swahili"},
	{"ta", "Tamil"}, {"te", "Telugu"}, {"tg", "Tajik"}, {"th", "Thai"}, {"ti", "Tigrinya"}, {"tk", "Turkmen"},
	{"tl", "Tagalog"}, {"tn", "Tswana"}, {"to", "Tonga"}, {"tr", "Turkish"}, {"ts", "Tsonga"}, {"tt", "Tatar"},
	{"tw", "Twi"}, {"ty", "Tahitian"},
	{"ug", "Uyghur"}, {"uk", "Ukrainian"}, {"ur", "Urdu"}, {"uz", "Uzbek"},
	{"ve", "Venda"}, {"vi", "Vietnamese"}, {"vo", "Volapük"},
	{"wa", "Walloon"}, {"wo", "Wolof"},
	{"xh", "Xhosa"},
	{"yi", "Yiddish"}, {"yo", "Yoruba"},
	{"za", "Zhuang"}, {"zh", "Chinese"}, {"zu", "Zulu"},
}

// Language is a language as a user picks it: code and English name.
type Language struct {
	Code string `bson:"code" json:"code"`
	Name string `bson:"name" json:"name"`
}

// Languages returns the active languages, by name: what a user can choose
// as the content language (preferences).
func (s *Store) Languages(ctx context.Context) ([]Language, error) {
	out := []Language{}
	if err := findAll(ctx, s.db, CollLanguage, bson.D{e("active", true)},
		options.Find().SetSort(bson.D{e("name", 1), e("code", 1)}).SetProjection(bson.D{e("code", 1), e("name", 1)}), &out); err != nil {
		return nil, fmt.Errorf("languages: %w", err)
	}
	return out, nil
}
