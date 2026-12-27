package store

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/auth"
)

// TestFavoritesSchema: MaxFavorites is the schema's maxItems, and every menu
// point id fits the schema's pattern.
func TestFavoritesSchema(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.user.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Favorites struct {
					MaxItems int `json:"maxItems"`
					Items    struct {
						Pattern   string `json:"pattern"`
						MaxLength int    `json:"maxLength"`
					} `json:"items"`
				} `json:"favorites"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	fav := f.JSONSchema.Properties.Favorites
	if fav.MaxItems != MaxFavorites {
		t.Errorf("schema maxItems %d, MaxFavorites %d", fav.MaxItems, MaxFavorites)
	}
	re := regexp.MustCompile(fav.Items.Pattern)
	for _, a := range auth.Menu {
		for _, it := range a.Items {
			if !re.MatchString(it.ID) || len(it.ID) > fav.Items.MaxLength {
				t.Errorf("menu point %q does not fit the favorites schema", it.ID)
			}
		}
	}
}
