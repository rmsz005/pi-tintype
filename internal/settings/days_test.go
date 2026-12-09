package settings

import (
	"strings"
	"testing"
	"time"
)

func localAt(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

// A day that starts at 18:02: the Day number changes then, and a
// day is named after the date it starts on.
func TestDaysStartWhenTheOwnerSays(t *testing.T) {
	s := Defaults()
	s.Days.Start = "18:02"
	s.Plantings = []Planting{{Name: "old", Day1: "2026-08-01", End: "2026-09-20"}, {Name: "Tomatoes", Day1: "2026-09-26"}}
	for _, c := range []struct {
		t, day, planting string
		n                int
	}{
		{"2026-09-26 18:02", "2026-09-26", "Tomatoes", 1},
		{"2026-09-27 18:01", "2026-09-26", "Tomatoes", 1}, // still the 26th's day
		{"2026-09-27 18:02", "2026-09-27", "Tomatoes", 2},
		{"2026-10-06 21:04", "2026-10-06", "Tomatoes", 11},
		{"2026-09-26 12:00", "2026-09-25", "", 0}, // before Day 1
		{"2026-09-20 20:00", "2026-09-20", "old", 51},
		{"2026-09-21 20:00", "2026-09-21", "", 0}, // between plantings
	} {
		if i, d := s.PlantingIndexAt(localAt(c.t)); (i == 0) != (c.planting == "") || d != c.n || (i > 0 && s.Plantings[i-1].Name != c.planting) {
			t.Errorf("%s: PlantingIndexAt = %d, %d; want %q day %d", c.t, i, d, c.planting, c.n)
		}
		g, n, ok := s.PlantingAt(localAt(c.t))
		if s.DayOf(localAt(c.t)) != c.day || g.Name != c.planting || n != c.n || ok != (c.planting != "") {
			t.Errorf("%s: day %s, planting %q day %d; want %s, %q day %d", c.t, s.DayOf(localAt(c.t)), g.Name, n, c.day, c.planting, c.n)
		}
	}
	if n := s.NextDayStart(localAt("2026-10-06 21:04")); !n.Equal(localAt("2026-10-07 18:02")) {
		t.Errorf("next day starts %v", n)
	}
	if n := s.NextDayStart(localAt("2026-10-06 09:00")); !n.Equal(localAt("2026-10-06 18:02")) {
		t.Errorf("next day starts %v", n)
	}
	m := Defaults() // midnight
	if _, n, _ := (Settings{Plantings: []Planting{{Name: "g", Day1: "2026-10-01"}}}).PlantingAt(localAt("2026-10-01 00:00")); n != 1 || m.DayOf(localAt("2026-10-01 23:59")) != "2026-10-01" {
		t.Errorf("midnight days: Day %d", n)
	}
}

func TestPlantingsAreChecked(t *testing.T) {
	for _, c := range []struct {
		plantings []Planting
		want      string
	}{
		{[]Planting{{Name: "a", Day1: "2026-09-01"}, {Name: "b", Day1: "2026-10-01"}}, "only one planting can be running"},
		{[]Planting{{Name: "a", Day1: "2026-09-01", End: "2026-09-10"}, {Name: "b", Day1: "2026-09-05"}}, "overlap"},
		{[]Planting{{Name: " ", Day1: "2026-09-01"}}, "a name"},
		{[]Planting{{Name: "a", Day1: "1 Sep"}}, "must be a date"},
		{[]Planting{{Name: "a", Day1: "2026-09-10", End: "2026-09-01"}}, "on or after Day 1"},
	} {
		s := Defaults()
		s.Plantings = c.plantings
		if err := s.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.plantings, err, c.want)
		}
	}
	s := Defaults()
	s.Days = Days{Start: "18:02", Scope: "age"}
	s.Plantings = []Planting{{Name: " Tomatoes ", Day1: "2026-09-26"}, {Name: "old", Day1: "2026-08-01", End: "2026-09-20"}}
	if err := s.Validate(); err != nil || s.Plantings[0].Name != "Tomatoes" {
		t.Errorf("valid plantings: %v (%q)", err, s.Plantings[0].Name)
	}
	s.Days.Start = "25:00"
	if err := s.Validate(); err == nil {
		t.Error("25:00 accepted")
	}
}
