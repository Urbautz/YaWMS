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

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/dad"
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
	case "config":
		return runConfig(rest)
	case "start", "stop", "mum", "child":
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
  dad [-check]   run the Dad process: update the database schema, then watch.
                 -check: report connection and schema status, change nothing, exit
  config purge-allowed true|false
                 allow or forbid test tooling to purge this database
                 (versioned change; "true" is refused when YAWMS_ENV=production)
  version        print the version
  help           show this help

Planned: start, stop, mum, child (see docs/PROCESS_MODEL.md)

Configuration comes from environment variables, optionally from a .env file
(see .env.example).
`)
}

func runDad(args []string) int {
	fs := flag.NewFlagSet("dad", flag.ContinueOnError)
	check := fs.Bool("check", false, "test the MongoDB connection, report and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawms: configuration error:\n%v\n", err)
		return exitUsage
	}

	log := newLogger(cfg).With("role", "dad", "pid", os.Getpid())
	if cfg.EnvFile != "" {
		log.Info("configuration loaded", "envFile", cfg.EnvFile, "env", cfg.Env)
	} else {
		log.Info("configuration loaded from environment only", "env", cfg.Env)
	}
	for _, w := range cfg.Warnings {
		log.Warn(w)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := dad.Run(ctx, cfg, log, dad.Options{CheckOnly: *check, Version: version}); err != nil {
		if errors.Is(err, context.Canceled) {
			return exitOK // interrupted while still connecting
		}
		log.Error("Dad failed", "err", err)
		return exitFailure
	}
	return exitOK
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
