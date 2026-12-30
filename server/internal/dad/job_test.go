package dad

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// TestMain lets the test binary be the job Child of TestRunJob.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "child" {
		fakeChild(os.Getenv("FAKE_CHILD"))
		return
	}
	os.Exit(m.Run())
}

func fakeChild(mode string) {
	out := json.NewEncoder(os.Stdout)
	_ = out.Encode(proc.Message{Type: proc.MsgReady})
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var m proc.Message
		_ = json.Unmarshal(in.Bytes(), &m)
		switch m.Type {
		case proc.MsgBind:
			if mode == "nobind" {
				os.Exit(1)
			}
			_ = out.Encode(proc.Message{Type: proc.MsgBound})
		case proc.MsgRun:
			switch mode {
			case "ok":
				_ = out.Encode(proc.Message{Type: proc.MsgDone})
			case "fails":
				_ = out.Encode(proc.Message{Type: proc.MsgDone, Error: "no space"})
			case "dies":
				os.Exit(3)
			case "hangs":
				select {}
			}
		case proc.MsgShutdown:
			return
		}
	}
}

type fakeRuns struct{ started, failed []string }

func (f *fakeRuns) Start(_ context.Context, trigger string) (string, error) {
	f.started = append(f.started, trigger)
	return "7", nil
}

func (f *fakeRuns) Fail(_ context.Context, run, reason string) error {
	f.failed = append(f.failed, run+" "+reason)
	return nil
}

// TestRunJob: Dad logs a run exactly when its Child cannot, and ends it
// whenever it failed.
func TestRunJob(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { jobTimeout = d }(jobTimeout)
	jobTimeout = 3 * time.Second
	log := slog.New(slog.DiscardHandler)
	for mode, wantError := range map[string]string{
		"ok": "", "fails": "", "dies": "the job Child failed", "nobind": "cannot start a Child", "hangs": "took too long",
	} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("FAKE_CHILD", mode)
			var got []store.LogEntry
			logs := translog.NewWriter(func(_ context.Context, es []store.LogEntry) (int, error) { got = append(got, es...); return 0, nil }, log)
			var runs fakeRuns
			ok := runJob(t.Context(), exe, "J", time.Now(), &runs, logs, log)
			logs.Close(time.Second)
			if ok != (mode == "ok") {
				t.Errorf("succeeded: %v", ok)
			}
			if want := map[bool]int{true: 0, false: 1}[ok]; len(runs.started) != 1 || len(runs.failed) != want {
				t.Errorf("runs %+v", runs)
			}
			if reason := map[string]string{"fails": "7 no space", "hangs": "7 the job took too long"}[mode]; reason != "" && !strings.HasPrefix(runs.failed[0], reason) {
				t.Errorf("ended with %q, want %q", runs.failed[0], reason)
			}
			if wantError == "" {
				if len(got) != 0 {
					t.Errorf("Dad logged what the Child logs: %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != store.LogJob || got[0].Result != store.LogError || got[0].Action != "J" ||
				!strings.Contains(got[0].Error, wantError) || got[0].ErrorDetail == "" || got[0].Stack == "" {
				t.Errorf("entries %+v, want one with %q", got, wantError)
			}
		})
	}
}
