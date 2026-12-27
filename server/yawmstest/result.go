package yawmstest

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

// Status of a step or test.
const (
	StatusPassed  = "passed"
	StatusFailed  = "failed"
	StatusAborted = "aborted"
	StatusNotRun  = "not run"
)

// Report is the result of one run of yawmstest.
type Report struct {
	Started  time.Time
	Duration time.Duration
	Version  string // of yawms.exe
	Command  string
	Tests    []*TestResult
}

// Passed reports whether every test passed.
func (r *Report) Passed() bool {
	return !slices.ContainsFunc(r.Tests, func(t *TestResult) bool { return t.Status != StatusPassed })
}

// TestResult is the result of one test.
type TestResult struct {
	Name, Description string
	Database          string
	DatabaseState     string // "dropped", "kept", "" (not created)
	URL               string // of the instance
	Running           bool   // the instance still runs (the report while the runner waits)
	Logins            string // users and passwords for the instance
	Log               string // file name of the instance's log, beside the report
	Status            string
	Error             string
	Started           time.Time
	Duration          time.Duration
	Steps             []*StepResult
}

// StepResult is the result of one step.
type StepResult struct {
	Name, Title, Action string
	User, Role          string
	Status              string
	Error               string
	Started             time.Time
	Duration            time.Duration

	mu      sync.Mutex
	Checks  []Check
	Metrics []Metric
	Logs    []string
}

// Check is one verification of a step.
type Check struct {
	Name      string
	Want, Got string
	OK        bool
}

// Metric is a measured value of a step, e.g. requests per second.
type Metric struct{ Name, Value string }

// Failed is the number of failed checks.
func (s *StepResult) Failed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.Checks {
		if !c.OK {
			n++
		}
	}
	return n
}

func (s *StepResult) addCheck(c Check) {
	s.mu.Lock()
	s.Checks = append(s.Checks, c)
	s.mu.Unlock()
}

func (s *StepResult) addMetric(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.Metrics, func(m Metric) bool { return m.Name == name }); i >= 0 {
		s.Metrics[i].Value = value
		return
	}
	s.Metrics = append(s.Metrics, Metric{name, value})
}

func (s *StepResult) addLog(line string) {
	s.mu.Lock()
	s.Logs = append(s.Logs, line)
	s.mu.Unlock()
}

// recorder counts the HTTP requests of a step and their times.
type recorder struct {
	mu         sync.Mutex
	n          int
	total, max time.Duration
}

func (r *recorder) add(d time.Duration) {
	r.mu.Lock()
	r.n++
	r.total += d
	r.max = max(r.max, d)
	r.mu.Unlock()
}

// metrics adds the request metrics to s.
func (r *recorder) metrics(s *StepResult, elapsed time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == 0 {
		return
	}
	s.addMetric("HTTP requests", fmt.Sprint(r.n))
	s.addMetric("Requests per second", fmt.Sprintf("%.1f", float64(r.n)/max(elapsed.Seconds(), 0.001)))
	s.addMetric("Mean request time", fmtDuration(r.total/time.Duration(r.n)))
	s.addMetric("Longest request", fmtDuration(r.max))
}

func fmtDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return d.String()
	case d < time.Second:
		return d.Round(100 * time.Microsecond).String()
	case d < time.Minute:
		return d.Round(10 * time.Millisecond).String()
	default:
		return d.Round(time.Second).String()
	}
}
