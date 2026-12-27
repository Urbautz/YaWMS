package yawmstest

import (
	"errors"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.myTasks", tbAction(listMyTasks))
}

// Moved from internal/list/workflow_tasks_integration_test.go.

// TestMyTasks (MongoDB): My tasks shows the open run steps assigned to the
// role of the session, or to no role, with the object of their run; a save
// tells the steps it completed.
func listMyTasks(t *TB) {
	ctx, en, s := testEngine(t)
	get := func(id string) *list.List {
		l, ok := catalogOf(en).Get(id)
		if !ok {
			t.Fatalf("no list %s", id)
		}
		return l
	}
	items, steps, roles, tasks := get(store.CollItem), get(store.CollWorkflowStep), get(store.CollRole), get(list.ListMyTasks)
	save := func(l *list.List, req list.SaveRequest) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, l, req, "user:test")
		if err != nil {
			t.Fatalf("save %s: %v", l.ID, err)
		}
		return r
	}
	mine := func(role string) []list.Row {
		t.Helper()
		c := ctx
		if role != "" {
			c = list.WithRole(ctx, role)
		}
		res, err := en.Query(c, tasks, list.Query{Search: "WF-T1"})
		if err != nil {
			t.Fatalf("my tasks of %q: %v", role, err)
		}
		if int(res.Total) != len(res.Rows) {
			t.Errorf("total %d, %d rows", res.Total, len(res.Rows))
		}
		return res.Rows
	}
	assign := func(step string, js string) {
		t.Helper()
		var d bson.D
		if err := s.DB().Collection(store.CollWorkflowStep).FindOne(ctx, bson.D{{Key: "code", Value: step}}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		st := list.EncodeRow(d)
		save(steps, list.SaveRequest{ID: st["id"].(string), Version: st["version"].(int64), Values: values(t, `{"assignTo":`+js+`}`)})
	}
	save(roles, list.SaveRequest{Values: values(t, `{"code":"WF_ROLE","name":"Workflow role","permissions":[],"allowedDeviceTypes":[]}`)})

	// Not assigned: every role has it.
	item := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"WF-T1"}`)})
	run := rowCodes(item[store.WorkflowRunsField])[0]
	got := mine("WF_ROLE")
	if len(got) != 1 {
		t.Fatalf("WF_ROLE: %+v", got)
	}
	if r := got[0]; r["run"] != run || r["title"] != "Select Item Type" || r["status"] != store.RunActive ||
		r["list"] != store.CollItem || r["record"] != item["id"] || r["key"] != "WF-T1" {
		t.Errorf("task: %+v", r)
	}
	if m := tasks.Meta(); m.Opens == nil || *m.Opens != (list.Opens{List: "list", Record: "record", Key: "key"}) {
		t.Errorf("opens: %+v", m.Opens)
	}

	// Assigned to ADMIN: only ADMIN has it (and a ctx without a role).
	assign("ITEM_TYPE", `["ADMIN"]`)
	if got := mine("WF_ROLE"); len(got) != 0 {
		t.Errorf("WF_ROLE after assigning to ADMIN: %+v", got)
	}
	if got := mine(store.AdminRole); len(got) != 1 {
		t.Errorf("ADMIN: %+v", got)
	}
	if got := mine(""); len(got) != 1 {
		t.Errorf("no role: %+v", got)
	}
	id := mine(store.AdminRole)[0]["id"].(string)
	if _, err := en.Row(list.WithRole(ctx, "WF_ROLE"), tasks, id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row of another role's task: %v", err)
	}
	if _, err := en.Row(list.WithRole(ctx, store.AdminRole), tasks, id); err != nil {
		t.Errorf("row of the own task: %v", err)
	}

	// The save that selects the item type completes the step; the next one
	// is everyone's again.
	cctx, completed := list.WithCompleted(ctx)
	if _, _, err := en.Save(cctx, items, list.SaveRequest{ID: item["id"].(string), Version: item["version"].(int64),
		Values: values(t, `{"itemType":"BEV_NONALCOHOLIC"}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if c := completed(); len(c) != 1 || c[0] != (list.CompletedStep{Run: run, Workflow: store.MaintainItemWorkflow, Step: "ITEM_TYPE", Title: "Select Item Type"}) {
		t.Errorf("completed: %+v", c)
	}
	if got := mine("WF_ROLE"); len(got) != 1 || got[0]["title"] != "Set measures" {
		t.Errorf("WF_ROLE after the item type: %+v", got)
	}
}
