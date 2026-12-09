package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/moves"
	"github.com/rmsz005/pi-tintype/internal/photos"
)

// movesServer is a test server with markers and n timelapse photos; the
// named profile is each photo's. It returns the photos' names, oldest first
// (photos of the same second are named -2, -3 and sort after each other; apart
// waits between photos, for tests that cut by time).
func movesServer(t *testing.T, n int, profile string, apart ...time.Duration) (*Server, []string) {
	t.Helper()
	s := newTestServer(t)
	s.Moves = moves.Open(filepath.Join(t.TempDir(), "moves.json"))
	var names []string
	for i := 0; i < n; i++ {
		p, err := s.Photos.Capture("timelapse", func(jpeg, thumb, preview string) (photos.Shot, error) {
			os.WriteFile(preview, []byte("preview"), 0o644)
			return photos.Shot{Width: 2592, Height: 1936, Profile: profile}, os.WriteFile(jpeg, []byte("x"), 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, p.Name)
		for _, d := range apart {
			time.Sleep(d)
		}
	}
	return s, names
}

func getMoves(t *testing.T, h http.Handler) (out struct {
	Detect  bool           `json:"detect"`
	Moves   []moves.Marker `json:"moves"`
	Removed []moves.Marker `json:"removed"`
}) {
	t.Helper()
	w := do(h, "GET", "/api/moves", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"moves":[`) || !strings.Contains(w.Body.String(), `"removed":[`) {
		t.Fatalf("GET /api/moves: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMoveEndpoints(t *testing.T) {
	s, names := movesServer(t, 3, "")
	h := s.Handler()
	if l := getMoves(t, h); !l.Detect || len(l.Moves) != 0 {
		t.Fatalf("at first: %+v", l)
	}

	// Add by hand, with a name.
	w := do(h, "PATCH", "/api/moves/"+names[1], `{"edit":"add","label":" pot "}`)
	var st moves.State
	json.Unmarshal(w.Body.Bytes(), &st)
	if w.Code != 200 || !st.Marker || st.By != "hand" || st.Edit != "add" || st.Label != "pot" {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if l := getMoves(t, h); len(l.Moves) != 1 || l.Moves[0].Name != names[1] || l.Moves[0].By != "hand" || l.Moves[0].Label != "pot" || l.Moves[0].Taken == 0 {
		t.Fatalf("list: %+v", l)
	}
	// Name it again alone; read it back.
	if w := do(h, "PATCH", "/api/moves/"+names[1], `{"label":"plant"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"label":"plant"`) {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/moves/"+names[1], ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"marker":true`) {
		t.Fatalf("GET one: %d %s", w.Code, w.Body)
	}

	// Detection flags the first photo; the owner removes it; it is listed as removed, and reset brings it back.
	taken := func(i int) int64 { p, _ := s.Photos.Get(names[i]); return p.Taken }
	s.Moves.SetDetections(map[string]moves.Detected{names[0]: {Taken: taken(0), Score: 8.2}})
	if l := getMoves(t, h); len(l.Moves) != 2 || l.Moves[0].By != "detected" || l.Moves[0].Score != 8.2 {
		t.Fatalf("detected: %+v", l)
	}
	if w := do(h, "PATCH", "/api/moves/"+names[0], `{"edit":"remove"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	s.Moves.SetDetections(map[string]moves.Detected{names[0]: {Taken: taken(0), Score: 9}}) // a re-run
	if l := getMoves(t, h); len(l.Moves) != 1 || len(l.Removed) != 1 || l.Removed[0].Name != names[0] {
		t.Fatalf("removed: %+v", l)
	}
	if w := do(h, "PATCH", "/api/moves/"+names[0], `{"edit":"reset"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"by":"detected"`) {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if l := getMoves(t, h); len(l.Moves) != 2 || len(l.Removed) != 0 {
		t.Fatalf("after reset: %+v", l)
	}
}

func TestMoveEndpointsCheckTheirInput(t *testing.T) {
	s, names := movesServer(t, 1, "")
	h := s.Handler()
	one := "/api/moves/" + names[0]
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/moves", "", 405},
		{"PATCH", "/api/moves", "", 405},
		{"DELETE", one, "", 405},
		{"PUT", one, `{"edit":"add"}`, 405},
		{"GET", "/api/moves/nonsense", "", 404},
		{"PATCH", "/api/moves/20260101-000000", `{"edit":"add"}`, 404}, // no such photo
		{"GET", "/api/moves/20260101-000000", "", 404},
		{"PATCH", one, ``, 400},
		{"PATCH", one, `{}`, 400},
		{"PATCH", one, `{"edit":"sideways"}`, 400},
		{"PATCH", one, `{"edit":"add","extra":1}`, 400},
		{"PATCH", one, `{"label":"` + strings.Repeat("x", 41) + `"}`, 400},
		{"PATCH", one, `{"label":"two\nlines"}`, 400},
		{"PATCH", one, `{"edit":"remove","label":"pot"}`, 400},
		{"PATCH", one, `{"label":"pot"}`, 409}, // no marker to name
		{"PATCH", one, `{"edit":"add","label":"` + strings.Repeat("é", 40) + `"}`, 200},
	}
	for _, c := range cases {
		if w := do(h, c.method, c.path, c.body); w.Code != c.want {
			t.Errorf("%s %s %s: %d, want %d (%s)", c.method, c.path, c.body, w.Code, c.want, strings.TrimSpace(w.Body.String()))
		}
	}
	// Nothing was left half-done by the refused ones.
	if st := s.Moves.State(names[0]); st.Edit != "add" || len(st.Label) == 0 {
		t.Errorf("state = %+v", st)
	}
}

func TestMovesWithoutAStore(t *testing.T) {
	s := newTestServer(t) // Moves unset
	h := s.Handler()
	if l := getMoves(t, h); len(l.Moves) != 0 {
		t.Errorf("%+v", l)
	}
	p, _ := s.Photos.Capture("timelapse", func(jpeg, thumb, preview string) (photos.Shot, error) {
		return photos.Shot{}, os.WriteFile(jpeg, []byte("x"), 0o644)
	})
	if w := do(h, "PATCH", "/api/moves/"+p.Name, `{"edit":"add"}`); w.Code != 404 {
		t.Errorf("PATCH without a store: %d", w.Code)
	}
	if w := do(h, "GET", "/api/photos", ""); !strings.Contains(w.Body.String(), `"moves":[]`) {
		t.Errorf("photo list: %s", w.Body)
	}
}

// The markers reach the players with the frames (the index of the photo in
// "frames", the form of the strip's snap marks) and the photo list, whose
// rows keep their layout for a dashboard cached from before.
func TestMarkersComeWithFramesAndPhotos(t *testing.T) {
	s, names := movesServer(t, 4, "day", 1100*time.Millisecond) // different seconds, for from=
	h := s.Handler()
	p2, _ := s.Photos.Get(names[2])
	s.Moves.SetDetections(map[string]moves.Detected{names[2]: {Taken: p2.Taken, Score: 7.5}})
	do(h, "PATCH", "/api/moves/"+names[1], `{"edit":"add","label":"pot"}`)

	var tl struct {
		Frames [][]any
		Moves  []struct {
			I     int
			Name  string
			Taken int64
			By    string
			Score float64
			Label string
		}
	}
	get := func(q string) {
		tl.Frames, tl.Moves = nil, nil
		if err := json.Unmarshal(do(h, "GET", "/api/timelapse?"+q, "").Body.Bytes(), &tl); err != nil {
			t.Fatal(err)
		}
	}
	get("")
	if len(tl.Frames) != 4 || len(tl.Frames[0]) != 5 {
		t.Fatalf("frames: %v", tl.Frames)
	}
	if len(tl.Moves) != 2 || tl.Moves[0].I != 1 || tl.Moves[0].Name != names[1] || tl.Moves[0].By != "hand" || tl.Moves[0].Label != "pot" ||
		tl.Moves[1].I != 2 || tl.Moves[1].By != "detected" || tl.Moves[1].Score != 7.5 || tl.Frames[tl.Moves[1].I][0] != names[2] {
		t.Fatalf("moves: %+v", tl.Moves)
	}
	// Indexes follow the range asked for, and markers outside it are left out.
	get(fmt.Sprintf("from=%d", tl.Moves[1].Taken))
	if len(tl.Moves) != 0 && tl.Frames[tl.Moves[0].I][0] != tl.Moves[0].Name {
		t.Errorf("index doesn't name its frame: %+v of %v", tl.Moves, tl.Frames)
	}
	get(fmt.Sprintf("from=%d", p2.Taken))
	if len(tl.Frames) != 2 || len(tl.Moves) != 1 || tl.Moves[0].I != 0 || tl.Moves[0].Name != names[2] {
		t.Errorf("from the third photo: %d frames, moves %+v", len(tl.Frames), tl.Moves)
	}
	get("skip=day")
	if len(tl.Frames) != 0 || len(tl.Moves) != 0 || !strings.Contains(do(h, "GET", "/api/timelapse?skip=day", "").Body.String(), `"moves":[]`) {
		t.Errorf("skipped profile: %d frames, %+v", len(tl.Frames), tl.Moves)
	}

	// The photo list: same rows, a new key, and an ETag that follows the markers.
	var pl struct {
		Photos [][]any
		Moves  []moves.Marker
	}
	w := do(h, "GET", "/api/photos", "")
	etag := w.Header().Get("ETag")
	if err := json.Unmarshal(w.Body.Bytes(), &pl); err != nil || len(pl.Photos) != 4 || len(pl.Photos[0]) != 8 || pl.Photos[0][7] != "day" || len(pl.Moves) != 2 {
		t.Fatalf("photos: %v %+v", err, pl)
	}
	if w := do(h, "GET", "/api/photos", "", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Errorf("unchanged list: %d", w.Code)
	}
	do(h, "PATCH", "/api/moves/"+names[3], `{"edit":"add"}`)
	if w := do(h, "GET", "/api/photos", "", "If-None-Match", etag); w.Code != 200 {
		t.Errorf("a new marker leaves the list cached: %d", w.Code)
	}
}

func TestMoveDetectionSetting(t *testing.T) {
	s, _ := movesServer(t, 1, "")
	h := s.Handler()
	if w := do(h, "PATCH", "/api/settings", `{"moves":{"detect":false}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if l := getMoves(t, h); l.Detect {
		t.Error("/api/moves says detection is on")
	}
	if w := do(h, "PATCH", "/api/settings", `{"moves":{"detect":"yes"}}`); w.Code != 400 {
		t.Errorf("a non-boolean: %d", w.Code)
	}
	if w := do(h, "PATCH", "/api/settings", `{"moves":{"sensitivity":3}}`); w.Code != 400 {
		t.Errorf("an unknown key: %d", w.Code)
	}
	var v struct {
		Settings struct{ Moves struct{ Detect bool } }
	}
	json.Unmarshal(do(h, "GET", "/api/settings", "").Body.Bytes(), &v)
	if v.Settings.Moves.Detect {
		t.Error("settings say it is on")
	}
}
