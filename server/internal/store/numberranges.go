package store

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Number ranges (base.numberrange) give out numbers one after the other, e.g.
// the codes of the workflow runs. For now a range is just its last number;
// prefixes, lengths and intervals come later.

// WorkflowRunRange is the number range of the codes of the workflow runs.
const WorkflowRunRange = "WORKFLOW_RUN"

// NextNumber gives out the next number of the range code: its number + 1,
// versioned like every change (the history keeps each number given out).
// It runs in a transaction of its own, so a write that fails afterwards
// leaves a gap. Errors: ErrNotFound if there is no such range.
func (s *Store) NextNumber(ctx context.Context, code, actor string) (int64, error) {
	d, err := s.versioned(CollNumberRange, actor)
	if err != nil {
		return 0, err
	}
	var n int64
	now := nowMillis()
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		var after bson.D
		err := s.db.Collection(CollNumberRange).FindOneAndUpdate(ctx, bson.D{e("code", code)}, bson.D{
			e("$inc", bson.D{e("number", int64(1)), e("version", int64(1))}),
			e("$set", bson.D{e("updatedAt", now)}),
		}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&after)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		n = toInt64(lookup(after, "number"))
		return s.insertHistory(ctx, d, lookup(after, "_id"), versionOf(after), "update", now, actor, "", after, []string{"number"})
	})
	if err != nil {
		return 0, fmt.Errorf("number range %s: %w", code, err)
	}
	return n, nil
}

// numberRangeSteps are the seed steps of the number ranges. A range is only
// created: its number is never set back.
func numberRangeSteps() []seedStep {
	return []seedStep{{coll: CollNumberRange, filter: bson.D{e("code", WorkflowRunRange)}, label: "base.numberrange " + WorkflowRunRange, createOnly: true,
		doc: func() (bson.D, error) {
			return bson.D{e("code", WorkflowRunRange), e("description", "Codes of the workflow runs"), e("number", int64(0))}, nil
		}}}
}

// upgradeNumberRange
//
//	v1: base.numberrange is new: the ranges of YaWMS are created at once, so
//	    a database from before can start workflow runs without -init.
func upgradeNumberRange(ctx context.Context, s *Store, from int) error {
	if from >= 1 {
		return nil
	}
	return seedAll(ctx, s, numberRangeSteps())
}

// seedAll writes the seed steps steps (Store.seed).
func seedAll(ctx context.Context, s *Store, steps []seedStep) error {
	for _, st := range steps {
		if _, _, err := s.seed(ctx, st); err != nil {
			return fmt.Errorf("%s: %w", st.label, err)
		}
	}
	return nil
}
