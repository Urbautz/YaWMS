package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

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

// TestSessionSelectionPassword (MongoDB): session documents, the choices
// after login, saving the choice, and changing the password.
func TestSessionSelectionPassword(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	if _, err := Bootstrap(ctx, s, BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadSystemConfig(ctx, db)
	if err != nil || cfg.PasswordMinLength != DefaultPasswordMinLength {
		t.Fatalf("config: %+v, %v", cfg, err)
	}

	// Master data: a second warehouse (inactive: never offered), a picker
	// role that operates forklifts, two forklifts (one inactive) and a reach
	// truck of an inactive type.
	insert := func(coll string, doc bson.D) {
		t.Helper()
		if _, err := s.InsertVersioned(ctx, coll, doc, "test"); err != nil {
			t.Fatalf("insert %s: %v", coll, err)
		}
	}
	insert(CollWarehouse, bson.D{e("code", "WH2"), e("name", "Closed"), e("address", PlaceholderAddress()), e("active", false)})
	insert(CollWarehouse, bson.D{e("code", "WH3"), e("name", "Three"), e("address", PlaceholderAddress()), e("active", true)})
	insert(CollDeviceType, bson.D{e("code", "FORKLIFT"), e("name", "Forklift"), e("active", true)})
	insert(CollDeviceType, bson.D{e("code", "REACH"), e("name", "Reach truck"), e("active", false)})
	insert(CollRole, bson.D{e("code", "PICK"), e("name", "Picker"), e("permissions", bson.A{}), e("allowedDeviceTypes", bson.A{"FORKLIFT", "REACH"})})
	insert(CollDevice, bson.D{e("code", "FL-2"), e("name", "Forklift 2"), e("deviceType", "FORKLIFT"), e("active", true)})
	insert(CollDevice, bson.D{e("code", "FL-1"), e("name", "Forklift 1"), e("deviceType", "FORKLIFT"), e("active", true)})
	insert(CollDevice, bson.D{e("code", "FL-9"), e("name", "Broken"), e("deviceType", "FORKLIFT"), e("active", false)})
	insert(CollDevice, bson.D{e("code", "RT-1"), e("name", "Reach 1"), e("deviceType", "REACH"), e("active", true)})
	insert(CollUser, bson.D{e("username", "pia"), e("passwordHash", fakeHash), e("roles", bson.A{"PICK"}),
		e("warehouses", bson.A{"WH1", "WH2"}), e("companies", bson.A{}), e("active", true)})

	var admin, pia LoginUser
	if admin, err = FindLoginUser(ctx, db, "admin"); err != nil {
		t.Fatal(err)
	}
	if pia, err = FindLoginUser(ctx, db, "pia"); err != nil {
		t.Fatal(err)
	}

	// Choices.
	u, err := FindUserByID(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	o, err := LoadSelectionOptions(ctx, db, u)
	if err != nil {
		t.Fatal(err)
	}
	if codes(o.Warehouses) != "WH1 WH3" || len(o.Roles) != 1 || o.Roles[0].Code != AdminRole || len(o.Devices) != 0 {
		t.Errorf("admin options = %+v", o)
	}
	pu, err := FindUserByID(ctx, db, pia.ID)
	if err != nil {
		t.Fatal(err)
	}
	po, err := LoadSelectionOptions(ctx, db, pu)
	if err != nil {
		t.Fatal(err)
	}
	var devs []string
	for _, d := range po.Devices {
		devs = append(devs, d.Code)
	}
	if codes(po.Warehouses) != "WH1" || len(po.Roles) != 1 || strings.Join(devs, " ") != "FL-1 FL-2" {
		t.Errorf("pia options = %+v", po)
	}

	// Session documents.
	now := time.Now()
	sess := Session{TokenHash: HashSessionToken("tok"), SessionID: "5e55a001", UserID: pia.ID, Username: "pia", MustChangePassword: true,
		Host: "wms.example", RemoteAddr: "192.0.2.1", UserAgent: strings.Repeat("a", 600),
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	got, err := FindSessionByToken(ctx, db, HashSessionToken("tok"))
	if err != nil || got.SessionID != "5e55a001" || len(got.UserAgent) != 500 || got.Warehouse != nil {
		t.Fatalf("FindSessionByToken = %+v, %v", got, err)
	}
	if _, err := FindSessionByID(ctx, db, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	expired := sess
	expired.TokenHash, expired.SessionID, expired.ExpiresAt = HashSessionToken("old"), "5e55a000", now.Add(-time.Minute)
	if err := CreateSession(ctx, db, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := FindSessionByID(ctx, db, "5e55a000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired session found: %v", err)
	}

	sel, err := po.Resolve("WH1", "PICK", "FL-2")
	if err != nil {
		t.Fatal(err)
	}
	if err := SetSessionSelection(ctx, db, "5e55a001", sel); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLastSelection(ctx, pia.ID, sel, "user:pia"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLastSelection(ctx, pia.ID, sel, "user:pia"); err != nil { // unchanged: no new version
		t.Fatal(err)
	}
	got, _ = FindSessionByID(ctx, db, "5e55a001")
	if got.Warehouse == nil || *got.Warehouse != (CodeName{"WH1", "Warehouse 1"}) || got.Role == nil || got.Role.Code != "PICK" ||
		got.Device == nil || *got.Device != (CodeName{"FL-2", "Forklift 2"}) || got.SelectedAt == nil {
		t.Errorf("session after selection = %+v", got)
	}
	pu, _ = FindUserByID(ctx, db, pia.ID)
	if l := pu.LastSelection; l == nil || l.Warehouse != "WH1" || l.Role != "PICK" || l.Device != "FL-2" || pu.Version != 2 {
		t.Errorf("lastSelection = %+v, version %d", pu.LastSelection, pu.Version)
	}
	// A role without devices removes the device from the session.
	if err := SetSessionSelection(ctx, db, "5e55a001", Selection{Warehouse: sel.Warehouse, Role: sel.Role}); err != nil {
		t.Fatal(err)
	}
	if got, _ = FindSessionByID(ctx, db, "5e55a001"); got.Device != nil {
		t.Errorf("device left in session: %+v", got.Device)
	}
	if err := SetSessionSelection(ctx, db, "nope", sel); !errors.Is(err, ErrNotFound) {
		t.Errorf("selection for unknown session: %v", err)
	}

	// Password change.
	if err := s.ChangePassword(ctx, admin.ID, "wrong", "new-pw", "user:admin"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong current password: %v", err)
	}
	var pe *PasswordPolicyError
	if err := s.ChangePassword(ctx, admin.ID, "initial", "abc", "user:admin"); !errors.As(err, &pe) || pe.Reason != "tooShort" || pe.MinLength != 5 {
		t.Errorf("short password: %v", err)
	}
	if err := s.ChangePassword(ctx, admin.ID, "initial", "new-pw", "user:admin"); err != nil {
		t.Fatal(err)
	}
	after, err := FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := password.Verify("new-pw", after.PasswordHash); !ok || after.MustChangePassword {
		t.Errorf("after change: verify %v, mustChangePassword %v", ok, after.MustChangePassword)
	}
	hist := historyOf(t, ctx, db, CollUser, admin.ID)
	if last := hist[len(hist)-1]; last["changedBy"] != "user:admin" || strings.Contains(fmt.Sprint(last), after.PasswordHash) {
		t.Errorf("history entry of the change: %v", last)
	}

	if err := SetSessionPasswordChanged(ctx, db, "5e55a001"); err != nil {
		t.Fatal(err)
	}
	if got, _ = FindSessionByID(ctx, db, "5e55a001"); got.MustChangePassword {
		t.Error("session still requires a password change")
	}
	if err := DeleteSession(ctx, db, HashSessionToken("tok")); err != nil {
		t.Fatal(err)
	}
	if _, err := FindSessionByID(ctx, db, "5e55a001"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted session found: %v", err)
	}
}

// TestConfigUpgradeV3 (MongoDB): a base.config from before v3 gets
// passwordMinLength 5, through a versioned update.
func TestConfigUpgradeV3(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	if _, err := Bootstrap(ctx, New(db, defs), BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	before, err := LoadSystemConfig(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// Turn it back into a v2 config (which the v3 validator would refuse).
	if _, err := db.Collection(CollConfig).UpdateOne(ctx, bson.D{}, bson.D{e("$unset", bson.D{e("passwordMinLength", "")})},
		options.UpdateOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, CollConfig, 2, "test"); err != nil {
		t.Fatal(err)
	}
	ensure(t, ctx, db, defs)
	cfg, err := LoadSystemConfig(ctx, db)
	if err != nil || cfg.PasswordMinLength != DefaultPasswordMinLength || cfg.Version != before.Version+1 {
		t.Errorf("after upgrade: %+v, %v", cfg, err)
	}
}

func codes(list []CodeName) string {
	var out []string
	for _, c := range list {
		out = append(out, c.Code)
	}
	return strings.Join(out, " ")
}
