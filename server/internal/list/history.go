package list

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// History of a list's documents, from <collection>.history (written by the
// store, docs/DATA_MODEL.md §3.1). Each entry holds the full state after a
// change, so:
//
//   - the history of one document is its entries, newest first;
//   - the state of all documents at a time T is, per document, its newest
//     entry changed at or before T, unless that entry is a delete.
//
// A query "as of T" rebuilds those states with a few stages in front of the
// normal pipeline, which then filters, sorts and groups them like current
// documents. It reads the whole history up to T: fine for master data,
// to be revisited for collections with many changes.

// maxHistory bounds the entries a history request returns.
const maxHistory = 500

// HistoryEntry is one change of a document, as the client gets it.
type HistoryEntry struct {
	Version   int64  `json:"version"`
	Op        string `json:"op"` // create, update, delete, baseline
	ChangedAt string `json:"changedAt"`
	ChangedBy string `json:"changedBy"`
	// Row is the state after the change (for delete: the last state), with
	// the list's fields only.
	Row Row `json:"row"`
	// Redacted names excluded fields this change set; their values are not
	// recorded.
	Redacted []string `json:"redacted,omitempty"`
	// WorkflowRun is the code of the workflow run whose system action made
	// the change, or whose cancel or restart changed the object's runs
	// (store.HistoryWorkflowRun).
	WorkflowRun string `json:"workflowRun,omitempty"`
	// RequestID is the request that made the change (sys.logs, which may
	// have deleted it). Only for roles that may read the log.
	RequestID string `json:"requestId,omitempty"`
}

// HistoryResult answers a history request.
type HistoryResult struct {
	Entries []HistoryEntry `json:"entries"`
	// More: there are older entries than those returned.
	More bool `json:"more,omitempty"`
}

// parseAsOf reads an AsOf time; zero time for "". A list without history has
// no past states.
func (l *List) parseAsOf(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if !l.History || err != nil || t.Year() < 2000 || t.Year() > 9999 {
		return time.Time{}, &FilterError{Path: []int{}, Field: "asOf", Reason: ReasonAsOf}
	}
	return t, nil
}

// asOfStages are the stages that turn the history collection into the
// documents as they were at asOf; nil for "" (no stages: the current
// collection is read).
func (l *List) asOfStages(asOf string) (bson.A, error) {
	t, err := l.parseAsOf(asOf)
	if err != nil || t.IsZero() {
		return nil, err
	}
	return bson.A{
		bson.D{{Key: "$match", Value: bson.D{{Key: "changedAt", Value: bson.D{{Key: "$lte", Value: t}}}}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "docId", Value: 1}, {Key: "version", Value: -1}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$docId"}, {Key: "e", Value: bson.D{{Key: "$first", Value: "$$ROOT"}}}}}},
		bson.D{{Key: "$match", Value: bson.D{{Key: "e.op", Value: bson.D{{Key: "$ne", Value: "delete"}}}}}},
		bson.D{{Key: "$replaceRoot", Value: bson.D{{Key: "newRoot", Value: bson.D{{Key: "$mergeObjects", Value: bson.A{
			"$e.data", bson.D{{Key: "_id", Value: "$e.docId"}},
		}}}}}}},
	}, nil
}

// source is the collection a compiled request runs on.
func (l *List) source(history bool) string {
	if history {
		return store.HistoryOf(l.Collection)
	}
	return l.Collection
}

// History returns the changes of the document id (hex), newest first.
// Errors: store.ErrNotFound if it has none.
func (en *Engine) History(ctx context.Context, l *List, id string) (HistoryResult, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil || !l.History {
		return HistoryResult{}, store.ErrNotFound
	}
	cur, err := en.s.DB().Collection(store.HistoryOf(l.Collection)).Find(ctx,
		bson.D{{Key: "docId", Value: oid}},
		options.Find().SetSort(bson.D{{Key: "version", Value: -1}}).SetLimit(maxHistory+1))
	if err != nil {
		return HistoryResult{}, fmt.Errorf("list %s history %s: %w", l.ID, id, err)
	}
	var docs []bson.D
	if err := cur.All(ctx, &docs); err != nil {
		return HistoryResult{}, fmt.Errorf("list %s history %s: %w", l.ID, id, err)
	}
	// Of a company ctx may not see, as the document is now or was last.
	if len(docs) == 0 || !l.inScope(ctx, l.historyEntry(docs[0]).Row) {
		return HistoryResult{}, store.ErrNotFound
	}
	if row, err := en.row(ctx, l, id); err == nil && !l.inScope(ctx, row) {
		return HistoryResult{}, store.ErrNotFound
	}
	res := HistoryResult{Entries: []HistoryEntry{}}
	if len(docs) > maxHistory {
		res.More = true
		docs = docs[:maxHistory]
	}
	rows := make([]Row, 0, len(docs))
	for _, d := range docs {
		e := l.historyEntry(d)
		res.Entries = append(res.Entries, e)
		rows = append(rows, e.Row)
	}
	if err := en.addCurrencies(ctx, l, rows); err != nil {
		return HistoryResult{}, err
	}
	return res, nil
}

// RowAsOf returns the document id (hex) as it was at asOf. Errors:
// store.ErrNotFound if it did not exist then; *FilterError for a bad asOf.
func (en *Engine) RowAsOf(ctx context.Context, l *List, id, asOf string) (Row, error) {
	t, err := l.parseAsOf(asOf)
	if err != nil {
		return nil, err
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, store.ErrNotFound
	}
	var d bson.D
	err = en.s.DB().Collection(store.HistoryOf(l.Collection)).FindOne(ctx,
		bson.D{{Key: "docId", Value: oid}, {Key: "changedAt", Value: bson.D{{Key: "$lte", Value: t}}}},
		options.FindOne().SetSort(bson.D{{Key: "version", Value: -1}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list %s row %s as of %s: %w", l.ID, id, asOf, err)
	}
	e := l.historyEntry(d)
	if e.Op == "delete" || !l.inScope(ctx, e.Row) {
		return nil, store.ErrNotFound
	}
	if err := en.addCurrencies(ctx, l, []Row{e.Row}); err != nil {
		return nil, err
	}
	return e.Row, nil
}

// historyEntry decodes a history document.
func (l *List) historyEntry(d bson.D) HistoryEntry {
	e := HistoryEntry{
		Version:   toInt64(lookup(d, "version")),
		ChangedBy: fmt.Sprint(lookup(d, "changedBy")),
	}
	e.Op, _ = lookup(d, "op").(string)
	e.WorkflowRun, _ = lookup(d, store.HistoryWorkflowRun).(string)
	e.RequestID, _ = lookup(d, store.HistoryRequestID).(string)
	switch t := lookup(d, "changedAt").(type) {
	case bson.DateTime:
		e.ChangedAt = formatTime(t.Time())
	case time.Time:
		e.ChangedAt = formatTime(t)
	}
	data, _ := lookup(d, "data").(bson.D)
	all := l.encode(data)
	row := Row{"id": EncodeValue(lookup(d, "docId"))}
	for _, f := range l.Fields {
		if v, ok := all[f.Name]; ok {
			row[f.Name] = v
		}
	}
	e.Row = row
	if r, ok := lookup(d, "redacted").(bson.A); ok {
		for _, x := range r {
			if s, ok := x.(string); ok {
				e.Redacted = append(e.Redacted, s)
			}
		}
	}
	return e
}
