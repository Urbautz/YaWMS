// Package mum implements the Mum process (docs/PROCESS_MODEL.md §4): the HTTP
// front door. It gives every session its own Child process and forwards the
// session's requests to it, and it keeps Dad alive.
//
// Startup:
//  1. connect to MongoDB, retrying while it is unreachable
//  2. check that the database schema matches this binary (only Dad changes it)
//  3. take the lease mum@<host> (at most one Mum per host)
//  4. listen on YAWMS_HTTP_ADDR
//  5. loop: heartbeat, restart Dad if it is gone, expire idle sessions
//
// Shutdown (stop requested, or Ctrl+C): stop accepting requests, drain open
// requests, stop the Children, release the lease.
//
// Login and logout: login.go.
//
// Logged-in sessions are stored in sys.session (session.go).
//
// Still to come: API keys, the warm pool of
// spare Children, /readyz and /metrics.
package mum

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
	"github.com/Urbautz/YaWMS/server/schema"
)

const (
	appName      = "yawms-mum"
	startTimeout = 30 * time.Second // schema check, lease, configuration
	drainTimeout = 30 * time.Second // open requests at shutdown
	childGrace   = 10 * time.Second // a Child's own shutdown

	logFlushTimeout = 3 * time.Second // the last entries of the transaction log
)

// Options control a Mum run.
type Options struct {
	// Version of the binary, recorded in sys.process.
	Version string
	// Executable is the yawms binary, used to start Children and Dad.
	Executable string
	// Spawned is set when Dad started this Mum. Then a pending stop request
	// is respected; otherwise (an operator started Mum) it is cleared.
	Spawned bool
}

// Run starts Mum and blocks until it is stopped.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, opts Options) error {
	log.Info("Mum starting", "listen", cfg.HTTPAddr, "spawned", opts.Spawned)
	if opts.Executable == "" {
		return errors.New("no executable to start Children with")
	}

	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return fmt.Errorf("schema definitions: %w", err)
	}
	host, err := proc.Host()
	if err != nil {
		return err
	}

	client, err := store.ConnectRetry(ctx, cfg.MongoURI, appName, cfg.MongoConnectTimeout, log)
	if err != nil {
		return err
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Disconnect(dctx)
	}()
	db := client.Database(cfg.MongoDatabase)

	sctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	// Only Dad changes the schema; Mum works on an up-to-date database only.
	effective, err := store.EffectiveDefinitions(sctx, db, defs)
	if err != nil {
		return fmt.Errorf("individual definitions: %w", err)
	}
	rep, err := store.CheckSchema(sctx, db, effective)
	if err != nil {
		return fmt.Errorf("check schema: %w", err)
	}
	if !rep.Usable() {
		return errors.New("database schema does not match this binary; Dad updates it when it starts")
	}

	lease, err := proc.Acquire(sctx, db, proc.AcquireOptions{
		ID: proc.MumID(host), Role: proc.RoleMum, Host: host, Version: opts.Version,
		Timeout: cfg.HeartbeatTimeout, ClearStop: !opts.Spawned,
	})
	if err != nil {
		return fmt.Errorf("Mum: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.Background(), cfg.MongoConnectTimeout)
		defer cancel()
		if err := lease.Release(rctx); err != nil {
			log.Warn("could not release the lease", "err", err)
		}
	}()
	if lease.Record().Stop {
		log.Info("a stop is requested for this Mum; not starting")
		return nil
	}

	sc, err := store.LoadSystemConfig(sctx, db)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.RuntimeDir, 0o700); err != nil {
		return fmt.Errorf("runtime directory: %w", err)
	}

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	f := newFront(opts.Executable, sc.MaxChildren.Mum, log)
	f.host, f.idle = host, cfg.SessionIdleTimeout
	f.findUser = func(ctx context.Context, username string) (store.LoginUser, error) {
		return store.FindLoginUser(ctx, db, username)
	}
	f.logs = translog.NewWriter(func(ctx context.Context, entries []store.LogEntry) (int, error) {
		return store.InsertLogs(ctx, db, entries)
	}, log)
	defer f.logs.Close(logFlushTimeout)
	f.persist = dbSessions{db: db, live: store.NewLive(db, defs)}
	srv := &http.Server{
		Handler:           f,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	log.Info("Mum running; serving HTTP", "url", "http://"+ln.Addr().String(),
		"maxChildren", sc.MaxChildren.Mum, "sessionIdleTimeout", cfg.SessionIdleTimeout)

	runErr := proc.Loop{
		DB:        db,
		Lease:     lease,
		Interval:  cfg.HeartbeatInterval,
		OpTimeout: cfg.MongoConnectTimeout,
		Watcher: &proc.Watcher{
			DB: db, PeerID: proc.DadID, Name: "Dad",
			Exe: opts.Executable, Args: []string{"dad", "-spawned"},
			Host: host, Timeout: cfg.HeartbeatTimeout, Log: log,
		},
		OnTick: func() {
			f.expireIdle(cfg.SessionIdleTimeout, childGrace)
			f.dropEnded(ctx, childGrace)
		},
		Fatal: serveErr,
		Log:   log,
	}.Run(ctx)
	if errors.Is(runErr, http.ErrServerClosed) {
		runErr = nil
	}

	log.Info("Mum stopping")
	stopBeat := lease.KeepBeating(cfg.HeartbeatInterval, cfg.MongoConnectTimeout, proc.StateStopping)
	f.stopping.Store(true)
	dctx, dcancel := context.WithTimeout(context.Background(), drainTimeout)
	if err := srv.Shutdown(dctx); err != nil {
		log.Warn("open requests cut off after the drain timeout", "err", err)
		_ = srv.Close()
	}
	dcancel()
	f.stopChildren(childGrace)
	stopBeat()
	log.Info("Mum stopped")
	return runErr
}

// dbSessions keeps logged-in sessions in sys.session.
type dbSessions struct {
	db   *mongo.Database
	live *store.Live
}

func (d dbSessions) Create(ctx context.Context, s store.Session) error {
	return store.CreateSession(ctx, d.db, s)
}

func (d dbSessions) Find(ctx context.Context, tokenHash string) (store.Session, error) {
	return store.FindSessionByToken(ctx, d.db, tokenHash)
}

func (d dbSessions) Touch(ctx context.Context, tokenHash string, lastSeen, expires time.Time) error {
	return store.TouchSession(ctx, d.db, tokenHash, lastSeen, expires)
}

// Delete ends the session and releases its device. The session must go even
// if the device cannot be released: it is free anyway once it has no session.
func (d dbSessions) Delete(ctx context.Context, tokenHash string) error {
	defs, err := d.live.Current(ctx)
	if err == nil {
		err = defs.Store.EndSession(ctx, tokenHash, store.ActorMum)
	}
	if err == nil {
		return nil
	}
	return errors.Join(err, store.DeleteSession(ctx, d.db, tokenHash))
}

func (d dbSessions) Ended(ctx context.Context, tokenHashes []string) ([]string, error) {
	return store.EndedSessions(ctx, d.db, tokenHashes)
}
