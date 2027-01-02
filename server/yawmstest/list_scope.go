package yawmstest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.companyScope", tbAction(listCompanyScope))
	register("list.warehouseScope", tbAction(listWarehouseScope))
	register("list.lastAdmin", tbAction(listLastAdmin))
	register("list.setPasswordEndsSessions", tbAction(listSetPasswordEndsSessions))
}

// Moved from internal/list/scope_integration_test.go.

// TestCompanyScope: a user who may work for some companies sees only their
// records, and those of no company.
func listCompanyScope(t *TB) {
	ctx, _, s := testEngine(t)
	live := store.NewLive(s.DB(), loadFiles(t))
	check := func(d store.Definitions) []store.Issue { return nil }
	if _, err := live.SaveCustom(ctx, store.CustomCollection{Collection: "ind.shipment", Title: "Shipments", Active: true, History: true,
		Properties: []store.Property{
			{Name: "owner", Title: "Owner", Type: store.PropReference, Active: true, RefersTo: store.CollCompany},
			store.NameProperty(),
		}}, check, "user:admin", "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cat := list.NewCatalog(d.All, d.Custom)
	en := newEngine(d.Store, cat)
	shipments, _ := cat.Get("ind.shipment")
	companies, _ := cat.Get(store.CollCompany)
	users, _ := cat.Get(store.CollUser)
	owner := store.FieldName("ind.shipment", "owner")
	if shipments.CompanyField != owner || shipments.Meta().CompanyField != owner || companies.CompanyField != "" {
		t.Fatalf("company fields: %q, %q", shipments.CompanyField, companies.CompanyField)
	}

	save := func(ctx context.Context, l *list.List, id string, version int64, js string) (list.Row, error) {
		t.Helper()
		var values map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &values); err != nil {
			t.Fatal(err)
		}
		return saveRow(ctx, en, l, list.SaveRequest{ID: id, Version: version, Values: values}, "user:test")
	}
	for _, c := range []string{"ACME", "BETA"} {
		if _, err := save(ctx, companies, "", 0, `{"code":"`+c+`","name":"`+c+`","address.street":"S","address.locality":"L","address.countryCode":"DE"}`); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]string{}
	for code, js := range map[string]string{"S1": `"` + owner + `":"ACME"`, "S2": `"` + owner + `":"BETA"`, "S3": `"name":"none"`} {
		r, err := save(ctx, shipments, "", 0, `{"code":"`+code+`",`+js+`}`)
		if err != nil {
			t.Fatal(err)
		}
		ids[code] = r["id"].(string)
	}

	acme := list.WithCompanies(ctx, []string{"ACME"})
	keys := func(ctx context.Context, l *list.List) []string {
		t.Helper()
		res, err := en.Query(ctx, l, list.Query{})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range res.Rows {
			out = append(out, r[l.Key].(string))
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		ctx  context.Context
		l    *list.List
		want []string
	}{
		{acme, shipments, []string{"S1", "S3"}},
		{acme, companies, []string{"ACME"}},
		{list.WithCompanies(ctx, nil), shipments, []string{"S3"}},
		{list.WithCompanies(ctx, []string{"*"}), shipments, []string{"S1", "S2", "S3"}},
		{ctx, companies, []string{"ACME", "BETA", store.OwnCompanyCode}},
	} {
		if got := keys(c.ctx, c.l); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.l.ID, got, c.want)
		}
	}
	if vals, err := en.Values(acme, shipments, list.ValuesQuery{Field: owner}); err != nil || slices.ContainsFunc(vals, func(v list.Value) bool { return v.Value == "BETA" }) {
		t.Errorf("values: %+v, %v", vals, err)
	}
	if targets, err := en.Targets(acme, shipments, owner, ""); err != nil || len(targets) != 1 || targets[0].Code != "ACME" {
		t.Errorf("targets: %+v, %v", targets, err)
	}
	// A picker asks for more, up to MaxPickTargets; beyond, the default.
	for limit, want := range map[int]int{2: 2, list.MaxPickTargets: 3, list.MaxPickTargets + 1: 3, 0: 3} {
		if targets, err := en.TargetsN(ctx, users, "companies", "", limit); err != nil || len(targets) != want {
			t.Errorf("targets, limit %d: %+v, %v; want %d", limit, targets, err, want)
		}
	}

	// BETA's shipment is not there for ACME's user.
	notFound := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v, want not found", what, err)
		}
	}
	_, err = en.Row(acme, shipments, ids["S2"])
	notFound("row", err)
	_, err = en.History(acme, shipments, ids["S2"])
	notFound("history", err)
	_, err = en.RowAsOf(acme, shipments, ids["S2"], time.Now().UTC().Format(time.RFC3339))
	notFound("as of", err)
	notFound("visible", en.Visible(acme, shipments, ids["S2"]))
	_, err = save(acme, shipments, ids["S2"], 1, `{"name":"mine"}`)
	notFound("save", err)
	notFound("delete", en.Delete(acme, shipments, list.DeleteRequest{ID: ids["S2"], Version: 1}, "user:test"))
	if err := en.Visible(acme, shipments, ids["S1"]); err != nil {
		t.Errorf("visible S1: %v", err)
	}
	// Nor can it be given to BETA, or name all companies.
	reason := func(err error, field string) string {
		var ve *list.ValidationError
		if !errors.As(err, &ve) {
			return "no validation error: " + errString(err)
		}
		return ve.Fields[field]
	}
	if _, err := save(acme, shipments, ids["S1"], 1, `{"`+owner+`":"BETA"}`); reason(err, owner) != list.ReasonFiltered {
		t.Errorf("S1 to BETA: %v", err)
	}
	if _, err := save(acme, shipments, "", 0, `{"code":"S4","`+owner+`":"BETA"}`); reason(err, owner) != list.ReasonFiltered {
		t.Errorf("new for BETA: %v", err)
	}
	if _, err := save(acme, users, "", 0, `{"username":"bert","roles":[],"companies":["*"]}`); reason(err, "companies") != list.ReasonFiltered {
		t.Errorf("user for all companies: %v", err)
	}
	if _, err := save(acme, users, "", 0, `{"username":"bert","roles":[],"companies":["ACME"]}`); err != nil {
		t.Errorf("user for ACME: %v", err)
	}
	// Deleted: its history is still BETA's.
	if err := en.Delete(ctx, shipments, list.DeleteRequest{ID: ids["S2"], Version: 1}, "user:test"); err != nil {
		t.Fatal(err)
	}
	notFound("deleted, visible", en.Visible(acme, shipments, ids["S2"]))
	if err := en.Visible(ctx, shipments, ids["S2"]); err != nil {
		t.Errorf("deleted, visible to all: %v", err)
	}
}

// listWarehouseScope: a session that works in one warehouse sees only the
// records of that warehouse, and those of none; with "All", those of the
// user's warehouses. The warehouses themselves are not limited.
func listWarehouseScope(t *TB) {
	ctx, _, s := testEngine(t)
	live := store.NewLive(s.DB(), loadFiles(t))
	check := func(d store.Definitions) []store.Issue { return nil }
	if _, err := live.SaveCustom(ctx, store.CustomCollection{Collection: "ind.bin", Title: "Bins", Active: true, History: true,
		Properties: []store.Property{
			{Name: "site", Title: "Site", Type: store.PropReference, Active: true, RefersTo: store.CollWarehouse},
			store.NameProperty(),
		}}, check, "user:admin", "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cat := list.NewCatalog(d.All, d.Custom)
	en := newEngine(d.Store, cat)
	bins, _ := cat.Get("ind.bin")
	warehouses, _ := cat.Get(store.CollWarehouse)
	definitions, _ := cat.Get(store.CollLocationDefinition)
	locations, _ := cat.Get(store.CollLocation)
	rankings, _ := cat.Get(store.CollLocationRanking)
	site := store.FieldName("ind.bin", "site")
	if bins.WarehouseField != site || definitions.WarehouseField != "warehouse" || locations.WarehouseField != "warehouse" ||
		rankings.WarehouseField != "warehouse" || warehouses.WarehouseField != "" {
		t.Fatalf("warehouse fields: %q, %q, %q, %q, %q", bins.WarehouseField, definitions.WarehouseField, locations.WarehouseField,
			rankings.WarehouseField, warehouses.WarehouseField)
	}

	save := func(ctx context.Context, l *list.List, id string, version int64, js string) (list.Row, error) {
		t.Helper()
		var values map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &values); err != nil {
			t.Fatal(err)
		}
		return saveRow(ctx, en, l, list.SaveRequest{ID: id, Version: version, Values: values}, "user:test")
	}
	for _, w := range []string{"WH2", "WH3"} {
		if _, err := save(ctx, warehouses, "", 0, `{"code":"`+w+`","name":"`+w+`","timeZone":"Europe/Berlin",`+
			`"address.street":"S","address.locality":"L","address.countryCode":"DE"}`); err != nil {
			t.Fatal(err)
		}
	}
	// A ranking gets the warehouse of its definition.
	for _, w := range []string{"WH1", "WH2"} {
		if _, err := save(ctx, definitions, "", 0, `{"code":"`+w+`-T","warehouse":"`+w+`","type":"palletRack",`+
			`"dimensions":[{"name":"A","charset":"numeric","from":"1","to":"3"}],"format":"A","displayFormat":"A","checkCode":"num3","active":true}`); err != nil {
			t.Fatal(err)
		}
		r, err := save(ctx, rankings, "", 0, `{"definition":"`+w+`-T","rankingType":"pick","method":"sorting",`+
			`"sorting":[{"dimension":"A","desc":false}],"active":true}`)
		if err != nil || r["warehouse"] != w {
			t.Errorf("ranking of %s-T: warehouse %v, %v", w, r["warehouse"], err)
		}
	}
	if _, err := save(ctx, rankings, "", 0, `{"definition":"WH1-T","rankingType":"abcA","method":"sorting",`+
		`"sorting":[{"dimension":"A","desc":false}],"active":true,"warehouse":"WH2"}`); err == nil {
		t.Error("a ranking with a warehouse typed in: saved")
	}

	ids := map[string]string{}
	for code, js := range map[string]string{"B1": `"` + site + `":"WH1"`, "B2": `"` + site + `":"WH2"`, "B3": `"name":"none"`} {
		r, err := save(ctx, bins, "", 0, `{"code":"`+code+`",`+js+`}`)
		if err != nil {
			t.Fatal(err)
		}
		ids[code] = r["id"].(string)
	}

	wh1 := list.WithWarehouses(ctx, []string{"WH1"})
	keys := func(ctx context.Context, l *list.List) []string {
		t.Helper()
		res, err := en.Query(ctx, l, list.Query{})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range res.Rows {
			out = append(out, r[l.Key].(string))
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		name string
		ctx  context.Context
		l    *list.List
		want []string
	}{
		{"WH1", wh1, bins, []string{"B1", "B3"}},
		{"WH1 and WH2 (All)", list.WithWarehouses(ctx, []string{"WH1", "WH2"}), bins, []string{"B1", "B2", "B3"}},
		{"none", list.WithWarehouses(ctx, nil), bins, []string{"B3"}},
		{"all", list.WithWarehouses(ctx, []string{"*"}), bins, []string{"B1", "B2", "B3"}},
		{"WH1, the warehouses", wh1, warehouses, []string{"WH1", "WH2", "WH3"}},
		{"WH1, the rankings", wh1, rankings, []string{"WH1-T"}},
		{"WH2, the rankings", list.WithWarehouses(ctx, []string{"WH2"}), rankings, []string{"WH2-T"}},
	} {
		if got := keys(c.ctx, c.l); !slices.Equal(got, c.want) {
			t.Errorf("%s: %s: %v, want %v", c.name, c.l.ID, got, c.want)
		}
	}
	// The warehouse of a bin can only be one the session works in.
	if targets, err := en.Targets(wh1, bins, site, ""); err != nil || len(targets) != 1 || targets[0].Code != "WH1" {
		t.Errorf("targets in WH1: %+v, %v", targets, err)
	}
	if targets, err := en.Targets(ctx, bins, site, ""); err != nil || len(targets) != 3 {
		t.Errorf("targets in all: %+v, %v", targets, err)
	}

	notFound := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v, want not found", what, err)
		}
	}
	_, err = en.Row(wh1, bins, ids["B2"])
	notFound("row", err)
	_, err = en.History(wh1, bins, ids["B2"])
	notFound("history", err)
	notFound("visible", en.Visible(wh1, bins, ids["B2"]))
	_, err = save(wh1, bins, ids["B2"], 1, `{"name":"mine"}`)
	notFound("save", err)
	notFound("delete", en.Delete(wh1, bins, list.DeleteRequest{ID: ids["B2"], Version: 1}, "user:test"))
	if err := en.Visible(wh1, bins, ids["B1"]); err != nil {
		t.Errorf("visible B1: %v", err)
	}
	reason := func(err error, field string) string {
		var ve *list.ValidationError
		if !errors.As(err, &ve) {
			return "no validation error: " + errString(err)
		}
		return ve.Fields[field]
	}
	if _, err := save(wh1, bins, ids["B1"], 1, `{"`+site+`":"WH2"}`); reason(err, site) != list.ReasonFiltered {
		t.Errorf("B1 to WH2: %v", err)
	}
	if _, err := save(wh1, bins, "", 0, `{"code":"B4","`+site+`":"WH3"}`); reason(err, site) != list.ReasonFiltered {
		t.Errorf("new in WH3: %v", err)
	}
	if _, err := save(wh1, bins, "", 0, `{"code":"B4","`+site+`":"WH1"}`); err != nil {
		t.Errorf("new in WH1: %v", err)
	}
	// Assigning warehouses to users is not limited by the session's.
	users, _ := cat.Get(store.CollUser)
	if _, err := save(wh1, users, "", 0, `{"username":"bert","roles":[],"warehouses":["*"]}`); err != nil {
		t.Errorf("user for all warehouses: %v", err)
	}
}

// TestLastAdmin: someone must still be able to sign in as administrator.
func listLastAdmin(t *TB) {
	ctx, en, _ := testEngine(t)
	users, _ := catalogOf(en).Get(store.CollUser)
	admin := findRow(t, en, users, "admin")
	save := func(row list.Row, js string) (list.Row, error) {
		t.Helper()
		var values map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &values); err != nil {
			t.Fatal(err)
		}
		id, version := "", int64(0)
		if row != nil {
			id, version = row["id"].(string), row["version"].(int64)
		}
		return saveRow(ctx, en, users, list.SaveRequest{ID: id, Version: version, Values: values}, "user:test")
	}
	reason := func(err error, field string) string {
		var ve *list.ValidationError
		if !errors.As(err, &ve) {
			return "no validation error: " + errString(err)
		}
		return ve.Fields[field]
	}
	for field, js := range map[string]string{"active": `{"active":false}`, "roles": `{"roles":[]}`, "warehouses": `{"warehouses":[]}`} {
		if _, err := save(admin, js); reason(err, field) != list.ReasonLastAdmin {
			t.Errorf("%s: %v", js, err)
		}
	}
	// Other changes are fine.
	admin, err := save(admin, `{"displayName":"Admin","companies":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	// With a second administrator, the first may go.
	bob, err := save(nil, `{"username":"bob","roles":["ADMIN"],"warehouses":["*"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if admin, err = save(admin, `{"active":false}`); err != nil {
		t.Fatalf("deactivate admin with bob there: %v", err)
	}
	if err := en.Delete(ctx, users, list.DeleteRequest{ID: bob["id"].(string), Version: bob["version"].(int64)}, "user:test"); !errors.Is(err, list.ErrLastAdmin) {
		t.Errorf("delete bob, the last one: %v", err)
	}
	// An inactive administrator does not count, and can be changed freely.
	if _, err := save(admin, `{"roles":[]}`); err != nil {
		t.Errorf("roles of inactive admin: %v", err)
	}
}

// TestSetPasswordEndsSessions: a new password ends the user's sessions,
// not those of others.
func listSetPasswordEndsSessions(t *TB) {
	ctx, en, s := testEngine(t)
	users, _ := catalogOf(en).Get(store.CollUser)
	admin := findRow(t, en, users, "admin")
	other, err := saveRow(ctx, en, users, list.SaveRequest{Values: map[string]json.RawMessage{"username": json.RawMessage(`"carl"`)}}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, u := range []list.Row{admin, admin, other} {
		uid, _ := bson.ObjectIDFromHex(u["id"].(string))
		token := bson.NewObjectID().Hex()
		if err := store.CreateSession(ctx, s.DB(), store.Session{TokenHash: store.HashSessionToken(token), SessionID: token,
			UserID: uid, Username: u["username"].(string), Host: "test", RemoteAddr: "127.0.0.1",
			CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatalf("session %d: %v", i, err)
		}
	}
	_, secret, err := en.Action(ctx, users, "setPassword", list.ActionRequest{ID: admin["id"].(string), Version: admin["version"].(int64)}, "user:test")
	if err != nil || len(secret) != store.TemporaryPasswordDigits {
		t.Fatalf("set password: %q, %v", secret, err)
	}
	count := func(u list.Row) int64 {
		uid, _ := bson.ObjectIDFromHex(u["id"].(string))
		n, err := s.DB().Collection(store.CollSession).CountDocuments(ctx, bson.D{{Key: "userId", Value: uid}})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if a, o := count(admin), count(other); a != 0 || o != 1 {
		t.Errorf("sessions after: admin %d, other %d; want 0, 1", a, o)
	}
}
