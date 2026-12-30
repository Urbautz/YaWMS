package translog

import (
	"context"
	"log/slog"
	"runtime/debug"
)

// Handler is a slog.Handler that passes everything on to another one, and
// also notes what is logged with the context of a Recorder in its entry. The
// level of the other handler (YAWMS_LOG_LEVEL) counts for both.
type Handler struct {
	next slog.Handler
	with []func(slog.Handler) slog.Handler // WithAttrs and WithGroup since NewHandler
}

// NewHandler returns a Handler that passes on to next.
func NewHandler(next slog.Handler) *Handler { return &Handler{next: next} }

// Enabled implements slog.Handler.
func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

// WithAttrs implements slog.Handler.
func (h *Handler) WithAttrs(as []slog.Attr) slog.Handler {
	return h.and(func(x slog.Handler) slog.Handler { return x.WithAttrs(as) })
}

// WithGroup implements slog.Handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	return h.and(func(x slog.Handler) slog.Handler { return x.WithGroup(name) })
}

func (h *Handler) and(f func(slog.Handler) slog.Handler) slog.Handler {
	return &Handler{next: f(h.next), with: append(h.with[:len(h.with):len(h.with)], f)}
}

// Handle implements slog.Handler.
func (h *Handler) Handle(ctx context.Context, rec slog.Record) error {
	if r := From(ctx); r != nil {
		h.note(ctx, r, rec)
		rec = rec.Clone()
		r.mu.Lock()
		id := r.entry.RequestID
		r.mu.Unlock()
		rec.AddAttrs(slog.String("requestId", id))
	}
	return h.next.Handle(ctx, rec)
}

// note adds rec to the entry of r: a line, and for an error its details.
func (h *Handler) note(ctx context.Context, r *Recorder, rec slog.Record) {
	var err error
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == "err" {
			err, _ = a.Value.Any().(error)
		}
		return err == nil
	})
	var stack string
	if rec.Level >= slog.LevelError {
		stack = string(debug.Stack())
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	var line slog.Handler = slog.NewTextHandler(&r.debug, &slog.HandlerOptions{Level: slog.LevelDebug - 100})
	for _, f := range h.with {
		line = f(line)
	}
	_ = line.Handle(ctx, rec)
	switch {
	case rec.Level >= slog.LevelError:
		r.report(rec.Message, err, stack)
	case rec.Level >= slog.LevelWarn && err != nil:
		r.detail(rec.Message, err)
	}
}
