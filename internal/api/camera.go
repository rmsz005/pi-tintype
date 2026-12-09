package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/rmsz005/pi-tintype/internal/ocellus"
)

// POST /api/photo
func (s *Server) handlePhoto(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	// The before-photo hook, when Take photo uses it: called, then the photo
	// waits its lead time. Leaving the page cancels the wait.
	if s.Hook != nil && s.Settings.Get().Hook.Manual {
		s.Hook.Fire("manual")
		select {
		case <-time.After(s.Hook.Lead):
		case <-r.Context().Done():
			return
		}
	}
	p, err := s.Capture("manual")
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.invalidateState()
	writeJSON(w, http.StatusOK, p)
}

// focusWaitMax and focusWaitStep bound GET /api/focus?after=<seq>: how long it
// waits for a newer reading, and how often it looks.
var (
	focusWaitMax  = 2 * time.Second
	focusWaitStep = 100 * time.Millisecond
)

// GET /api/focus: focus assist. Each call keeps ocellus measuring (a few-second
// lease) the focus box saved in the settings; dashboards move the box with
// PATCH /api/settings.
func (s *Server) handleFocus(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodGet) {
		return
	}
	if s.Hook != nil && s.Settings.Get().Hook.Focus {
		s.Hook.Ping() // at most every 20 s while focus assist runs
	}
	f, box, err := s.Camera.Focus()
	// With ?after=<seq> the reply is held until the reading is newer than that
	// (or the cap passes): one round trip per update on a slow link.
	if after, perr := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64); perr == nil {
		deadline := time.NewTimer(focusWaitMax)
		defer deadline.Stop()
		tick := time.NewTicker(focusWaitStep)
		defer tick.Stop()
	wait:
		for err == nil && int64(f.Seq) == after {
			select {
			case <-r.Context().Done():
				return
			case <-deadline.C:
				break wait
			case <-tick.C:
				f, box, err = s.Camera.Focus()
			}
		}
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	// Full frame size, so the dashboard can draw the measured area to scale.
	fullW, fullH := s.Camera.FrameSize()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"seq": f.Seq, "score": f.Score, "mean": f.Mean,
		"width": f.Width, "height": f.Height, "frameWidth": fullW, "frameHeight": fullH,
		"motion": f.Motion, "stable": f.Stable,
		"x": f.X, "y": f.Y, "tracking": f.Tracking, "previewScale": f.PreviewScale,
		"box": box,
		// Box limits in sensor px, from ocellus (the dashboard keeps no copy).
		"limits": s.Camera.FocusLimits(),
	})
}

// GET /api/focus.jpg (full-resolution crop) and /api/focus-overview.jpg
// (the whole current frame), both written by ocellus during focus assist.
func (s *Server) handleFocusImage(w http.ResponseWriter, r *http.Request) {
	file := ocellus.FocusImage(r.URL.Path == "/api/focus-overview.jpg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, file)
}

// POST /api/autofocus: one autofocus scan (cameras with a focus motor).
func (s *Server) handleAutofocus(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	if err := s.Camera.AutofocusScan(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
