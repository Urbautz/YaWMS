package translog

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

const (
	queueSize    = 1000 // entries waiting to be written
	batchSize    = 100
	writeTimeout = 10 * time.Second
)

// Insert stores entries and returns how many were lost (store.InsertLogs).
type Insert func(ctx context.Context, entries []store.LogEntry) (lost int, err error)

// Writer stores entries in the background, so that no request waits for its
// own log. Entries it cannot store are lost; how many, it logs. A nil Writer
// stores nothing.
type Writer struct {
	insert Insert
	log    *slog.Logger
	queue  chan store.LogEntry
	lost   atomic.Int64 // not queued, not reported yet
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.RWMutex // held for reading while queueing
	closed bool
}

// NewWriter starts a Writer. Call Close to write what is still waiting.
func NewWriter(insert Insert, log *slog.Logger) *Writer {
	ctx, cancel := context.WithCancel(context.Background())
	w := &Writer{insert: insert, log: log, queue: make(chan store.LogEntry, queueSize), cancel: cancel, done: make(chan struct{})}
	go w.run(ctx)
	return w
}

// Write queues e. It never waits: if the queue is full, e is lost.
func (w *Writer) Write(e store.LogEntry) {
	if w == nil {
		return
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return
	}
	select {
	case w.queue <- e:
	default:
		w.lost.Add(1)
	}
}

// Close writes the waiting entries, for at most timeout, and ends the Writer.
func (w *Writer) Close(timeout time.Duration) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
	stop := time.AfterFunc(timeout, w.cancel)
	<-w.done
	stop.Stop()
	w.cancel()
}

func (w *Writer) run(ctx context.Context) {
	defer close(w.done)
	for e := range w.queue {
		batch := []store.LogEntry{e}
	more:
		for len(batch) < batchSize {
			select {
			case e, ok := <-w.queue:
				if !ok {
					break more
				}
				batch = append(batch, e)
			default:
				break more
			}
		}
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		lost, err := w.insert(wctx, batch)
		cancel()
		if n := int64(lost) + w.lost.Swap(0); n > 0 || err != nil {
			w.log.Warn("log entries lost: they could not be written to "+store.CollLogs, "count", n, "err", err)
		}
	}
}
