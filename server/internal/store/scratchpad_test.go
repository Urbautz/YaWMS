package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestScratchpad(t *testing.T) {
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
	const dev = "665f1c2e9b1d4a0012345678"
	keys := func(es []ScratchpadEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, fmt.Sprintf("%s/%s/%s/%s", e.List, e.ID, e.Code, e.Remark))
		}
		return out
	}
	stored := func() []ScratchpadEntry {
		t.Helper()
		u, err := FindUserByID(ctx, db, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Scratchpad
	}
	add := func(e ScratchpadEntry, want ...string) {
		t.Helper()
		got, err := s.AddToScratchpad(ctx, admin.ID, e, "user:admin")
		if err != nil || !slices.Equal(keys(got), want) || !slices.Equal(keys(stored()), want) {
			t.Fatalf("add %+v = %q, %v; stored %q; want %q", e, keys(got), err, keys(stored()), want)
		}
	}

	add(ScratchpadEntry{List: "base.device", ID: dev, Code: "FL-1", Name: "Forklift 1"}, "base.device/"+dev+"/FL-1/")
	add(ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK", Remark: "check rights"},
		"base.role/a1/PICK/check rights", "base.device/"+dev+"/FL-1/")
	// Again: to the top, with the new code, keeping its remark.
	add(ScratchpadEntry{List: "base.device", ID: dev, Code: "FL-1b"},
		"base.device/"+dev+"/FL-1b/", "base.role/a1/PICK/check rights")
	add(ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK"},
		"base.role/a1/PICK/check rights", "base.device/"+dev+"/FL-1b/")
	// A new remark replaces the old one.
	add(ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK", Remark: "done"},
		"base.role/a1/PICK/done", "base.device/"+dev+"/FL-1b/")
	if e := stored()[1]; e.Name != "" || e.At.IsZero() {
		t.Errorf("name of the second add not replaced, or no time: %+v", e)
	}

	for field, e := range map[string]ScratchpadEntry{
		"list":   {List: "Base.device", ID: dev, Code: "x"},
		"id":     {List: "base.device", ID: "a/b", Code: "x"},
		"code":   {List: "base.device", ID: dev, Code: strings.Repeat("x", 201)},
		"remark": {List: "base.device", ID: dev, Code: "x", Remark: strings.Repeat("ü", 501)},
	} {
		var se *ScratchpadError
		if _, err := s.AddToScratchpad(ctx, admin.ID, e, "user:admin"); !errors.As(err, &se) || se.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}

	got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.role", "a1", "user:admin")
	if err != nil || !slices.Equal(keys(got), []string{"base.device/" + dev + "/FL-1b/"}) {
		t.Fatalf("remove = %q, %v", keys(got), err)
	}
	if got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.role", "a1", "user:admin"); err != nil || len(got) != 1 {
		t.Fatalf("remove again = %q, %v", keys(got), err)
	}
	if got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.device", dev, "user:admin"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("remove the last = %#v, %v", got, err)
	}

	// Full: a new object is refused, one already on it still moves up.
	for i := range MaxScratchpad {
		if _, err := s.AddToScratchpad(ctx, admin.ID, ScratchpadEntry{List: "base.device", ID: fmt.Sprint(i), Code: "x"}, "user:admin"); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if _, err := s.AddToScratchpad(ctx, admin.ID, ScratchpadEntry{List: "base.device", ID: "new", Code: "x"}, "user:admin"); !errors.Is(err, ErrScratchpadFull) {
		t.Errorf("add to a full scratchpad: %v", err)
	}
	if got, err := s.AddToScratchpad(ctx, admin.ID, ScratchpadEntry{List: "base.device", ID: "0", Code: "x"}, "user:admin"); err != nil || got[0].ID != "0" || len(got) != MaxScratchpad {
		t.Errorf("move up in a full scratchpad: %v", err)
	}
}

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
