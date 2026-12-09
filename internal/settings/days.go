package settings

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Days and plantings: a planting's age, "Day N", counted from a Day 1 the
// owner picks, in days that start at a time of their choosing, e.g. when the
// lights come on, not necessarily midnight.

// Days is when a new day starts, and what follows it.
type Days struct {
	Start string `json:"start"` // "HH:MM" ("" = midnight)
	// "all": the gallery's days, the day chips and the seek bar's ticks split
	// there too; "age": only the Day number does ("" = all).
	Scope string `json:"scope"`
}

// Planting is a stretch of the timelapse with a Day 1: one plant (or any
// subject) from Day1 to End. One runs at a time (End "").
type Planting struct {
	Name string `json:"name"`
	Day1 string `json:"day1"`          // YYYY-MM-DD
	End  string `json:"end,omitempty"` // its last day, YYYY-MM-DD ("" = running)
}

const (
	MaxPlantings = 50
	dateLayout   = "2006-01-02"
)

// DayStart is the minutes after midnight a new day starts at.
func (s Settings) DayStart() int {
	m, _ := ParseHHMM(s.Days.Start)
	return m
}

// DayOf is the day t belongs to (YYYY-MM-DD, named after the date it starts on).
func (s Settings) DayOf(t time.Time) string {
	return t.Add(-time.Duration(s.DayStart()) * time.Minute).Format(dateLayout)
}

// daysBetween counts calendar days from a to b (YYYY-MM-DD; negative if b is earlier).
func daysBetween(a, b string) int {
	ta, err1 := time.Parse(dateLayout, a)
	tb, err2 := time.Parse(dateLayout, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(tb.Sub(ta).Hours() / 24) // both UTC midnights: whole days
}

// PlantingAt is the planting t falls in and its Day number there (Day 1 = Day1's day).
func (s Settings) PlantingAt(t time.Time) (Planting, int, bool) {
	i, n := s.PlantingIndexAt(t)
	if i == 0 {
		return Planting{}, 0, false
	}
	return s.Plantings[i-1], n, true
}

// PlantingIndexAt is PlantingAt for the API: the planting's place in Plantings, counted from 1
// (0 = t is in no planting), and the Day number there (0 when in none).
func (s Settings) PlantingIndexAt(t time.Time) (index, day int) {
	d := s.DayOf(t)
	for i, g := range s.Plantings {
		if d >= g.Day1 && (g.End == "" || d <= g.End) {
			return i + 1, daysBetween(g.Day1, d) + 1
		}
	}
	return 0, 0
}

// NextDayStart is when the next day starts after t.
func (s Settings) NextDayStart(t time.Time) time.Time {
	m := s.DayStart()
	n := time.Date(t.Year(), t.Month(), t.Day(), m/60, m%60, 0, 0, t.Location())
	if !n.After(t) {
		n = time.Date(t.Year(), t.Month(), t.Day()+1, m/60, m%60, 0, 0, t.Location())
	}
	return n
}

func (s *Settings) validateDays() []error {
	var errs []error
	if s.Days.Start != "" {
		if _, ok := ParseHHMM(s.Days.Start); !ok {
			errs = append(errs, errors.New("a new day's start must be HH:MM"))
		}
	}
	if !oneOf(s.Days.Scope, "", "all", "age") {
		errs = append(errs, errors.New(`what follows the day's start must be "all" or "age"`))
	}
	if len(s.Plantings) > MaxPlantings {
		errs = append(errs, fmt.Errorf("at most %d plantings", MaxPlantings))
	}
	running := 0
	for i := range s.Plantings {
		g := &s.Plantings[i]
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" || len([]rune(g.Name)) > 40 {
			errs = append(errs, fmt.Errorf("planting %d: a name of 1 to 40 characters", i+1))
		}
		if _, err := time.Parse(dateLayout, g.Day1); err != nil {
			errs = append(errs, fmt.Errorf("planting %q: Day 1 must be a date (YYYY-MM-DD)", g.Name))
			continue
		}
		if g.End == "" {
			running++
		} else if _, err := time.Parse(dateLayout, g.End); err != nil || g.End < g.Day1 {
			errs = append(errs, fmt.Errorf("planting %q: its end must be a date on or after Day 1", g.Name))
		}
	}
	if running > 1 {
		errs = append(errs, errors.New("only one planting can be running: end the other first"))
	}
	// No two plantings on the same day.
	for i, a := range s.Plantings {
		for _, b := range s.Plantings[i+1:] {
			aEnd, bEnd := a.End, b.End
			if aEnd == "" {
				aEnd = "9999-12-31"
			}
			if bEnd == "" {
				bEnd = "9999-12-31"
			}
			if a.Day1 <= bEnd && b.Day1 <= aEnd {
				errs = append(errs, fmt.Errorf("plantings %q and %q overlap", a.Name, b.Name))
			}
		}
	}
	return errs
}
