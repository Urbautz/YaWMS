package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The command bar history (sys.commandhistory): the commands a user ran,
// newest first, each once. It is runtime data, not versioned: every command
// changes it, and a new user version with a history snapshot each time would
// only bury the real changes.
//
// A command is kept in its parts (Command), not as the text typed: the
// function and the search text, view and filter it opens with. The command
// bar writes the text from them (base.device scanner -v compact -f open).

// MaxCommandHistory is how many commands the history keeps; kept equal to
// maxItems of entries in schema/collections/sys.commandhistory.json (a test
// checks it).
const MaxCommandHistory = 50

// MaxCommandSearch is the longest search text of a command, in characters
// (the schema's maxLength; the list's quick search allows as much).
const MaxCommandSearch = 200

// maxCommandFn is the longest function id (the schema's maxLength).
const maxCommandFn = 64

// commandFnPattern is the schema's pattern of fn: a menu point id (a test
// checks it).
var commandFnPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-zA-Z][a-zA-Z0-9_-]*)+$`)

// ErrInvalidCommand: the function is not a menu point id, the view or filter
// not a saved name, or the search text too long or with control characters.
var ErrInvalidCommand = errors.New("invalid command")

// Command is one command of the command bar: the function (menu point id)
// and what it opens with; empty: not given.
type Command struct {
	Fn     string `bson:"fn" json:"fn"`
	Search string `bson:"search,omitempty" json:"search,omitempty"`
	View   string `bson:"view,omitempty" json:"view,omitempty"`
	Filter string `bson:"filter,omitempty" json:"filter,omitempty"`
}

// CommandEntry is one command of the history, with when it was run last.
type CommandEntry struct {
	Command `bson:",inline"`
	At      time.Time `bson:"at" json:"at"`
}

type commandHistory struct {
	Entries []CommandEntry `bson:"entries"`
}

// NormalizeCommand trims the parts of c and checks them; ErrInvalidCommand
// if it cannot be kept.
func NormalizeCommand(c Command) (Command, error) {
	c = Command{
		Fn:     strings.TrimSpace(c.Fn),
		Search: strings.TrimSpace(c.Search),
		View:   strings.TrimSpace(c.View),
		Filter: strings.TrimSpace(c.Filter),
	}
	if len(c.Fn) > maxCommandFn || !commandFnPattern.MatchString(c.Fn) ||
		(c.View != "" && !ValidViewName(c.View)) || (c.Filter != "" && !ValidViewName(c.Filter)) ||
		!utf8.ValidString(c.Search) || utf8.RuneCountInString(c.Search) > MaxCommandSearch ||
		strings.ContainsFunc(c.Search, unicode.IsControl) {
		return Command{}, ErrInvalidCommand
	}
	return c, nil
}

// commandDoc is c as stored, without the parts not given.
func commandDoc(c Command) bson.D {
	d := bson.D{e("fn", c.Fn)}
	for _, p := range []struct{ k, v string }{{"search", c.Search}, {"view", c.View}, {"filter", c.Filter}} {
		if p.v != "" {
			d = append(d, e(p.k, p.v))
		}
	}
	return d
}

// otherCommands is the expression of the stored entries without c: an
// entry is c if all its parts are the same (a missing part counts as
// empty). $literal: the values are data, never field paths or operators.
func otherCommands(c Command) bson.D {
	part := func(k, v string) bson.D {
		return bson.D{e("$eq", bson.A{bson.D{e("$ifNull", bson.A{"$$this." + k, ""})}, bson.D{e("$literal", v)}})}
	}
	same := bson.D{e("$and", bson.A{part("fn", c.Fn), part("search", c.Search), part("view", c.View), part("filter", c.Filter)})}
	return bson.D{e("$filter", bson.D{
		e("input", bson.D{e("$ifNull", bson.A{"$entries", bson.A{}})}),
		e("cond", bson.D{e("$not", bson.A{same})}),
	})}
}

// CommandHistory returns the user's commands, newest first.
func (s *Store) CommandHistory(ctx context.Context, userID bson.ObjectID) ([]CommandEntry, error) {
	var h commandHistory
	err := s.db.Collection(CollCommandHistory).FindOne(ctx, bson.D{e("_id", userID)}).Decode(&h)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return []CommandEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read command history: %w", err)
	}
	return nonNil(h.Entries), nil
}

// AddCommand puts c first in the user's history (taking it out further
// down, if it is there) and keeps the newest MaxCommandHistory. It returns
// the history afterwards.
func (s *Store) AddCommand(ctx context.Context, userID bson.ObjectID, c Command) ([]CommandEntry, error) {
	c, err := NormalizeCommand(c)
	if err != nil {
		return nil, err
	}
	now := nowMillis()
	// One update, so two commands at the same time cannot lose each other.
	entry := bson.D{e("$literal", append(commandDoc(c), e("at", now)))}
	pipeline := mongo.Pipeline{{e("$set", bson.D{
		e("entries", bson.D{e("$slice", bson.A{bson.D{e("$concatArrays", bson.A{bson.A{entry}, otherCommands(c)})}, MaxCommandHistory})}),
		e("updatedAt", now),
	})}}
	return s.updateCommandHistory(ctx, userID, pipeline, true)
}

// RemoveCommand takes c out of the user's history and returns the history
// afterwards.
func (s *Store) RemoveCommand(ctx context.Context, userID bson.ObjectID, c Command) ([]CommandEntry, error) {
	c, err := NormalizeCommand(c)
	if err != nil {
		return nil, err
	}
	pipeline := mongo.Pipeline{{e("$set", bson.D{
		e("entries", otherCommands(c)),
		e("updatedAt", nowMillis()),
	})}}
	return s.updateCommandHistory(ctx, userID, pipeline, false)
}

func (s *Store) updateCommandHistory(ctx context.Context, userID bson.ObjectID, update any, upsert bool) ([]CommandEntry, error) {
	var h commandHistory
	err := s.db.Collection(CollCommandHistory).FindOneAndUpdate(ctx, bson.D{e("_id", userID)}, update,
		options.FindOneAndUpdate().SetUpsert(upsert).SetReturnDocument(options.After)).Decode(&h)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return []CommandEntry{}, nil // nothing to remove from
	}
	if err != nil {
		return nil, fmt.Errorf("write command history: %w", err)
	}
	return nonNil(h.Entries), nil
}

// ParseCommandText splits a command as typed in the command bar
// ("base.device scanner -v compact -f open": the function, then -v and -f
// with a name in any order, the rest the search text) into its parts. It
// does not resolve the function or check the parts (NormalizeCommand).
// Used by the upgrade of the history kept as texts (sys.commandhistory v1).
func ParseCommandText(text string) Command {
	words := strings.Fields(text)
	if len(words) == 0 {
		return Command{}
	}
	c := Command{Fn: words[0]}
	var search []string
	for i := 1; i < len(words); i++ {
		switch w := words[i]; {
		case (w == "-v" || w == "-f") && i+1 < len(words):
			if w == "-v" {
				c.View = words[i+1]
			} else {
				c.Filter = words[i+1]
			}
			i++
		default:
			search = append(search, w)
		}
	}
	c.Search = strings.Join(search, " ")
	return c
}

// upgradeCommandHistory v2: the commands are kept in parts (fn, search,
// view, filter) instead of as texts. Each text is split (ParseCommandText);
// one that does not make a valid command, or repeats a newer one, is
// dropped. Entries already in parts stay as they are, so running it again
// changes nothing. Not versioned: sys.commandhistory has no history.
func upgradeCommandHistory(ctx context.Context, s *Store, from int) error {
	if from >= 2 {
		return nil
	}
	c := s.db.Collection(CollCommandHistory)
	cur, err := c.Find(ctx, bson.D{e("entries.text", bson.D{e("$exists", true)})})
	if err != nil {
		return err
	}
	var docs []struct {
		ID      bson.ObjectID `bson:"_id"`
		Entries []struct {
			Text    string `bson:"text"`
			Command `bson:",inline"`
			At      time.Time `bson:"at"`
		} `bson:"entries"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return err
	}
	for _, d := range docs {
		entries := bson.A{}
		seen := map[Command]bool{}
		for _, old := range d.Entries {
			cmd := old.Command
			if old.Text != "" {
				cmd = ParseCommandText(old.Text)
			}
			cmd, err := NormalizeCommand(cmd)
			if err != nil || seen[cmd] {
				continue
			}
			seen[cmd] = true
			entries = append(entries, append(commandDoc(cmd), e("at", old.At)))
		}
		if _, err := c.UpdateOne(ctx, bson.D{e("_id", d.ID)}, bson.D{e("$set", bson.D{e("entries", entries)})}); err != nil {
			return fmt.Errorf("upgrade the command history of %s: %w", d.ID.Hex(), err)
		}
	}
	return nil
}
