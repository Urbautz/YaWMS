package child

import (
	"context"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// logFlushTimeout bounds writing the last log entries when the Child ends.
const logFlushTimeout = 3 * time.Second

// serveLogged serves a request of the logged-in session with an entry in the
// transaction log. A panic is answered with 500 and logged with its stack.
func (h *handler) serveLogged(w http.ResponseWriter, r *http.Request) {
	st, _ := h.snapshot()
	id := r.Header.Get(proc.HeaderRequestID)
	if id == "" {
		id = proc.NewID(8)
	}
	waited, _ := strconv.ParseInt(r.Header.Get(proc.HeaderWait), 10, 64)
	rec := translog.New(store.LogRequest, r.Method+" "+r.URL.Path, id, time.Duration(waited)*time.Millisecond)
	rec.Set(func(e *store.LogEntry) {
		e.SessionID, e.User, e.Child = st.sessionID, st.username, h.id
		e.RemoteAddr = r.Header.Get("X-Forwarded-For") // Mum sets it to the client's address
		if st.selection != nil {
			e.Role = st.selection.Role.Code
		}
	})
	lw, lr := translog.Capture(rec, w, r)
	if strings.HasPrefix(r.URL.Path, "/api/list/"+store.CollLogs+"/") {
		rec.OmitResponse()
	}
	defer func() {
		v := recover()
		started := lw.Started()
		if v != nil && v != http.ErrAbortHandler {
			stack := debug.Stack()
			rec.Panic(v, stack)
			h.log.Error("request panicked", "requestId", id, "panic", v, "stack", string(stack))
			if !started {
				for _, k := range []string{"Content-Length", "Content-Disposition", "ETag"} {
					lw.Header().Del(k)
				}
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeJSONError(lw, http.StatusInternalServerError, "internal")
				} else {
					http.Error(lw, "Something went wrong. Please try again.", http.StatusInternalServerError)
				}
			}
		}
		h.mu.RLock()
		logs := h.logs
		h.mu.RUnlock()
		logs.Write(rec.Finish())
		if v != nil && (started || v == http.ErrAbortHandler) {
			panic(http.ErrAbortHandler) // half an answer: cut the connection, so it is not taken for a whole one
		}
	}()
	h.serve(lw, lr, true)
}

// runJob does what the run message m of Dad asks for, with an entry in the
// transaction log, and returns the done message.
func (h *handler) runJob(ctx context.Context, m proc.Message) proc.Message {
	h.mu.RLock()
	db, logs := h.db, h.logs
	h.mu.RUnlock()

	rec := translog.New(store.LogJob, m.Trigger, m.RequestID, time.Duration(m.WaitMs)*time.Millisecond)
	rec.Set(func(e *store.LogEntry) { e.Child = h.id })
	ctx = translog.With(ctx, rec)
	reply := proc.Message{Type: proc.MsgDone, Trigger: m.Trigger}
	func() {
		defer func() {
			if v := recover(); v != nil {
				stack := debug.Stack()
				rec.Panic(v, stack)
				h.log.Error("job panicked", "trigger", m.Trigger, "panic", v, "stack", string(stack))
				reply.Error = "panic"
			}
		}()
		result, err := db.RunJobs(ctx, h.log, m.Run)
		rec.Set(func(e *store.LogEntry) { e.Response, e.ResponseSize = result, int64(len(result)) })
		if err != nil {
			rec.Fail("job failed", err)
			reply.Error = err.Error()
		}
	}()
	logs.Write(rec.Finish())
	return reply
}
