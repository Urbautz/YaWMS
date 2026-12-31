package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

func TestResolve(t *testing.T) {
	o := SelectionOptions{
		Warehouses: []CodeName{{"WH1", "One"}, {"WH2", "Two"}},
		Roles: []RoleOption{
			{Code: "ADMIN", Name: "Admin", DeviceTypes: []string{"WEB"}}, // no WEB devices exist
			{Code: "PICK", Name: "Picker", DeviceTypes: []string{"FORKLIFT", "JACK"}},
			{Code: "CLERK", Name: "Clerk", DeviceTypes: []string{}},
		},
		Devices: []DeviceOption{
			{Code: "FL-1", Name: "Forklift 1", DeviceType: "FORKLIFT"},
			{Code: "PJ-1", Name: "Jack 1", DeviceType: "JACK"},
			{Code: "RT-1", Name: "Reach 1", DeviceType: "REACH"},
		},
	}
	for _, c := range []struct {
		wh, role, device string
		err              string // "" or "field: reason"
		wantDevice       string
	}{
		{"WH1", "ADMIN", "", "", ""},
		{"WH2", "CLERK", "", "", ""},
		{"WH1", "PICK", "FL-1", "", "FL-1"},
		{"WH1", "PICK", "PJ-1", "", "PJ-1"},
		{"", "PICK", "FL-1", "warehouse: required", ""},
		{"WH9", "PICK", "FL-1", "warehouse: invalid", ""},
		{"wh1", "PICK", "FL-1", "warehouse: invalid", ""},
		{"WH1", "", "", "role: required", ""},
		{"WH1", "BOSS", "", "role: invalid", ""},
		{"WH1", "PICK", "", "device: required", ""},
		{"WH1", "PICK", "RT-1", "device: invalid", ""}, // a type the role may not operate
		{"WH1", "CLERK", "FL-1", "device: invalid", ""},
		{"WH1", "ADMIN", "FL-1", "device: invalid", ""},
	} {
		sel, err := o.Resolve(c.wh, c.role, c.device)
		var se *SelectionError
		switch {
		case c.err == "" && err != nil:
			t.Errorf("Resolve(%q, %q, %q): %v", c.wh, c.role, c.device, err)
		case c.err != "" && (!errors.As(err, &se) || se.Error() != c.err):
			t.Errorf("Resolve(%q, %q, %q): error %v, want %s", c.wh, c.role, c.device, err, c.err)
		case c.err == "":
			if sel.Warehouse.Code != c.wh || sel.Role.Code != c.role || sel.Warehouse.Name == "" || sel.Role.Name == "" {
				t.Errorf("Resolve(%q, %q, %q) = %+v", c.wh, c.role, c.device, sel)
			}
			got := ""
			if sel.Device != nil {
				got = sel.Device.Code
			}
			if got != c.wantDevice {
				t.Errorf("Resolve(%q, %q, %q): device %q, want %q", c.wh, c.role, c.device, got, c.wantDevice)
			}
		}
	}
}

func TestCheckNewPassword(t *testing.T) {
	for _, c := range []struct {
		current, next string
		min           int
		reason        string
	}{
		{"old-pw", "abcde", 5, ""},
		{"old-pw", "abcd", 5, "tooShort"},
		{"old-pw", "äöüßé", 5, ""}, // characters, not bytes
		{"old-pw", "äöüß", 5, "tooShort"},
		{"old-pw", "", 1, "tooShort"},
		{"old-pw", "old-pw", 5, "unchanged"},
		{"old-pw", strings.Repeat("x", password.MaxLength), 5, ""},
		{"old-pw", strings.Repeat("x", password.MaxLength+1), 5, "tooLong"},
		{"old-pw", strings.Repeat("ä", password.MaxLength/2+1), 5, "tooLong"}, // bytes count for the upper limit
	} {
		err := CheckNewPassword(c.current, c.next, c.min)
		var pe *PasswordPolicyError
		got := ""
		if errors.As(err, &pe) {
			got = pe.Reason
			if pe.MinLength != c.min {
				t.Errorf("MinLength = %d, want %d", pe.MinLength, c.min)
			}
		} else if err != nil {
			t.Errorf("unexpected error %v", err)
		}
		if got != c.reason {
			t.Errorf("CheckNewPassword(%q, %.10q…, %d) = %q, want %q", c.current, c.next, c.min, got, c.reason)
		}
	}
}

func codes(list []CodeName) string {
	var out []string
	for _, c := range list {
		out = append(out, c.Code)
	}
	return strings.Join(out, " ")
}

// setStatus changes a device's status as a user would.
func setStatus(t *testing.T, ctx context.Context, s *Store, code, status string) {
	t.Helper()
	d, err := s.findDevice(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVersioned(ctx, CollDevice, d.ID, d.Version, bson.D{e("status", status)}, "user:test"); err != nil {
		t.Fatalf("%s to %s: %v", code, status, err)
	}
}

// TestSelectionCompany: one of the user's companies, or any ("*" or none chosen).
func TestSelectionCompany(t *testing.T) {
	o := SelectionOptions{Companies: []CodeName{{Code: "ACME", Name: "Acme"}}}
	for code, want := range map[string]CodeName{"": {Code: AnyCompany}, "*": {Code: AnyCompany}, "ACME": {Code: "ACME", Name: "Acme"}} {
		if got, err := o.Company(code); err != nil || got != want {
			t.Errorf("Company(%q) = %+v, %v; want %+v", code, got, err, want)
		}
	}
	var se *SelectionError
	if _, err := o.Company("BETA"); !errors.As(err, &se) || se.Field != "company" || se.Reason != "invalid" {
		t.Errorf("Company(BETA): %v", err)
	}
}

// "All" is a choice only with two or more warehouses; a session works in the
// chosen one while the user may, else in none, and with "All" in the user's.
func TestSelectionWarehouses(t *testing.T) {
	two := SelectionOptions{Warehouses: []CodeName{{"WH1", "One"}, {"WH2", "Two"}}, Roles: []RoleOption{{Code: "CLERK", Name: "Clerk"}}}
	sel, err := two.Resolve(AllWarehouses, "CLERK", "")
	if err != nil || sel.Warehouse != (CodeName{Code: AllWarehouses}) {
		t.Errorf("all of two: %+v, %v", sel.Warehouse, err)
	}
	one := SelectionOptions{Warehouses: two.Warehouses[:1], Roles: two.Roles}
	var se *SelectionError
	if _, err := one.Resolve(AllWarehouses, "CLERK", ""); !errors.As(err, &se) || se.Field != "warehouse" || se.Reason != "invalid" {
		t.Errorf("all of one: %v", err)
	}
	for _, c := range []struct {
		chosen string
		user   []string
		want   string
	}{
		{"WH1", []string{"WH1", "WH2"}, "[WH1]"},
		{"WH1", []string{AccessAll}, "[WH1]"},
		{"WH1", []string{"WH2"}, "[]"}, // no longer the user's
		{AllWarehouses, []string{"WH1", "WH2"}, "[WH1 WH2]"},
		{AllWarehouses, []string{AccessAll}, "[*]"},
		{AllWarehouses, nil, "[]"},
	} {
		got := Selection{Warehouse: CodeName{Code: c.chosen}}.Warehouses(c.user)
		if fmt.Sprint(got) != c.want || got == nil {
			t.Errorf("%s of %v: %v, want %s", c.chosen, c.user, got, c.want)
		}
	}
}
