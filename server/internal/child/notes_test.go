package child

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/document"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// fakeNote is a comment or document of the fake backend. The store's own
// behaviour is tested in package store (notes_integration_test.go).
type fakeNote struct {
	coll    string
	rec     store.RecordRef
	comment store.Comment
	doc     store.Document
	data    []byte
	deleted bool
}

func (n fakeNote) id() bson.ObjectID {
	if n.coll == store.CollComment {
		return n.comment.ID
	}
	return n.doc.ID
}

// noRecord is a record that does not exist; every other one does.
var noRecord = bson.NewObjectID()

func (f *fakeBackend) live(r store.RecordRef, coll string) []fakeNote {
	var out []fakeNote
	for _, n := range f.notes {
		if n.rec == r && n.coll == coll && !n.deleted {
			out = append(out, n)
		}
	}
	return out
}

func (f *fakeBackend) CountNotes(_ context.Context, r store.RecordRef) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(f.live(r, store.CollComment))), int64(len(f.live(r, store.CollDocument))), f.fail
}

func (f *fakeBackend) Comments(_ context.Context, r store.RecordRef) (cs []store.Comment, more bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.live(r, store.CollComment) {
		cs = append(cs, n.comment)
	}
	return cs, false, f.fail
}

func (f *fakeBackend) Documents(_ context.Context, r store.RecordRef) (ds []store.Document, more bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.live(r, store.CollDocument) {
		ds = append(ds, n.doc)
	}
	return ds, false, f.fail
}

func (f *fakeBackend) AddComment(_ context.Context, r store.RecordRef, text, author, actor string) (store.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.ID == noRecord {
		return store.Comment{}, store.ErrNotFound
	}
	if text == "" || len(text) > store.MaxComment {
		return store.Comment{}, store.ErrInvalidComment
	}
	c := store.Comment{ID: bson.NewObjectID(), Text: text, Author: author}
	f.notes, f.actor = append(f.notes, fakeNote{coll: store.CollComment, rec: r, comment: c}), actor
	return c, f.fail
}

func (f *fakeBackend) AddDocument(_ context.Context, r store.RecordRef, name, typ string, data []byte, author, actor string) (store.Document, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.ID == noRecord {
		return store.Document{}, store.ErrNotFound
	}
	d := store.Document{ID: bson.NewObjectID(), Name: name, Type: typ, Size: int64(len(data)), Author: author}
	f.notes, f.actor = append(f.notes, fakeNote{coll: store.CollDocument, rec: r, doc: d, data: bytes.Clone(data)}), actor
	return d, f.fail
}

func (f *fakeBackend) FindDocument(_ context.Context, r store.RecordRef, id bson.ObjectID) (store.Document, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.notes {
		if n.rec == r && n.coll == store.CollDocument && n.doc.ID == id {
			return n.doc, n.deleted, nil
		}
	}
	return store.Document{}, false, store.ErrNotFound
}

func (f *fakeBackend) DocumentContent(_ context.Context, d store.Document) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.notes {
		if n.doc.ID == d.ID {
			return n.data, nil
		}
	}
	return nil, store.ErrNotFound
}

func (f *fakeBackend) DeleteNote(_ context.Context, coll string, r store.RecordRef, id bson.ObjectID, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, n := range f.notes {
		if n.rec == r && n.coll == coll && n.id() == id && !n.deleted {
			f.notes[i].deleted, f.actor = true, actor
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeBackend) NoteHistory(_ context.Context, r store.RecordRef) (cs []store.NoteChange, more bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.notes {
		if n.rec == r && n.deleted {
			cs = append(cs, store.NoteChange{Collection: n.coll, ID: n.id(), Op: "delete", ChangedBy: "user:anna", Text: n.comment.Text, Name: n.doc.Name})
		}
	}
	return cs, false, f.fail
}

// setRole gives the session's role PICK the permissions perms.
func (f *fakeBackend) setRole(perms ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roles = map[string][]string{"PICK": perms}
}

// request sends data as the bound principal, and returns the response with its body.
func (c *testChild) request(method, path string, data []byte, header ...string) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, "http://child"+path, bytes.NewReader(data))
	req.Header.Set(proc.HeaderPrincipal, "s1")
	req.Header.Set(proc.HeaderToken, "tok")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(res.Body)
	return res, b.String()
}

func TestNotesAPI(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"PICK"}
	f.setRole("base.device:comment")
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	rec, other := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	base := "/api/notes/base.device/" + rec
	c.expect("GET", base+"/count", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"PICK","device":"FL-1"}`, http.StatusNoContent)

	upload := func(name string, data []byte, status int, contains string) string {
		t.Helper()
		res, body := c.request("POST", base+"/documents?name="+url.QueryEscape(name), data)
		if res.StatusCode != status || !strings.Contains(body, contains) {
			t.Errorf("upload %s: %d %s; want %d %s", name, res.StatusCode, body, status, contains)
		}
		return body
	}
	idOf := func(body string) string {
		t.Helper()
		_, rest, ok := strings.Cut(body, `"id":"`)
		if !ok || len(rest) < 24 {
			t.Fatalf("no id in %s", body)
		}
		return rest[:24]
	}
	pdf := []byte("%PDF-1.7 hello")

	// comment: add, but delete nothing, not even one's own; no history.
	c.expect("GET", "/api/list/base.device/meta", "", http.StatusOK, `"canComment":true`, `"canWrite":false`)
	comment := idOf(c.expect("POST", base+"/comments", `{"text":"Fork <b>bent</b>"}`, http.StatusCreated, `"author":"anna"`))
	if f.actor != "user:anna" {
		t.Errorf("actor = %q", f.actor)
	}
	doc := idOf(upload("Prüf\"bericht.pdf", pdf, http.StatusCreated, `"type":"pdf","size":14`))
	c.expect("GET", base+"/count", "", http.StatusOK, `"comments":1`, `"documents":1`)
	c.expect("GET", base+"/comments", "", http.StatusOK, comment, `"more":false`)
	c.expect("GET", base+"/documents", "", http.StatusOK, doc)
	c.expect("POST", base+"/comments/"+comment+"/delete", "", http.StatusForbidden, `"forbidden"`)
	c.expect("POST", base+"/documents/"+doc+"/delete", "", http.StatusForbidden, `"forbidden"`)
	c.expect("GET", base+"/history", "", http.StatusForbidden, `"forbidden"`)

	// Refused.
	c.expect("POST", base+"/comments", `{"text":""}`, http.StatusUnprocessableEntity, `"invalidText"`, `"max":4000`)
	upload("setup.exe", []byte("MZ"), http.StatusUnprocessableEntity, `"unsupportedType"`)
	upload("setup.pdf", []byte("MZ"), http.StatusUnprocessableEntity, `"wrongContent"`)
	upload("a.pdf", nil, http.StatusUnprocessableEntity, `"empty"`)
	upload(".pdf", pdf, http.StatusUnprocessableEntity, `"invalidName"`)
	upload("a.png", make([]byte, document.MaxImageSize+1), http.StatusUnprocessableEntity, `"imageTooLarge"`)
	upload("a.pdf", make([]byte, document.MaxSize+1), http.StatusRequestEntityTooLarge, `"tooLarge"`)
	upload("max.pdf", append([]byte("%PDF-"), make([]byte, document.MaxSize-5)...), http.StatusCreated, `"size":26214400`)
	c.expect("POST", "/api/notes/base.device/"+noRecord.Hex()+"/comments", `{"text":"x"}`, http.StatusNotFound, `"notFound"`)
	c.expect("GET", "/api/notes/base.nope/"+rec+"/count", "", http.StatusNotFound, `"unknownList"`)
	// Of a company the user may not work for: not there.
	c.expect("GET", "/api/notes/base.device/"+hiddenRecord+"/comments", "", http.StatusNotFound, `"notFound"`)
	c.expect("GET", "/api/notes/base.device/x/count", "", http.StatusNotFound, `"notFound"`)
	c.expect("GET", "/api/notes/base.devicetype/"+rec+"/comments", "", http.StatusForbidden, `"forbidden"`)
	c.expect("GET", base+"/comments/"+comment, "", http.StatusNotFound)
	c.expect("GET", base+"/comments/"+comment+"/delete", "", http.StatusMethodNotAllowed)
	c.expect("POST", base+"/count", "{}", http.StatusMethodNotAllowed)

	// The file.
	res, body := c.request("GET", base+"/documents/"+doc, nil)
	h := res.Header
	if res.StatusCode != http.StatusOK || body != string(pdf) || h.Get("Content-Type") != "application/pdf" ||
		h.Get("Content-Disposition") != "inline; filename*=utf-8''Pr%C3%BCf%22bericht.pdf" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != documentCSP {
		t.Errorf("open: %d %v %q", res.StatusCode, h, body)
	}
	if res, _ := c.request("GET", base+"/documents/"+doc, nil, "If-None-Match", h.Get("ETag")); res.StatusCode != http.StatusNotModified {
		t.Errorf("same ETag: %d", res.StatusCode)
	}
	zpl := idOf(upload("label.zpl", []byte("^XA^XZ"), http.StatusCreated, `"zpl"`))
	if res, _ := c.request("GET", base+"/documents/"+zpl, nil); !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("zpl: %v", res.Header)
	}
	// Only through its own record.
	c.expect("GET", "/api/notes/base.device/"+other+"/documents/"+doc, "", http.StatusNotFound, `"notFound"`)

	// read: see everything, add nothing.
	f.setRole("base.device:read")
	c.expect("GET", "/api/list/base.device/meta", "", http.StatusOK, `"canComment":false`)
	c.expect("GET", base+"/comments", "", http.StatusOK, comment)
	c.expect("POST", base+"/comments", `{"text":"x"}`, http.StatusForbidden, `"forbidden"`)
	upload("a.pdf", pdf, http.StatusForbidden, `"forbidden"`)

	// write: delete, whoever added it, but not add.
	f.setRole("base.device:write")
	c.expect("POST", base+"/comments", `{"text":"x"}`, http.StatusForbidden, `"forbidden"`)
	c.expect("POST", "/api/notes/base.device/"+other+"/comments/"+comment+"/delete", "", http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/documents/"+comment+"/delete", "", http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/comments/"+comment+"/delete", "", http.StatusNoContent)
	c.expect("POST", base+"/comments/"+comment+"/delete", "", http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/documents/"+doc+"/delete", "", http.StatusNoContent)
	c.expect("GET", base+"/count", "", http.StatusOK, `"comments":0`)
	c.expect("GET", base+"/documents/"+doc, "", http.StatusForbidden, `"forbidden"`)

	// history: also what was deleted.
	f.setRole("base.device:history")
	c.expect("GET", base+"/history", "", http.StatusOK, `"kind":"comment"`, `"kind":"document"`, `"op":"delete"`, `"by":"user:anna"`)
	if res, body := c.request("GET", base+"/documents/"+doc, nil); res.StatusCode != http.StatusOK || body != string(pdf) {
		t.Errorf("deleted document with history: %d %q", res.StatusCode, body)
	}
}
