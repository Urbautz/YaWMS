package store

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestSavedViewSchema: the Go limits are the schemas'.
func TestSavedViewSchema(t *testing.T) {
	read := func(name string, v any) {
		t.Helper()
		b, err := os.ReadFile("../../schema/collections/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	var view struct {
		JSONSchema struct {
			Properties struct {
				Name  struct{ Pattern string } `json:"name"`
				State struct{ MaxLength int }  `json:"state"`
				Kind  struct{ Enum []string }  `json:"kind"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("sys.view.json", &view)
	if p := view.JSONSchema.Properties; p.Name.Pattern != viewNamePattern.String() || p.State.MaxLength != MaxViewState ||
		!slices.Equal(p.Kind.Enum, []string{KindView, KindFilter}) {
		t.Errorf("sys.view schema %+v does not match the Go limits", p)
	}
	var user struct {
		JSONSchema struct {
			Properties struct {
				ListDefaults struct{ MaxItems int } `json:"listDefaults"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("base.user.json", &user)
	if n := user.JSONSchema.Properties.ListDefaults.MaxItems; n != MaxListDefaults {
		t.Errorf("listDefaults maxItems %d, MaxListDefaults %d", n, MaxListDefaults)
	}
	var hist struct {
		JSONSchema struct {
			Properties struct {
				Entries struct {
					MaxItems int
					Items    struct {
						Properties struct {
							Fn struct {
								Pattern   string
								MaxLength int
							} `json:"fn"`
							Search struct{ MaxLength int }  `json:"search"`
							View   struct{ Pattern string } `json:"view"`
							Filter struct{ Pattern string } `json:"filter"`
							Exec   struct{ Pattern string } `json:"exec"`
							Set    struct {
								MaxItems int
								Items    struct {
									Properties struct {
										Field struct{ Pattern string } `json:"field"`
										Value struct{ MaxLength int }  `json:"value"`
									} `json:"properties"`
								} `json:"items"`
							} `json:"set"`
							Objects struct {
								MaxItems int
								Items    struct {
									MaxItems int
									Items    struct{ MaxLength int } `json:"items"`
								} `json:"items"`
							} `json:"objects"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"entries"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("sys.commandhistory.json", &hist)
	en := hist.JSONSchema.Properties.Entries
	if p := en.Items.Properties; en.MaxItems != MaxCommandHistory || p.Search.MaxLength != MaxCommandSearch ||
		p.Fn.Pattern != commandFnPattern.String() || p.Fn.MaxLength != maxCommandFn ||
		p.View.Pattern != viewNamePattern.String() || p.Filter.Pattern != viewNamePattern.String() ||
		p.Exec.Pattern != commandExecPattern.String() || p.Set.MaxItems != MaxCommandSet ||
		p.Set.Items.Properties.Field.Pattern != commandFieldPattern.String() || p.Set.Items.Properties.Value.MaxLength != MaxCommandSearch ||
		p.Objects.MaxItems != MaxCommandObjects || p.Objects.Items.MaxItems != MaxCommandKeys || p.Objects.Items.Items.MaxLength != MaxCommandKey {
		t.Errorf("sys.commandhistory schema %+v does not match the Go limits", en)
	}
}

func TestParseCommandText(t *testing.T) {
	for text, want := range map[string]Command{
		"base.device":                            {Fn: "base.device"},
		"  base.device   fork  lift ":            {Fn: "base.device", Search: "fork lift"},
		"base.device -v compact scanner -f open": {Fn: "base.device", Search: "scanner", View: "compact", Filter: "open"},
		"base.device -f open -v compact":         {Fn: "base.device", View: "compact", Filter: "open"},
		"base.device -f a -f b":                  {Fn: "base.device", Filter: "b"},
		"base.device scanner -v":                 {Fn: "base.device", Search: "scanner -v"},
		"":                                       {},
	} {
		if got := ParseCommandText(text); !got.Same(want) {
			t.Errorf("ParseCommandText(%q) = %+v, want %+v", text, got, want)
		}
	}
}
