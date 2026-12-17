package acquisition

import (
	"strconv"
	"strings"
	"time"
)

// Precision of a MusicBrainz release date.
const (
	precisionNone  = 0
	precisionYear  = 1
	precisionMonth = 2
	precisionDay   = 3
)

// relDate is a release date as MusicBrainz knows it: "2026", "2026-03" or
// "2026-03-14". A partial date covers a period: Start is its first day, End
// its last. Which of the two counts depends on the question, see the methods.
type relDate struct {
	Start, End time.Time
	Precision  int
}

// parseRelDate reads a release date. Dates MusicBrainz doesn't have, and
// ones that make no sense, give ok = false.
func parseRelDate(s string) (relDate, bool) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, "-")
	if len(parts) == 0 || len(parts) > 3 || len(parts[0]) != 4 {
		return relDate{}, false
	}
	y, err := strconv.Atoi(parts[0])
	if err != nil || y < 1000 {
		return relDate{}, false
	}
	month := func(p string) (int, bool) {
		n, err := strconv.Atoi(p)
		return n, err == nil && len(p) == 2 && n >= 1 && n <= 12
	}
	switch len(parts) {
	case 1:
		return relDate{time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC), precisionYear}, true
	case 2:
		mo, ok := month(parts[1])
		if !ok {
			return relDate{}, false
		}
		start := time.Date(y, time.Month(mo), 1, 0, 0, 0, 0, time.UTC)
		return relDate{start, start.AddDate(0, 1, -1), precisionMonth}, true
	}
	mo, ok := month(parts[1])
	if !ok || len(parts[2]) != 2 {
		return relDate{}, false
	}
	d, err := strconv.Atoi(parts[2])
	if err != nil || d < 1 || d > 31 {
		return relDate{}, false
	}
	day := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	if day.Day() != d { // 31 February
		return relDate{}, false
	}
	return relDate{day, day, precisionDay}, true
}

// today is the date of t as a day at midnight UTC (dates here carry no zone).
func today(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Released reports whether the release can be out: its first possible day has
// come. A release dated "2026-12" counts from 1 December. Wanting a release a
// little early costs nothing, because the search backs off while nothing is found.
func (d relDate) Released(now time.Time) bool { return !d.Start.After(today(now)) }

// Upcoming is the opposite of Released: not even the first possible day has come.
func (d relDate) Upcoming(now time.Time) bool { return !d.Released(now) }

// NotBefore reports whether the release is no older than the day: its last
// possible day isn't earlier. A release dated "2026" is therefore as new as
// anything in 2026, which errs on the side of reporting it.
func (d relDate) NotBefore(day time.Time) bool { return !d.End.Before(today(day)) }
