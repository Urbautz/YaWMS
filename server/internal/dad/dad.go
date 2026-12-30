// Package dad implements the Dad process (docs/PROCESS_MODEL.md §3).
//
// Startup sequence (docs/DATA_MODEL.md, "Startup"):
//  1. load the collection definitions embedded from server/schema
//  2. connect to MongoDB, retrying while it is unreachable
//  3. report on the deployment
//  4. take the lease "dad" in sys.process (at most one Dad)
//  5. bring the database schema up to date (store.EnsureEffectiveSchema)
//  6. with Init: write the initial data (store.Bootstrap, versioned); without:
//     refuse a database that has none
//  7. load and log the system configuration
//  8. loop until stopped: heartbeat; start Mum, and restart it when it is
//     gone; start the cyclic workflow triggers when they are due (scheduler.go)
//
// Still to come: a pool of waiting Job Children.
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
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

const (
	appName       = "yawms-dad"
	schemaTimeout = 2 * time.Minute // index builds on large collections can take a while
)

// Options control a Dad run.
type Options struct {
	// CheckOnly connects once, reports (including the schema status), and
	// returns. It changes nothing and does not retry or watch.
	CheckOnly bool
	// Version of the binary; recorded with every schema change.
	Version string
	// Init writes the initial data (store.Bootstrap): missing documents are
	// created, existing ones get their seeded values back. Without it Dad
	// writes none, and refuses a database that has none yet.
	Init bool
	// InitialPurgeAllowed: if Dad creates base.config (empty database), it
	// sets purgeAllowed to this value. Only cmd/testreset sets it, right after
	// purging a database that was purgeable, so it stays purgeable. Refused
	// when YAWMS_ENV=production.
	InitialPurgeAllowed bool
	// Executable is the yawms binary, used to start Mum and job Children.
	// Empty: Dad does not start or watch Mum and runs no cyclic triggers
	// (cmd/testreset, whose binary has neither).
	Executable string
	// Spawned is set when Mum started this Dad. Then a pending stop request
	// is respected; otherwise (an operator started Dad) it is cleared, for
	// Dad and for the Mum on this host.
	Spawned bool
}

// Run starts Dad and blocks until ctx is cancelled, or returns at once with CheckOnly.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, opts Options) error {
	log.Info("Dad starting",
		"mongo", store.RedactURI(cfg.MongoURI),
		"database", cfg.MongoDatabase,
		"checkOnly", opts.CheckOnly,
		"init", opts.Init)

	if opts.Init && opts.CheckOnly {
		return errors.New("-init and -check cannot be combined: -check changes nothing")
	}

	if opts.InitialPurgeAllowed && cfg.Env == config.EnvProduction {
		return errors.New("refusing to create a purgeable database while YAWMS_ENV=production")
	}

	// Broken schema files are a build problem: fail before touching the database.
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return fmt.Errorf("schema definitions: %w", err)
	}

	var client *mongo.Client
	if opts.CheckOnly {
		client, err = store.Connect(ctx, cfg.MongoURI, appName, cfg.MongoConnectTimeout)
		if err != nil {
			return fmt.Errorf("connect to MongoDB: %w", err)
		}
		log.Info("connected to MongoDB")
	} else if client, err = store.ConnectRetry(ctx, cfg.MongoURI, appName, cfg.MongoConnectTimeout, log); err != nil {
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
		if _, err := logSystemConfig(sctx, db, cfg, log); errors.Is(err, mongo.ErrNoDocuments) {
			log.Warn("the database has no initial data yet; start Dad once with -init (yawms dad -init)")
		} else if err != nil {
			return err
		}
		return nil
	}

	// The lease comes first: two Dads must never update the schema at once.
	host, err := proc.Host()
	if err != nil {
		return err
	}
	lease, err := proc.Acquire(sctx, db, proc.AcquireOptions{
		ID: proc.DadID, Role: proc.RoleDad, Host: host, Version: opts.Version,
		Timeout: cfg.HeartbeatTimeout, ClearStop: !opts.Spawned,
	})
	if err != nil {
		return fmt.Errorf("Dad: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.Background(), cfg.MongoConnectTimeout)
		defer cancel()
		if err := lease.Release(rctx); err != nil {
			log.Warn("could not release the lease", "err", err)
		}
	}()
	if lease.Record().Stop {
		log.Info("a stop is requested for Dad; not starting")
		return nil
	}
	// Schema updates can take minutes: keep the heartbeat going meanwhile,
	// or Mum would take Dad for dead and start a second one.
	stopBeat := lease.KeepBeating(cfg.HeartbeatInterval, cfg.MongoConnectTimeout, proc.StateRunning)
	defer stopBeat()

	defs, err = store.EnsureEffectiveSchema(sctx, db, defs, "yawms dad "+opts.Version, log)
	if err != nil {
		return fmt.Errorf("database schema: %w", err)
	}
	log.Info("database schema up to date", "collections", len(defs))
	if err := bootstrap(sctx, store.New(db, defs), cfg, opts, log); err != nil {
		return err
	}
	sc, err := logSystemConfig(sctx, db, cfg, log)
	if err != nil {
		return err
	}

	var watcher *proc.Watcher
	if opts.Executable != "" {
		if !opts.Spawned {
			// An operator started Dad: the system is meant to run, Mum included.
			if err := proc.ClearStop(sctx, db, proc.MumID(host)); err != nil {
				return fmt.Errorf("clear Mum's stop request: %w", err)
			}
		}
		watcher = &proc.Watcher{
			DB: db, PeerID: proc.MumID(host), Name: "Mum",
			Exe: opts.Executable, Args: []string{"mum", "-spawned"},
			Host: host, Timeout: cfg.HeartbeatTimeout, Log: log,
		}
	} else {
		log.Info("Mum supervision and cyclic triggers disabled")
	}
	cancel()   // the startup timeout no longer applies
	stopBeat() // the loop writes the heartbeat from here on

	stopJobs := func() {}
	if opts.Executable != "" {
		stopJobs = startScheduler(store.New(db, defs), opts.Executable, int(sc.MaxChildren.Dad), log)
	}
	defer stopJobs()

	log.Info("Dad running; Ctrl+C or `yawms stop` stops all YaWMS processes", "heartbeat", cfg.HeartbeatInterval)
	err = proc.Loop{
		DB:        db,
		Lease:     lease,
		Interval:  cfg.HeartbeatInterval,
		OpTimeout: cfg.MongoConnectTimeout,
		Watcher:   watcher,
		Log:       log,
	}.Run(ctx)
	stopBeat = lease.KeepBeating(cfg.HeartbeatInterval, cfg.MongoConnectTimeout, proc.StateStopping)
	stopJobs()
	stopBeat()
	log.Info("Dad stopped")
	return err
}

// checkSchema logs the schema status without changing anything. It fails only
// if the database is newer than this binary, because then Dad would refuse to start.
func checkSchema(ctx context.Context, db *mongo.Database, defs []store.Collection, log *slog.Logger) error {
	defs, err := store.EffectiveDefinitions(ctx, db, defs)
	if err != nil {
		return fmt.Errorf("individual definitions: %w", err)
	}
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

// bootstrap writes the initial data with Init (store.Bootstrap), and else
// only checks that there is some (store.ErrNotInitialized if not). It warns
// while admin still has its initial password and while active companies or
// warehouses still have the placeholder address.
func bootstrap(ctx context.Context, s *store.Store, cfg *config.Config, opts Options, log *slog.Logger) error {
	if !opts.Init {
		st, err := store.CheckInitialData(ctx, s, cfg.AdminInitialPassword)
		if err != nil {
			return err
		}
		if !st.Initialized {
			return store.ErrNotInitialized
		}
		warnInitialData(st, cfg, log)
		return nil
	}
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
	for _, c := range res.Updated {
		log.Info("initial data updated", "document", c)
	}
	log.Info("initial data written", "created", len(res.Created), "updated", len(res.Updated))
	warnInitialData(res.DataStatus, cfg, log)
	return nil
}

// warnInitialData warns about the initial password of admin and the
// placeholder addresses.
func warnInitialData(res store.DataStatus, cfg *config.Config, log *slog.Logger) {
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
}

func logSystemConfig(ctx context.Context, db *mongo.Database, cfg *config.Config, log *slog.Logger) (store.SystemConfig, error) {
	sc, err := store.LoadSystemConfig(ctx, db)
	if err != nil {
		return sc, err
	}
	log.Info("system configuration",
		"purgeAllowed", sc.PurgeAllowed,
		"maxChildren.dad", sc.MaxChildren.Dad,
		"maxChildren.mum", sc.MaxChildren.Mum,
		"logKeepGoodMinutes", sc.LogKeepGoodMinutes,
		"logKeepErrorMinutes", sc.LogKeepErrorMinutes,
		"logKeepChangeMinutes", sc.LogKeepChangeMinutes,
		"version", sc.Version,
		"updatedAt", sc.UpdatedAt.Format(time.RFC3339))
	if sc.PurgeAllowed && cfg.Env == config.EnvProduction {
		log.Warn("purgeAllowed is TRUE on a database used with YAWMS_ENV=production; test tooling could wipe it. Set it to false.")
	}
	return sc, nil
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
