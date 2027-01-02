// Command yawmstest runs the scenario tests of YaWMS: each test has its own
// database and an instance of yawms.exe on it, and works through its steps
// as the users and roles they name. Steps can be breakpoints. A report
// (HTML) opens at the end. See docs/DEV_SETUP.md, "yawmstest".
//
//	yawmstest -test Test1 -b step3
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/yawmstest"
)

const (
	exitOK      = 0
	exitFailure = 1 // a test failed, or the run could not be done
	exitUsage   = 2
)

// breakpoints collects -b, repeated or with commas.
type breakpoints []string

func (b *breakpoints) String() string { return strings.Join(*b, ",") }
func (b *breakpoints) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*b = append(*b, s)
		}
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("yawmstest", flag.ContinueOnError)
	test := fs.String("test", "", "the test to run, or all")
	var bps breakpoints
	fs.Var(&bps, "b", "pause before this step (repeatable, or a comma list)")
	list := fs.Bool("list", false, "list the tests; with a test name after it, its steps")
	drop := fs.Bool("drop", false, "drop the databases the test left (with -test), then exit")
	port := fs.Int("port", 8793, "HTTP port of the test instance")
	keep := fs.Bool("keep", false, "never drop the test database")
	noOpen := fs.Bool("noopen", false, "do not open the report in the browser")
	dir := fs.String("dir", "", "folder of the test files (default: server/yawmstest/tests)")
	out := fs.String("out", "", "folder of the reports (default: server/testresults)")
	yawms := fs.String("yawms", "", "path of yawms.exe (default: next to yawmstest)")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Usage: yawmstest -test <name>|all [-b <step>]… [flags]
       yawmstest -list [<name>]
       yawmstest -drop -test <name>|all

Runs scenario tests against a yawms instance on a database of their own
(yawmstest_<test>). At a breakpoint the run pauses before the step: Enter
runs on to the next breakpoint, a step name to that step, q aborts.

Flags:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if (fs.NArg() > 0 && !*list) || fs.NArg() > 1 || (*test == "" && !*list) {
		fs.Usage()
		return exitUsage
	}

	testsDir := *dir
	if testsDir == "" {
		d, err := yawmstest.FindTestsDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, "yawmstest:", err)
			return exitUsage
		}
		testsDir = d
	}
	tests, err := yawmstest.LoadTests(testsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawmstest: %v\n", err)
		return exitUsage
	}
	if *list {
		name := fs.Arg(0)
		if name == "" {
			name = *test
		}
		return listTests(tests, name, testsDir)
	}

	var chosen []*yawmstest.Test
	if strings.EqualFold(*test, "all") {
		chosen = tests
	} else {
		i := slices.IndexFunc(tests, func(t *yawmstest.Test) bool { return strings.EqualFold(t.Name, *test) })
		if i < 0 {
			fmt.Fprintf(os.Stderr, "yawmstest: no test %q in %s (see -list)\n", *test, testsDir)
			return exitUsage
		}
		chosen = []*yawmstest.Test{tests[i]}
	}
	for _, b := range bps {
		if !slices.ContainsFunc(chosen, func(t *yawmstest.Test) bool { return slices.Contains(t.StepNames(), b) }) {
			fmt.Fprintf(os.Stderr, "yawmstest: breakpoint %q is not a step of the test (see -list)\n", b)
			return exitUsage
		}
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawmstest: configuration error:\n%v\n", err)
		return exitUsage
	}
	uri := cfg.MongoURI
	if u := os.Getenv("YAWMS_TEST_MONGO_URI"); u != "" {
		uri = u
	}
	if *drop {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		dropped, err := yawmstest.DropDatabases(ctx, cfg, uri, chosen)
		for _, n := range dropped {
			fmt.Println("dropped", n)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "yawmstest:", err)
			return exitFailure
		}
		if len(dropped) == 0 {
			fmt.Println("no test databases to drop")
		}
		return exitOK
	}

	exe := *yawms
	if exe == "" {
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "yawmstest:", err)
			return exitFailure
		}
		name := "yawms"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		exe = filepath.Join(filepath.Dir(self), name)
	}
	if needsInstance(chosen) {
		if _, err := os.Stat(exe); err != nil {
			fmt.Fprintf(os.Stderr, "yawmstest: cannot find yawms (%v); build it with build.ps1 or name it with -yawms\n", err)
			return exitUsage
		}
	}
	results := *out
	if results == "" {
		// tests dir is <server>/yawmstest/tests
		results = filepath.Join(filepath.Dir(filepath.Dir(testsDir)), "testresults")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	interactive := yawmstest.IsTerminal(os.Stdin)
	rep, repDir, err := yawmstest.Run(ctx, yawmstest.Options{
		Tests: chosen, Breakpoints: bps, Port: *port, Keep: *keep, Yawms: exe, ResultsDir: results,
		Config: cfg, MongoURI: uri, In: os.Stdin, Interactive: interactive, Out: os.Stdout,
		Command: "yawmstest " + strings.Join(args, " "), Open: !*noOpen,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "yawmstest:", err)
		if rep == nil {
			return exitFailure
		}
	}
	page := filepath.Join(repDir, "report.html")
	fmt.Printf("\nReport: %s\n", page)
	if !rep.Passed() {
		fmt.Println("FAILED")
		return exitFailure
	}
	fmt.Println("PASSED")
	return exitOK
}

func needsInstance(tests []*yawmstest.Test) bool {
	return slices.ContainsFunc(tests, func(t *yawmstest.Test) bool { return t.HasInstance() })
}

// listTests prints the tests with their descriptions; with name, the steps
// of that test with their titles instead.
func listTests(tests []*yawmstest.Test, name, testsDir string) int {
	if name == "" {
		w := 0
		for _, t := range tests {
			w = max(w, len(t.Name))
		}
		for _, t := range tests {
			fmt.Printf("%-*s  %s\n", w, t.Name, t.Description)
		}
		return exitOK
	}
	i := slices.IndexFunc(tests, func(t *yawmstest.Test) bool { return strings.EqualFold(t.Name, name) })
	if i < 0 {
		fmt.Fprintf(os.Stderr, "yawmstest: no test %q in %s (see -list)\n", name, testsDir)
		return exitUsage
	}
	t := tests[i]
	fmt.Printf("%s  %s\n", t.Name, t.Description)
	titles := map[string]string{yawmstest.SetupStep: "Create the users and roles of the test"}
	for _, s := range t.Steps {
		titles[s.Name] = s.Title
	}
	names := t.StepNames()
	w := 0
	for _, n := range names {
		w = max(w, len(n))
	}
	for _, n := range names {
		fmt.Printf("  %-*s  %s\n", w, n, titles[n])
	}
	return exitOK
}
