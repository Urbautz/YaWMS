package yawmstest

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("store.sessionSelectionPassword", tbAction(storeSessionSelectionPassword))
	register("store.configUpgradeV3", tbAction(storeConfigUpgradeV3))
	register("store.claimDevice", tbAction(storeClaimDevice))
	register("store.deviceUpgradeV3", tbAction(storeDeviceUpgradeV3))
}

// Moved from internal/store/selection_test.go.

// TestSessionSelectionPassword (MongoDB): session documents, the choices
// after login, saving the choice, and changing the password.
func storeSessionSelectionPassword(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := store.LoadSystemConfig(ctx, db)
	if err != nil || cfg.PasswordMinLength != store.DefaultPasswordMinLength {
		t.Fatalf("config: %+v, %v", cfg, err)
	}

	// Master data: a second warehouse (inactive: never offered), a picker
	// role that operates forklifts (FORKLIFT is created by Bootstrap), two
	// forklifts and a defective one, and a reach truck of an inactive type.
	insert := func(coll string, doc bson.D) {
		t.Helper()
		if _, err := s.InsertVersioned(ctx, coll, doc, "test"); err != nil {
			t.Fatalf("insert %s: %v", coll, err)
		}
	}
	insert(store.CollWarehouse, bson.D{e("code", "WH2"), e("name", "Closed"), e("address", store.PlaceholderAddress()), e("active", false)})
	insert(store.CollWarehouse, bson.D{e("code", "WH3"), e("name", "Three"), e("address", store.PlaceholderAddress()), e("active", true)})
	insert(store.CollDeviceType, bson.D{e("code", "REACH"), e("name", "Reach truck"), e("active", false)})
	insert(store.CollRole, bson.D{e("code", "PICK"), e("name", "Picker"), e("permissions", bson.A{}), e("allowedDeviceTypes", bson.A{"FORKLIFT", "REACH"})})
	insert(store.CollDevice, bson.D{e("code", "FL-2"), e("name", "Forklift 2"), e("deviceType", "FORKLIFT"), e("status", "parked")})
	insert(store.CollDevice, bson.D{e("code", "FL-1"), e("name", "Forklift 1"), e("deviceType", "FORKLIFT"), e("status", "parked")})
	insert(store.CollDevice, bson.D{e("code", "FL-9"), e("name", "Broken"), e("deviceType", "FORKLIFT"), e("status", "parked")})
	setStatus(t, ctx, s, "FL-9", store.DeviceDefective)
	insert(store.CollDevice, bson.D{e("code", "RT-1"), e("name", "Reach 1"), e("deviceType", "REACH"), e("status", "parked")})
	insert(store.CollUser, bson.D{e("username", "pia"), e("passwordHash", fakeHash), e("roles", bson.A{"PICK"}),
		e("warehouses", bson.A{"WH1", "WH2"}), e("companies", bson.A{}), e("active", true)})

	var admin, pia store.LoginUser
	if admin, err = store.FindLoginUser(ctx, db, "admin"); err != nil {
		t.Fatal(err)
	}
	if pia, err = store.FindLoginUser(ctx, db, "pia"); err != nil {
		t.Fatal(err)
	}

	// Choices.
	u, err := store.FindUserByID(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.SelectionOptions(ctx, u, "")
	if err != nil {
		t.Fatal(err)
	}
	if codes(o.Warehouses) != "WH1 WH3" || len(o.Roles) != 1 || o.Roles[0].Code != store.AdminRole || len(o.Devices) != 0 {
		t.Errorf("admin options = %+v", o)
	}
	pu, err := store.FindUserByID(ctx, db, pia.ID)
	if err != nil {
		t.Fatal(err)
	}
	po, err := s.SelectionOptions(ctx, pu, "")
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
	sess := store.Session{TokenHash: store.HashSessionToken("tok"), SessionID: "5e55a001", UserID: pia.ID, Username: "pia", MustChangePassword: true,
		Host: "wms.example", RemoteAddr: "192.0.2.1", UserAgent: strings.Repeat("a", 600),
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := store.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	got, err := store.FindSessionByToken(ctx, db, store.HashSessionToken("tok"))
	if err != nil || got.SessionID != "5e55a001" || len(got.UserAgent) != 500 || got.Warehouse != nil {
		t.Fatalf("FindSessionByToken = %+v, %v", got, err)
	}
	if _, err := store.FindSessionByID(ctx, db, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
	expired := sess
	expired.TokenHash, expired.SessionID, expired.ExpiresAt = store.HashSessionToken("old"), "5e55a000", now.Add(-time.Minute)
	if err := store.CreateSession(ctx, db, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindSessionByID(ctx, db, "5e55a000"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("expired session found: %v", err)
	}

	sel, err := po.Resolve("WH1", "PICK", "FL-2")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetSessionSelection(ctx, db, "5e55a001", sel); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLastSelection(ctx, pia.ID, sel, "user:pia"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLastSelection(ctx, pia.ID, sel, "user:pia"); err != nil { // unchanged: no new version
		t.Fatal(err)
	}
	got, _ = store.FindSessionByID(ctx, db, "5e55a001")
	if got.Warehouse == nil || *got.Warehouse != (store.CodeName{Code: "WH1", Name: "Warehouse 1"}) || got.Role == nil || got.Role.Code != "PICK" ||
		got.Device == nil || *got.Device != (store.CodeName{Code: "FL-2", Name: "Forklift 2"}) || got.SelectedAt == nil {
		t.Errorf("session after selection = %+v", got)
	}
	pu, _ = store.FindUserByID(ctx, db, pia.ID)
	if l := pu.LastSelection; l == nil || l.Warehouse != "WH1" || l.Role != "PICK" || l.Device != "FL-2" || pu.Version != 2 {
		t.Errorf("lastSelection = %+v, version %d", pu.LastSelection, pu.Version)
	}
	// A role without devices removes the device from the session.
	if err := store.SetSessionSelection(ctx, db, "5e55a001", store.Selection{Warehouse: sel.Warehouse, Role: sel.Role}); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.FindSessionByID(ctx, db, "5e55a001"); got.Device != nil {
		t.Errorf("device left in session: %+v", got.Device)
	}
	if err := store.SetSessionSelection(ctx, db, "nope", sel); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("selection for unknown session: %v", err)
	}

	// Password change.
	if err := s.ChangePassword(ctx, admin.ID, "wrong", "new-pw", "user:admin"); !errors.Is(err, store.ErrWrongPassword) {
		t.Errorf("wrong current password: %v", err)
	}
	var pe *store.PasswordPolicyError
	if err := s.ChangePassword(ctx, admin.ID, "initial", "abc", "user:admin"); !errors.As(err, &pe) || pe.Reason != "tooShort" || pe.MinLength != 5 {
		t.Errorf("short password: %v", err)
	}
	if err := s.ChangePassword(ctx, admin.ID, "initial", "new-pw", "user:admin"); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := password.Verify("new-pw", after.PasswordHash); !ok || after.MustChangePassword {
		t.Errorf("after change: verify %v, mustChangePassword %v", ok, after.MustChangePassword)
	}
	hist := historyOf(t, ctx, db, store.CollUser, admin.ID)
	if last := hist[len(hist)-1]; last["changedBy"] != "user:admin" || strings.Contains(fmt.Sprint(last), after.PasswordHash) {
		t.Errorf("history entry of the change: %v", last)
	}

	if err := store.SetSessionPasswordChanged(ctx, db, "5e55a001"); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.FindSessionByID(ctx, db, "5e55a001"); got.MustChangePassword {
		t.Error("session still requires a password change")
	}
	if err := store.DeleteSession(ctx, db, store.HashSessionToken("tok")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindSessionByID(ctx, db, "5e55a001"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted session found: %v", err)
	}
}

// TestConfigUpgradeV3 (MongoDB): a base.config from before v3 gets
// passwordMinLength 5, through a versioned update.
func storeConfigUpgradeV3(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	if _, err := store.Bootstrap(ctx, store.New(db, defs), store.BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadSystemConfig(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// Turn it back into a v2 config (which the v3 validator would refuse).
	if _, err := db.Collection(store.CollConfig).UpdateOne(ctx, bson.D{}, bson.D{e("$unset", bson.D{e("passwordMinLength", "")})},
		options.UpdateOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollConfig, 2, "test"); err != nil {
		t.Fatal(err)
	}
	ensure(t, ctx, db, defs)
	cfg, err := store.LoadSystemConfig(ctx, db)
	if err != nil || cfg.PasswordMinLength != store.DefaultPasswordMinLength || cfg.Version != before.Version+1 {
		t.Errorf("after upgrade: %+v, %v", cfg, err)
	}
}

// TestClaimDevice (MongoDB): choosing a device claims it, and whose session
// keeps it from whom.
func storeClaimDevice(t *TB) {
	t.Parallel()
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "x"}); err != nil {
		t.Fatal(err)
	}
	insert := func(coll string, doc bson.D) {
		t.Helper()
		if _, err := s.InsertVersioned(ctx, coll, doc, "test"); err != nil {
			t.Fatal(err)
		}
	}
	insert(store.CollRole, bson.D{e("code", "PICK"), e("name", "Picker"), e("permissions", bson.A{}), e("allowedDeviceTypes", bson.A{"FORKLIFT"})})
	for _, c := range []string{"FL-1", "FL-2"} {
		insert(store.CollDevice, bson.D{e("code", c), e("name", c), e("deviceType", "FORKLIFT"), e("status", "parked")})
	}
	anna := store.User{ID: bson.NewObjectID(), Username: "anna", Roles: []string{"PICK"}, Warehouses: []string{"*"}}
	bert := store.User{ID: bson.NewObjectID(), Username: "bert", Roles: []string{"PICK"}, Warehouses: []string{"*"}}
	session := func(id string, u store.User, idle time.Duration) {
		t.Helper()
		now := time.Now()
		if err := store.CreateSession(ctx, db, store.Session{TokenHash: store.HashSessionToken(id), SessionID: id, UserID: u.ID, Username: u.Username,
			Host: "h", CreatedAt: now, LastSeenAt: now.Add(-idle), ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	idle := func(id string, d time.Duration) {
		t.Helper()
		if err := store.TouchSession(ctx, db, store.HashSessionToken(id), time.Now().Add(-d), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id string, u store.User, device string) error {
		sel := store.Selection{Warehouse: store.CodeName{Code: "WH1", Name: "W"}, Role: store.CodeName{Code: "PICK", Name: "P"}}
		if device != "" {
			sel.Device = &store.CodeName{Code: device, Name: device}
		}
		return s.SelectWorkplace(ctx, id, u.ID, sel, "user:"+u.Username)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	refused := func(err error, reason, by string) {
		t.Helper()
		var se *store.SelectionError
		if !errors.As(err, &se) || se.Field != "device" || se.Reason != reason || se.By != by {
			t.Errorf("err = %v, want device %s by %q", err, reason, by)
		}
	}
	status := func(code, want string) {
		t.Helper()
		if d, err := findDevice(ctx, s, code); err != nil || d.Status != want {
			t.Errorf("%s is %q (%v), want %q", code, d.Status, err, want)
		}
	}
	alive := func(id string, want bool) {
		t.Helper()
		if _, err := store.FindSessionByID(ctx, db, id); (err == nil) != want {
			t.Errorf("session %s: %v, want alive %v", id, err, want)
		}
	}

	// A parked device: claimed, and kept when chosen again.
	session("aaaaaaa1", anna, 0)
	must(claim("aaaaaaa1", anna, "FL-1"))
	status("FL-1", store.DeviceInUse)
	d, _ := findDevice(ctx, s, "FL-1")
	must(claim("aaaaaaa1", anna, "FL-1"))
	if again, _ := findDevice(ctx, s, "FL-1"); again.Version != d.Version {
		t.Errorf("choosing the same device again changed it: v%d to v%d", d.Version, again.Version)
	}

	// Busy for someone else while the session is active, up to an hour.
	session("bbbbbbb1", bert, 0)
	refused(claim("bbbbbbb1", bert, "FL-1"), "inUse", "anna")
	idle("aaaaaaa1", 59*time.Minute)
	refused(claim("bbbbbbb1", bert, "FL-1"), "inUse", "anna")
	o, err := s.SelectionOptions(ctx, bert, "bbbbbbb1")
	must(err)
	if len(o.Devices) != 2 || o.Devices[0].InUseBy != "anna" || o.Devices[1].InUseBy != "" {
		t.Errorf("devices for bert = %+v", o.Devices)
	}
	if o, err = s.SelectionOptions(ctx, anna, "aaaaaaa1"); err != nil || o.Devices[0].InUseBy != "" {
		t.Errorf("devices for anna = %+v, %v", o.Devices, err)
	}

	// Idle for more than an hour: the session ends, the device changes hands.
	idle("aaaaaaa1", 61*time.Minute)
	must(claim("bbbbbbb1", bert, "FL-1"))
	alive("aaaaaaa1", false)
	status("FL-1", store.DeviceInUse)
	ended, err := store.EndedSessions(ctx, db, []string{store.HashSessionToken("aaaaaaa1"), store.HashSessionToken("bbbbbbb1")})
	if err != nil || len(ended) != 1 || ended[0] != store.HashSessionToken("aaaaaaa1") {
		t.Errorf("ended = %v, %v", ended, err)
	}
	d, _ = findDevice(ctx, s, "FL-1")
	hist := historyOf(t, ctx, db, store.CollDevice, d.ID)
	if n := len(hist); n != 4 || lookup(hist[2]["data"].(bson.D), "status") != "parked" || hist[3]["changedBy"] != "user:bert" {
		t.Errorf("history of the takeover = %v", hist)
	}

	// The user's own other session gives it up at once.
	session("bbbbbbb2", bert, 0)
	must(claim("bbbbbbb2", bert, "FL-1"))
	alive("bbbbbbb1", false)

	// Another device: the first one is parked. No device: the second one too.
	must(claim("bbbbbbb2", bert, "FL-2"))
	status("FL-1", store.DeviceParked)
	status("FL-2", store.DeviceInUse)
	must(claim("bbbbbbb2", bert, ""))
	status("FL-2", store.DeviceParked)

	// The end of the session parks the device, unless its status changed.
	must(claim("bbbbbbb2", bert, "FL-1"))
	must(s.EndSession(ctx, store.HashSessionToken("bbbbbbb2"), store.ActorMum))
	alive("bbbbbbb2", false)
	status("FL-1", store.DeviceParked)
	must(s.EndSession(ctx, store.HashSessionToken("bbbbbbb2"), store.ActorMum)) // gone already
	session("bbbbbbb3", bert, 0)
	must(claim("bbbbbbb3", bert, "FL-1"))
	setStatus(t, ctx, s, "FL-1", store.DeviceDefective)
	must(s.EndSession(ctx, store.HashSessionToken("bbbbbbb3"), store.ActorMum))
	status("FL-1", store.DeviceDefective)

	// Defective devices cannot be chosen; one in use without a session can.
	session("aaaaaaa2", anna, 0)
	refused(claim("aaaaaaa2", anna, "FL-1"), "invalid", "")
	refused(claim("aaaaaaa2", anna, "FL-9"), "invalid", "")
	setStatus(t, ctx, s, "FL-2", store.DeviceInUse)
	must(claim("aaaaaaa2", anna, "FL-2"))
	status("FL-2", store.DeviceInUse)
	if err := claim("cccccccc", anna, "FL-2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("claim without a session: %v", err)
	}

	// Two at once: one wins.
	must(claim("aaaaaaa2", anna, ""))
	session("bbbbbbb4", bert, 0)
	errs := make(chan error, 2)
	go func() { errs <- claim("aaaaaaa2", anna, "FL-2") }()
	go func() { errs <- claim("bbbbbbb4", bert, "FL-2") }()
	e1, e2 := <-errs, <-errs
	if (e1 == nil) == (e2 == nil) {
		t.Errorf("two claims at once: %v, %v", e1, e2)
	}
}

// TestDeviceUpgradeV3 (MongoDB): active becomes status, versioned.
func storeDeviceUpgradeV3(t *TB) {
	t.Parallel()
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	now := nowMillis()
	ids := map[bool]bson.ObjectID{true: bson.NewObjectID(), false: bson.NewObjectID()}
	for active, id := range ids {
		if _, err := db.Collection(store.CollDevice).InsertOne(ctx, bson.D{e("_id", id), e("code", fmt.Sprintf("D-%v", len(fmt.Sprint(active)))), e("name", "D"),
			e("deviceType", "WEB"), e("active", active), e("createdAt", now), e("updatedAt", now), e("version", int64(1))},
			options.InsertOne().SetBypassDocumentValidation(true)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := recordVersion(ctx, db, store.CollDevice, 2, "test"); err != nil {
			t.Fatal(err)
		}
		ensure(t, ctx, db, defs)
	}
	for active, want := range map[bool]string{true: store.DeviceParked, false: store.DeviceMaintenance} {
		var d bson.M
		if err := db.Collection(store.CollDevice).FindOne(ctx, bson.D{e("_id", ids[active])}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if _, has := d["active"]; has || d["status"] != want || d["version"] != int64(2) {
			t.Errorf("active %v became %v", active, d)
		}
	}
}
