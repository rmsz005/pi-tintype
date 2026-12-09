// Package timelapse takes the interval photos: in each period of the daily
// schedule that has photos on, one every IntervalMin minutes counted from the
// period's start, dropping frames darker than the period's MinLux. It knows
// nothing about cameras or HTTP; the camera uses the period's profile.
package timelapse

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// State is what the dashboard shows about the schedule.
type State struct {
	NextRun     int64  `json:"nextRun"`     // 0 = no photos scheduled
	NextProfile string `json:"nextProfile"` // profile of the next photo
	LastRun     int64  `json:"lastRun"`
	LastResult  string `json:"lastResult"`
}

type Scheduler struct {
	settings *settings.Store
	capture  func() (photos.Photo, error)
	discard  func(name string)
	wakeup   chan struct{}

	// Called before each photo, each its lead ahead: the camera's warm-up
	// (so it's settled, and the photo on time, when the slot comes) and the
	// before-photo hook. Longest lead first.
	before []beforePhoto

	mu    sync.Mutex
	state State
}

// New makes a scheduler that takes photos with capture and deletes frames
// that turned out too dark with discard. It follows the settings by itself.
func New(st *settings.Store, capture func() (photos.Photo, error), discard func(name string)) *Scheduler {
	t := &Scheduler{settings: st, capture: capture, discard: discard, wakeup: make(chan struct{}, 1)}
	st.Subscribe("timelapse", func(old, cur settings.Settings) error {
		t.wake() // the schedule may have changed
		return nil
	})
	return t
}

type beforePhoto struct {
	lead time.Duration
	fn   func()
}

// Before makes the scheduler call fn lead before each photo (fn must return
// quickly). Set them before Run.
func (t *Scheduler) Before(lead time.Duration, fn func()) {
	t.before = append(t.before, beforePhoto{lead, fn})
	sort.SliceStable(t.before, func(i, j int) bool { return t.before[i].lead > t.before[j].lead })
}

// WarmUp is Before for the camera's warm-up.
func (t *Scheduler) WarmUp(lead time.Duration, fn func()) { t.Before(lead, fn) }

// wake makes the scheduler recompute its next photo.
func (t *Scheduler) wake() {
	select {
	case t.wakeup <- struct{}{}:
	default:
	}
}

func (t *Scheduler) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}

// Run schedules photos forever; start it on its own goroutine.
func (t *Scheduler) Run() {
	for {
		next, period, ok := t.settings.Get().NextShot(time.Now())
		t.mu.Lock()
		t.state.NextRun, t.state.NextProfile = 0, ""
		if ok {
			t.state.NextRun, t.state.NextProfile = next.Unix(), period.Profile
		}
		t.mu.Unlock()

		wait := time.Hour // nothing scheduled: re-check now and then
		if ok {
			wait = time.Until(next)
		}
		woken := false
		for _, b := range t.before { // longest lead first
			if !ok || time.Until(next) <= b.lead {
				continue // too late for this one (it's just after a wake-up)
			}
			select {
			case <-time.After(time.Until(next) - b.lead):
				b.fn()
			case <-t.wakeup:
				woken = true
			}
			if woken {
				break
			}
		}
		if woken {
			continue
		}
		if ok {
			wait = time.Until(next)
		}
		select {
		case <-time.After(wait):
		case <-t.wakeup:
			continue
		}
		if !ok {
			continue
		}
		period, due := t.settings.Get().ShotDue(next) // still due with the current settings?
		if !due {
			continue
		}
		result := t.frame(period.MinLux)
		if strings.HasPrefix(result, "failed:") {
			sdlog.Errorf("timelapse: %s", result)
		} else {
			sdlog.Infof("timelapse: %s", result)
		}
		t.mu.Lock()
		t.state.LastRun, t.state.LastResult = time.Now().Unix(), result
		t.mu.Unlock()
	}
}

// frame takes one timelapse photo and says what became of it.
func (t *Scheduler) frame(minLux float64) string {
	p, err := t.capture()
	switch {
	case err != nil:
		return "failed: " + err.Error()
	case minLux > 0 && p.Lux < minLux:
		t.discard(p.Name)
		return fmt.Sprintf("skipped, too dark (%.0f lux)", p.Lux)
	default:
		return "saved " + p.Name
	}
}
