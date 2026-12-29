package menus

import (
	"testing"
	"time"
	_ "time/tzdata"
)

// The menu page has the same cases in orderHours.test.js; keep them in step.
func TestHours(t *testing.T) {
	sofia, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		t.Fatal(err)
	}
	h := Hours{
		"mon": {{"18:00", "22:00"}, {"10:00", "14:30"}}, // in any order
		"fri": {{"18:00", "02:00"}},
		"sun": {{"00:00", "00:00"}}, // all day
	}
	// 2026-12-28 is a Monday.
	for _, c := range []struct {
		at   string
		open bool
		next string
	}{
		{"2026-12-28 09:59", false, "2026-12-28 10:00"},
		{"2026-12-28 10:00", true, "2026-12-28 18:00"},
		{"2026-12-28 14:29", true, "2026-12-28 18:00"},
		{"2026-12-28 14:30", false, "2026-12-28 18:00"},
		{"2026-12-28 22:00", false, "2027-01-01 18:00"}, // Friday
		{"2026-12-29 12:00", false, "2027-01-01 18:00"},
		{"2027-01-01 23:30", true, "2027-01-03 00:00"},
		{"2027-01-02 01:59", true, "2027-01-03 00:00"},
		{"2027-01-02 02:00", false, "2027-01-03 00:00"},
		{"2027-01-03 00:00", true, "2027-01-04 10:00"},
		{"2027-01-03 23:59", true, "2027-01-04 10:00"},
		{"2027-01-04 00:00", false, "2027-01-04 10:00"},
	} {
		at, err := time.ParseInLocation("2006-01-02 15:04", c.at, sofia)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.OpenAt(at.Add(30 * time.Second)); got != c.open {
			t.Errorf("%s: open %v, want %v", c.at, got, c.open)
		}
		if next, ok := h.NextOpening(at); !ok || next.Format("2006-01-02 15:04") != c.next {
			t.Errorf("%s: next opening %v, want %s", c.at, next, c.next)
		}
	}

	at := time.Date(2026, 12, 28, 12, 0, 0, 0, sofia)
	for name, none := range map[string]Hours{"nil": nil, "empty day": {"mon": {}}, "unreadable": {"mon": {{"", ""}, {"25:00", "26:00"}}}} {
		if none.OpenAt(at) {
			t.Errorf("%s: open without hours", name)
		}
		if _, ok := none.NextOpening(at); ok {
			t.Errorf("%s: opens without hours", name)
		}
	}
	// Open once a week, and it has just closed: that's a week ahead.
	once := Hours{"mon": {{"10:00", "11:00"}}}
	if next, ok := once.NextOpening(at); !ok || next.Format("2006-01-02 15:04") != "2027-01-04 10:00" {
		t.Errorf("once a week: got %v", next)
	}
}
