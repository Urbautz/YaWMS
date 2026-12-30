package child

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/document"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// Comments and documents (attached files) on the records of the object lists
// (store notes.go). {list} is the list's menu point, {id} the record. All
// paths are under /api/notes/{list}/{id}. Seeing them needs read on the
// list, adding comment, deleting write (also one's own), and seeing what was
// deleted history.
//
//	GET  /count                      → {"comments": n, "documents": n}
//	GET  /comments                   → {"comments": [{"id", "text", "author", "at"}], "more"}, newest first
//	POST /comments                   {"text"} → 201 {"comment"}
//	POST /comments/{noteId}/delete   → 204
//	GET  /documents                  → {"documents": [{"id", "name", "type", "size", "author", "at"}], "more"}
//	POST /documents?name=<file name> the file itself as the body → 201 {"document"}
//	GET  /documents/{noteId}         → the file; images and PDFs open in the browser, others are
//	                                 downloaded. A deleted document needs history
//	POST /documents/{noteId}/delete  → 204
//	GET  /history                    → {"changes": [{"kind": "comment"|"document", "id", "op": "create"|"delete",
//	                                 "at", "by", "text" | "name"}], "more"}, newest first
//
// Errors:
//
//	404 {"error": "unknownList"} | {"error": "notFound"}  no such list, record, comment or document
//	403 {"error": "forbidden"}                            the role lacks the right
//	413 {"error": "tooLarge", "max"}                      over 25 MB
//	422 {"error": "imageTooLarge", "max"}                 an image over 5 MB: the browser scales it down first
//	422 {"error": "unsupportedType" | "wrongContent" | "macros" | "empty" | "invalidName"}  package document
//	422 {"error": "invalidText", "max"}                   an empty or too long comment
//	503 {"error": "unavailable"}

const (
	// maxCommentBody: every character of a comment can take several bytes, more if escaped.
	maxCommentBody = 64 << 10
	// transferTimeout bounds the upload or download of a file.
	transferTimeout = 5 * time.Minute
)

type commentJSON struct {
	ID     string    `json:"id"`
	Text   string    `json:"text"`
	Author string    `json:"author"`
	At     time.Time `json:"at"`
}

type documentJSON struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	Size   int64     `json:"size"`
	Author string    `json:"author"`
	At     time.Time `json:"at"`
}

type noteChangeJSON struct {
	Kind string    `json:"kind"`
	ID   string    `json:"id"`
	Op   string    `json:"op"`
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Text string    `json:"text,omitempty"`
	Name string    `json:"name,omitempty"`
	// RequestID is set for roles that may read the log (sys.logs).
	RequestID string `json:"requestId,omitempty"`
}

func commentOf(c store.Comment) commentJSON {
	return commentJSON{ID: c.ID.Hex(), Text: c.Text, Author: c.Author, At: c.CreatedAt}
}

func documentOf(d store.Document) documentJSON {
	return documentJSON{ID: d.ID.Hex(), Name: d.Name, Type: d.Type, Size: d.Size, Author: d.Author, At: d.CreatedAt}
}

func (h *handler) serveNotes(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(rest, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}
	l, ok := h.findList(w, r, parts[0])
	if !ok {
		return
	}
	if l.Derived {
		writeJSONError(w, http.StatusNotFound, "unknownList")
		return
	}
	what := parts[2]
	notes := what == "comments" || what == "documents"
	var action, noteID string
	switch {
	case len(parts) == 3 && (what == "count" || what == "history"):
		action = what
	case len(parts) == 3 && notes:
		action = "list"
		if r.Method == http.MethodPost {
			action = "add"
		}
	case len(parts) == 4 && what == "documents":
		action, noteID = "open", parts[3]
	case len(parts) == 5 && notes && parts[4] == "delete":
		action, noteID = "delete", parts[3]
	default:
		http.NotFound(w, r)
		return
	}
	right := auth.Read
	switch action {
	case "add":
		right = auth.Comment
	case "delete":
		if !allowMethods(w, r, http.MethodPost) {
			return
		}
		right = auth.Write
	case "history":
		right = auth.History
	}
	if action != "add" && action != "delete" {
		methods := []string{http.MethodGet, http.MethodHead}
		if action == "list" {
			methods = append(methods, http.MethodPost)
		}
		if !allowMethods(w, r, methods...) {
			return
		}
	}

	st, db, perms, companies, ok := h.roleAccess(w, r)
	if !ok {
		return
	}
	// allowed checks a right; a refusal is answered and logged.
	allowed := func(right string) bool {
		if perms.Allows(l.ID, right) {
			return true
		}
		h.log.WarnContext(r.Context(), "notes request refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID, "right", right)
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return false
	}
	if !allowed(right) {
		return
	}
	recordID, err := bson.ObjectIDFromHex(parts[1])
	var id bson.ObjectID
	if err == nil && noteID != "" {
		id, err = bson.ObjectIDFromHex(noteID)
	}
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "notFound")
		return
	}
	rec := store.RecordRef{List: l.ID, Collection: l.Collection, ID: recordID}

	if action == "add" || action == "delete" {
		translog.From(r.Context()).Attempt(l.Collection, recordID.Hex(), "")
	}

	timeout := apiTimeout
	if what == "documents" && (action == "add" || action == "open") {
		timeout = transferTimeout
	}
	ctx, cancel := context.WithTimeout(list.WithCompanies(r.Context(), companies), timeout)
	defer cancel()
	// Only of records the user may see (a company of the user's).
	if h.noteError(w, r, st, rec, db.ListVisible(ctx, l, rec.ID.Hex())) {
		return
	}

	switch action {
	case "count":
		comments, documents, err := db.CountNotes(ctx, rec)
		if h.noteError(w, r, st, rec, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]int64{"comments": comments, "documents": documents})

	case "list":
		if what == "comments" {
			cs, more, err := db.Comments(ctx, rec)
			if h.noteError(w, r, st, rec, err) {
				return
			}
			out := make([]commentJSON, 0, len(cs))
			for _, c := range cs {
				out = append(out, commentOf(c))
			}
			writeJSON(w, http.StatusOK, map[string]any{"comments": out, "more": more})
			return
		}
		ds, more, err := db.Documents(ctx, rec)
		if h.noteError(w, r, st, rec, err) {
			return
		}
		out := make([]documentJSON, 0, len(ds))
		for _, d := range ds {
			out = append(out, documentOf(d))
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": out, "more": more})

	case "add":
		if what == "documents" {
			h.addDocument(ctx, w, r, st, db, rec)
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if !decodeJSONPostMax(w, r, &req, maxCommentBody) {
			return
		}
		c, err := db.AddComment(ctx, rec, req.Text, st.username, st.actor())
		if h.noteError(w, r, st, rec, err) {
			return
		}
		h.log.InfoContext(r.Context(), "comment added", "user", st.username, "list", l.ID, "record", rec.ID.Hex(), "id", c.ID.Hex())
		writeJSON(w, http.StatusCreated, map[string]any{"comment": commentOf(c)})

	case "open":
		d, deleted, err := db.FindDocument(ctx, rec, id)
		if h.noteError(w, r, st, rec, err) {
			return
		}
		if deleted && !allowed(auth.History) {
			return
		}
		h.sendDocument(ctx, w, r, st, db, rec, d)

	case "delete":
		coll := store.CollComment
		if what == "documents" {
			coll = store.CollDocument
		}
		if h.noteError(w, r, st, rec, db.DeleteNote(ctx, coll, rec, id, st.actor())) {
			return
		}
		h.log.InfoContext(r.Context(), "deleted from record", "user", st.username, "what", what, "list", l.ID, "record", rec.ID.Hex(), "id", noteID)
		w.WriteHeader(http.StatusNoContent)

	case "history":
		cs, more, err := db.NoteHistory(ctx, rec)
		if h.noteError(w, r, st, rec, err) {
			return
		}
		out := make([]noteChangeJSON, 0, len(cs))
		for _, c := range cs {
			kind := "comment"
			if c.Collection == store.CollDocument {
				kind = "document"
			}
			x := noteChangeJSON{Kind: kind, ID: c.ID.Hex(), Op: c.Op, At: c.ChangedAt, By: c.ChangedBy, Text: c.Text, Name: c.Name}
			if perms.Allows(store.CollLogs, auth.Read) {
				x.RequestID = c.RequestID
			}
			out = append(out, x)
		}
		writeJSON(w, http.StatusOK, map[string]any{"changes": out, "more": more})
	}
}

// addDocument stores the body of the request as a document of rec.
func (h *handler) addDocument(ctx context.Context, w http.ResponseWriter, r *http.Request, st sessionState, db backend, rec store.RecordRef) {
	// The name first: no need to read a file that is refused anyway.
	name := r.URL.Query().Get("name")
	_, typ, err := document.CheckName(name)
	if h.noteError(w, r, st, rec, err) {
		return
	}
	switch {
	case r.ContentLength > document.MaxSize:
		err = document.ErrTooLarge
	case typ.Image && r.ContentLength > document.MaxImageSize:
		err = document.ErrImageSize
	}
	if h.noteError(w, r, st, rec, err) {
		return
	}
	translog.From(r.Context()).OmitRequest()
	// ctx does not end a read that is waiting for a slow client.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTimeout))
	var buf bytes.Buffer
	if r.ContentLength > 0 {
		buf.Grow(int(r.ContentLength) + bytes.MinRead)
	}
	if _, err := io.Copy(&buf, http.MaxBytesReader(w, r.Body, document.MaxSize)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.noteError(w, r, st, rec, document.ErrTooLarge)
			return
		}
		h.log.InfoContext(r.Context(), "upload broken off", "user", st.username, "err", err)
		writeJSONError(w, http.StatusBadRequest, "malformed")
		return
	}
	name, typ, err = document.Check(name, buf.Bytes())
	if h.noteError(w, r, st, rec, err) {
		return
	}
	d, err := db.AddDocument(ctx, rec, name, typ.Name, buf.Bytes(), st.username, st.actor())
	if h.noteError(w, r, st, rec, err) {
		return
	}
	h.log.InfoContext(r.Context(), "document added", "user", st.username, "list", rec.List, "record", rec.ID.Hex(), "id", d.ID.Hex(), "type", d.Type, "size", d.Size)
	writeJSON(w, http.StatusCreated, map[string]any{"document": documentOf(d)})
}

// documentCSP: a file opened in the browser may load and run nothing.
const documentCSP = "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// sendDocument answers with the content of d.
func (h *handler) sendDocument(ctx context.Context, w http.ResponseWriter, r *http.Request, st sessionState, db backend, rec store.RecordRef, d store.Document) {
	hd := w.Header()
	// The content never changes, but every use asks: the right may be gone,
	// or another user signed in.
	etag := `"` + d.ID.Hex() + `"`
	hd.Set("ETag", etag)
	hd.Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	data, err := db.DocumentContent(ctx, d)
	if err != nil {
		hd.Del("ETag")
		h.noteError(w, r, st, rec, err)
		return
	}
	disposition := "attachment"
	contentType := "application/octet-stream"
	if t, ok := document.ByName(d.Type); ok {
		contentType = t.ContentType
		if t.Inline {
			disposition = "inline"
		}
	}
	translog.From(r.Context()).OmitResponse()
	hd.Set("Content-Type", contentType)
	hd.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": d.Name}))
	hd.Set("Content-Security-Policy", documentCSP)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// noteError answers err, if there is one, and reports whether it did.
func (h *handler) noteError(w http.ResponseWriter, r *http.Request, st sessionState, rec store.RecordRef, err error) bool {
	refuse := func(code string, extra ...any) { writeJSONError(w, http.StatusUnprocessableEntity, code, extra...) }
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	case errors.Is(err, store.ErrInvalidComment):
		refuse("invalidText", "max", store.MaxComment)
	case errors.Is(err, document.ErrTooLarge):
		writeJSONError(w, http.StatusRequestEntityTooLarge, "tooLarge", "max", document.MaxSize)
	case errors.Is(err, document.ErrImageSize):
		refuse("imageTooLarge", "max", document.MaxImageSize)
	case errors.Is(err, document.ErrUnsupported):
		refuse("unsupportedType")
	case errors.Is(err, document.ErrContent):
		refuse("wrongContent")
	case errors.Is(err, document.ErrMacros):
		refuse("macros")
	case errors.Is(err, document.ErrEmpty):
		refuse("empty")
	case errors.Is(err, document.ErrName):
		refuse("invalidName")
	default:
		h.log.ErrorContext(r.Context(), "notes request failed", "user", st.username, "list", rec.List, "record", rec.ID.Hex(), "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	}
	return true
}
