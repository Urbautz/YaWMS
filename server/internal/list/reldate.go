package list

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Relative days: a filter value of a date or datetime field that names a
// day relative to today (in the time zone of the request) instead of a
// fixed one, so that a saved filter moves with the calendar. The same rules
// are in web/src/grid/reldate.ts.
//
//	value  = anchor [ ("+" | "-") count unit ]
//	anchor = today | weekStart | weekEnd | monthStart | monthEnd | yearStart | yearEnd
//	unit   = d | w | m | y   (days, weeks, months, years)
//
// Weeks start on Monday. A month or year added to a day past the end of the
// target month ends at its last day (31 March - 1m = 28 or 29 February).
// An offset in the unit of the anchor's period or a larger one moves the
// day first and takes the anchor of that day (monthEnd-1m: the end of last
// month); a smaller one moves from the anchor (monthStart+14d: the 15th).
// Case is ignored.

var relativeDayRe = regexp.MustCompile(`^(?i)(today|weekstart|weekend|monthstart|monthend|yearstart|yearend)(?:([+-])(\d{1,4})([dwmy]))?$`)

// maxRelativeCount is the largest count of an offset (9999 days … years).
const maxRelativeCount = 9999

// unitRank orders the units, and the anchors' periods among them.
var unitRank = map[string]int{"d": 0, "w": 1, "m": 2, "y": 3}

// isRelativeDay reports whether s is a relative day.
func isRelativeDay(s string) bool { return relativeDayRe.MatchString(strings.TrimSpace(s)) }

// relativeDay resolves the relative day s for now in loc: the day
// "YYYY-MM-DD"; false if s is no relative day.
func relativeDay(s string, now time.Time, loc *time.Location) (string, bool) {
	m := relativeDayRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	anchor := strings.ToLower(m[1])
	n := 0
	unit := "d"
	if m[2] != "" {
		n, _ = strconv.Atoi(m[3])
		if n > maxRelativeCount {
			return "", false
		}
		if m[2] == "-" {
			n = -n
		}
		unit = strings.ToLower(m[4])
	}
	y, mo, d := now.In(loc).Date()
	today := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC) // a calendar day, computed in UTC
	var day time.Time
	if anchor == "today" {
		day = addUnits(today, n, unit)
	} else {
		period, end := strings.CutSuffix(anchor, "end")
		if !end {
			period = strings.TrimSuffix(anchor, "start")
		}
		rank := map[string]int{"week": 1, "month": 2, "year": 3}[period]
		if unitRank[unit] >= rank {
			day = boundary(addUnits(today, n, unit), period, end)
		} else {
			day = addUnits(boundary(today, period, end), n, unit)
		}
	}
	return day.Format(time.DateOnly), true
}

// addUnits adds n days, weeks, months or years to the day t; months and
// years end at the last day of a shorter month.
func addUnits(t time.Time, n int, unit string) time.Time {
	switch unit {
	case "w":
		return t.AddDate(0, 0, 7*n)
	case "m", "y":
		months := n
		if unit == "y" {
			months = 12 * n
		}
		first := time.Date(t.Year(), t.Month()+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
		last := first.AddDate(0, 1, -1).Day()
		return time.Date(first.Year(), first.Month(), min(t.Day(), last), 0, 0, 0, 0, time.UTC)
	}
	return t.AddDate(0, 0, n)
}

// boundary returns the first (end: last) day of the week (from Monday),
// month or year of the day t.
func boundary(t time.Time, period string, end bool) time.Time {
	switch period {
	case "week":
		start := t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
		if end {
			return start.AddDate(0, 0, 6)
		}
		return start
	case "month":
		start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		if end {
			return start.AddDate(0, 1, -1)
		}
		return start
	}
	start := time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	if end {
		return time.Date(t.Year(), 12, 31, 0, 0, 0, 0, time.UTC)
	}
	return start
}
