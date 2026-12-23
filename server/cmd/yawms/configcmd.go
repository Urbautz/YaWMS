package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"syscall"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// runConfig changes the system configuration from the command line. It goes
// through the versioned store, so every change is recorded in
// base.config.history. Never edit versioned collections by hand.
//
//	yawms config purge-allowed true|false
func runConfig(args []string) int {
	if len(args) != 2 || args[0] != "purge-allowed" || (args[1] != "true" && args[1] != "false") {
		fmt.Fprintln(os.Stderr, "usage: yawms config purge-allowed true|false")
		return exitUsage
	}
	allow := args[1] == "true"

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yawms: configuration error:\n%v\n", err)
		return exitUsage
	}
	log := newLogger(cfg).With("role", "cli")
	if allow && cfg.Env == config.EnvProduction {
		log.Error("refusing to allow purging while YAWMS_ENV=production")
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		log.Error("schema definitions", "err", err)
		return exitFailure
	}
	client, err := store.Connect(ctx, cfg.MongoURI, "yawms-cli", cfg.MongoConnectTimeout)
	if err != nil {
		log.Error("connect to MongoDB", "err", err)
		return exitFailure
	}
	defer client.Disconnect(context.Background())
	db := client.Database(cfg.MongoDatabase)

	// Only Dad changes the schema; the CLI works on an up-to-date database only.
	effective, err := store.EffectiveDefinitions(ctx, db, defs)
	if err != nil {
		log.Error("individual definitions", "err", err)
		return exitFailure
	}
	rep, err := store.CheckSchema(ctx, db, effective)
	if err != nil {
		log.Error("check schema", "err", err)
		return exitFailure
	}
	if !rep.Usable() {
		log.Error("database schema is not up to date; start `yawms dad` once first")
		return exitFailure
	}

	v, err := store.New(db, defs).SetPurgeAllowed(ctx, allow, actor())
	if err != nil {
		log.Error("update base.config", "err", err)
		return exitFailure
	}
	log.Info("base.config updated", "database", cfg.MongoDatabase, "purgeAllowed", allow, "version", v)
	return exitOK
}

// actor names the person running the CLI, for the history.
func actor() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return "cli:" + u.Username
	}
	return "cli:unknown"
}
