package list

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRelativeDay(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	// 23:30 UTC on Tuesday 31 March is already Wednesday 1 April in Berlin.
	now := time.Date(2026, 3, 31, 21, 30, 0, 0, time.UTC).Add(2 * time.Hour)
	for _, c := range []struct{ in, want string }{
		{"today", "2026-04-01"},
		{" TODAY ", "2026-04-01"},
		{"today-1d", "2026-03-31"},
		{"today-6d", "2026-03-26"},
		{"today+2w", "2026-04-15"},
		{"today-1m", "2026-03-01"},
		{"today+1y", "2027-04-01"},
		{"weekStart", "2026-03-30"}, // Monday
		{"weekend", "2026-04-05"},
		{"weekStart-1w", "2026-03-23"},
		{"weekStart+2d", "2026-04-01"}, // a smaller unit: from the anchor
		{"monthStart", "2026-04-01"},
		{"monthEnd", "2026-04-30"},
		{"monthStart-1m", "2026-03-01"},
		{"monthEnd-1m", "2026-03-31"},
		{"monthEnd-2m", "2026-02-28"},
		{"monthStart+14d", "2026-04-15"},
		{"yearStart", "2026-01-01"},
		{"yearEnd", "2026-12-31"},
		{"yearEnd-1y", "2025-12-31"},
		{"yearStart+2m", "2026-03-01"},
	} {
		if got, ok := relativeDay(c.in, now, berlin); !ok || got != c.want {
			t.Errorf("relativeDay(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	if got, _ := relativeDay("today", now, time.UTC); got != "2026-03-31" {
		t.Errorf("today in UTC = %s", got)
	}
	// A shorter month: the last day of it.
	end := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct{ in, want string }{{"today-1m", "2026-02-28"}, {"monthEnd-1m", "2026-02-28"}, {"today+1m", "2026-04-30"}} {
		if got, _ := relativeDay(c.in, end, time.UTC); got != c.want {
			t.Errorf("relativeDay(%q) on 31 March = %q; want %q", c.in, got, c.want)
		}
	}
	if got, _ := relativeDay("today+1y", time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC), time.UTC); got != "2029-02-28" {
		t.Errorf("29 February + 1y = %s", got)
	}
	for _, s := range []string{"", "tomorrow", "today-7", "today - 7d", "today-10000d", "today-7x", "2026-01-01", "monthStart-1m-1d"} {
		if got, ok := relativeDay(s, now, berlin); ok {
			t.Errorf("relativeDay(%q) = %q, want none", s, got)
		}
	}
}

func TestRelativeDayInFilters(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	c := &compiler{loc: berlin, now: time.Date(2026, 1, 10, 23, 30, 0, 0, time.UTC)} // 11 January in Berlin
	start, end, reason := c.timeValue(json.RawMessage(`"today-1d"`))
	if reason != "" || !start.Equal(time.Date(2026, 1, 9, 23, 0, 0, 0, time.UTC)) || !end.Equal(time.Date(2026, 1, 10, 23, 0, 0, 0, time.UTC)) {
		t.Errorf("timeValue(today-1d) = %v, %v, %q", start, end, reason)
	}
	if v, reason := c.parseValue(&Field{Type: TypeDate}, json.RawMessage(`"monthStart"`)); v != "2026-01-01" || reason != "" {
		t.Errorf("parseValue(date, monthStart) = %v, %q", v, reason)
	}
	if _, reason := c.parseValue(&Field{Type: TypeDate}, json.RawMessage(`"someday"`)); reason != ReasonValue {
		t.Errorf("parseValue(date, someday): %q", reason)
	}
	if _, reason := c.parseValue(&Field{Type: TypeString}, json.RawMessage(`"today"`)); reason != "" {
		t.Errorf("a text may be the word today: %q", reason)
	}
}
