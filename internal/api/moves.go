package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rmsz005/pi-tintype/internal/moves"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Move markers. The list is /api/moves; the players get the
// markers with the frames they draw (GET /api/timelapse: "moves", each one's
// index in "frames") and the photo list with its rows (GET /api/photos:
// "moves"). Rows keep their layout, so a dashboard cached from before
// ignores the new key.

// movesVersion is the markers' version for list ETags (0 = none kept).
func (s *Server) movesVersion() int {
	if s.Moves == nil {
		return 0
	}
	return s.Moves.Version()
}

// markers lists the effective markers ([] when none are kept).
func (s *Server) markers() []moves.Marker {
	if s.Moves == nil {
		return []moves.Marker{}
	}
	return s.Moves.Markers()
}

// frameMove is a marker as the timelapse players get it: i is the index of
// its photo in "frames" (the first photo of the new arrangement), the form
// the strip's snap marks use.
type frameMove struct {
	I int `json:"i"`
	moves.Marker
}

// frameMoves lists the markers whose photo is one of the frames.
func (s *Server) frameMoves(frames []photos.TimelapseRef) []frameMove {
	at := make(map[string]int, len(frames))
	for i, f := range frames {
		at[f.Name] = i
	}
	out := []frameMove{}
	for _, m := range s.markers() {
		if i, ok := at[m.Name]; ok {
			out = append(out, frameMove{i, m})
		}
	}
	return out
}

// GET /api/moves -> {"detect": bool, "moves": [{name, taken, by, score,
// label}], "removed": [...]}: the effective markers, oldest first (by is
// "detected" or "hand"), and the detected ones the owner removed.
func (s *Server) handleMoves(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodGet) {
		return
	}
	removed := []moves.Marker{}
	if s.Moves != nil {
		removed = s.Moves.Removed()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"detect": s.Settings.Get().Moves.Detect, "moves": s.markers(), "removed": removed})
}

// GET /api/moves/<name> -> {"name", "marker", "by", "score", "edit",
// "label", "detected"}: what is known about the photo.
// PATCH /api/moves/<name> {"edit": "add"|"remove"|"reset", "label": "pot"}
// changes the owner's say and gives the same answer; either key may be left
// out. add and remove are the owner's, and win over detection whenever it
// runs; reset gives the photo back to detection (and drops the name); label
// names the marker ("" takes the name off; at most 40 characters).
func (s *Server) handleMoveOne(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/moves/")
	if !photos.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	if !methods(w, r, http.MethodGet, http.MethodPatch) {
		return
	}
	if s.Moves == nil {
		writeError(w, http.StatusNotFound, "markers are off")
		return
	}
	p, err := s.Photos.Get(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.Moves.State(name))
		return
	}
	var in struct {
		Edit  *string `json:"edit"`
		Label *string `json:"label"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || (in.Edit == nil && in.Label == nil) {
		writeError(w, http.StatusBadRequest, `expected {"edit": "add"|"remove"|"reset"} and/or {"label": "text"}`)
		return
	}
	if in.Label != nil { // checked before anything changes
		if _, err := moves.CleanLabel(*in.Label); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Edit != nil && *in.Edit != moves.EditAdd && in.Label != nil && *in.Label != "" {
		writeError(w, http.StatusBadRequest, "only a marker can be named: send the name with edit add, or alone")
		return
	}
	st := s.Moves.State(name)
	if in.Edit != nil {
		switch *in.Edit {
		case moves.EditAdd:
			st, err = s.Moves.Mark(name, p.Taken)
		case moves.EditRemove:
			st, err = s.Moves.Unmark(name, p.Taken)
		case "reset":
			st, err = s.Moves.Reset(name)
		default:
			writeError(w, http.StatusBadRequest, `edit must be "add", "remove" or "reset"`)
			return
		}
		sdlog.Infof("moves: %s %s by %s", *in.Edit, name, deviceLabel(r.UserAgent()))
	}
	if err == nil && in.Label != nil {
		st, err = s.Moves.SetLabel(name, p.Taken, *in.Label)
		if err == nil {
			sdlog.Infof("moves: %s named %q by %s", name, st.Label, deviceLabel(r.UserAgent()))
		}
	}
	switch {
	case errors.Is(err, moves.ErrNoMarker):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, moves.ErrBadLabel):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, st)
	}
}
