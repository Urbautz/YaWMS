package list

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// ReasonNotForCodes: YaWMS uses the numbers of the range as codes (A-Z,
// 0-9, _ . -, store.CodeRanges), which the separator / would not give.
const ReasonNotForCodes = "notForCodes"

var (
	rangeTypes = []store.StatusValue{
		{Value: store.RangeUUID, Title: "UUID (random)"},
		{Value: store.RangeUUID7, Title: "UUID (date sorted)"},
		{Value: store.RangeSSCC, Title: "SSCC"},
		{Value: store.RangeFlexible, Title: "Flexible"},
	}
	separators = []store.StatusValue{
		{Value: "-", Title: "-"},
		{Value: "_", Title: "_"},
		{Value: ".", Title: "."},
		{Value: "/", Title: "/"},
	}
	dateParts = []store.StatusValue{
		{Value: store.DateYear, Title: "YYYY"},
		{Value: store.DateMonth, Title: "YYYYMM"},
		{Value: store.DateDay, Title: "YYYYMMDD"},
		{Value: store.DateMonthDash, Title: "YYYY-MM"},
		{Value: store.DateDayDash, Title: "YYYY-MM-DD"},
	}
	counterTypes = []store.StatusValue{
		{Value: store.CounterNumeric, Title: "Numeric (0-9)"},
		{Value: store.CounterHex, Title: "Hexadecimal (0-9, A-F)"},
		{Value: store.CounterAlphanumeric, Title: "Alphanumeric (0-9, A-Z)"},
		{Value: store.CounterSafe, Title: "Safe alphanumeric (no I, L, O, Q)"},
	}
)

func numberRangeList() *List {
	datePartSet := []string{store.DateYear, store.DateMonth, store.DateDay}
	codeRanges := make([]any, len(store.CodeRanges))
	for i, c := range store.CodeRanges {
		codeRanges[i] = c
	}
	return &List{
		ID:         store.CollNumberRange,
		Collection: store.CollNumberRange,
		Title:      "Number ranges",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				{Name: "description", Title: "Description", Type: TypeString, MinLength: 1, MaxLength: 100},
				{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Default: store.RangeFlexible, Options: rangeTypes},
				{Name: "ssccExtension", Title: "Extension digit", Type: TypeInt, Min: "0", Max: "9", Default: int64(0),
					ShownIf: "type", ShownFor: []string{store.RangeSSCC}},
				{Name: "ssccCompanyPrefix", Title: "GS1 company prefix", Type: TypeString, Pattern: "^[0-9]{7,10}$", Description: "7 to 10 digits",
					ShownIf: "type", ShownFor: []string{store.RangeSSCC}},
				{Name: "prefix", Title: "Prefix", Type: TypeCode, Pattern: "^[A-Z0-9][A-Z0-9_.-]{0,11}$", MaxLength: 12,
					ShownIf: "type", ShownFor: []string{store.RangeFlexible}},
				{Name: "separator", Title: "Separator", Type: TypeChoice, Options: separators,
					ShownIf: "type", ShownFor: []string{store.RangeFlexible}},
				{Name: "datePart", Title: "Date", Type: TypeChoice, Options: dateParts,
					ShownIf: "type", ShownFor: []string{store.RangeFlexible}},
				{Name: "counter", Title: "Counter", Type: TypeChoice, Default: store.CounterNumeric, Options: counterTypes,
					ShownIf: "type", ShownFor: []string{store.RangeFlexible}},
				{Name: "fixedLength", Title: "Fixed length", Type: TypeBool, Default: false,
					ShownIf: "type", ShownFor: []string{store.RangeFlexible}},
				{Name: "length", Title: "Counter length", Type: TypeInt, Min: "1", Max: "12", ShownIf: "fixedLength"},
				{Name: "last", Title: "Last counter value", Type: TypeCode, Pattern: "^[0-9A-Z]{1,32}$", MaxLength: 32,
					ShownIf: "type", ShownFor: []string{store.RangeSSCC, store.RangeFlexible}},
				{Name: "period", Title: "Date of the last counter value", Type: TypeString, Pattern: "^[0-9]{4}(-?[0-9]{2}){0,2}$", ReadOnly: true, Hidden: true,
					ShownIf: "datePart", ShownFor: datePartSet},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "description"},
		Unique:      []string{"code"},
		// The ranges YaWMS draws codes from: -init would start them again.
		Locks: []Lock{{Field: "code", Values: codeRanges, DeleteOnly: true}},
		verify: func(_ context.Context, _ *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
			return verifyNumberRange(r), nil
		},
		onSave: lastEntered,
	}
}

// lastEntered is the onSave of base.numberrange: a last counter value that
// is entered counts for today, so the date of the last one (period) goes,
// and the next number goes on from it instead of starting again at 1.
func lastEntered(ch Changes, create bool) Changes {
	if !hasKey(ch.Set, "last") && !slices.Contains(ch.Unset, "last") {
		return ch
	}
	ch.Set = slices.DeleteFunc(ch.Set, func(e bson.E) bool { return e.Key == "period" })
	if !create && !slices.Contains(ch.Unset, "period") {
		ch.Unset = append(ch.Unset, "period")
	}
	return ch
}

// verifyNumberRange checks what the type of a range needs: an SSCC its
// company prefix (without an extension digit it is 0), a flexible range its
// counter and, with a fixed length, the length; the last counter value of
// the counter's characters and within what the range can count to.
// A flexible number has at most 32 characters. The numbers of a range YaWMS
// draws codes from must be codes (UUIDs are, without their dashes).
func verifyNumberRange(r Row) map[string]string {
	errs := map[string]string{}
	str := func(k string) string { s, _ := r[k].(string); return s }
	num := func(k string) (int64, bool) { n, ok := r[k].(int64); return n, ok }
	nr := store.NumberRange{Type: str("type"), Counter: str("counter"), SSCCCompanyPrefix: str("ssccCompanyPrefix"),
		Prefix: str("prefix"), Separator: str("separator"), DatePart: str("datePart"), Fixed: r["fixedLength"] == true, Last: str("last")}
	nr.Length, _ = num("length")
	switch nr.Type {
	case store.RangeSSCC:
		if nr.SSCCCompanyPrefix == "" {
			errs["ssccCompanyPrefix"] = ReasonRequired
		}
	case store.RangeFlexible:
		if nr.Counter == "" {
			errs["counter"] = ReasonRequired
		}
		switch {
		case nr.Fixed && nr.Length == 0:
			errs["length"] = ReasonRequired
		case nr.Fixed && nr.PartsLength()+int(nr.Length) > store.MaxNumberLength:
			errs["length"] = ReasonTooLarge
		}
		if slices.Contains(store.CodeRanges, str("code")) && nr.Separator == "/" {
			errs["separator"] = ReasonNotForCodes
		}
	}
	if nr.Counts() && len(errs) == 0 {
		switch _, err := nr.LastNumber(); {
		case errors.Is(err, store.ErrCounterInvalid):
			errs["last"] = ReasonInvalid
		case err != nil:
			errs["last"] = ReasonTooLarge
		}
	}
	return errs
}
