package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Cyclic workflow triggers (base.workflowtrigger with event cycle): Dad
// starts them when they are due (package dad, scheduler.go), a job Child does
// the job steps of their workflow (package jobs). When each ran and runs next
// is kept in sys.schedule, so a restart of Dad does not start the cycles anew.

// CycleTrigger is an active cyclic trigger of an active workflow.
type CycleTrigger struct {
	Code         string `bson:"code"`
	Workflow     string `bson:"workflow"`
	EveryMinutes int64  `bson:"everyMinutes"`
}

// Every is the time from one start to the next.
func (t CycleTrigger) Every() time.Duration { return time.Duration(t.EveryMinutes) * time.Minute }

// Schedule is when a cyclic trigger ran and runs next (sys.schedule).
type Schedule struct {
	Trigger      string    `bson:"_id"`
	EveryMinutes int64     `bson:"everyMinutes"`
	NextAt       time.Time `bson:"nextAt"`
	StartedAt    time.Time `bson:"startedAt"`
}

// DueAt is when t is due, s being its schedule (the zero Schedule: it never
// ran, so it is due at once). After a change of the interval, the new one
// counts from the last start.
func (t CycleTrigger) DueAt(s Schedule) time.Time {
	if s.NextAt.IsZero() || s.EveryMinutes == t.EveryMinutes {
		return s.NextAt
	}
	return s.StartedAt.Add(t.Every())
}

// NextAt is when t runs next if it was due at due and starts now. The cycle
// keeps its rhythm; starts missed meanwhile are made up by this one.
func (t CycleTrigger) NextAt(due, now time.Time) time.Time {
	if next := due.Add(t.Every()); next.After(now) {
		return next
	}
	return now.Add(t.Every())
}

// CycleTriggers returns the active cyclic triggers of active workflows, by code.
func CycleTriggers(ctx context.Context, db *mongo.Database) ([]CycleTrigger, error) {
	var ts []CycleTrigger
	if err := findAll(ctx, db, CollWorkflowTrigger, bson.D{e("event", EventCycle), e("active", true), e("everyMinutes", bson.D{e("$gte", 1)})},
		options.Find().SetSort(bson.D{e("code", 1)}), &ts); err != nil {
		return nil, err
	}
	var out []CycleTrigger
	for _, t := range ts {
		ok, err := workflowActive(ctx, db, t.Workflow)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func workflowActive(ctx context.Context, db *mongo.Database, code string) (bool, error) {
	n, err := db.Collection(CollWorkflow).CountDocuments(ctx, bson.D{e("code", code), e("active", true)}, options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("workflow %s: %w", code, err)
	}
	return n > 0, nil
}

// Schedules returns the schedules of all cyclic triggers that ever ran, by code.
func Schedules(ctx context.Context, db *mongo.Database) (map[string]Schedule, error) {
	var ss []Schedule
	if err := findAll(ctx, db, CollSchedule, bson.D{}, options.Find(), &ss); err != nil {
		return nil, err
	}
	out := make(map[string]Schedule, len(ss))
	for _, s := range ss {
		out[s.Trigger] = s
	}
	return out, nil
}

// ScheduleStarted records that t started at now and runs next at next.
func ScheduleStarted(ctx context.Context, db *mongo.Database, t CycleTrigger, now, next time.Time) error {
	_, err := db.Collection(CollSchedule).UpdateOne(ctx, bson.D{e("_id", t.Code)}, bson.D{e("$set", bson.D{
		e("everyMinutes", t.EveryMinutes), e("startedAt", now), e("nextAt", next),
	})}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("record the start of %s: %w", t.Code, err)
	}
	return nil
}

// ScheduleEnded records how the run of the trigger code ended.
func ScheduleEnded(ctx context.Context, db *mongo.Database, code string, at time.Time, ok bool) error {
	_, err := db.Collection(CollSchedule).UpdateOne(ctx, bson.D{e("_id", code)}, bson.D{e("$set", bson.D{
		e("endedAt", at), e("result", LogResult(ok)),
	})})
	if err != nil {
		return fmt.Errorf("record the end of %s: %w", code, err)
	}
	return nil
}

// JobStep is a step of the workflow of a cyclic trigger.
type JobStep struct {
	Code  string `bson:"code"`
	Seq   int64  `bson:"seq"`
	Title string `bson:"title"`
	Type  string `bson:"type"`
	Job   string `bson:"job"`
}

// JobSteps returns the active steps of the workflow of the cyclic trigger
// code, by sequence; ErrNotFound if there is no such trigger.
func JobSteps(ctx context.Context, db *mongo.Database, code string) ([]JobStep, error) {
	var t CycleTrigger
	err := db.Collection(CollWorkflowTrigger).FindOne(ctx, bson.D{e("code", code), e("event", EventCycle)}).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("trigger %s: %w", code, err)
	}
	var steps []JobStep
	err = findAll(ctx, db, CollWorkflowStep, bson.D{e("workflow", t.Workflow), e("active", true)}, options.Find().SetSort(bson.D{e("seq", 1)}), &steps)
	return steps, err
}
