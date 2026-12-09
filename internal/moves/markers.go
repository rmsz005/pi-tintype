package moves

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Markers. A marker belongs to the first photo of a new
// arrangement. For each photo the store keeps what detection says (a score,
// when it flagged the photo), what the owner says (added by hand, removed, or
// nothing) and the name he gave it. The owner always wins: a marker he
// removed stays removed whatever detection says later, and one he added stays
// whatever detection says. Reset puts a photo back to what detection says.

// MaxLabel is the longest name a marker may have, in characters.
const MaxLabel = 40

// Layout is the version of the document in the bucket (docs/storage-layout.md)
// and of the file on the Pi.
const Layout = 1

// The owner's edit of a photo.
const (
	EditNone   = ""
	EditAdd    = "add"
	EditRemove = "remove"
)

// Who a marker is from.
const (
	ByDetected = "detected"
	ByHand     = "hand"
)

var (
	ErrNoMarker = errors.New("the photo has no marker to name")
	ErrBadLabel = fmt.Errorf("a name is at most %d characters, without line breaks or control characters", MaxLabel)
)

// CleanLabel trims a name and checks it.
func CleanLabel(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxLabel || !utf8.ValidString(s) {
		return "", ErrBadLabel
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", ErrBadLabel
		}
	}
	return s, nil
}

// entry is one photo's record, as saved.
type entry struct {
	Taken int64   `json:"taken,omitempty"`
	Score float64 `json:"score,omitempty"` // detection's: > 0 = it flagged the photo
	Edit  string  `json:"edit,omitempty"`  // the owner's: "add", "remove" or nothing
	Label string  `json:"label,omitempty"` // the owner's name for the marker
}

func (e entry) empty() bool { return e.Score == 0 && e.Edit == EditNone && e.Label == "" }

// marked: the effective answer, the owner's if there is one.
func (e entry) marked() bool {
	switch e.Edit {
	case EditAdd:
		return true
	case EditRemove:
		return false
	}
	return e.Score > 0
}

type fileDoc struct {
	Version int               `json:"version"`
	Photos  map[string]*entry `json:"photos"`
}

// Marker is an effective marker, as the API and the bucket show it.
type Marker struct {
	Name  string  `json:"name"`
	Taken int64   `json:"taken"`
	By    string  `json:"by"` // "detected" or "hand" (added by the owner)
	Score float64 `json:"score,omitempty"`
	Label string  `json:"label,omitempty"`
}

// State is everything known about one photo.
type State struct {
	Name   string  `json:"name"`
	Marker bool    `json:"marker"`       // the effective answer
	By     string  `json:"by,omitempty"` // when it is a marker
	Score  float64 `json:"score,omitempty"`
	Edit   string  `json:"edit"` // the owner's: "", "add" or "remove"
	Label  string  `json:"label,omitempty"`
	// Detected: what detection says, whatever the owner said.
	Detected bool `json:"detected"`
}

// Store keeps the markers in one small file: changes are written
// at once, atomically.
type Store struct {
	path string

	mu      sync.Mutex
	photos  map[string]*entry
	version int // bumped on every change
}

// Open reads the markers file. It never fails: a missing file is an empty
// store, and one that can't be read is moved aside (so the owner's edits are
// not overwritten and can be recovered by hand) with a warning.
func Open(path string) *Store {
	s := &Store{path: path, photos: map[string]*entry{}, version: 1}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	var doc fileDoc
	if err == nil {
		err = json.Unmarshal(b, &doc)
	}
	if err == nil && doc.Version != Layout {
		err = fmt.Errorf("version %d, this tintype reads %d", doc.Version, Layout)
	}
	if err != nil {
		aside := fmt.Sprintf("%s.invalid-%d", path, time.Now().Unix())
		if rerr := os.Rename(path, aside); rerr != nil {
			sdlog.Warnf("moves: %s is unreadable (%v) and can't be moved aside (%v): starting without markers", path, err, rerr)
		} else {
			sdlog.Warnf("moves: %s is unreadable (%v): kept as %s, starting without markers", path, err, aside)
		}
		return s
	}
	for name, e := range doc.Photos {
		if e == nil || !photos.ValidName(name) {
			continue
		}
		if e.Edit != EditAdd && e.Edit != EditRemove {
			e.Edit = EditNone
		}
		if l, err := CleanLabel(e.Label); err == nil {
			e.Label = l
		} else {
			e.Label = ""
		}
		if !e.empty() {
			s.photos[name] = e
		}
	}
	return s
}

// save writes the file; call with s.mu held.
func (s *Store) save() error {
	b, err := json.MarshalIndent(fileDoc{Version: Layout, Photos: s.photos}, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, b)
}

// change applies fn to a photo's record and saves; on a failed save the
// record goes back to what it was.
func (s *Store) change(name string, taken int64, fn func(*entry) error) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.photos[name]
	e := entry{}
	if had {
		e = *old
	}
	if taken != 0 {
		e.Taken = taken
	}
	if err := fn(&e); err != nil {
		return stateOf(name, s.photos[name]), err
	}
	if e.empty() {
		delete(s.photos, name)
	} else {
		s.photos[name] = &e
	}
	if err := s.save(); err != nil {
		if had {
			s.photos[name] = old
		} else {
			delete(s.photos, name)
		}
		return stateOf(name, s.photos[name]), err
	}
	s.version++
	return stateOf(name, s.photos[name]), nil
}

// Mark makes the photo a marker by the owner's hand (it stays one whatever
// detection says).
func (s *Store) Mark(name string, taken int64) (State, error) {
	return s.change(name, taken, func(e *entry) error { e.Edit = EditAdd; return nil })
}

// Unmark removes the photo's marker by the owner's hand (it does not come
// back from detection).
func (s *Store) Unmark(name string, taken int64) (State, error) {
	return s.change(name, taken, func(e *entry) error { e.Edit = EditRemove; return nil })
}

// Reset puts the photo back to what detection says: the owner's edit and
// name are dropped.
func (s *Store) Reset(name string) (State, error) {
	return s.change(name, 0, func(e *entry) error { e.Edit, e.Label = EditNone, ""; return nil })
}

// SetLabel names the photo's marker ("" takes the name off).
func (s *Store) SetLabel(name string, taken int64, label string) (State, error) {
	label, err := CleanLabel(label)
	if err != nil {
		return s.State(name), err
	}
	return s.change(name, taken, func(e *entry) error {
		if label != "" && !e.marked() {
			return ErrNoMarker
		}
		e.Label = label
		return nil
	})
}

func stateOf(name string, e *entry) State {
	st := State{Name: name, Edit: EditNone}
	if e == nil {
		return st
	}
	st.Edit, st.Label, st.Detected = e.Edit, e.Label, e.Score > 0
	if st.Detected {
		st.Score = round2(e.Score)
	}
	if st.Marker = e.marked(); st.Marker {
		st.By = ByDetected
		if e.Edit == EditAdd {
			st.By = ByHand
		}
	} else {
		st.Label = "" // a name belongs to a marker
	}
	return st
}

// State returns what is known about a photo.
func (s *Store) State(name string) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return stateOf(name, s.photos[name])
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func markerOf(name string, e *entry) Marker {
	st := stateOf(name, e)
	return Marker{Name: name, Taken: e.Taken, By: st.By, Score: st.Score, Label: st.Label}
}

// Markers lists the effective markers, oldest first.
func (s *Store) Markers() []Marker {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(e *entry) bool { return e.marked() })
}

// Removed lists the markers detection made that the owner removed.
func (s *Store) Removed() []Marker {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(func(e *entry) bool { return e.Score > 0 && e.Edit == EditRemove })
}

func (s *Store) list(keep func(*entry) bool) []Marker {
	out := []Marker{}
	for name, e := range s.photos {
		if keep(e) {
			out = append(out, markerOf(name, e))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Taken != out[j].Taken {
			return out[i].Taken < out[j].Taken
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Version changes whenever the markers do (counted from the start).
func (s *Store) Version() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Detected is what detection says about a photo.
type Detected struct {
	Taken int64
	Score float64
}

// SetDetections replaces what detection says, for every photo at once; the
// owner's edits and names are not touched. It reports whether anything
// changed.
func (s *Store) SetDetections(hits map[string]Detected) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]*entry, len(s.photos))
	for name, e := range s.photos {
		c := *e
		c.Score = 0
		next[name] = &c
	}
	for name, h := range hits {
		e := next[name]
		if e == nil {
			e = &entry{}
			next[name] = e
		}
		e.Score = round2(h.Score)
		if e.Taken == 0 {
			e.Taken = h.Taken
		}
	}
	for name, e := range next {
		if e.empty() {
			delete(next, name)
		}
	}
	if sameEntries(s.photos, next) {
		return false, nil
	}
	old := s.photos
	s.photos = next
	if err := s.save(); err != nil {
		s.photos = old
		return false, err
	}
	s.version++
	return true, nil
}

func sameEntries(a, b map[string]*entry) bool {
	if len(a) != len(b) {
		return false
	}
	for n, e := range a {
		if o, ok := b[n]; !ok || *o != *e {
			return false
		}
	}
	return true
}

// Document is the markers document for the storage bucket (see
// docs/storage-layout.md), and how many markers it holds.
func (s *Store) Document() ([]byte, int) {
	marks := s.Markers()
	b, _ := json.MarshalIndent(struct {
		Layout int      `json:"layout"`
		Moves  []Marker `json:"moves"`
	}{Layout, marks}, "", "  ")
	return b, len(marks)
}
