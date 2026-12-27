package store

import (
	"errors"
	"regexp"
	"testing"
	"time"
)

func TestCheckDigit(t *testing.T) {
	for digits, want := range map[string]int{
		"400638133393":      1, // GTIN-13 4006381333931
		"629104150021":      3, // GTIN-13 6291041500213
		"00000000000000000": 0,
	} {
		if got := CheckDigit(digits); got != want {
			t.Errorf("CheckDigit(%s) = %d, want %d", digits, got, want)
		}
	}
}

func TestNumberRangeFormat(t *testing.T) {
	for _, c := range []struct {
		r      NumberRange
		n      int64
		period string
		want   string
	}{
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric}, 7, "", "7"},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Fixed: true, Length: 6, Prefix: "WE-"}, 42, "", "WE-000042"},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Fixed: true, Length: 4, DatePart: DateYear}, 1, "2026", "20260001"},
		{NumberRange{Type: RangeFlexible, Counter: CounterHex, Fixed: true, Length: 4}, 255, "", "00FF"},
		{NumberRange{Type: RangeFlexible, Counter: CounterHex, Fixed: true, Length: 6, Prefix: "WF", Separator: "-", DatePart: DateMonth}, 10542908, "202612", "WF-202612-A0DF3C"},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Fixed: true, Length: 4, Prefix: "RE", Separator: "/"}, 7, "", "RE/0007"},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Separator: "."}, 7, "20261227", "20261227.7"},
		{NumberRange{Type: RangeFlexible, Counter: CounterAlphanumeric}, 36, "", "10"},
		{NumberRange{Type: RangeFlexible, Counter: CounterAlphanumeric, Fixed: true, Length: 3}, 35, "", "00Z"},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Fixed: true, Length: 3}, 0, "", "000"},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Fixed: true, Length: 3}, 18, "", "00J"},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Fixed: true, Length: 3}, 32, "", "010"},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe}, 31, "", "Z"},
		// The example of the GS1 General Specifications: extension 1, company
		// prefix 0614141, serial reference 123456789, check digit 7.
		{NumberRange{Type: RangeSSCC, SSCCExtension: 1, SSCCCompanyPrefix: "0614141"}, 123456789, "", "106141411234567897"},
		{NumberRange{Type: RangeSSCC, SSCCCompanyPrefix: "0614141"}, 1, "", "006141410000000012"},
		{NumberRange{Type: RangeSSCC, SSCCExtension: 3, SSCCCompanyPrefix: "4012345000"}, 123456, "", "340123450001234565"},
	} {
		got, err := c.r.Format(c.n, c.period)
		if err != nil || got != c.want {
			t.Errorf("%+v Format(%d, %q) = %q, %v; want %q", c.r, c.n, c.period, got, err, c.want)
		}
		if c.r.Type == RangeSSCC && (len(got) != 18 || CheckDigit(got[:17]) != int(got[17]-'0')) {
			t.Errorf("SSCC %s: not 18 digits with its check digit", got)
		}
	}
}

func TestNumberRangeSafeCounter(t *testing.T) {
	for _, c := range counterDigits[CounterSafe] {
		switch c {
		case 'I', 'L', 'O', 'Q':
			t.Errorf("safe counter has %c", c)
		}
	}
}

func TestNumberRangeNext(t *testing.T) {
	at := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	r := NumberRange{Type: RangeFlexible, Counter: CounterNumeric, DatePart: DateMonth, Last: "41", Period: "202612"}
	if n, p, err := r.Next(at); n != 42 || p != "202612" || err != nil {
		t.Errorf("same month: %d %q %v", n, p, err)
	}
	// The same moment in Berlin is in January: the counter starts again.
	berlin := time.FixedZone("CET", 3600)
	if n, p, err := r.Next(at.In(berlin)); n != 1 || p != "202701" || err != nil {
		t.Errorf("new month: %d %q %v", n, p, err)
	}
	// Entered without its date: it counts for this month.
	r.Period = ""
	if n, p, err := r.Next(at); n != 42 || p != "202612" || err != nil {
		t.Errorf("entered: %d %q %v", n, p, err)
	}
	// Without a date part the counter goes on.
	r = NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Last: "41"}
	if n, p, err := r.Next(at); n != 42 || p != "" || err != nil {
		t.Errorf("no date: %d %q %v", n, p, err)
	}
	// A length of 2 in hex ends at FF.
	r = NumberRange{Type: RangeFlexible, Counter: CounterHex, Fixed: true, Length: 2, Last: "FF"}
	if _, _, err := r.Next(at); !errors.Is(err, ErrRangeExhausted) {
		t.Errorf("hex FF: %v, want exhausted", err)
	}
	// Without a length the number ends at 32 characters: 32 - 12 - 1 - 8 - 1
	// leaves 10 digits.
	r = NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Prefix: "ABCDEFGHIJKL", Separator: "-", DatePart: DateDay, Period: "20261231", Last: "9999999998"}
	if n, _, err := r.Next(at); n != 9999999999 || err != nil {
		t.Errorf("10 digits: %d %v", n, err)
	}
	r.Last = "9999999999"
	if _, _, err := r.Next(at); !errors.Is(err, ErrRangeExhausted) {
		t.Errorf("11 digits: %v, want exhausted", err)
	}
	// A 10 digit company prefix leaves 6 digits of serial reference.
	r = NumberRange{Type: RangeSSCC, SSCCCompanyPrefix: "4012345000", Last: "999999"}
	if _, _, err := r.Next(at); !errors.Is(err, ErrRangeExhausted) {
		t.Errorf("SSCC: %v, want exhausted", err)
	}
}

// TestNumberRangeLast: the last counter value is read in the counter's
// characters, with or without its padding.
func TestNumberRangeLast(t *testing.T) {
	for _, c := range []struct {
		r    NumberRange
		want int64
		err  error
	}{
		{NumberRange{Type: RangeFlexible, Counter: CounterHex, Last: "A3F"}, 0xA3F, nil},
		{NumberRange{Type: RangeFlexible, Counter: CounterHex, Fixed: true, Length: 6, Last: "000A3F"}, 0xA3F, nil},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Last: "32"}, 98, nil},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Last: "10"}, 32, nil},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric}, 0, nil},
		{NumberRange{Type: RangeSSCC, SSCCCompanyPrefix: "0614141", Last: "000000042"}, 42, nil},
		{NumberRange{Type: RangeFlexible, Counter: CounterNumeric, Last: "A3F"}, 0, ErrCounterInvalid},
		{NumberRange{Type: RangeFlexible, Counter: CounterSafe, Last: "1O"}, 0, ErrCounterInvalid},
		{NumberRange{Type: RangeFlexible, Counter: CounterHex, Fixed: true, Length: 2, Last: "100"}, 0, ErrRangeExhausted},
		{NumberRange{Type: RangeFlexible, Counter: CounterAlphanumeric, Last: "ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"}, 0, ErrRangeExhausted},
	} {
		n, err := c.r.LastNumber()
		if n != c.want || !errors.Is(err, c.err) {
			t.Errorf("%+v: %d %v, want %d %v", c.r, n, err, c.want, c.err)
		}
	}
}

func TestStoredUUID(t *testing.T) {
	for in, want := range map[string]string{
		"01a2b683-7c00-7abc-8def-0123456789ab": "01A2B6837C007ABC8DEF0123456789AB",
		"01A2B683-7C00-7ABC-8DEF-0123456789AB": "01A2B6837C007ABC8DEF0123456789AB",
		"01A2B6837C007ABC8DEF0123456789AB":     "01A2B6837C007ABC8DEF0123456789AB",
		"WF-202612-A0DF3C":                     "WF-202612-A0DF3C",
		"01a2b683-7c00":                        "01a2b683-7c00",
	} {
		if got := StoredUUID(in); got != want {
			t.Errorf("StoredUUID(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestUUIDs(t *testing.T) {
	// 32 hex digits in upper case: a code.
	v4 := regexp.MustCompile(`^[0-9A-F]{12}4[0-9A-F]{3}[89AB][0-9A-F]{15}$`)
	v7 := regexp.MustCompile(`^[0-9A-F]{12}7[0-9A-F]{3}[89AB][0-9A-F]{15}$`)
	if a, b := NewUUID(), NewUUID(); !v4.MatchString(a) || a == b {
		t.Errorf("v4: %s %s", a, b)
	}
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	a, b := NewUUID7(at), NewUUID7(at.Add(time.Millisecond))
	if !v7.MatchString(a) || !(a < b) {
		t.Errorf("v7: %s %s: not sorted by date", a, b)
	}
	// 2026-12-27T08:00Z is 1798358400000 ms, 0x01a2b6837c00.
	if a[:12] != "01A2B6837C00" {
		t.Errorf("v7 time: %s", a)
	}
}
