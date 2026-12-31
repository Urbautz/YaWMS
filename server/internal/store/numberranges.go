package store

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Number ranges (base.numberrange) give out numbers, e.g. the codes of the
// workflow runs. A range has a type: a random or a date sorted UUID, an
// SSCC with its check digit, or a flexible number of an optional prefix, an
// optional date and a counter, with an optional separator between them.

// WorkflowRunRange is the number range of the codes of the workflow runs.
const WorkflowRunRange = "WORKFLOW_RUN"

// CodeRanges are the number ranges whose numbers YaWMS uses as codes (at
// most 32 characters of A-Z, 0-9, _ . -): no separator /.
var CodeRanges = []string{WorkflowRunRange}

// MaxNumberLength is the most characters of a flexible number (and of a
// code).
const MaxNumberLength = 32

// Types of number ranges (base.numberrange type).
const (
	RangeUUID     = "uuid"
	RangeUUID7    = "uuid7"
	RangeSSCC     = "sscc"
	RangeFlexible = "flexible"
)

// Date parts of a flexible number range (datePart).
const (
	DateYear      = "YYYY"
	DateMonth     = "YYYYMM"
	DateDay       = "YYYYMMDD"
	DateMonthDash = "YYYY-MM"
	DateDayDash   = "YYYY-MM-DD"
)

// Counters of a flexible number range (counter).
const (
	CounterNumeric      = "numeric"
	CounterHex          = "hex"
	CounterAlphanumeric = "alphanumeric"
	CounterSafe         = "safe"
)

// MaxCounterLength is the most characters a counter is padded to.
const MaxCounterLength = 12

// counterDigits are the characters of each counter, lowest first. The safe
// one leaves out the letters easily mistaken for 0 and 1: I, L, O, Q.
var counterDigits = map[string]string{
	CounterNumeric:      "0123456789",
	CounterHex:          "0123456789ABCDEF",
	CounterAlphanumeric: "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ",
	CounterSafe:         "0123456789ABCDEFGHJKMNPRSTUVWXYZ",
}

// ErrRangeExhausted: the number range has no number left (its counter has
// reached the most its length allows).
var ErrRangeExhausted = errors.New("number range exhausted")

// ErrCounterInvalid: a counter value has a character that is not one of
// the counter's.
var ErrCounterInvalid = errors.New("not a value of the counter")

// NumberRange is a document of base.numberrange.
type NumberRange struct {
	ID      bson.ObjectID `bson:"_id"`
	Code    string        `bson:"code"`
	Type    string        `bson:"type"`
	Version int64         `bson:"version"`
	// Last is the counter of the last number given out, in the counter's
	// characters (of an SSCC: digits) as in that number; "": none yet.
	Last   string `bson:"last"`
	Period string `bson:"period"`
	Prefix string `bson:"prefix"`
	// Separator goes between the prefix, the date and the counter.
	Separator string `bson:"separator"`
	DatePart  string `bson:"datePart"`
	Counter   string `bson:"counter"`
	// Fixed: the counter has Length characters, padded in front.
	Fixed  bool  `bson:"fixedLength"`
	Length int64 `bson:"length"`
	// SSCCExtension is the extension digit of an SSCC, SSCCCompanyPrefix
	// the GS1 company prefix (7 to 10 digits).
	SSCCExtension     int64  `bson:"ssccExtension"`
	SSCCCompanyPrefix string `bson:"ssccCompanyPrefix"`
}

// Counts reports whether the range counts (its numbers come from Last).
func (r *NumberRange) Counts() bool { return r.Type == RangeSSCC || r.Type == RangeFlexible }

// digits are the characters of the range's counter, lowest first; "" for
// a type or counter without.
func (r *NumberRange) digits() string {
	if r.Type == RangeSSCC {
		return counterDigits[CounterNumeric]
	}
	return counterDigits[r.Counter]
}

// MaxNumber is the highest number the counter of the range can have: by the
// serial reference of an SSCC, the length of a flexible counter.
func (r *NumberRange) MaxNumber() int64 {
	switch {
	case r.Type == RangeSSCC:
		return pow(10, 16-len(r.SSCCCompanyPrefix)) - 1
	case r.Type == RangeFlexible && r.digits() != "":
		return pow(int64(len(r.digits())), r.CounterLength()) - 1
	}
	return 1<<63 - 1
}

// CounterLength is the most characters of the counter of a flexible
// range: its fixed length, else what MaxNumberLength leaves (0 or less:
// none fit).
func (r *NumberRange) CounterLength() int {
	if r.Fixed && r.Length > 0 {
		return int(r.Length)
	}
	return MaxNumberLength - r.PartsLength()
}

// PartsLength is the characters of a flexible number besides the counter:
// the prefix, the date part and the separators between the parts.
func (r *NumberRange) PartsLength() int {
	n := len(r.Prefix) + len(r.DatePart)
	if r.Prefix != "" {
		n += len(r.Separator)
	}
	if r.DatePart != "" {
		n += len(r.Separator)
	}
	return n
}

// LastNumber is the value of Last; 0 without one. Errors: ErrCounterInvalid
// for a character that is not the counter's, ErrRangeExhausted for a value
// beyond MaxNumber.
func (r *NumberRange) LastNumber() (int64, error) {
	if r.Last == "" {
		return 0, nil
	}
	d := r.digits()
	if d == "" {
		return 0, fmt.Errorf("counter %q unknown", r.Counter)
	}
	base := int64(len(d))
	var v int64
	for i := range len(r.Last) {
		x := strings.IndexByte(d, r.Last[i])
		if x < 0 {
			return 0, ErrCounterInvalid
		}
		if v > (r.MaxNumber()-int64(x))/base {
			return 0, ErrRangeExhausted
		}
		v = v*base + int64(x)
	}
	return v, nil
}

// PeriodAt is the date part of a number given out at t, in the time zone
// of t ("" without a date part). NextNumber takes the server's time zone.
func (r *NumberRange) PeriodAt(t time.Time) string {
	layout := map[string]string{DateYear: "2006", DateMonth: "200601", DateDay: "20060102", DateMonthDash: "2006-01", DateDayDash: "2006-01-02"}[r.DatePart]
	if layout == "" {
		return ""
	}
	return t.Format(layout)
}

// Next gives the counter and the period of the number after the range's
// last one at t: the counter starts again at 1 when the period changes. A
// last one without a period (entered, or given out without a date part)
// counts for the period of t.
func (r *NumberRange) Next(t time.Time) (n int64, period string, err error) {
	period = r.PeriodAt(t)
	last, err := r.LastNumber()
	if err != nil {
		return 0, "", err
	}
	n = last + 1
	if r.Period != "" && period != r.Period {
		n = 1
	}
	if n > r.MaxNumber() || n < 1 {
		return 0, "", ErrRangeExhausted
	}
	return n, period, nil
}

// CounterText is the counter n as a number of the range has it: the serial
// reference of an SSCC, the counter of a flexible number (padded to its
// fixed length).
func (r *NumberRange) CounterText(n int64) (string, error) {
	d := r.digits()
	if d == "" {
		return "", fmt.Errorf("number range of type %q, counter %q: no counter", r.Type, r.Counter)
	}
	if n > r.MaxNumber() {
		return "", ErrRangeExhausted
	}
	pad := 0
	switch {
	case r.Type == RangeSSCC:
		pad = 16 - len(r.SSCCCompanyPrefix)
	case r.Fixed:
		pad = int(r.Length)
	}
	return encodeCounter(n, d, pad), nil
}

// Format gives the number of a counting range with the counter n of the
// period.
func (r *NumberRange) Format(n int64, period string) (string, error) {
	c, err := r.CounterText(n)
	if err != nil {
		return "", err
	}
	if r.Type == RangeSSCC {
		digits := fmt.Sprintf("%d%s%s", r.SSCCExtension, r.SSCCCompanyPrefix, c)
		return digits + string(rune('0'+CheckDigit(digits))), nil
	}
	parts := make([]string, 0, 3)
	for _, p := range []string{r.Prefix, period, c} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, r.Separator), nil
}

// encodeCounter writes n in the digits d, padded in front with the lowest
// digit to length (0: as short as possible).
func encodeCounter(n int64, d string, length int) string {
	base := int64(len(d))
	var b []byte
	for v := n; v > 0 || len(b) == 0; v /= base {
		b = append(b, d[v%base])
	}
	for len(b) < length {
		b = append(b, d[0])
	}
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// CheckDigit is the GS1 check digit (modulo 10) of the digits, e.g. of the
// first 17 digits of an SSCC: from the right, the digits count 3, 1, 3 …
func CheckDigit(digits string) int {
	sum := 0
	for i := range len(digits) {
		w := 1
		if (len(digits)-i)%2 == 1 {
			w = 3
		}
		sum += int(digits[i]-'0') * w
	}
	return (10 - sum%10) % 10
}

func pow(b int64, e int) int64 {
	p := int64(1)
	for range e {
		if p > (1<<63-1)/b {
			return 1<<63 - 1
		}
		p *= b
	}
	return p
}

// NewUUID is a random UUID (version 4) as 32 hex digits in upper case,
// without the dashes, so that it is a code: e.g.
// "3D0F1B9E6C1A4F8E9B7D2A5C8E4F1A60" (shown as
// 3d0f1b9e-6c1a-4f8e-9b7d-2a5c8e4f1a60).
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return formatUUID(b)
}

// NewUUID7 is a date sorted UUID (version 7) for t, written like NewUUID:
// its first 48 bits are the milliseconds since 1970, the rest is random.
func NewUUID7(t time.Time) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(t.UnixMilli()))
	copy(b[:6], ms[2:])
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return formatUUID(b)
}

func formatUUID(b [16]byte) string { return strings.ToUpper(hex.EncodeToString(b[:])) }

// uuidText matches a UUID as it is shown and typed: with the dashes, in
// either case.
var uuidText = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

// StoredUUID gives a UUID typed with its dashes (s) as number ranges keep
// it: without the dashes, in upper case. Any other s stays as it is.
func StoredUUID(s string) string {
	if !uuidText.MatchString(s) {
		return s
	}
	return strings.ToUpper(strings.ReplaceAll(s, "-", ""))
}

// NextNumber gives out the next number of the range code. A counting range
// (SSCC, flexible) takes the next counter, versioned like every change (the
// history keeps each number given out), in a transaction of its own, so a
// write that fails afterwards leaves a gap. A UUID changes nothing.
// Errors: ErrNotFound if there is no such range, ErrRangeExhausted if it has
// no number left.
func (s *Store) NextNumber(ctx context.Context, code, actor string) (string, error) {
	d, err := s.versioned(CollNumberRange, actor)
	if err != nil {
		return "", err
	}
	var out string
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		c := s.db.Collection(CollNumberRange)
		var r NumberRange
		if err := c.FindOne(ctx, bson.D{e("code", code)}).Decode(&r); errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		now := nowMillis()
		switch r.Type {
		case RangeUUID:
			out = NewUUID()
			return nil
		case RangeUUID7:
			out = NewUUID7(now)
			return nil
		}
		n, period, err := r.Next(now.Local())
		if err != nil {
			return err
		}
		if out, err = r.Format(n, period); err != nil {
			return err
		}
		last, err := r.CounterText(n)
		if err != nil {
			return err
		}
		// Two at once: the second write conflicts, and the transaction
		// starts again with the first one's number.
		set := bson.D{e("last", last), e("updatedAt", now)}
		changed := []string{"last"}
		if period != "" {
			set = append(set, e("period", period))
		}
		update := bson.D{e("$set", set), e("$inc", bson.D{e("version", int64(1))})}
		if period == "" && r.Period != "" {
			update = append(update, e("$unset", bson.D{e("period", "")}))
		}
		if period != r.Period {
			changed = append(changed, "period")
		}
		res, err := c.UpdateOne(ctx, bson.D{e("_id", r.ID), e("version", r.Version)}, update)
		if err != nil {
			return err
		}
		if res.MatchedCount == 0 {
			return ErrVersionConflict
		}
		var after bson.D
		if err := c.FindOne(ctx, bson.D{e("_id", r.ID)}).Decode(&after); err != nil {
			return err
		}
		return s.insertHistory(ctx, d, r.ID, versionOf(after), "update", now, actor, "", after, changed)
	})
	if err != nil {
		return "", fmt.Errorf("number range %s: %w", code, err)
	}
	return out, nil
}

// numberRangeSteps are the seed steps of the number ranges. A range is only
// created: its number is never set back. The workflow runs are numbered by
// month: 2026-12-000001, 2026-12-000002, … 2026-12-00000Z, 2026-12-000010, …
func numberRangeSteps() []seedStep {
	return []seedStep{{coll: CollNumberRange, filter: bson.D{e("code", WorkflowRunRange)}, label: "base.numberrange " + WorkflowRunRange, createOnly: true,
		doc: func() (bson.D, error) {
			return append(bson.D{e("code", WorkflowRunRange), e("description", "Codes of the workflow runs")}, workflowRunFormat...), nil
		}}}
}

// workflowRunFormat is how WORKFLOW_RUN numbers: YYYY-MM-xxxxxx, the counter
// alphanumeric (0-9, A-Z) with 6 characters, starting again each month.
var workflowRunFormat = bson.D{e("type", RangeFlexible), e("separator", "-"), e("datePart", DateMonthDash),
	e("counter", CounterAlphanumeric), e("fixedLength", true), e("length", int32(6))}

// upgradeNumberRange
//
//	v1: base.numberrange is new: the ranges of YaWMS are created at once, so
//	    a database from before can start workflow runs without -init.
//	v2: a range has a type; the existing ones are flexible with a numeric
//	    counter and no length, so they go on as before (1, 2, …).
//	v3: the time zone goes, the date is in the server's: it is removed.
//	v4: last, the last counter value in the counter's characters, replaces
//	    number; a range with a length gets fixedLength.
//	v5: the safe counter has 0 and 1 too; nothing to change: the counter
//	    goes on from its last value, in the same order.
//	v6: WORKFLOW_RUN numbers YYYY-MM-xxxxxx, if it still numbers as YaWMS
//	    created it (1, 2, …: numeric, nothing else); its counter starts
//	    again. The codes so far have no date: none can come again.
//
// From v1 to v3 all at once: the v4 validator is in place.
func upgradeNumberRange(ctx context.Context, s *Store, from int) error {
	if from == 0 {
		return seedAll(ctx, s, numberRangeSteps())
	}
	if from < 4 {
		if err := upgradeNumberRangeV4(ctx, s); err != nil {
			return err
		}
	}
	if from < 6 {
		return upgradeWorkflowRunRange(ctx, s)
	}
	return nil
}

// upgradeWorkflowRunRange gives WORKFLOW_RUN workflowRunFormat if it is as
// YaWMS created it before v6.
func upgradeWorkflowRunRange(ctx context.Context, s *Store) error {
	none := func(f string) bson.E { return e(f, bson.D{e("$exists", false)}) }
	var r NumberRange
	err := s.db.Collection(CollNumberRange).FindOne(ctx, bson.D{e("code", WorkflowRunRange), e("type", RangeFlexible),
		e("counter", CounterNumeric), none("prefix"), none("separator"), none("datePart"), none("length"),
		e("fixedLength", bson.D{e("$ne", true)})}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // changed by an admin, or done
	}
	if err != nil {
		return fmt.Errorf("number range %s: %w", WorkflowRunRange, err)
	}
	if _, err := s.UpdateVersionedUnset(ctx, CollNumberRange, r.ID, r.Version, workflowRunFormat, []string{"last", "period"}, ActorDad); err != nil {
		return fmt.Errorf("number range %s: %w", WorkflowRunRange, err)
	}
	return nil
}

// upgradeNumberRangeV4 brings the ranges from v1 to v3 to v4 (all at once:
// the v4 validator is in place).
func upgradeNumberRangeV4(ctx context.Context, s *Store) error {
	exists := func(f string) bson.D { return bson.D{e(f, bson.D{e("$exists", true)})} }
	var docs []bson.Raw
	if err := findAll(ctx, s.db, CollNumberRange, bson.D{e("$or", bson.A{
		bson.D{e("type", bson.D{e("$exists", false)})}, exists("timeZone"), exists("number"),
		bson.D{e("length", bson.D{e("$exists", true)}), e("fixedLength", bson.D{e("$exists", false)})},
	})}, options.Find(), &docs); err != nil {
		return err
	}
	for _, raw := range docs {
		var r NumberRange
		if err := bson.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("number range %s: %w", raw, err)
		}
		var set bson.D
		var unset []string
		if r.Type == "" {
			r.Type, r.Counter = RangeFlexible, CounterNumeric
			set = append(set, e("type", r.Type), e("counter", r.Counter))
		}
		if _, err := raw.LookupErr("timeZone"); err == nil {
			unset = append(unset, "timeZone")
		}
		if _, err := raw.LookupErr("fixedLength"); err != nil && r.Length > 0 {
			r.Fixed = true
			set = append(set, e("fixedLength", true))
		}
		if v, err := raw.LookupErr("number"); err == nil {
			unset = append(unset, "number")
			if n, ok := v.AsInt64OK(); ok && n > 0 && r.Counts() {
				last, err := r.CounterText(n)
				if err != nil {
					last = encodeCounter(n, r.digits(), 0)
				}
				set = append(set, e("last", last))
			}
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollNumberRange, r.ID, r.Version, set, unset, ActorDad); err != nil {
			return fmt.Errorf("number range %s: %w", r.Code, err)
		}
	}
	return nil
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
