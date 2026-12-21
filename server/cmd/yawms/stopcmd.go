package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// runStop stops YaWMS (docs/PROCESS_MODEL.md §10): it sets the stop flag on
// every process record in sys.process, so Dad and Mum stop within one
// heartbeat interval and neither restarts the other; Mum shuts its Children
// down. Then it waits until every process is gone.
//
//	yawms stop [-timeout 60s]
func runStop(args []string) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	timeout := fs.Duration("timeout", 60*time.Second, "how long to wait for the processes to stop")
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
	log := newLogger(cfg).With("role", "cli")
	host, err := proc.Host()
	if err != nil {
		log.Error("cannot determine host name", "err", err)
		return exitFailure
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout+cfg.MongoConnectTimeout)
	defer cancel()
	client, err := store.Connect(ctx, cfg.MongoURI, "yawms-cli", cfg.MongoConnectTimeout)
	if err != nil {
		log.Error("connect to MongoDB", "err", err)
		return exitFailure
	}
	defer client.Disconnect(context.Background())
	db := client.Database(cfg.MongoDatabase)

	n, err := proc.RequestStop(ctx, db)
	if err != nil {
		log.Error("stop failed", "err", err)
		return exitFailure
	}
	log.Info("stop requested", "database", cfg.MongoDatabase, "processRecords", n)

	deadline := time.Now().Add(*timeout)
	for {
		recs, err := proc.List(ctx, db)
		if err != nil {
			log.Error("read process records", "err", err)
			return exitFailure
		}
		var running []proc.Record
		for _, r := range recs {
			if gone, _ := r.Gone(time.Now(), cfg.HeartbeatTimeout, host); !gone {
				running = append(running, r)
			}
		}
		if len(running) == 0 {
			log.Info("YaWMS is stopped")
			return exitOK
		}
		if time.Now().After(deadline) {
			for _, r := range running {
				log.Error("still running", "process", r.ID, "pid", r.PID, "host", r.Host, "state", r.State)
			}
			return exitFailure
		}
		time.Sleep(500 * time.Millisecond)
	}
}
