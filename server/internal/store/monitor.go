package store

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// commandMonitor logs every MongoDB command at debug: its name, collection
// and duration. It never logs values: they may be secret or personal.
func commandMonitor() *event.CommandMonitor {
	var colls sync.Map // collection by request id: only the start event has it
	done := func(ctx context.Context, e event.CommandFinishedEvent, attrs ...any) {
		coll, _ := colls.LoadAndDelete(e.RequestID)
		slog.DebugContext(ctx, "MongoDB command", append([]any{"command", e.CommandName, "collection", coll, "took", e.Duration}, attrs...)...)
	}
	return &event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			key := e.CommandName
			if key == "getMore" {
				key = "collection"
			}
			coll, _ := e.Command.Lookup(key).StringValueOK()
			colls.Store(e.RequestID, coll)
		},
		Succeeded: func(ctx context.Context, e *event.CommandSucceededEvent) { done(ctx, e.CommandFinishedEvent) },
		Failed: func(ctx context.Context, e *event.CommandFailedEvent) {
			// The message may quote values; the caller has the full error.
			reason := "no answer"
			var ce mongo.CommandError
			if errors.As(e.Failure, &ce) {
				reason = ce.Name
			}
			done(ctx, e.CommandFinishedEvent, "failed", reason)
		},
	}
}
