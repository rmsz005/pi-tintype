package moves

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	pA = "20261007-114200"
	pB = "20261007-124200"
	pC = "20261007-134200"
)

func newStore(t *testing.T) (*Store, string) {
	path := filepath.Join(t.TempDir(), "moves.json")
	return Open(path), path
}

func names(ms []Marker) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestOwnerAddsRemovesAndResets(t *testing.T) {
	s, path := newStore(t)
	if len(s.Markers()) != 0 || s.Version() == 0 {
		t.Fatal("a new store isn't empty")
	}
	// Detection flags A; the owner adds B by hand.
	if _, err := s.SetDetections(map[string]Detected{pA: {Taken: 100, Score: 7.456}}); err != nil {
		t.Fatal(err)
	}
	st, err := s.Mark(pB, 200)
	if err != nil || !st.Marker || st.By != ByHand || st.Edit != EditAdd || st.Detected {
		t.Fatalf("Mark = %+v, %v", st, err)
	}
	if got := s.Markers(); !reflect.DeepEqual(names(got), []string{pA, pB}) || got[0].By != ByDetected || got[0].Score != 7.46 {
		t.Fatalf("markers = %+v", got)
	}

	// The owner removes A: gone, whatever detection says afterwards.
	if st, _ := s.Unmark(pA, 100); st.Marker || st.Edit != EditRemove || !st.Detected {
		t.Fatalf("Unmark = %+v", st)
	}
	for _, hits := range []map[string]Detected{
		{pA: {100, 9}},               // a re-run flags it again, stronger
		{pA: {100, 9}, pC: {300, 6}}, // and another
		{},                           // or no longer
		{pA: {100, 5.5}},
	} {
		if _, err := s.SetDetections(hits); err != nil {
			t.Fatal(err)
		}
		if got := names(s.Markers()); !reflect.DeepEqual(got, append([]string{pB}, onlyIf(hits, pC)...)) {
			t.Fatalf("after detection says %v: markers %v", hits, got)
		}
	}
	if got := names(s.Removed()); len(got) != 1 || got[0] != pA {
		t.Errorf("removed = %v", got)
	}
	// A restart keeps the owner's say.
	s2 := Open(path)
	if st := s2.State(pA); st.Marker || st.Edit != EditRemove {
		t.Fatalf("after a restart: %+v", st)
	}
	if st := s2.State(pB); !st.Marker || st.By != ByHand {
		t.Fatalf("after a restart: %+v", st)
	}
	// The hand-made one stays when detection says nothing there.
	s2.SetDetections(map[string]Detected{})
	if !s2.State(pB).Marker {
		t.Fatal("a marker added by hand went away with detection")
	}
	// Reset gives the photo back to detection (here: it flags A again).
	s2.SetDetections(map[string]Detected{pA: {100, 6}})
	if st, _ := s2.Reset(pA); !st.Marker || st.By != ByDetected || st.Edit != EditNone {
		t.Fatalf("Reset = %+v", st)
	}
	if st, _ := s2.Reset(pB); st.Marker || st.Edit != EditNone || st.Detected {
		t.Fatalf("Reset of a hand-made one = %+v", st)
	}
	// Nothing left of B in the file.
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), pB) {
		t.Errorf("the file still holds %s: %s", pB, b)
	}
}

// onlyIf is name when detection flagged it.
func onlyIf(hits map[string]Detected, name string) []string {
	if _, ok := hits[name]; ok {
		return []string{name}
	}
	return []string{}
}

func TestMarkerNames(t *testing.T) {
	s, path := newStore(t)
	if _, err := s.SetLabel(pA, 100, "pot"); !errors.Is(err, ErrNoMarker) {
		t.Fatalf("naming a photo without a marker: %v", err)
	}
	s.Mark(pA, 100)
	st, err := s.SetLabel(pA, 0, "  big pot \t")
	if err != nil || st.Label != "big pot" {
		t.Fatalf("SetLabel = %+v, %v", st, err)
	}
	if _, err := s.SetLabel(pA, 0, strings.Repeat("é", 40)); err != nil {
		t.Errorf("40 characters (not bytes) refused: %v", err)
	}
	for _, bad := range []string{strings.Repeat("x", 41), "two\nlines", "bell\a", "bad\xffutf8"} {
		if _, err := s.SetLabel(pA, 0, bad); !errors.Is(err, ErrBadLabel) {
			t.Errorf("name %q accepted: %v", bad, err)
		}
	}
	s.SetLabel(pA, 0, "plant")
	if got := s.Markers(); got[0].Label != "plant" || got[0].Taken != 100 {
		t.Fatalf("markers = %+v", got)
	}
	if Open(path).State(pA).Label != "plant" {
		t.Error("the name didn't survive a restart")
	}
	// A name goes with its marker: hidden when removed, dropped by reset.
	if st, _ := s.Unmark(pA, 0); st.Label != "" {
		t.Errorf("a removed marker still shows a name: %+v", st)
	}
	s.Mark(pA, 0)
	if s.State(pA).Label != "plant" {
		t.Error("adding the marker again lost its name")
	}
	if st, _ := s.Reset(pA); st.Label != "" || st.Marker {
		t.Errorf("Reset = %+v", st)
	}
	// Taking the name off.
	s.Mark(pB, 200)
	s.SetLabel(pB, 0, "pot")
	if st, err := s.SetLabel(pB, 0, " "); err != nil || st.Label != "" {
		t.Errorf("clearing the name: %+v, %v", st, err)
	}
	// A detected marker can be named too, and stays detected.
	s.SetDetections(map[string]Detected{pC: {300, 6}})
	if st, err := s.SetLabel(pC, 0, "camera"); err != nil || st.By != ByDetected || st.Label != "camera" || st.Edit != EditNone {
		t.Fatalf("naming a detected marker: %+v, %v", st, err)
	}
	// ...and keeps its name when a re-run no longer flags it? No: it is no marker then, and the name is hidden.
	s.SetDetections(map[string]Detected{})
	if st := s.State(pC); st.Marker || st.Label != "" {
		t.Errorf("after detection dropped it: %+v", st)
	}
}

func TestMarkersFileRoundTripAndFormat(t *testing.T) {
	s, path := newStore(t)
	s.SetDetections(map[string]Detected{pB: {200, 12.3456}})
	s.Mark(pA, 100)
	s.SetLabel(pA, 0, "pot")
	var f struct {
		Version int `json:"version"`
		Photos  map[string]struct {
			Taken int64
			Score float64
			Edit  string
			Label string
		} `json:"photos"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &f); err != nil || f.Version != 1 || len(f.Photos) != 2 ||
		f.Photos[pA].Edit != "add" || f.Photos[pA].Label != "pot" || f.Photos[pB].Score != 12.35 || f.Photos[pB].Taken != 200 {
		t.Fatalf("file = %s (%v)", b, err)
	}
	if got := Open(path).Markers(); !reflect.DeepEqual(got, s.Markers()) {
		t.Errorf("reopened %+v, want %+v", got, s.Markers())
	}
	doc, n := s.Document()
	if n != 2 || !strings.Contains(string(doc), `"layout": 1`) || !strings.Contains(string(doc), `"by": "hand"`) {
		t.Errorf("document (%d) = %s", n, doc)
	}
}

// Files written by older versions or by hand: missing keys, extra keys,
// photos that aren't named like photos.
func TestMarkersFileLoadsLeniently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moves.json")
	os.WriteFile(path, []byte(`{"version":1,"later":"a key from a newer tintype","photos":{
	  "`+pA+`":{"edit":"remove"},
	  "`+pB+`":{"score":6.5,"taken":5,"somethingNew":true},
	  "`+pC+`":{"edit":"sideways","label":"`+strings.Repeat("x", 90)+`"},
	  "../etc/passwd":{"edit":"add"},
	  "20261007-000000":{}}}`), 0o644)
	s := Open(path)
	if got := names(s.Markers()); !reflect.DeepEqual(got, []string{pB}) {
		t.Errorf("markers = %v", got)
	}
	if st := s.State(pA); st.Edit != EditRemove {
		t.Errorf("A = %+v", st)
	}
	if st := s.State(pC); st.Edit != EditNone || st.Label != "" {
		t.Errorf("C = %+v", st)
	}
	if st := s.State("../etc/passwd"); st.Edit != EditNone {
		t.Errorf("a bad name was kept: %+v", st)
	}
}

// A file that can't be read is kept aside, not overwritten: the owner's
// edits in it can be recovered, and tintype starts without markers.
func TestUnreadableMarkersFileIsKeptAside(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":        "{not json",
		"truncated":      `{"version":1,"photos":{"` + pA + `":{"edit":"rem`,
		"a newer layout": `{"version":2,"photos":{"` + pA + `":{"edit":"remove"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "moves.json")
			os.WriteFile(path, []byte(content), 0o644)
			s := Open(path)
			if len(s.Markers()) != 0 {
				t.Fatal("markers from an unreadable file")
			}
			aside, _ := filepath.Glob(path + ".invalid-*")
			if len(aside) != 1 {
				t.Fatalf("aside = %v", aside)
			}
			if b, _ := os.ReadFile(aside[0]); string(b) != content {
				t.Errorf("the aside copy changed: %s", b)
			}
			if _, err := os.Stat(path); err == nil {
				t.Error("the unreadable file is still in the way")
			}
			// It works afterwards, writing a new file.
			if _, err := s.Mark(pA, 100); err != nil {
				t.Fatal(err)
			}
			if !Open(path).State(pA).Marker {
				t.Error("an edit after the recovery wasn't saved")
			}
		})
	}
}

// If the file can't be written the edit is refused, and not half-done.
func TestFailedSaveChangesNothing(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "gone", "moves.json"))
	v := s.Version()
	if _, err := s.Mark(pA, 100); err == nil {
		t.Fatal("saved into a folder that isn't there")
	}
	if s.State(pA).Marker || s.Version() != v {
		t.Errorf("a refused edit left a trace: %+v", s.State(pA))
	}
	if _, err := s.SetDetections(map[string]Detected{pA: {100, 6}}); err == nil || len(s.Markers()) != 0 {
		t.Errorf("detections kept though not saved: %v", err)
	}
}

func TestVersionChangesWithTheMarkers(t *testing.T) {
	s, _ := newStore(t)
	v := s.Version()
	s.Mark(pA, 1)
	if s.Version() == v {
		t.Error("version unchanged by an edit")
	}
	v = s.Version()
	if changed, _ := s.SetDetections(map[string]Detected{}); changed || s.Version() != v {
		t.Error("detection with nothing new changed the version")
	}
}
