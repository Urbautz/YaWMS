package list

import (
	"context"
	"slices"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// ListMyTasks is the id of My tasks: the run steps to be done (active or in
// progress) that are assigned to the session's role (base.workflowstep
// assignTo; none: all roles), with the object of their run. Every role may
// read it (auth.Item.Everyone). Opening a task opens its object.
const ListMyTasks = "workflow.mytask"

// openTasks are the statuses of a run step that is to be done.
var openTasks = bson.A{store.RunActive, store.RunStepWIP}

func myTaskList() *List {
	return &List{
		ID:         ListMyTasks,
		Collection: store.CollWorkflowRunStep,
		Title:      "My tasks",
		Key:        "run",
		Label:      "title",
		ReadOnly:   true,
		Derived:    true,
		Fields: readOnly(fields(
			[]Field{
				{Name: "key", Title: "Object", Type: TypeString, MaxLength: 200},
				// The list of the run's object, not the step's.
				listField("List"),
				{Name: "title", Title: "Task", Type: TypeString, MinLength: 1, MaxLength: 100},
				{Name: "run", Title: "Run", Type: TypeCode, Pattern: codePattern, MaxLength: 32, NumberRange: store.WorkflowRunRange},
				{Name: "workflow", Title: "Workflow", Type: TypeCode, Pattern: codePattern, MaxLength: 32},
				// The values and rules come from the schema file (catalog.go).
				{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
				{Name: "activatedAt", Title: "Since", Type: TypeDateTime},
				{Name: "message", Title: "Message", Type: TypeString, MinLength: 1, MaxLength: 1000},
				{Name: "assignTo", Title: "Assigned to", Type: TypeCodes, Pattern: codePattern, MaxLength: 32, Hidden: true},
				{Name: "record", Title: "Record", Type: TypeString, Hidden: true},
				// An approval is done with the function Approve.
				{Name: "type", Title: "Type", Type: TypeChoice, Options: allStepTypes, Hidden: true},
			},
			standardFields,
		)),
		DefaultSort: []Sort{{Field: "activatedAt"}},
		Search:      []string{"key", "title", "run", "workflow"},
		Opens:       &Opens{List: "list", Record: "record", Key: "key"},
		Omitted: []string{"step", "seq", "doneAt", "cancelledAt", "parent", "decision", "decidedBy", "decidedAt", "params",
			"loopDone", "loopTotal", "job", "result", "failedAt"},
		stages:      myTaskStages(),
		scope:       &rowScope{filter: assignedFilter, holds: assignedHolds},
		Actions:     []Action{approveTaskAction},
	}
}

// myTaskStages pick the open run steps and add the roles of their step
// (assignTo, [] if none) and the object of their run (list, record, key).
func myTaskStages() bson.A {
	first := func(path string) bson.D { return bson.D{{Key: "$first", Value: path}} }
	return bson.A{
		bson.D{{Key: "$match", Value: bson.D{{Key: "status", Value: bson.D{{Key: "$in", Value: openTasks}}},
			// Nobody does a system job.
			{Key: "type", Value: bson.D{{Key: "$ne", Value: store.StepJob}}}}}},
		bson.D{{Key: "$lookup", Value: bson.D{
			{Key: "from", Value: store.CollWorkflowStep}, {Key: "localField", Value: "step"}, {Key: "foreignField", Value: "code"},
			{Key: "pipeline", Value: bson.A{bson.D{{Key: "$project", Value: bson.D{{Key: "assignTo", Value: 1}}}}}},
			{Key: "as", Value: "_step"}}}},
		bson.D{{Key: "$lookup", Value: bson.D{
			{Key: "from", Value: store.CollWorkflowRun}, {Key: "localField", Value: "run"}, {Key: "foreignField", Value: "code"},
			{Key: "pipeline", Value: bson.A{bson.D{{Key: "$project", Value: bson.D{{Key: "list", Value: 1}, {Key: "record", Value: 1}, {Key: "key", Value: 1}}}}}},
			{Key: "as", Value: "_run"}}}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: "assignTo", Value: bson.D{{Key: "$ifNull", Value: bson.A{first("$_step.assignTo"), bson.A{}}}}},
			{Key: "list", Value: first("$_run.list")},
			{Key: "record", Value: bson.D{{Key: "$toString", Value: first("$_run.record")}}},
			{Key: "key", Value: first("$_run.key")},
		}}},
		bson.D{{Key: "$unset", Value: bson.A{"_step", "_run"}}},
	}
}

// assignedFilter is the filter of the tasks of the role of ctx: those
// assigned to it or to no role.
func assignedFilter(ctx context.Context) bson.D {
	role, ok := roleOf(ctx)
	if !ok {
		return nil
	}
	return bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: "assignTo", Value: bson.D{{Key: "$size", Value: 0}}}},
		bson.D{{Key: "assignTo", Value: role}},
	}}}
}

// assignedHolds reports whether the task row is the role of ctx's.
func assignedHolds(ctx context.Context, row Row) bool {
	role, ok := roleOf(ctx)
	if !ok {
		return true
	}
	roles := toBSONCodes(row["assignTo"])
	return len(roles) == 0 || slices.Contains(roles, any(role))
}

// CompletedStep is a run step that a request completed, told to the user
// ("Workflow 123 step "Select Item Type" is completed").
type CompletedStep struct {
	Run      string `json:"run"`
	Workflow string `json:"workflow"`
	Step     string `json:"step"`
	Title    string `json:"title"`
	// RunDone: it was the last step; the run is done.
	RunDone bool `json:"runDone,omitempty"`
}

type completedKey struct{}

// completedSteps collects the steps completed in one request.
type completedSteps struct {
	mu    sync.Mutex
	steps []CompletedStep
}

// WithCompleted returns ctx collecting the run steps that the writes made
// with it complete, and the function that returns them, in order.
func WithCompleted(ctx context.Context) (context.Context, func() []CompletedStep) {
	c := &completedSteps{}
	return context.WithValue(ctx, completedKey{}, c), func() []CompletedStep {
		c.mu.Lock()
		defer c.mu.Unlock()
		return slices.Clone(c.steps)
	}
}

// noteCompleted adds s to the steps that ctx collects, if it does.
func noteCompleted(ctx context.Context, s CompletedStep) {
	if c, ok := ctx.Value(completedKey{}).(*completedSteps); ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.steps = append(c.steps, s)
	}
}
