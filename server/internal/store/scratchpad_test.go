package store

import (
	"encoding/json"
	"os"
	"testing"
)

// TestScratchpadSchema: the limits and patterns in Go are those of the schema.
func TestScratchpadSchema(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.user.json")
	if err != nil {
		t.Fatal(err)
	}
	type str struct {
		Pattern   string `json:"pattern"`
		MaxLength int    `json:"maxLength"`
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Scratchpad struct {
					MaxItems int `json:"maxItems"`
					Items    struct {
						Properties map[string]str `json:"properties"`
					} `json:"items"`
				} `json:"scratchpad"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	sp := f.JSONSchema.Properties.Scratchpad
	if sp.MaxItems != MaxScratchpad {
		t.Errorf("schema maxItems %d, MaxScratchpad %d", sp.MaxItems, MaxScratchpad)
	}
	p := sp.Items.Properties
	if p["list"].Pattern != scratchpadListPattern.String() || p["id"].Pattern != scratchpadIDPattern.String() {
		t.Errorf("patterns differ: schema %q %q, Go %q %q", p["list"].Pattern, p["id"].Pattern, scratchpadListPattern, scratchpadIDPattern)
	}
	if p["list"].MaxLength != 64 || p["code"].MaxLength != 200 || p["name"].MaxLength != 200 || p["remark"].MaxLength != 500 {
		t.Errorf("max lengths differ from check(): %+v", p)
	}
}
