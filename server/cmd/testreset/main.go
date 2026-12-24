// Command testreset gives a test or development database a fresh start: it
// purges the database, then runs Dad, which creates the schema and the
// initial data again and keeps running until Ctrl+C.
//
//	go run ./cmd/testreset
//
// Safety: it purges only a database whose base.config says
// purgeAllowed: true (allow it once with `yawms config purge-allowed true`),
// and never when YAWMS_ENV=production. After a purge, the new database is
// created purgeable again, so the next run works too. A database that was
// already empty is created with purgeAllowed: false, as by plain `yawms dad`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/dad"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("testreset", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Usage: testreset

Purges the configured database (YAWMS_MONGO_URI, YAWMS_MONGO_DB), then runs
Dad on it until Ctrl+C. Refuses unless base.config has purgeAllowed: true,
and always when YAWMS_ENV=production.
`)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testreset: configuration error:\n%v\n", err)
		return exitUsage
	}
	log := newLogger(cfg).With("role", "testreset", "pid", os.Getpid())
	for _, w := range cfg.Warnings {
		log.Warn(w)
	}
	if cfg.Env == config.EnvProduction {
		log.Error("refusing to purge while YAWMS_ENV=production")
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	purged, err := purge(ctx, cfg, log)
	if err != nil {
		log.Error("purge failed; nothing was deleted", "err", err)
		return exitFailure
	}

	err = dad.Run(ctx, cfg, newLogger(cfg).With("role", "dad", "pid", os.Getpid()), dad.Options{
		Version:             "testreset",
		Init:                true,   // the database is empty
		InitialPurgeAllowed: purged, // stays purgeable only if it was before
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error("Dad failed", "err", err)
		return exitFailure
	}
	return exitOK
}

// purge drops the configured database if base.config allows it. It reports
// whether anything was dropped.
func purge(ctx context.Context, cfg *config.Config, log *slog.Logger) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	client, err := store.Connect(ctx, cfg.MongoURI, "yawms-testreset", cfg.MongoConnectTimeout)
	if err != nil {
		return false, err
	}
	defer client.Disconnect(context.Background())

	log.Info("purging database", "mongo", store.RedactURI(cfg.MongoURI), "database", cfg.MongoDatabase)
	purged, err := store.PurgeDatabase(ctx, client.Database(cfg.MongoDatabase))
	if err != nil {
		return false, err
	}
	if purged {
		log.Info("database purged", "database", cfg.MongoDatabase)
	} else {
		log.Info("database is empty; nothing to purge", "database", cfg.MongoDatabase)
	}
	return purged, nil
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
