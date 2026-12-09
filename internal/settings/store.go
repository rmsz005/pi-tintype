package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Author is who made a change.
type Author struct {
	Device    string `json:"device"` // e.g. "Chrome on Android"
	IP        string `json:"ip"`
	Dashboard string `json:"dashboard,omitempty"` // the browser tab's dashboard id
}

func (a Author) String() string { return fmt.Sprintf("%s (%s)", a.Device, a.IP) }

// Change is one saved change, kept in the history so it can be undone.
type Change struct {
	ID     int     `json:"id"`
	Time   int64   `json:"time"` // unix seconds
	By     Author  `json:"by"`
	Fields []Field `json:"fields"`
}

// Result of an update: the settings before and after, the recorded change
// (nil when nothing actually changed) and how each subscriber applied it.
type Result struct {
	Old, New Settings
	Change   *Change
	Applied  []Applied
}

// Applied is one subscriber's outcome of applying a change.
type Applied struct {
	Name  string `json:"name"`            // e.g. "camera", "timelapse"
	Error string `json:"error,omitempty"` // "" = applied
}

type subscriber struct {
	name string
	fn   func(old, cur Settings) error
}

const historySize = 50

// Store holds the current settings, persists every change atomically, keeps
// a short history of changes (saved next to the settings, so it survives
// restarts) and tells subscribers what changed.
type Store struct {
	mu      sync.Mutex
	path    string
	cur     Settings
	history []Change // oldest first
	nextID  int

	subMu sync.Mutex
	subs  []subscriber
}

// Load reads the settings file, migrating a file from before profiles and
// periods (kept as <path>.pre-profiles). It never refuses to start over a bad
// file: that is kept as <path>.invalid and the defaults are used, preserving
// the schedule, profiles and colour profiles if they are valid on their own.
func Load(path string) (*Store, error) {
	st := &Store{path: path, cur: Defaults(), nextID: 1}
	st.loadHistory()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, st.saveLocked()
	}
	if err != nil {
		return nil, err
	}
	s := Defaults() // fields missing from older files keep their defaults
	err = json.Unmarshal(raw, &s)
	migrated := false
	if err == nil {
		migrated, err = migrateLegacy(raw, &s)
	}
	if err == nil {
		err = s.Validate()
	}
	if err == nil {
		st.cur = s
		if migrated {
			os.WriteFile(path+".pre-profiles", raw, 0o644)
			sdlog.Infof("settings: moved to profiles and periods; the old file is kept as %s.pre-profiles", path)
			return st, st.saveLocked()
		}
		return st, nil
	}
	sdlog.Errorf("settings: %s is invalid (%v); using defaults, kept as %s.invalid", path, err, path)
	os.WriteFile(path+".invalid", raw, 0o644)
	keep := st.cur.Clone()
	keep.Tuning = s.Tuning
	if keep.Validate() == nil {
		st.cur = keep
	}
	keep = st.cur.Clone()
	keep.Profiles, keep.DefaultProfile, keep.Periods = s.Profiles, s.DefaultProfile, s.Periods
	if keep.Validate() == nil {
		st.cur = keep
	}
	return st, st.saveLocked()
}

// migrateLegacy turns a settings file from before profiles and periods (one
// set of camera settings and one timelapse window) into profile "default" and
// equivalent periods. It reports whether the file needed it.
func migrateLegacy(raw []byte, s *Settings) (bool, error) {
	var old struct {
		Profiles  json.RawMessage `json:"profiles"`
		Look      *Look           `json:"look"`
		Lock      *Lock           `json:"lock"`
		Photo     *Photo          `json:"photo"`
		Focus     *LensFocus      `json:"focus"` // mode and lens sat next to the focus spot
		Timelapse *struct {
			Enabled     bool    `json:"enabled"`
			IntervalMin int     `json:"intervalMin"`
			ActiveFrom  string  `json:"activeFrom"`
			ActiveTo    string  `json:"activeTo"`
			MinLux      float64 `json:"minLux"`
		} `json:"timelapse"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return false, err
	}
	if old.Profiles != nil || (old.Look == nil && old.Timelapse == nil) {
		return false, nil
	}
	p := DefaultProfile()
	if old.Look != nil {
		p.Look = *old.Look
	}
	if old.Lock != nil {
		p.Lock = *old.Lock
	}
	if old.Photo != nil {
		p.Photo = *old.Photo
	}
	if old.Focus != nil && old.Focus.Mode != "" {
		p.Lens = *old.Focus
	}
	s.Profiles = map[string]Profile{"default": p}
	s.DefaultProfile = "default"
	if t := old.Timelapse; t != nil {
		interval := t.IntervalMin
		if interval < 1 {
			interval = 10
		}
		_, okFrom := ParseHHMM(t.ActiveFrom)
		_, okTo := ParseHHMM(t.ActiveTo)
		if okFrom && okTo && t.ActiveFrom != t.ActiveTo {
			s.Periods = []Period{
				{Start: t.ActiveFrom, End: t.ActiveTo, Profile: "default", Photos: t.Enabled, IntervalMin: interval, MinLux: t.MinLux},
				{Start: t.ActiveTo, End: t.ActiveFrom, Profile: "default", IntervalMin: interval},
			}
		} else {
			s.Periods = []Period{{Start: "00:00", End: "00:00", Profile: "default", Photos: t.Enabled, IntervalMin: interval, MinLux: t.MinLux}}
		}
	}
	return true, nil
}

func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.cur.Clone()
}

// Subscribe registers fn to apply every saved change, in order of
// subscription, on the goroutine that made the change. Its error is reported
// to whoever made the change (the change stays saved).
func (st *Store) Subscribe(name string, fn func(old, cur Settings) error) {
	st.subMu.Lock()
	st.subs = append(st.subs, subscriber{name, fn})
	st.subMu.Unlock()
}

// Update applies fn to a copy, validates and saves it, records the change
// and notifies subscribers. On any error nothing changes.
func (st *Store) Update(by Author, fn func(*Settings) error) (Result, error) {
	st.mu.Lock()
	old := st.cur.Clone()
	next := st.cur.Clone()
	if err := fn(&next); err != nil {
		st.mu.Unlock()
		return Result{Old: old, New: old}, err
	}
	if err := next.Validate(); err != nil {
		st.mu.Unlock()
		return Result{Old: old, New: old}, err
	}
	prev := st.cur
	st.cur = next
	if err := st.saveLocked(); err != nil {
		st.cur = prev
		st.mu.Unlock()
		return Result{Old: old, New: old}, err
	}
	res := Result{Old: old, New: next.Clone(), Applied: []Applied{}}
	if fields := Diff(old, next); len(fields) > 0 {
		ch := Change{ID: st.nextID, Time: time.Now().Unix(), By: by, Fields: fields}
		st.nextID++
		st.history = append(st.history, ch)
		if len(st.history) > historySize {
			st.history = st.history[len(st.history)-historySize:]
		}
		st.saveHistoryLocked()
		res.Change = &ch
	}
	st.mu.Unlock()

	if res.Change != nil {
		st.subMu.Lock()
		subs := st.subs
		st.subMu.Unlock()
		for _, sub := range subs {
			a := Applied{Name: sub.name}
			if err := sub.fn(old, next.Clone()); err != nil {
				a.Error = err.Error()
			}
			res.Applied = append(res.Applied, a)
		}
	}
	return res, nil
}

// Undo puts back the values a recorded change replaced (other settings
// changed since are kept). The undo is itself a change.
func (st *Store) Undo(by Author, id int) (Result, error) {
	var target *Change
	st.mu.Lock()
	for i := range st.history {
		if st.history[i].ID == id {
			target = &st.history[i]
		}
	}
	var values map[string]string
	if target != nil {
		values = map[string]string{}
		for _, f := range target.Fields {
			values[f.Path] = f.Old
		}
	}
	st.mu.Unlock()
	if target == nil {
		return Result{}, fmt.Errorf("change %d is not in the history any more", id)
	}
	return st.Update(by, func(s *Settings) error {
		restored, err := withValues(*s, values)
		if err == nil {
			*s = restored
		}
		return err
	})
}

// History returns the recent changes, newest first.
func (st *Store) History() []Change {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]Change, len(st.history))
	for i, ch := range st.history {
		out[len(out)-1-i] = ch
	}
	return out
}

func (st *Store) historyPath() string { return strings.TrimSuffix(st.path, ".json") + ".history.json" }

// loadHistory reads the saved history; a missing or broken file just means
// starting with an empty one.
func (st *Store) loadHistory() {
	raw, err := os.ReadFile(st.historyPath())
	if err != nil || json.Unmarshal(raw, &st.history) != nil {
		st.history = nil
		return
	}
	for _, ch := range st.history {
		st.nextID = max(st.nextID, ch.ID+1)
	}
}

func (st *Store) saveHistoryLocked() {
	js, _ := json.Marshal(st.history)
	if err := atomicfile.Write(st.historyPath(), js); err != nil {
		sdlog.Errorf("settings history: %v", err)
	}
}

func (st *Store) saveLocked() error {
	js, _ := json.MarshalIndent(st.cur, "", "  ")
	return atomicfile.Write(st.path, js)
}
