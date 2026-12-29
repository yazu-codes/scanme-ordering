package menus

import (
	"fmt"
	"strings"
	"time"
)

// Hours are the times a place takes one kind of order, by weekday ("mon" to
// "sun"), on the place's clock. No times means closed.
type Hours map[string][]TimeRange

// TimeRange ends on the next day when Close isn't after Open.
type TimeRange struct {
	Open  string `json:"open"`
	Close string `json:"close"`
}

func (h Hours) on(day time.Weekday) []TimeRange {
	return h[strings.ToLower(day.String()[:3])]
}

// minutes returns -1 for anything that isn't a time of day, so a range that
// can't be read is closed.
func minutes(s string) int {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}

// OpenAt says whether orders are taken at t. The opening minute is open, the
// closing minute isn't. t must be in the place's time zone.
func (h Hours) OpenAt(t time.Time) bool {
	now := t.Hour()*60 + t.Minute()
	for _, r := range h.on(t.Weekday()) {
		from, to := minutes(r.Open), minutes(r.Close)
		if from >= 0 && to >= 0 && now >= from && (now < to || to <= from) {
			return true
		}
	}
	// What started yesterday and goes on after midnight.
	for _, r := range h.on((t.Weekday() + 6) % 7) {
		from, to := minutes(r.Open), minutes(r.Close)
		if from >= 0 && to >= 0 && to <= from && now < to {
			return true
		}
	}
	return false
}

// NextOpening is the next time after t that orders start, or false when there
// are no hours at all.
func (h Hours) NextOpening(t time.Time) (time.Time, bool) {
	for ahead := 0; ahead <= 7; ahead++ {
		var next time.Time
		for _, r := range h.on((t.Weekday() + time.Weekday(ahead)) % 7) {
			from := minutes(r.Open)
			if from < 0 || minutes(r.Close) < 0 {
				continue
			}
			at := time.Date(t.Year(), t.Month(), t.Day()+ahead, from/60, from%60, 0, 0, t.Location())
			if at.After(t) && (next.IsZero() || at.Before(next)) {
				next = at
			}
		}
		if !next.IsZero() {
			return next, true
		}
	}
	return time.Time{}, false
}
