package child

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/jobs"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// backend is what a logged-in session's Child reads and writes. dbBackend
// implements it on MongoDB; tests use a fake.
type backend interface {
	Session(ctx context.Context, sessionID string) (store.Session, error)
	User(ctx context.Context, id bson.ObjectID) (store.User, error)
	PasswordMinLength(ctx context.Context) (int, error)
	// ChangePassword returns store.ErrWrongPassword or a *store.PasswordPolicyError if refused.
	ChangePassword(ctx context.Context, userID bson.ObjectID, current, next, actor string) error
	SetPasswordChanged(ctx context.Context, sessionID string) error
	Options(ctx context.Context, u store.User, sessionID string) (store.SelectionOptions, error)
	// RolePermissions returns store.ErrNotFound for an unknown role.
	RolePermissions(ctx context.Context, role string) ([]string, error)
	// SaveSelection records sel in the session and as the user's
	// lastSelection, and claims the device. It returns a
	// *store.SelectionError if the device is not free any more.
	SaveSelection(ctx context.Context, sessionID string, userID bson.ObjectID, sel store.Selection, actor string) error
	// SavePreferences returns a *store.PreferencesError if p is not allowed.
	SavePreferences(ctx context.Context, userID bson.ObjectID, p store.Preferences, actor string) error
	// Languages returns the active languages, by name.
	Languages(ctx context.Context) ([]store.Language, error)
	// SetFavorite stars a menu point or takes the star away, and returns the
	// favorites; store.ErrUnknownMenuPoint or store.ErrTooManyFavorites if refused.
	SetFavorite(ctx context.Context, userID bson.ObjectID, id string, favorite bool, actor string) ([]string, error)
	// AddToScratchpad returns a *store.ScratchpadError or store.ErrScratchpadFull if refused.
	AddToScratchpad(ctx context.Context, userID bson.ObjectID, e store.ScratchpadEntry, actor string) ([]store.ScratchpadEntry, error)
	RemoveFromScratchpad(ctx context.Context, userID bson.ObjectID, list, id, actor string) ([]store.ScratchpadEntry, error)

	// Saved views and filters (views.go, store views.go).
	ListViews(ctx context.Context, list, username string) ([]store.SavedView, error)
	// FindView returns store.ErrNotFound if there is no such view.
	FindView(ctx context.Context, id bson.ObjectID) (store.SavedView, error)
	// SaveView returns store.ErrViewNameTaken or store.ErrInvalidView if refused.
	SaveView(ctx context.Context, v store.SavedView, overwrite bool, actor string) (store.SavedView, error)
	DeleteView(ctx context.Context, id bson.ObjectID, version int64, actor string) error
	SetSharedDefault(ctx context.Context, list, kind string, id *bson.ObjectID, actor string) error
	SetPersonalDefault(ctx context.Context, userID bson.ObjectID, list, kind string, id *bson.ObjectID, standard bool, actor string) ([]store.ListDefault, error)

	// The command bar history (commandhistory.go). AddCommand and
	// RemoveCommand return store.ErrInvalidCommand for a command that cannot
	// be kept.
	CommandHistory(ctx context.Context, userID bson.ObjectID) ([]store.CommandEntry, error)
	AddCommand(ctx context.Context, userID bson.ObjectID, c store.Command) ([]store.CommandEntry, error)
	RemoveCommand(ctx context.Context, userID bson.ObjectID, c store.Command) ([]store.CommandEntry, error)

	// The object lists (lists.go, package list).
	Catalog(ctx context.Context) (*list.Catalog, error)
	ListQuery(ctx context.Context, l *list.List, q list.Query) (list.Result, error)
	ListValues(ctx context.Context, l *list.List, q list.ValuesQuery) ([]list.Value, error)
	// ListRow returns the row as it is, or with asOf as it was then.
	ListRow(ctx context.Context, l *list.List, id, asOf string) (list.Row, error)
	// ListSave also returns the secret of a new record, if its list makes one.
	ListSave(ctx context.Context, l *list.List, req list.SaveRequest, actor string) (list.Row, string, error)
	// ListAction returns the record afterwards, and the action's secret if any.
	ListAction(ctx context.Context, l *list.List, action string, req list.ActionRequest, actor string) (list.Row, string, error)
	// ListActionData returns the data of the action's dialog for the record id.
	ListActionData(ctx context.Context, l *list.List, action, id string) (any, error)
	// ListVisible returns store.ErrNotFound if the companies of ctx may not see the record.
	ListVisible(ctx context.Context, l *list.List, id string) error
	ListDelete(ctx context.Context, l *list.List, req list.DeleteRequest, actor string) error
	ListHistory(ctx context.Context, l *list.List, id string) (list.HistoryResult, error)
	// ListTargets returns the records a reference field may name.
	// ListTargets returns at most limit records (list.Engine.TargetsN).
	ListTargets(ctx context.Context, l *list.List, field, search string, limit int) ([]list.Target, error)

	// Individual collections and properties (collections.go, store custom.go).
	// SaveDefinition returns a *store.DefinitionError, store.ErrNotApplied …
	SaveDefinition(ctx context.Context, c store.CustomCollection, actor string, log *slog.Logger) (store.CustomCollection, error)
	CollectionRights(ctx context.Context, coll string) ([]store.RoleRights, error)
	SetCollectionRights(ctx context.Context, coll string, changes []store.RoleRights, actor string) error

	// Comments and documents on records (notes.go, store notes.go). They
	// return store.ErrNotFound if there is no such record, comment or
	// document, AddComment store.ErrInvalidComment.
	CountNotes(ctx context.Context, r store.RecordRef) (comments, documents int64, err error)
	Comments(ctx context.Context, r store.RecordRef) (cs []store.Comment, more bool, err error)
	Documents(ctx context.Context, r store.RecordRef) (ds []store.Document, more bool, err error)
	AddComment(ctx context.Context, r store.RecordRef, text, author, actor string) (store.Comment, error)
	// AddDocument stores a file that passed document.Check.
	AddDocument(ctx context.Context, r store.RecordRef, name, typ string, data []byte, author, actor string) (store.Document, error)
	// FindDocument also finds a deleted document, from the history.
	FindDocument(ctx context.Context, r store.RecordRef, id bson.ObjectID) (d store.Document, deleted bool, err error)
	DocumentContent(ctx context.Context, d store.Document) ([]byte, error)
	// DeleteNote deletes from coll: store.CollComment or store.CollDocument.
	DeleteNote(ctx context.Context, coll string, r store.RecordRef, id bson.ObjectID, actor string) error
	NoteHistory(ctx context.Context, r store.RecordRef) (cs []store.NoteChange, more bool, err error)
	// InsertLogs writes entries of the transaction log (store.InsertLogs).
	InsertLogs(ctx context.Context, entries []store.LogEntry) (lost int, err error)
	// RunJobs does the run (workflow.run) of a cyclic trigger, or the job
	// step in progress of a run with an object (jobs.Run).
	RunJobs(ctx context.Context, log *slog.Logger, run string) (string, error)
	Close()
}

// openBackend connects to MongoDB; tests replace it.
var openBackend = func(ctx context.Context, cfg *config.Config) (backend, error) {
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return nil, fmt.Errorf("schema definitions: %w", err)
	}
	client, err := store.Connect(ctx, cfg.MongoURI, "yawms-child", cfg.MongoConnectTimeout)
	if err != nil {
		return nil, err
	}
	db := client.Database(cfg.MongoDatabase)
	return &dbBackend{db: db, s: store.New(db, defs), live: store.NewLive(db, defs)}, nil
}

type dbBackend struct {
	db *mongo.Database
	// s has the definitions of the schema files: for collections that admins
	// cannot add to. Everything else uses current.
	s    *store.Store
	live *store.Live

	mu  sync.Mutex
	cur *definitions
}

// definitions are the store, the lists and their engine for the definitions
// of one moment.
type definitions struct {
	*store.Definitions
	cat   *list.Catalog
	lists *list.Engine
}

// current returns the definitions as they are now.
func (b *dbBackend) current(ctx context.Context) (*definitions, error) {
	d, err := b.live.Current(ctx)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cur == nil || b.cur.Definitions != d {
		cat := list.NewCatalog(d.All, d.Custom)
		b.cur = &definitions{Definitions: d, cat: cat, lists: list.NewEngine(d.Store, cat)}
	}
	return b.cur, nil
}

// engine returns the engine of the definitions that Catalog read last, for
// the lists it returned.
func (b *dbBackend) engine(ctx context.Context) (*list.Engine, error) {
	b.mu.Lock()
	cur := b.cur
	b.mu.Unlock()
	if cur != nil {
		return cur.lists, nil
	}
	cur, err := b.current(ctx)
	if err != nil {
		return nil, err
	}
	return cur.lists, nil
}

func (b *dbBackend) Session(ctx context.Context, sessionID string) (store.Session, error) {
	return store.FindSessionByID(ctx, b.db, sessionID)
}

func (b *dbBackend) User(ctx context.Context, id bson.ObjectID) (store.User, error) {
	return store.FindUserByID(ctx, b.db, id)
}

func (b *dbBackend) PasswordMinLength(ctx context.Context) (int, error) {
	c, err := store.LoadSystemConfig(ctx, b.db)
	return c.PasswordMinLength, err
}

func (b *dbBackend) ChangePassword(ctx context.Context, userID bson.ObjectID, current, next, actor string) error {
	return b.s.ChangePassword(ctx, userID, current, next, actor)
}

func (b *dbBackend) SetPasswordChanged(ctx context.Context, sessionID string) error {
	return store.SetSessionPasswordChanged(ctx, b.db, sessionID)
}

func (b *dbBackend) Options(ctx context.Context, u store.User, sessionID string) (store.SelectionOptions, error) {
	d, err := b.current(ctx)
	if err != nil {
		return store.SelectionOptions{}, err
	}
	return d.Store.SelectionOptions(ctx, u, sessionID)
}

func (b *dbBackend) RolePermissions(ctx context.Context, role string) ([]string, error) {
	return store.RolePermissions(ctx, b.db, role)
}

func (b *dbBackend) SaveSelection(ctx context.Context, sessionID string, userID bson.ObjectID, sel store.Selection, actor string) error {
	d, err := b.current(ctx)
	if err != nil {
		return err
	}
	if err := d.Store.SelectWorkplace(ctx, sessionID, userID, sel, actor); err != nil {
		return err
	}
	return b.s.SaveLastSelection(ctx, userID, sel, actor)
}

func (b *dbBackend) SavePreferences(ctx context.Context, userID bson.ObjectID, p store.Preferences, actor string) error {
	return b.s.SavePreferences(ctx, userID, p, actor)
}

func (b *dbBackend) SetFavorite(ctx context.Context, userID bson.ObjectID, id string, favorite bool, actor string) ([]string, error) {
	d, err := b.current(ctx)
	if err != nil {
		return nil, err
	}
	return d.Store.SetFavorite(ctx, userID, id, favorite, actor)
}

func (b *dbBackend) AddToScratchpad(ctx context.Context, userID bson.ObjectID, e store.ScratchpadEntry, actor string) ([]store.ScratchpadEntry, error) {
	return b.s.AddToScratchpad(ctx, userID, e, actor)
}

func (b *dbBackend) RemoveFromScratchpad(ctx context.Context, userID bson.ObjectID, list, id, actor string) ([]store.ScratchpadEntry, error) {
	return b.s.RemoveFromScratchpad(ctx, userID, list, id, actor)
}

func (b *dbBackend) ListViews(ctx context.Context, list, username string) ([]store.SavedView, error) {
	return b.s.ListViews(ctx, list, username)
}

func (b *dbBackend) FindView(ctx context.Context, id bson.ObjectID) (store.SavedView, error) {
	return b.s.FindView(ctx, id)
}

func (b *dbBackend) SaveView(ctx context.Context, v store.SavedView, overwrite bool, actor string) (store.SavedView, error) {
	return b.s.SaveView(ctx, v, overwrite, actor)
}

func (b *dbBackend) DeleteView(ctx context.Context, id bson.ObjectID, version int64, actor string) error {
	return b.s.DeleteView(ctx, id, version, actor)
}

func (b *dbBackend) SetSharedDefault(ctx context.Context, list, kind string, id *bson.ObjectID, actor string) error {
	return b.s.SetSharedDefault(ctx, list, kind, id, actor)
}

func (b *dbBackend) SetPersonalDefault(ctx context.Context, userID bson.ObjectID, list, kind string, id *bson.ObjectID, standard bool, actor string) ([]store.ListDefault, error) {
	return b.s.SetPersonalDefault(ctx, userID, list, kind, id, standard, actor)
}

func (b *dbBackend) Languages(ctx context.Context) ([]store.Language, error) {
	return b.s.Languages(ctx)
}

func (b *dbBackend) CommandHistory(ctx context.Context, userID bson.ObjectID) ([]store.CommandEntry, error) {
	return b.s.CommandHistory(ctx, userID)
}

func (b *dbBackend) AddCommand(ctx context.Context, userID bson.ObjectID, c store.Command) ([]store.CommandEntry, error) {
	return b.s.AddCommand(ctx, userID, c)
}

func (b *dbBackend) RemoveCommand(ctx context.Context, userID bson.ObjectID, c store.Command) ([]store.CommandEntry, error) {
	return b.s.RemoveCommand(ctx, userID, c)
}

func (b *dbBackend) Catalog(ctx context.Context) (*list.Catalog, error) {
	d, err := b.current(ctx)
	if err != nil {
		return nil, err
	}
	return d.cat, nil
}

func (b *dbBackend) SaveDefinition(ctx context.Context, c store.CustomCollection, actor string, log *slog.Logger) (store.CustomCollection, error) {
	check := func(d store.Definitions) []store.Issue { return list.NewCatalog(d.All, d.Custom).Check(c.Collection) }
	return b.live.SaveCustom(ctx, c, check, actor, "yawms child", log)
}

func (b *dbBackend) CollectionRights(ctx context.Context, coll string) ([]store.RoleRights, error) {
	return b.s.CollectionRights(ctx, coll)
}

func (b *dbBackend) SetCollectionRights(ctx context.Context, coll string, changes []store.RoleRights, actor string) error {
	return b.s.SetCollectionRights(ctx, coll, changes, actor)
}

func (b *dbBackend) ListTargets(ctx context.Context, l *list.List, field, search string, limit int) ([]list.Target, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, err
	}
	return en.TargetsN(ctx, l, field, search, limit)
}

func (b *dbBackend) ListQuery(ctx context.Context, l *list.List, q list.Query) (list.Result, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return list.Result{}, err
	}
	return en.Query(ctx, l, q)
}

func (b *dbBackend) ListValues(ctx context.Context, l *list.List, q list.ValuesQuery) ([]list.Value, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, err
	}
	return en.Values(ctx, l, q)
}

func (b *dbBackend) ListRow(ctx context.Context, l *list.List, id, asOf string) (list.Row, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, err
	}
	if asOf != "" {
		return en.RowAsOf(ctx, l, id, asOf)
	}
	return en.Row(ctx, l, id)
}

func (b *dbBackend) ListDelete(ctx context.Context, l *list.List, req list.DeleteRequest, actor string) error {
	en, err := b.engine(ctx)
	if err != nil {
		return err
	}
	return en.Delete(ctx, l, req, actor)
}

func (b *dbBackend) ListHistory(ctx context.Context, l *list.List, id string) (list.HistoryResult, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return list.HistoryResult{}, err
	}
	return en.History(ctx, l, id)
}

func (b *dbBackend) ListSave(ctx context.Context, l *list.List, req list.SaveRequest, actor string) (list.Row, string, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, "", err
	}
	return en.Save(ctx, l, req, actor)
}

func (b *dbBackend) ListVisible(ctx context.Context, l *list.List, id string) error {
	en, err := b.engine(ctx)
	if err != nil {
		return err
	}
	return en.Visible(ctx, l, id)
}

func (b *dbBackend) ListAction(ctx context.Context, l *list.List, action string, req list.ActionRequest, actor string) (list.Row, string, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, "", err
	}
	return en.Action(ctx, l, action, req, actor)
}

func (b *dbBackend) ListActionData(ctx context.Context, l *list.List, action, id string) (any, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return nil, err
	}
	return en.ActionData(ctx, l, action, id)
}

func (b *dbBackend) CountNotes(ctx context.Context, r store.RecordRef) (comments, documents int64, err error) {
	return b.s.CountNotes(ctx, r)
}

func (b *dbBackend) Comments(ctx context.Context, r store.RecordRef) ([]store.Comment, bool, error) {
	return b.s.Comments(ctx, r)
}

func (b *dbBackend) Documents(ctx context.Context, r store.RecordRef) ([]store.Document, bool, error) {
	return b.s.Documents(ctx, r)
}

func (b *dbBackend) AddComment(ctx context.Context, r store.RecordRef, text, author, actor string) (store.Comment, error) {
	return b.s.AddComment(ctx, r, text, author, actor)
}

func (b *dbBackend) AddDocument(ctx context.Context, r store.RecordRef, name, typ string, data []byte, author, actor string) (store.Document, error) {
	return b.s.AddDocument(ctx, r, name, typ, data, author, actor)
}

func (b *dbBackend) FindDocument(ctx context.Context, r store.RecordRef, id bson.ObjectID) (store.Document, bool, error) {
	return b.s.FindDocument(ctx, r, id)
}

func (b *dbBackend) DocumentContent(ctx context.Context, d store.Document) ([]byte, error) {
	return b.s.DocumentContent(ctx, d)
}

func (b *dbBackend) DeleteNote(ctx context.Context, coll string, r store.RecordRef, id bson.ObjectID, actor string) error {
	return b.s.DeleteNote(ctx, coll, r, id, actor)
}

func (b *dbBackend) NoteHistory(ctx context.Context, r store.RecordRef) ([]store.NoteChange, bool, error) {
	return b.s.NoteHistory(ctx, r)
}

func (b *dbBackend) InsertLogs(ctx context.Context, entries []store.LogEntry) (int, error) {
	return store.InsertLogs(ctx, b.db, entries)
}

func (b *dbBackend) RunJobs(ctx context.Context, log *slog.Logger, run string) (string, error) {
	en, err := b.engine(ctx)
	if err != nil {
		return "", err
	}
	return jobs.Run(ctx, b.s, log, run, en)
}

func (b *dbBackend) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), bindTimeout)
	defer cancel()
	_ = b.db.Client().Disconnect(ctx)
}
