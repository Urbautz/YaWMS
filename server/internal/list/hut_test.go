package list

import (
	"encoding/json"
	"errors"
	"maps"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// huType is a valid handling unit type as a row: 600 × 400 × 300 mm outside.
func huType(loadType string, load ...int64) Row {
	r := Row{"code": "BOX", "loadType": loadType,
		"outside.lengthMm": int64(600), "outside.widthMm": int64(400), "outside.heightMm": int64(300),
		"loadSpace.lengthMm": int64(580), "loadSpace.widthMm": int64(380), "loadSpace.heightMm": int64(280)}
	for i, d := range []string{"lengthMm", "widthMm", "heightMm"}[:len(load)] {
		r["loadSpace."+d] = load[i]
	}
	return r
}

func TestVerifyHUType(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  Row
		want map[string]string
	}{
		{"inside, within", huType(loadInside), map[string]string{}},
		{"inside, equal", huType(loadInside, 600, 400, 300), map[string]string{}},
		{"inside, too high", huType(loadInside, 580, 380, 301), map[string]string{"loadSpace.heightMm": ReasonExceedsOutside}},
		{"on top, load height above the unit", huType(loadOnTop, 600, 400, 1800), map[string]string{}},
		{"on top, overhang", huType(loadOnTop, 601, 401, 1800),
			map[string]string{"loadSpace.lengthMm": ReasonExceedsOutside, "loadSpace.widthMm": ReasonExceedsOutside}},
	} {
		got, err := verifyHUType(t.Context(), nil, bson.ObjectID{}, tc.row)
		if err != nil || !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

// TestHUTypeValidate: measures and weights are whole numbers in mm and mg,
// the defaults fill in a new type, and the merged state of a change counts.
func TestHUTypeValidate(t *testing.T) {
	l, ok := testCatalog(t).Get(store.CollHUType)
	if !ok {
		t.Fatal("list mas.hut missing")
	}
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	ch, err := l.Validate(vals(`{"code":"BOX","name":"Box","outside.lengthMm":600,"outside.widthMm":400,"outside.heightMm":300,
		"loadSpace.lengthMm":580,"loadSpace.widthMm":380,"loadSpace.heightMm":280,"taraMg":"350000","maxLoadMg":20000000}`), true)
	if err != nil {
		t.Fatal(err)
	}
	r := Row{}.with(ch)
	if r["loadType"] != loadInside || r["maxStack"] != int64(1) || r["reusable"] != true || r["deleteWhenEmpty"] != false ||
		r["flexible.height"] != false || r["taraMg"] != int64(350000) || r["active"] != true {
		t.Errorf("new type = %v", r)
	}

	_, err = l.Validate(vals(`{"outside.lengthMm":"600.5","taraMg":-1,"maxLoadMg":0}`), false)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Fields["outside.lengthMm"] != ReasonInvalid || ve.Fields["taraMg"] != ReasonTooSmall ||
		ve.Fields["maxLoadMg"] != ReasonNotPositive {
		t.Errorf("fractions and limits: %v", err)
	}
	if _, err = l.Validate(vals(`{"code":"X","name":"X"}`), true); !errors.As(err, &ve) || ve.Fields["outside.heightMm"] != ReasonRequired ||
		ve.Fields["taraMg"] != ReasonRequired || ve.Fields["owner"] != "" {
		t.Errorf("required: %v", err)
	}

	// A change to inside is checked against the stored measures.
	ch, err = l.Validate(vals(`{"loadType":"inside"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := verifyHUType(t.Context(), nil, bson.ObjectID{}, huType(loadOnTop, 600, 400, 1800).with(ch))
	if got["loadSpace.heightMm"] != ReasonExceedsOutside {
		t.Errorf("on top to inside: %v", got)
	}
}

func TestRowWith(t *testing.T) {
	r := Row{"a": int64(1), "b": "x"}
	got := r.with(Changes{Set: bson.D{{Key: "a", Value: int32(2)}, {Key: "c", Value: bson.A{"X"}}}, Unset: []string{"b"}})
	if got["a"] != int64(2) || got["b"] != nil || len(rowCodes(got["c"])) != 1 || r["a"] != int64(1) || r["b"] != "x" {
		t.Errorf("with = %v, row = %v", got, r)
	}
}
