// Command yawms is the single YaWMS binary. The subcommand selects the
// process role (docs/PROCESS_MODEL.md).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // IANA time zones (list filters by day) also where the OS has none, e.g. Windows

	"github.com/Urbautz/YaWMS/server/internal/child"
	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/dad"
	"github.com/Urbautz/YaWMS/server/internal/mum"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// version is set at build time: go build -ldflags "-X main.version=1.2.3"
var version = "dev"

// Exit codes.
const (
	exitOK      = 0
	exitFailure = 1 // runtime error
	exitUsage   = 2 // bad command line or configuration
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage(os.Stderr)
		return exitUsage
	}

	switch cmd, rest := args[0], args[1:]; cmd {
	case "dad":
		return runDad(rest)
	case "mum":
		return runMum(rest)
	case "child":
		return runChild(rest)
	case "stop":
		return runStop(rest)
	case "config":
		return runConfig(rest)
	case "start":
		fmt.Fprintf(os.Stderr, "yawms %s: not implemented yet\n", cmd)
		return exitUsage
	case "version", "-version", "--version":
		fmt.Println("yawms", version)
		return exitOK
	case "help", "-h", "-help", "--help":
		usage(os.Stdout)
		return exitOK
	default:
		fmt.Fprintf(os.Stderr, "yawms: unknown command %q\n\n", cmd)
		usage(os.Stderr)
		return exitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage: yawms <command> [flags]

Commands:
  dad [-init | -check]
                 run Dad: update the database schema, start Mum, and keep
                 Mum running (Mum keeps Dad running in turn).
                 -init: also write the initial data (needed once on a new
                 database): create what is missing, reset what was changed
                 -check: report connection and schema status, change nothing, exit
  mum            run only Mum, the HTTP front door (normally Dad starts it)
  stop [-timeout 60s]
                 stop Dad, Mum and all Children, and wait until they are gone
  config purge-allowed true|false
                 allow or forbid test tooling to purge this database
                 (versioned change; "true" is refused when YAWMS_ENV=production)
  version        print the version
  help           show this help

Planned: start (see docs/PROCESS_MODEL.md). "child" is internal: Mum and
Dad run it.

Configuration comes from environment variables, optionally from a .env file
(see .env.example).
`)
}

func runDad(args []string) int {
	fs := flag.NewFlagSet("dad", flag.ContinueOnError)
	check := fs.Bool("check", false, "test the MongoDB connection, report and exit")
	initData := fs.Bool("init", false, "write the initial data: create missing documents, reset changed ones")
	spawned := fs.Bool("spawned", false, "internal: started by Mum")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	cfg, log, ok := loadConfig("dad")
	if !ok {
		return exitUsage
	}
	exe, err := os.Executable()
	if err != nil {
		log.Error("cannot find own executable", "err", err)
		return exitFailure
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *initData && *check {
		fmt.Fprintln(os.Stderr, "yawms dad: -init and -check cannot be combined")
		return exitUsage
	}
	opts := dad.Options{CheckOnly: *check, Init: *initData, Version: version, Executable: exe, Spawned: *spawned}
	if err := dad.Run(ctx, cfg, log, opts); err != nil {
		if errors.Is(err, context.Canceled) {
			return exitOK // interrupted while still connecting
		}
		log.Error("Dad failed", "err", err)
		return exitFailure
	}
	return exitOK
}

func runMum(args []string) int {
	fs := flag.NewFlagSet("mum", flag.ContinueOnError)
	spawned := fs.Bool("spawned", false, "internal: started by Dad")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	cfg, log, ok := loadConfig("mum")
	if !ok {
		return exitUsage
	}
	exe, err := os.Executable()
	if err != nil {
		log.Error("cannot find own executable", "err", err)
		return exitFailure
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := mum.Run(ctx, cfg, log, mum.Options{Version: version, Executable: exe, Spawned: *spawned}); err != nil {
		if errors.Is(err, context.Canceled) {
			return exitOK
		}
		log.Error("Mum failed", "err", err)
		return exitFailure
	}
	return exitOK
}

// runChild runs a Child. Only Mum and Dad start Children: the control channel is
// stdin/stdout, and the Child stops as soon as stdin closes.
func runChild(args []string) int {
	fs := flag.NewFlagSet("child", flag.ContinueOnError)
	id := fs.String("id", "", "Child id, chosen by the parent")
	if err := fs.Parse(args); err != nil || *id == "" {
		fmt.Fprintln(os.Stderr, "yawms child is started by Mum or Dad, not by hand")
		return exitUsage
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawms: configuration error:\n%v\n", err)
		return exitUsage
	}
	log := newLogger(cfg).With("role", "child", "child", *id, "pid", os.Getpid())
	slog.SetDefault(log)

	// Ctrl+C is for the parent: it shuts its Children down over the control channel.
	signal.Ignore(os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	if err := child.Run(ctx, cfg, log, *id, version, os.Stdin, os.Stdout); err != nil {
		log.Error("Child failed", "err", err)
		return exitFailure
	}
	return exitOK
}

// loadConfig loads the configuration and returns a logger for role. It
// reports configuration errors itself.
func loadConfig(role string) (*config.Config, *slog.Logger, bool) {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawms: configuration error:\n%v\n", err)
		return nil, nil, false
	}
	log := newLogger(cfg).With("role", role, "pid", os.Getpid())
	slog.SetDefault(log)
	if cfg.EnvFile != "" {
		log.Info("configuration loaded", "envFile", cfg.EnvFile, "env", cfg.Env)
	} else {
		log.Info("configuration loaded from environment only", "env", cfg.Env)
	}
	for _, w := range cfg.Warnings {
		log.Warn(w)
	}
	return cfg, log, true
}

// newLogger logs to stderr; what is logged for a request or job also goes
// into its entry in the transaction log (package translog).
func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	var h slog.Handler = slog.NewTextHandler(os.Stderr, opts)
	if cfg.LogFormat == "json" {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(translog.NewHandler(h))
}
