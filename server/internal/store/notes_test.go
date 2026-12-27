package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestCommentLimit: MaxComment is the schema's.
func TestCommentLimit(t *testing.T) {
	for _, d := range loadDefs(t) {
		if d.Name != CollComment {
			continue
		}
		props, _ := lookup(d.Schema, "properties").(bson.D)
		text, _ := lookup(props, "text").(bson.D)
		if got := lookup(text, "maxLength"); got != int32(MaxComment) {
			t.Errorf("maxLength = %v, want %d", got, MaxComment)
		}
		return
	}
	t.Error("no " + CollComment)
}

func TestNotes(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	device := func(code string) RecordRef {
		id, err := s.InsertVersioned(ctx, CollDevice, bson.D{e("code", code), e("name", code), e("deviceType", "WEB"), e("status", "parked")}, "user:anna")
		if err != nil {
			t.Fatal(err)
		}
		return RecordRef{List: "base.device", Collection: CollDevice, ID: id.(bson.ObjectID)}
	}
	a, b := device("A"), device("B")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	counts := func(r RecordRef, comments, documents int64) {
		t.Helper()
		c, d, err := s.CountNotes(ctx, r)
		if err != nil || c != comments || d != documents {
			t.Errorf("counts = %d, %d, %v; want %d, %d", c, d, err, comments, documents)
		}
	}

	c1, err := s.AddComment(ctx, a, " Fork is bent\r\nsee photo \n", "anna", "user:anna")
	must(err)
	if c1.Text != "Fork is bent\nsee photo" || c1.Author != "anna" || c1.CreatedAt.IsZero() {
		t.Errorf("comment = %+v", c1)
	}
	c2, err := s.AddComment(ctx, a, strings.Repeat("ä", MaxComment), "anna", "user:anna")
	must(err)
	_, err = s.AddComment(ctx, b, "other record", "anna", "user:anna")
	must(err)
	for _, bad := range []string{"", " \n ", "a\x00b", "\xff", strings.Repeat("ä", MaxComment+1)} {
		if _, err := s.AddComment(ctx, a, bad, "anna", "user:anna"); !errors.Is(err, ErrInvalidComment) {
			t.Errorf("comment of %d bytes: %v", len(bad), err)
		}
	}

	// Several chunks, through the validators of the GridFS collections.
	data := make([]byte, 700_000)
	_, _ = rand.Read(data)
	d1, err := s.AddDocument(ctx, a, "one.pdf", "pdf", data, "anna", "user:anna")
	must(err)
	d2, err := s.AddDocument(ctx, a, "two.zpl", "zpl", []byte("^XA^XZ"), "anna", "user:anna")
	must(err)
	counts(a, 2, 2)
	counts(b, 1, 0)

	ghost := RecordRef{List: "base.device", Collection: CollDevice, ID: bson.NewObjectID()}
	if _, err := s.AddComment(ctx, ghost, "x", "anna", "user:anna"); !errors.Is(err, ErrNotFound) {
		t.Errorf("comment on no record: %v", err)
	}
	if _, err := s.AddDocument(ctx, ghost, "x.pdf", "pdf", data, "anna", "user:anna"); !errors.Is(err, ErrNotFound) {
		t.Errorf("document on no record: %v", err)
	}
	// A document the database refuses leaves no content behind.
	if _, err := s.AddDocument(ctx, a, "x.exe", "exe", data, "anna", "user:anna"); err == nil {
		t.Error("a type outside the schema was stored")
	}
	files := func(want int64) {
		t.Helper()
		if n, err := db.Collection(fileBucket+".files").CountDocuments(ctx, bson.D{}); err != nil || n != want {
			t.Errorf("%d files, %v; want %d", n, err, want)
		}
	}
	files(2)

	cs, more, err := s.Comments(ctx, a)
	if err != nil || more || len(cs) != 2 || cs[0].ID != c2.ID {
		t.Errorf("comments: %d, %v, %v", len(cs), more, err)
	}
	content := func(id bson.ObjectID, wantDeleted bool, want []byte) {
		t.Helper()
		d, deleted, err := s.FindDocument(ctx, a, id)
		if err != nil || deleted != wantDeleted || d.ID != id {
			t.Fatalf("find: %+v, %v, %v", d, deleted, err)
		}
		got, err := s.DocumentContent(ctx, d)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("content of %s: %d bytes, %v", d.Name, len(got), err)
		}
	}
	content(d1.ID, false, data)
	if _, _, err := s.FindDocument(ctx, b, d1.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("document through another record: %v", err)
	}

	// Single deletes: by another user, into the history, the content stays.
	if err := s.DeleteNote(ctx, CollComment, b, c1.ID, "user:ben"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete through another record: %v", err)
	}
	must(s.DeleteNote(ctx, CollComment, a, c1.ID, "user:ben"))
	must(s.DeleteNote(ctx, CollDocument, a, d1.ID, "user:ben"))
	if err := s.DeleteNote(ctx, CollDocument, a, d1.ID, "user:ben"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	counts(a, 1, 1)
	content(d1.ID, true, data)
	hist, more, err := s.NoteHistory(ctx, a)
	if err != nil || more || len(hist) != 6 {
		t.Fatalf("history: %d changes, %v, %v", len(hist), more, err)
	}
	deletes := map[bson.ObjectID]NoteChange{}
	for _, h := range hist {
		if h.Op == "delete" {
			deletes[h.ID] = h
		}
	}
	if x := deletes[c1.ID]; x.ChangedBy != "user:ben" || x.Text != c1.Text || x.Collection != CollComment {
		t.Errorf("deleted comment: %+v", x)
	}
	if x := deletes[d1.ID]; x.ChangedBy != "user:ben" || x.Name != "one.pdf" || x.Collection != CollDocument {
		t.Errorf("deleted document: %+v", x)
	}

	// Deleting the record: nothing on a conflict, else everything at once.
	if err := s.DeleteRecord(ctx, a, 7, "user:ben"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("wrong version: %v", err)
	}
	counts(a, 1, 1)
	must(s.DeleteRecord(ctx, a, 1, "user:ben"))
	counts(a, 0, 0)
	counts(b, 1, 0)
	h := historyOf(t, ctx, db, CollDevice, a.ID)
	last := h[len(h)-1]
	if last["op"] != "delete" {
		t.Fatalf("last change of the record: %v", last)
	}
	hist, _, err = s.NoteHistory(ctx, a)
	must(err)
	if len(hist) != 8 || bson.NewDateTimeFromTime(hist[0].ChangedAt) != last["changedAt"] || hist[0].ChangedAt != hist[1].ChangedAt {
		t.Errorf("history after the record's delete: %+v", hist)
	}
	content(d2.ID, true, []byte("^XA^XZ"))
	files(2)
}
