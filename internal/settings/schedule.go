package settings

import (
	"errors"
	"fmt"
	"time"
)

const dayMinutes = 24 * 60

// span returns a period's minutes of the day as [from, to) on a 0..2880
// line: periods crossing midnight end after 1440. Start == End is all day.
func (p Period) span() (from, to int, ok bool) {
	from, ok1 := ParseHHMM(p.Start)
	to, ok2 := ParseHHMM(p.End)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	if to <= from {
		to += dayMinutes
	}
	return from, to, true
}

// covers reports whether the minute of the day m (0..1439) is in the period.
func (p Period) covers(m int) bool {
	from, to, ok := p.span()
	if !ok {
		return false
	}
	return (m >= from && m < to) || (m+dayMinutes >= from && m+dayMinutes < to)
}

func (s *Settings) validatePeriods() error {
	if len(s.Periods) > MaxPeriods {
		return fmt.Errorf("at most %d periods", MaxPeriods)
	}
	var taken [dayMinutes]int // period number + 1 covering each minute
	var errs []error
	for i, p := range s.Periods {
		n := i + 1
		from, to, ok := p.span()
		if !ok {
			errs = append(errs, fmt.Errorf("period %d: start and end must be HH:MM", n))
			continue
		}
		if to-from == dayMinutes && len(s.Periods) > 1 {
			errs = append(errs, fmt.Errorf("period %d covers the whole day, so it must be the only one", n))
		}
		if _, ok := s.Profiles[p.Profile]; !ok {
			errs = append(errs, fmt.Errorf("period %d: profile %q doesn't exist", n, p.Profile))
		}
		if p.IntervalMin < 1 || p.IntervalMin > dayMinutes {
			errs = append(errs, fmt.Errorf("period %d: interval must be 1-1440 minutes", n))
		}
		if p.MinLux < 0 {
			errs = append(errs, fmt.Errorf("period %d: minimum lux can't be negative", n))
		}
		for m := from; m < to; m++ {
			if other := taken[m%dayMinutes]; other != 0 {
				errs = append(errs, fmt.Errorf("periods %d and %d overlap", other, n))
				break
			}
			taken[m%dayMinutes] = n
		}
	}
	return errors.Join(errs...)
}

func minuteOfDay(t time.Time) int { return t.Hour()*60 + t.Minute() }

// PeriodAt returns the index of the period in force at t, or -1 outside
// every period.
func (s Settings) PeriodAt(t time.Time) int {
	m := minuteOfDay(t)
	for i, p := range s.Periods {
		if p.covers(m) {
			return i
		}
	}
	return -1
}

// ProfileAt is the name of the profile in force at t: the period's, or the
// default profile outside every period.
func (s Settings) ProfileAt(t time.Time) string {
	if i := s.PeriodAt(t); i >= 0 {
		return s.Periods[i].Profile
	}
	return s.DefaultProfile
}

// ShotDue reports whether an interval photo is due at minute t (seconds
// ignored): t is in a period with photos on and a whole number of intervals
// after the period's start.
func (s Settings) ShotDue(t time.Time) (Period, bool) {
	i := s.PeriodAt(t)
	if i < 0 || !s.Periods[i].Photos {
		return Period{}, false
	}
	p := s.Periods[i]
	from, _ := ParseHHMM(p.Start)
	since := (minuteOfDay(t) - from + dayMinutes) % dayMinutes
	return p, since%p.IntervalMin == 0
}

// NextShot returns the first minute strictly after t when an interval photo
// is due, within the next two days; false if none is scheduled.
func (s Settings) NextShot(t time.Time) (time.Time, Period, bool) {
	next := t.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 2*dayMinutes; i++ {
		c := next.Add(time.Duration(i) * time.Minute)
		if p, ok := s.ShotDue(c); ok {
			return c, p, true
		}
	}
	return time.Time{}, Period{}, false
}

// NextBoundary returns the first minute strictly after t when the profile in
// force changes; false if it never does.
func (s Settings) NextBoundary(t time.Time) (time.Time, bool) {
	cur := s.ProfileAt(t)
	next := t.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < dayMinutes; i++ {
		c := next.Add(time.Duration(i) * time.Minute)
		if s.ProfileAt(c) != cur {
			return c, true
		}
	}
	return time.Time{}, false
}
