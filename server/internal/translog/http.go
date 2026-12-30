package translog

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// How much of the bodies is kept, in bytes.
const (
	maxRequest  = 16 << 10
	maxResponse = 64 << 10
)

// exchange is the request and the answer of an entry. The handler's goroutine
// uses it; Finish is called when that is done.
type exchange struct {
	r        *http.Request
	in       *bodyReader
	out      *ResponseWriter
	omitIn   bool
	omitOut  bool
	clientOK func() bool // the client is still there
}

// Capture makes rec record the request r and its answer: the handler must use
// the returned writer and request, whose context has rec.
func Capture(rec *Recorder, w http.ResponseWriter, r *http.Request) (*ResponseWriter, *http.Request) {
	r = r.WithContext(With(r.Context(), rec))
	x := &exchange{r: r, out: &ResponseWriter{ResponseWriter: w}}
	x.clientOK = func() bool { return r.Context().Err() == nil }
	if r.Body != nil && r.Body != http.NoBody {
		x.in = &bodyReader{ReadCloser: r.Body}
		r.Body = x.in
	}
	rec.mu.Lock()
	rec.http = x
	rec.mu.Unlock()
	return x.out, r
}

// OmitRequest keeps the request body out of the entry: a file.
func (r *Recorder) OmitRequest() { r.omit(func(x *exchange) { x.omitIn = true }) }

// OmitResponse keeps the response body out of the entry: a file, or the log
// itself, which would else contain itself over and over.
func (r *Recorder) OmitResponse() { r.omit(func(x *exchange) { x.omitOut = true }) }

func (r *Recorder) omit(f func(x *exchange)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.http != nil {
		f(r.http)
	}
}

// finish enters the exchange in e.
func (x *exchange) finish(e *store.LogEntry) {
	if q := x.r.URL.RawQuery; q != "" {
		if len(q) > maxRequest {
			q, e.Truncated = q[:maxRequest], true
		}
		e.Request = "?" + q
	}
	if x.in != nil {
		x.in.mu.Lock()
		defer x.in.mu.Unlock()
		e.RequestSize = x.in.size
		body := ""
		switch {
		case sensitive[x.r.URL.Path]:
			body = onlyUsername(x.in.kept)
		case x.omitIn || !isJSON(x.r.Header):
			if x.in.size > 0 {
				body = "(" + contentType(x.r.Header) + ", not kept)"
			}
		default:
			body = redact(string(x.in.kept))
			e.Truncated = e.Truncated || x.in.size > int64(len(x.in.kept))
		}
		if body != "" && e.Request != "" {
			e.Request += "\n"
		}
		e.Request += body
	}

	e.Status, e.ResponseSize = x.out.status, x.out.size
	if e.Status == 0 {
		if !x.clientOK() {
			if e.Error == "" {
				e.Error = "The client closed the connection before the answer."
			}
			return
		}
		e.Status = http.StatusOK // what net/http sends if the handler writes nothing
	}
	h := x.out.Header()
	if x.omitOut || !isJSON(h) && !strings.HasPrefix(contentType(h), "text/") {
		if x.out.size > 0 {
			e.Response = "(" + contentType(h) + ", not kept)"
		}
	} else {
		e.Response = redact(string(x.out.kept))
		e.Truncated = e.Truncated || x.out.size > int64(len(x.out.kept))
	}
	if e.Status >= 400 && e.Error == "" {
		e.Error = short(refusal(x.out.kept))
		if e.Error == "" {
			e.Error = http.StatusText(e.Status)
		}
	}
}

// refusal is the reason an answer gives: the error code of a JSON answer
// ({"error": …}), else the first line of its text.
func refusal(body []byte) string {
	var j struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &j) == nil {
		return j.Error
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(body)), "\n")
	if strings.HasPrefix(line, "<") || strings.HasPrefix(line, "{") {
		return ""
	}
	return line
}

func contentType(h http.Header) string {
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		return "unknown type"
	}
	return mt
}

func isJSON(h http.Header) bool { return contentType(h) == "application/json" }

// bodyReader keeps the start of the body that is read through it. A proxy may
// still read it when the answer is already there, hence the lock.
type bodyReader struct {
	io.ReadCloser
	mu   sync.Mutex
	kept []byte
	size int64
}

func (b *bodyReader) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.size += int64(n)
	b.kept = keep(b.kept, p[:n], maxRequest)
	return n, err
}

// ResponseWriter keeps the status and the start of the body written to it.
type ResponseWriter struct {
	http.ResponseWriter
	status int
	kept   []byte
	size   int64
}

// Unwrap lets http.ResponseController reach the connection (flush, upgrade).
func (w *ResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Started reports whether the answer has begun: its status cannot change any more.
func (w *ResponseWriter) Started() bool { return w.status != 0 }

// WriteHeader implements http.ResponseWriter.
func (w *ResponseWriter) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write implements http.ResponseWriter.
func (w *ResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.size += int64(n)
	w.kept = keep(w.kept, p[:n], maxResponse)
	return n, err
}

// keep appends p to kept, up to limit bytes in all.
func keep(kept, p []byte, limit int) []byte {
	return append(kept, p[:min(len(p), limit-len(kept))]...)
}
