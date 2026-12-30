package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Comments (sys.comment) and documents (sys.document: attached files) on
// the records of any list. They are added and deleted, never changed. Both
// collections are versioned, so the history of a record can show what was
// added and deleted, by whom and when.
//
// The content of a document is in GridFS (bucket sys.file). It is written
// once and stays when the document is deleted: the history can still open
// it. A file without a document can only be left over from a crash in the
// middle of an upload.

const (
	// fileBucket is the GridFS bucket; its collections are fileBucket.files
	// and fileBucket.chunks.
	fileBucket = "sys.file"
	// MaxComment is the longest comment, in characters; kept equal to the
	// maxLength of text in schema/collections/sys.comment.json (a test checks it).
	MaxComment = 4000
	// MaxNotes bounds how many comments, documents or changes a request returns.
	MaxNotes = 500
)

// ErrInvalidComment: the comment is empty, too long or not text.
var ErrInvalidComment = errors.New("invalid comment")

// RecordRef names a record of a list.
type RecordRef struct {
	List       string // menu point id, e.g. base.device
	Collection string // the list's collection
	ID         bson.ObjectID
}

// filter selects the comments or documents of the record; prefix "data."
// selects their history entries.
func (r RecordRef) filter(prefix string) bson.D {
	return bson.D{e(prefix+"list", r.List), e(prefix+"record", r.ID)}
}

// Comment is a sys.comment document.
type Comment struct {
	ID        bson.ObjectID `bson:"_id"`
	Text      string        `bson:"text"`
	Author    string        `bson:"author"`
	CreatedAt time.Time     `bson:"createdAt"`
}

// Document is a sys.document document, without its content.
type Document struct {
	ID        bson.ObjectID `bson:"_id"`
	Name      string        `bson:"name"`
	Type      string        `bson:"type"` // package document, Type.Name
	Size      int64         `bson:"size"`
	File      bson.ObjectID `bson:"file"`
	Author    string        `bson:"author"`
	CreatedAt time.Time     `bson:"createdAt"`
}

// NoteChange is a comment or document that was added to or deleted from a
// record: Text for a comment, Name for a document.
type NoteChange struct {
	Collection string // CollComment or CollDocument
	ID         bson.ObjectID
	Op         string // create, delete
	ChangedAt  time.Time
	ChangedBy  string
	Text       string
	Name       string
	RequestID  string // the request that made the change (sys.logs), if known
}

// recordExists returns ErrNotFound if there is no such record. Like the
// reference check of a delete, it runs before the write, not in its
// transaction: what is added to a record while someone deletes it can stay
// behind. It then still shows in the record's history.
func (s *Store) recordExists(ctx context.Context, r RecordRef) error {
	n, err := s.db.Collection(r.Collection).CountDocuments(ctx, bson.D{e("_id", r.ID)}, options.Count().SetLimit(1))
	if err != nil {
		return fmt.Errorf("read %s %s: %w", r.Collection, r.ID.Hex(), err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddComment adds a comment to the record. Errors: ErrInvalidComment,
// ErrNotFound if the record does not exist.
func (s *Store) AddComment(ctx context.Context, r RecordRef, text, author, actor string) (Comment, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > MaxComment {
		return Comment{}, ErrInvalidComment
	}
	if err := s.recordExists(ctx, r); err != nil {
		return Comment{}, err
	}
	id, err := s.InsertVersioned(ctx, CollComment, append(r.filter(""), e("text", text), e("author", author)), actor)
	if err != nil {
		return Comment{}, err
	}
	var c Comment
	if err := s.db.Collection(CollComment).FindOne(ctx, bson.D{e("_id", id)}).Decode(&c); err != nil {
		return Comment{}, fmt.Errorf("read comment: %w", err)
	}
	return c, nil
}

// AddDocument attaches a file to the record. name, typ and data must have
// passed document.Check. Error: ErrNotFound if the record does not exist.
func (s *Store) AddDocument(ctx context.Context, r RecordRef, name, typ string, data []byte, author, actor string) (Document, error) {
	if err := s.recordExists(ctx, r); err != nil {
		return Document{}, err
	}
	// The content first, outside the transaction: it is too large for one.
	fileID := bson.NewObjectID()
	err := s.files().UploadFromStreamWithID(ctx, fileID, name, bytes.NewReader(data))
	var id any
	if err == nil {
		id, err = s.InsertVersioned(ctx, CollDocument, append(r.filter(""),
			e("name", name), e("type", typ), e("size", int64(len(data))), e("file", fileID), e("author", author)), actor)
	}
	if err != nil {
		// Also when the request was cancelled in the middle.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.files().Delete(cctx, fileID)
		return Document{}, fmt.Errorf("store document: %w", err)
	}
	var d Document
	if err := s.db.Collection(CollDocument).FindOne(ctx, bson.D{e("_id", id)}).Decode(&d); err != nil {
		return Document{}, fmt.Errorf("read document: %w", err)
	}
	return d, nil
}

func (s *Store) files() *mongo.GridFSBucket {
	return s.db.GridFSBucket(options.GridFSBucket().SetName(fileBucket))
}

func newestNotes() *options.FindOptionsBuilder {
	return options.Find().SetSort(bson.D{e("createdAt", -1), e("_id", -1)}).SetLimit(MaxNotes + 1)
}

// Comments returns the record's comments, newest first; more: there are
// older ones than those returned.
func (s *Store) Comments(ctx context.Context, r RecordRef) (cs []Comment, more bool, err error) {
	if err := findAll(ctx, s.db, CollComment, r.filter(""), newestNotes(), &cs); err != nil {
		return nil, false, err
	}
	return nonNil(cs[:min(len(cs), MaxNotes)]), len(cs) > MaxNotes, nil
}

// Documents returns the record's documents, newest first; more: there are
// older ones than those returned.
func (s *Store) Documents(ctx context.Context, r RecordRef) (ds []Document, more bool, err error) {
	if err := findAll(ctx, s.db, CollDocument, r.filter(""), newestNotes(), &ds); err != nil {
		return nil, false, err
	}
	return nonNil(ds[:min(len(ds), MaxNotes)]), len(ds) > MaxNotes, nil
}

// CountNotes counts the record's comments and documents.
func (s *Store) CountNotes(ctx context.Context, r RecordRef) (comments, documents int64, err error) {
	if comments, err = s.db.Collection(CollComment).CountDocuments(ctx, r.filter("")); err != nil {
		return 0, 0, fmt.Errorf("count comments: %w", err)
	}
	if documents, err = s.db.Collection(CollDocument).CountDocuments(ctx, r.filter("")); err != nil {
		return 0, 0, fmt.Errorf("count documents: %w", err)
	}
	return comments, documents, nil
}

// FindDocument returns a document of the record; deleted reports that it is
// known only from the history. Error: ErrNotFound.
func (s *Store) FindDocument(ctx context.Context, r RecordRef, id bson.ObjectID) (d Document, deleted bool, err error) {
	err = s.db.Collection(CollDocument).FindOne(ctx, append(r.filter(""), e("_id", id))).Decode(&d)
	if err == nil {
		return d, false, nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		var entry struct {
			Data Document `bson:"data"`
		}
		err = s.db.Collection(HistoryOf(CollDocument)).FindOne(ctx, append(r.filter("data."), e("docId", id)),
			options.FindOne().SetSort(bson.D{e("version", -1)})).Decode(&entry)
		if err == nil {
			entry.Data.ID = id // the history keeps it as docId
			return entry.Data, true, nil
		}
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return Document{}, false, ErrNotFound
	}
	return Document{}, false, fmt.Errorf("read document %s: %w", id.Hex(), err)
}

// DocumentContent returns the content of d.
func (s *Store) DocumentContent(ctx context.Context, d Document) ([]byte, error) {
	var b bytes.Buffer
	b.Grow(int(d.Size))
	if _, err := s.files().DownloadToStream(ctx, d.File, &b); err != nil {
		return nil, fmt.Errorf("read the content of document %s: %w", d.ID.Hex(), err)
	}
	return b.Bytes(), nil
}

// DeleteNote deletes a comment or document (coll: CollComment or
// CollDocument) of the record; the history keeps it. Error: ErrNotFound.
func (s *Store) DeleteNote(ctx context.Context, coll string, r RecordRef, id bson.ObjectID, actor string) error {
	if coll != CollComment && coll != CollDocument {
		return fmt.Errorf("%s holds no comments or documents", coll)
	}
	var doc bson.D
	err := s.db.Collection(coll).FindOne(ctx, append(r.filter(""), e("_id", id)),
		options.FindOne().SetProjection(bson.D{e("version", 1)})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read %s %s: %w", coll, id.Hex(), err)
	}
	return s.DeleteVersioned(ctx, coll, id, versionOf(doc), actor)
}

// NoteHistory returns the comments and documents added to and deleted from
// the record, newest first; more: there are older changes than those
// returned. Those deleted together with the record have its delete time.
func (s *Store) NoteHistory(ctx context.Context, r RecordRef) (changes []NoteChange, more bool, err error) {
	for _, coll := range []string{CollComment, CollDocument} {
		var entries []struct {
			DocID     bson.ObjectID `bson:"docId"`
			Op        string        `bson:"op"`
			ChangedAt time.Time     `bson:"changedAt"`
			ChangedBy string        `bson:"changedBy"`
			RequestID string        `bson:"requestId"`
			Data      struct {
				Text string `bson:"text"`
				Name string `bson:"name"`
			} `bson:"data"`
		}
		opts := options.Find().SetSort(bson.D{e("changedAt", -1), e("_id", -1)}).SetLimit(MaxNotes + 1)
		if err := findAll(ctx, s.db, HistoryOf(coll), r.filter("data."), opts, &entries); err != nil {
			return nil, false, err
		}
		for _, x := range entries {
			changes = append(changes, NoteChange{Collection: coll, ID: x.DocID, Op: x.Op, ChangedAt: x.ChangedAt, ChangedBy: x.ChangedBy,
				Text: x.Data.Text, Name: x.Data.Name, RequestID: x.RequestID})
		}
	}
	slices.SortStableFunc(changes, func(a, b NoteChange) int { return b.ChangedAt.Compare(a.ChangedAt) })
	return nonNil(changes[:min(len(changes), MaxNotes)]), len(changes) > MaxNotes, nil
}

// DeleteRecord is DeleteVersioned for a record of a list: in the same
// transaction, and with the same time, it deletes the record's comments and
// documents. The history keeps all of them.
func (s *Store) DeleteRecord(ctx context.Context, r RecordRef, expectedVersion int64, actor string) error {
	d, err := s.versioned(r.Collection, actor)
	if err != nil {
		return err
	}
	now := nowMillis()
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		if err := s.deleteOne(ctx, d, r.ID, expectedVersion, now, actor); err != nil {
			return err
		}
		for _, coll := range []string{CollComment, CollDocument} {
			if err := s.deleteNotes(ctx, coll, r, now, actor); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete %s %s: %w", r.Collection, r.ID.Hex(), err)
	}
	return nil
}

// deleteNotes deletes all comments or documents of the record, inside a transaction.
func (s *Store) deleteNotes(ctx context.Context, coll string, r RecordRef, now time.Time, actor string) error {
	def, err := s.versioned(coll, actor)
	if err != nil {
		return err
	}
	var docs []bson.D
	if err := findAll(ctx, s.db, coll, r.filter(""), options.Find(), &docs); err != nil {
		return err
	}
	if len(docs) == 0 {
		return nil
	}
	entries := make([]any, len(docs))
	for i, doc := range docs {
		entries[i] = addRequestID(ctx, historyEntry(lookup(doc, "_id"), versionOf(doc)+1, "delete", now, actor, doc, def.HistoryExclude, nil))
	}
	if _, err := s.db.Collection(HistoryOf(coll)).InsertMany(ctx, entries); err != nil {
		return fmt.Errorf("write history: %w", err)
	}
	if _, err := s.db.Collection(coll).DeleteMany(ctx, r.filter("")); err != nil {
		return fmt.Errorf("delete from %s: %w", coll, err)
	}
	return nil
}
