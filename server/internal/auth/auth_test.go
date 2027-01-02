package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestValidPermission(t *testing.T) {
	for _, p := range []string{
		"*", "*:read", "*:*", "base.*:read", "base.*:*", "base.user:read", "base.user:write.password",
		"base.devicetype:history", "inbound.goodsReceipt:write.post", "base.user:write.a.b.c", "ind.Pallet:write", "ind.my_pallet-2:read",
	} {
		if !ValidPermission(p) {
			t.Errorf("%q: want valid", p)
		}
	}
	for _, p := range []string{
		"", "**", "base", "base.user", "base.user:", ":read", "Base.user:read", "base.user:Read",
		"base:read", "base.user.x:read", "base.*.x:read", "base.user:write.", "base.user:write.*",
		"base.user:write.a.b.c.d", "inventory.read", "inventory.*", "base.user :read", "base.user:read ",
		"base._user:read", "Ind.Pallet:read", strings.Repeat("a", 41) + ".b:read",
	} {
		if ValidPermission(p) {
			t.Errorf("%q: want invalid", p)
		}
	}
}

func TestAllows(t *testing.T) {
	p := NewPermissions([]string{
		"base.user:write.password", // detailed right only
		"base.role:history",
		"base.*:read",
		"inbound.*:write",
		"top.*:write",
		"broken", // ignored
	})
	for _, c := range []struct {
		resource, right string
		want            bool
	}{
		{"base.user", Read, true},
		{"base.user", "write.password", true},
		{"base.user", Write, false},
		{"base.user", "write.access", false},
		{"base.user", History, false},
		{"base.role", History, true},
		{"base.role", Read, true},
		{"base.role", Write, false},
		{"base.role", Views, false},
		{"inbound.goodsReceipt", Views, false}, // views is not part of write
		{"base.warehouse", Read, true},
		{"base.warehouse", Write, false},
		{"inbound.goodsReceipt", Write, true},
		{"inbound.goodsReceipt", "write.post", true}, // write includes its details
		{"inbound.goodsReceipt", Read, true},         // any right includes read
		{"inbound.goodsReceipt", History, false},
		{"outbound.order", Read, false},
		{"baseline.x", Read, false}, // "base.*" is not a string prefix match
		{"top.locationdefinition", Write, true},
		{"top.location", Write, true},
		{"mas.item", Read, false},
	} {
		if got := p.Allows(c.resource, c.right); got != c.want {
			t.Errorf("Allows(%s, %s) = %v, want %v", c.resource, c.right, got, c.want)
		}
	}

	all := NewPermissions([]string{"*"})
	readAll := NewPermissions([]string{"*:read"})
	none := NewPermissions(nil)
	for _, a := range Menu {
		for _, it := range a.Items {
			for _, r := range it.Rights() {
				if !all.Allows(it.ID, r.Name) {
					t.Errorf("* does not allow %s:%s", it.ID, r.Name)
				}
				if readAll.Allows(it.ID, r.Name) != (r.Name == Read) {
					t.Errorf("*:read and %s:%s", it.ID, r.Name)
				}
				if none.Allows(it.ID, r.Name) {
					t.Errorf("no permissions allow %s:%s", it.ID, r.Name)
				}
			}
		}
	}
}

// TestMenu checks the catalog: unique ids in the right format, every right
// a valid permission, detailed rights below a standard right.
func TestMenu(t *testing.T) {
	seen := map[string]bool{}
	areaRE := regexp.MustCompile(`^[a-z][a-zA-Z0-9]{0,39}$`)
	areas := map[string]bool{}
	for _, a := range Menu {
		areas[a.ID] = true
	}
	for _, a := range Menu {
		if !areaRE.MatchString(a.ID) || seen[a.ID] || a.Title == "" || a.Icon == "" {
			t.Errorf("area %+v: bad or duplicate id, or missing title/icon", a)
		}
		seen[a.ID] = true
		for _, it := range a.Items {
			// Its own area's name, or another's: Topology has lists of Base and Masterdata.
			prefix, _, _ := strings.Cut(it.ID, ".")
			if !areas[prefix] || seen[it.ID] || it.Title == "" || it.Icon == "" {
				t.Errorf("item %s: id must start with an area, be unique, and have title, icon and description", it.ID)
			}
			seen[it.ID] = true
			names := map[string]bool{}
			for _, r := range it.Rights() {
				if !ValidPermission(it.ID+":"+r.Name) || names[r.Name] || r.Title == "" {
					t.Errorf("%s: right %q invalid, duplicate or untitled", it.ID, r.Name)
				}
				names[r.Name] = true
			}
			for _, d := range it.Details {
				base, _, _ := strings.Cut(d.Name, ".")
				if !slices.Contains([]string{Read, History, Write}, base) || !strings.Contains(d.Name, ".") {
					t.Errorf("%s: detailed right %q must be below read, history or write", it.ID, d.Name)
				}
			}
		}
	}
	if _, ok := ItemByID("base.user"); !ok {
		t.Error("ItemByID(base.user) not found")
	}
}

func TestMenuFor(t *testing.T) {
	m := MenuFor(NewPermissions([]string{"base.user:write.password", "base.config:read"}))
	b, _ := json.Marshal(m)
	got := string(b)
	for _, want := range []string{
		`"id":"base.user"`, `"rights":[{"name":"read","title":"Read"},{"name":"write.password","title":"Set passwords of other users"}]`,
		`"id":"base.config"`, `{"id":"yard","title":"Yard","icon":"local_shipping","items":[],"planned":true}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("menu lacks %s:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{`"base.role"`, `"base.warehouse"`, `"Details"`, `"write.access"`} {
		if strings.Contains(got, unwanted) {
			t.Errorf("menu contains %s:\n%s", unwanted, got)
		}
	}
	// Nothing granted: Base, Masterdata, Topology and System are left out, the
	// planned areas stay, and Workflow has only My tasks, with read.
	if m := MenuFor(NewPermissions(nil)); len(m) != len(Menu)-4 || m[0].ID != "yard" ||
		m[len(m)-1].ID != "workflow" || len(m[len(m)-1].Items) != 1 || m[len(m)-1].Items[0].ID != "workflow.mytask" ||
		fmt.Sprint(m[len(m)-1].Items[0].Rights) != "[{read Read}]" {
		t.Errorf("empty permissions: %+v", m)
	}
	// Base does not reach the lists of Topology.
	if p := NewPermissions([]string{"base.*:read"}); p.Allows("top.locationdefinition", Read) || !p.Allows("base.user", Read) {
		t.Error("base.*:read and the menu points of Topology")
	}
	// The former area and list names grant nothing any more (the upgrade of base.role renames them).
	if p := NewPermissions([]string{"topology.*:read", "mas.location:read"}); p.Allows("top.location", Read) {
		t.Error("topology.* and mas.location still grant top.location")
	}
	if m := MenuFor(NewPermissions([]string{"*"})); len(m[0].Items) != len(Menu[0].Items) {
		t.Errorf("*: %d items, want %d", len(m[0].Items), len(Menu[0].Items))
	}
}

// TestEveryone: every role may read My tasks, and nothing else on it, even
// with "*".
func TestEveryone(t *testing.T) {
	for _, p := range []Permissions{NewPermissions(nil), NewPermissions([]string{"*"})} {
		if !p.Allows("workflow.mytask", Read) || p.Allows("workflow.mytask", Write) || p.Allows("workflow.mytask", Comment) {
			t.Errorf("%+v: My tasks rights wrong", p)
		}
	}
	if it, _ := ItemByID("workflow.mytask"); len(it.Rights()) != 0 {
		t.Errorf("My tasks offers rights to grant: %v", it.Rights())
	}
}

// TestSchemaPattern: base.role permissions use PermissionPattern.
func TestSchemaPattern(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.role.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Permissions struct {
					Items struct {
						Pattern   string `json:"pattern"`
						MaxLength int    `json:"maxLength"`
					} `json:"items"`
				} `json:"permissions"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	items := f.JSONSchema.Properties.Permissions.Items
	if items.Pattern != PermissionPattern || items.MaxLength != MaxPermissionLength {
		t.Errorf("base.role permissions: pattern %q maxLength %d, want %q %d", items.Pattern, items.MaxLength, PermissionPattern, MaxPermissionLength)
	}
}
