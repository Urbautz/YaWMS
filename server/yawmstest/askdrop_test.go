package yawmstest

import (
	"context"
	"io"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// TestAskDrop: the instance waits for y or n; anything else asks again, and
// the end of the input keeps the database.
func TestAskDrop(t *testing.T) {
	client, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	for in, want := range map[string]bool{
		"y\n":            true,
		"maybe\n\nYES\n": true,
		"n\n":            false,
		" N \n":          false,
		"":               false,
	} {
		var out strings.Builder
		r := &testRun{
			test:   &Test{Name: "T"},
			out:    &console{w: &out},
			prompt: newPrompt(strings.NewReader(in), true),
			inst:   &instance{URL: "http://127.0.0.1:8793"},
			db:     client.Database("yawmstest_t"),
		}
		if got := r.askDrop(t.Context(), &TestResult{Status: StatusPassed}); got != want {
			t.Errorf("%q: drop %v, want %v", in, got, want)
		}
		if asks := strings.Count(out.String(), "[y/n]"); asks != strings.Count(in, "\n") && in != "" {
			t.Errorf("%q: asked %d times\n%s", in, asks, out.String())
		}
	}
	// -keep: Enter stops, the database is kept.
	r := &testRun{test: &Test{Name: "T"}, opts: Options{Keep: true}, out: &console{w: io.Discard},
		prompt: newPrompt(strings.NewReader("y\n"), true), inst: &instance{}, db: client.Database("yawmstest_t")}
	if r.askDrop(t.Context(), &TestResult{Status: StatusFailed}) {
		t.Error("-keep: dropped")
	}
}
