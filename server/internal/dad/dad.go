// Package dad implements the Dad process (docs/PROCESS_MODEL.md §3).
//
// Startup sequence (docs/DATA_MODEL.md, "Startup"):
//  1. load the collection definitions embedded from server/schema
//  2. connect to MongoDB, retrying while it is unreachable
//  3. report on the deployment
//  4. bring the database schema up to date (store.EnsureSchema)
//  5. create the initial documents if missing (store.Bootstrap, versioned)
//  6. load and log the system configuration
//  7. watch the connection until shutdown
//
// Still to come: heartbeat and lease in MongoDB, Mum supervision, the scheduler
// for recurring jobs, and the Job Child pools.
package dad

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

const (
	appName       = "yawms-dad"
	maxBackoff    = 30 * time.Second
	schemaTimeout = 2 * time.Minute // index builds on large collections can take a while
)

// Options control a Dad run.
type Options struct {
	// CheckOnly connects once, reports (including the schema status), and
	// returns. It changes nothing and does not retry or watch.
	CheckOnly bool
	// Version of the binary; recorded with every schema change.
	Version string
	// InitialPurgeAllowed: if Dad creates base.config (empty database), it
	// sets purgeAllowed to this value. Only cmd/testreset sets it, right after
	// purging a database that was purgeable, so it stays purgeable. Refused
	// when YAWMS_ENV=production.
	InitialPurgeAllowed bool
}

// Run starts Dad and blocks until ctx is cancelled, or returns at once with CheckOnly.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, opts Options) error {
	log.Info("Dad starting",
		"mongo", store.RedactURI(cfg.MongoURI),
		"database", cfg.MongoDatabase,
		"checkOnly", opts.CheckOnly)

	if opts.InitialPurgeAllowed && cfg.Env == config.EnvProduction {
		return errors.New("refusing to create a purgeable database while YAWMS_ENV=production")
	}

	// Broken schema files are a build problem: fail before touching the database.
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return fmt.Errorf("schema definitions: %w", err)
	}

	client, err := connect(ctx, cfg, log, !opts.CheckOnly)
	if err != nil {
		return err
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Disconnect(dctx); err != nil {
			log.Warn("disconnect from MongoDB failed", "err", err)
			return
		}
		log.Info("disconnected from MongoDB")
	}()

	report(ctx, client, cfg, log)

	db := client.Database(cfg.MongoDatabase)
	sctx, cancel := context.WithTimeout(ctx, schemaTimeout)
	defer cancel()

	if opts.CheckOnly {
		if err := checkSchema(sctx, db, defs, log); err != nil {
			return err
		}
		if err := logSystemConfig(sctx, db, cfg, log); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		return nil
	}

	if err := store.EnsureSchema(sctx, db, defs, "yawms dad "+opts.Version, log); err != nil {
		return fmt.Errorf("database schema: %w", err)
	}
	log.Info("database schema up to date", "collections", len(defs))
	if err := bootstrap(sctx, store.New(db, defs), cfg, opts, log); err != nil {
		return err
	}
	if err := logSystemConfig(sctx, db, cfg, log); err != nil {
		return err
	}

	return watch(ctx, client, cfg, log)
}

// checkSchema logs the schema status without changing anything. It fails only
// if the database is newer than this binary, because then Dad would refuse to start.
func checkSchema(ctx context.Context, db *mongo.Database, defs []store.Collection, log *slog.Logger) error {
	rep, err := store.CheckSchema(ctx, db, defs)
	if err != nil {
		return fmt.Errorf("check schema: %w", err)
	}
	for _, w := range rep.Warnings {
		log.Warn(w)
	}
	for _, s := range rep.Collections {
		if s.UpToDate() {
			log.Info("schema", "collection", s.Name, "version", s.Version, "status", s.String())
		} else {
			log.Warn("schema", "collection", s.Name, "version", s.DBVersion, "required", s.Version, "status", s.String())
		}
	}
	if len(rep.TooNew()) > 0 {
		return store.ErrSchemaTooNew
	}
	if !rep.UpToDate() {
		log.Warn("schema is not up to date; Dad will update it on its next start")
	}
	return nil
}

// bootstrap makes sure the initial documents exist (system configuration, WEB
// device type, ADMIN role, own company, first warehouse, admin user). It warns
// while admin still has its initial password and while active companies or
// warehouses still have the placeholder address.
func bootstrap(ctx context.Context, s *store.Store, cfg *config.Config, opts Options, log *slog.Logger) error {
	res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{
		AdminPassword: cfg.AdminInitialPassword,
		PurgeAllowed:  opts.InitialPurgeAllowed,
	})
	if err != nil {
		return err
	}
	for _, c := range res.Created {
		log.Info("initial data created", "document", c)
	}
	if res.AdminHasInitialPassword {
		const msg = "user 'admin' still has its initial password; change it"
		attrs := []any{"defaultPassword", cfg.AdminInitialPassword == config.DefaultAdminInitialPassword}
		if cfg.Env == config.EnvProduction {
			log.Error(msg+" NOW: anyone who knows it can log in", attrs...)
		} else {
			log.Warn(msg, attrs...)
		}
	}
	if len(res.PlaceholderAddress) > 0 {
		log.Warn("placeholder address (country "+store.PlaceholderCountry+") still in use; enter the real address before shipping or invoicing",
			"documents", res.PlaceholderAddress)
	}
	return nil
}

func logSystemConfig(ctx context.Context, db *mongo.Database, cfg *config.Config, log *slog.Logger) error {
	sc, err := store.LoadSystemConfig(ctx, db)
	if err != nil {
		return err
	}
	log.Info("system configuration",
		"purgeAllowed", sc.PurgeAllowed,
		"maxChildren.dad", sc.MaxChildren.Dad,
		"maxChildren.mum", sc.MaxChildren.Mum,
		"version", sc.Version,
		"updatedAt", sc.UpdatedAt.Format(time.RFC3339))
	if sc.PurgeAllowed && cfg.Env == config.EnvProduction {
		log.Warn("purgeAllowed is TRUE on a database used with YAWMS_ENV=production; test tooling could wipe it. Set it to false.")
	}
	return nil
}

// connect retries with exponential backoff while retry is set, because at
// boot MongoDB may come up after YaWMS.
func connect(ctx context.Context, cfg *config.Config, log *slog.Logger, retry bool) (*mongo.Client, error) {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		start := time.Now()
		client, err := store.Connect(ctx, cfg.MongoURI, appName, cfg.MongoConnectTimeout)
		if err == nil {
			log.Info("connected to MongoDB", "attempt", attempt, "took", time.Since(start).Round(time.Millisecond))
			return client, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !retry {
			return nil, fmt.Errorf("connect to MongoDB: %w", err)
		}
		log.Warn("MongoDB not reachable, retrying", "attempt", attempt, "retryIn", backoff, "err", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// report logs what Dad found. Problems found here are warnings, not errors:
// Dad keeps running and the operator decides.
func report(ctx context.Context, client *mongo.Client, cfg *config.Config, log *slog.Logger) {
	ictx, cancel := context.WithTimeout(ctx, cfg.MongoConnectTimeout)
	defer cancel()

	info, err := store.Inspect(ictx, client, cfg.MongoDatabase)
	if err != nil {
		log.Warn("could not inspect MongoDB", "err", err)
		return
	}

	topology := "standalone"
	if info.ReplicaSet != "" {
		topology = "replica set " + info.ReplicaSet
	}
	log.Info("MongoDB server", "version", info.Version, "topology", topology, "writablePrimary", info.WritablePrimary)

	if info.DatabaseExists {
		log.Info("database found", "database", cfg.MongoDatabase,
			"collections", len(info.Collections), "names", strings.Join(info.Collections, ","))
	} else {
		log.Warn("database does not exist yet; MongoDB creates it on the first write", "database", cfg.MongoDatabase)
	}

	if info.ReplicaSet == "" {
		log.Warn("MongoDB runs standalone; YaWMS needs a replica set for transactions and change streams (see docs/DEV_SETUP.md)")
	}
	if !info.WritablePrimary {
		log.Warn("connected member is not a writable primary")
	}
}

// watch pings MongoDB every heartbeat interval. It logs only state changes,
// so a healthy system stays quiet.
func watch(ctx context.Context, client *mongo.Client, cfg *config.Config, log *slog.Logger) error {
	log.Info("Dad running; press Ctrl+C to stop", "heartbeat", cfg.HeartbeatInterval)

	ticker := time.NewTicker(cfg.HeartbeatInterval)
	defer ticker.Stop()

	healthy := true
	for {
		select {
		case <-ctx.Done():
			log.Info("Dad stopping")
			return nil
		case <-ticker.C:
		}

		pctx, cancel := context.WithTimeout(ctx, cfg.MongoConnectTimeout)
		err := client.Ping(pctx, nil)
		cancel()
		if ctx.Err() != nil {
			continue // shutting down; the ping was cut short on purpose
		}

		switch {
		case err != nil && healthy:
			healthy = false
			log.Error("lost connection to MongoDB", "err", err)
		case err == nil && !healthy:
			healthy = true
			log.Info("connection to MongoDB restored")
		default:
			log.Debug("heartbeat", "mongoOK", err == nil)
		}
	}
}
