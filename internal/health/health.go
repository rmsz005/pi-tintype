// Package health checks the camera on its own instead of finding
// out from a failed timelapse photo, and, when enabled, heals the Pi:
// restart ocellus, then reboot (at most once an hour, three times a day;
// forced if the clean reboot hangs, see healer.go).
// Its state is exposed as metrics; alerts come from whatever scrapes them.
package health

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Every is how often the camera is checked when all is well; Retry, after a
// failure.
var (
	Every = 5 * time.Minute
	Retry = time.Minute
)

// Self-healing thresholds.
const (
	RestartAfter = 3              // failures in a row before restarting ocellus
	RebootAfter  = 2              // more failures after that restart before rebooting
	RebootGap    = time.Hour      // at most one reboot an hour
	RebootsADay  = 3              // and three a day; then only report
	window       = 24 * time.Hour //
)

type Checker struct {
	Wake func() error // starts and configures the camera (ocellus WAKE)
	Busy func() bool  // the camera is in use: don't check now
	// Due: a photo is due soon. Routine checks wait (the photo is the
	// check); retries after a failure don't: healing before the photo is
	// what saves it. nil = never.
	Due func() bool
	// Heal, when set, is called to restart ocellus ("restart") or reboot the
	// Pi ("reboot"). nil = report only.
	Heal      func(action string) error
	StatePath string        // remembers reboots across reboots
	every     time.Duration // Every, Retry when 0 (tests set them)
	retry     time.Duration

	mu           sync.Mutex
	ok           bool
	known        bool // checked (or a photo taken) at least once
	lastOK       time.Time
	failures     int
	lastErr      string
	restarted    bool // ocellus restarted in this run of failures
	sinceRestart int
	actions      map[string]int
	gaveUp       bool
	lastPhoto    time.Time
}

// Status is the camera's health for the dashboard and metrics.
type Status struct {
	OK        bool           `json:"ok"`
	Known     bool           `json:"known"`
	LastOK    int64          `json:"lastOk"`
	Failures  int            `json:"failures"`
	Error     string         `json:"error,omitempty"`
	Actions   map[string]int `json:"actions"`   // self-healing done since tintype started
	GaveUp    bool           `json:"gaveUp"`    // limits reached: reporting only
	LastPhoto int64          `json:"lastPhoto"` // the last photo saved (unix), seeded at start
}

func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{OK: c.ok, Known: c.known, Failures: c.failures, Error: c.lastErr, GaveUp: c.gaveUp, Actions: map[string]int{}}
	if !c.lastOK.IsZero() {
		st.LastOK = c.lastOK.Unix()
	}
	if !c.lastPhoto.IsZero() {
		st.LastPhoto = c.lastPhoto.Unix()
	}
	for k, v := range c.actions {
		st.Actions[k] = v
	}
	return st
}

// Run checks the camera until the process ends.
func (c *Checker) Run() {
	for {
		wait, retry := c.every, c.retry
		if wait == 0 {
			wait, retry = Every, Retry
		}
		failing := c.Status().Failures > 0
		if !c.Busy() && (failing || c.Due == nil || !c.Due()) {
			c.Record(c.Wake())
		}
		if c.Status().Failures > 0 {
			wait = retry
		}
		time.Sleep(wait)
	}
}

// SeedLastPhoto sets when the last photo was saved before this run (the
// newest in the library, or the start time when there's none), so "no
// photo for a while" alerts work from the start.
func (c *Checker) SeedLastPhoto(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastPhoto.IsZero() {
		c.lastPhoto = t
	}
}

// RecordPhoto takes a photo's result.
func (c *Checker) RecordPhoto(err error) {
	if err == nil {
		c.mu.Lock()
		c.lastPhoto = time.Now()
		c.mu.Unlock()
	}
	c.Record(err)
}

// Record takes a result: a check's, or a photo's (a photo that worked is
// as good as a check).
func (c *Checker) Record(err error) {
	c.mu.Lock()
	c.known = true
	if err == nil {
		if c.failures > 0 {
			sdlog.Infof("health: camera works again after %d failed checks", c.failures)
		}
		c.ok, c.lastOK, c.failures, c.lastErr, c.restarted, c.sinceRestart, c.gaveUp = true, time.Now(), 0, "", false, 0, false
		c.mu.Unlock()
		return
	}
	c.ok, c.lastErr = false, err.Error()
	c.failures++
	if c.restarted {
		c.sinceRestart++
	}
	action := ""
	switch {
	case c.Heal == nil || c.gaveUp:
	case !c.restarted && c.failures >= RestartAfter:
		action, c.restarted = "restart", true
	case c.restarted && c.sinceRestart >= RebootAfter:
		if c.rebootAllowed() {
			action = "reboot"
		} else {
			c.gaveUp = true
			sdlog.Errorf("health: camera still failing; reboot limits reached, reporting only")
		}
	}
	failures, msg := c.failures, c.lastErr
	c.mu.Unlock()
	sdlog.Errorf("health: camera check failed (%d in a row): %s", failures, msg)
	if action != "" {
		c.act(action)
	}
}

func (c *Checker) act(action string) {
	if action == "reboot" {
		c.noteReboot()
	}
	c.mu.Lock()
	if c.actions == nil {
		c.actions = map[string]int{}
	}
	c.actions[action]++
	c.mu.Unlock()
	sdlog.Infof("health: self-healing: %s", action)
	if err := c.Heal(action); err != nil {
		sdlog.Errorf("health: %s failed: %v", action, err)
	}
}

type state struct {
	Reboots []int64 `json:"reboots"` // unix seconds
}

func (c *Checker) load() state {
	var s state
	if b, err := os.ReadFile(c.StatePath); err == nil {
		json.Unmarshal(b, &s)
	}
	return s
}

// rebootAllowed: none in the last RebootGap, fewer than RebootsADay in a day.
func (c *Checker) rebootAllowed() bool {
	now := time.Now()
	n := 0
	for _, t := range c.load().Reboots {
		at := time.Unix(t, 0)
		if now.Sub(at) < RebootGap {
			return false
		}
		if now.Sub(at) < window {
			n++
		}
	}
	return n < RebootsADay
}

// noteReboot writes the reboot down, durably, before it happens.
func (c *Checker) noteReboot() {
	s := c.load()
	now := time.Now()
	keep := s.Reboots[:0]
	for _, t := range s.Reboots {
		if now.Sub(time.Unix(t, 0)) < window {
			keep = append(keep, t)
		}
	}
	s.Reboots = append(keep, now.Unix())
	b, _ := json.Marshal(s)
	if err := atomicfile.Write(c.StatePath, b); err != nil {
		sdlog.Errorf("health: %v", err)
	}
}
