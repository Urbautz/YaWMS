package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// fakeRecorder keeps what is recorded.
type fakeRecorder []string

func (f *fakeRecorder) done(_ context.Context, result string) error {
	*f = append(*f, "done "+result)
	return nil
}

func (f *fakeRecorder) failed(_ context.Context, result, reason string) error {
	*f = append(*f, "failed "+result+" "+reason)
	return nil
}

func TestRunStepsStopsAtFirstFailure(t *testing.T) {
	var ran []string
	do := func(name string, err error) job {
		return func(context.Context, *mongo.Database) (string, error) {
			ran = append(ran, name)
			return name + " done", err
		}
	}
	jobs := map[string]job{"a": do("a", nil), "b": do("b", errors.New("broken")), "c": do("c", nil)}
	step := func(j string) store.JobRunStep { return store.JobRunStep{Step: "S_" + j, Type: store.StepJob, Job: j} }
	log := slog.New(slog.DiscardHandler)

	var rec fakeRecorder
	out, err := runSteps(t.Context(), nil, log, jobs, []store.JobRunStep{step("a"), step("b"), step("c")}, &rec)
	if err == nil || !strings.Contains(err.Error(), "S_b") || strings.Join(ran, "") != "ab" || !strings.Contains(out, "S_a: a done") {
		t.Errorf("ran %v, out %q, err %v", ran, out, err)
	}
	if want := []string{"done a done", "failed b done broken"}; !slices.Equal(rec, want) {
		t.Errorf("recorded %q, want %q", rec, want)
	}
	rec = nil
	if _, err := runSteps(t.Context(), nil, log, jobs, []store.JobRunStep{step("x")}, &rec); err == nil || len(rec) != 1 {
		t.Errorf("an unknown job: %v, recorded %q", err, rec)
	}
	rec = nil
	if _, err := runSteps(t.Context(), nil, log, jobs, nil, &rec); err != nil || len(rec) != 1 {
		t.Errorf("no steps: %v, recorded %q", err, rec)
	}
}

// TestRegistry: every job that a step can name exists.
// Every job that base.workflowstep allows is one of this version.
func TestRegistry(t *testing.T) {
	data, err := fs.ReadFile(schema.FS, "collections/base.workflowstep.json")
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		JSONSchema struct {
			Properties struct {
				Job struct {
					Enum []string `json:"enum"`
				} `json:"job"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(data, &def); err != nil {
		t.Fatal(err)
	}
	jobs := def.JSONSchema.Properties.Job.Enum
	if !slices.Contains(jobs, store.JobCleanupLogs) || !slices.Contains(jobs, store.JobUpsertLocations) {
		t.Fatalf("the jobs of the schema: %v", jobs)
	}
	for _, j := range jobs {
		_, cycle := registry[j]
		_, object := objectJobs[j]
		if !cycle && !object {
			t.Errorf("no job %s", j)
		}
	}
	if objectJobs[store.JobUpsertLocations] == nil {
		t.Errorf("%s does not get the object of its run", store.JobUpsertLocations)
	}
}
