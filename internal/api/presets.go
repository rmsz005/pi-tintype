package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rmsz005/pi-tintype/internal/presets"
)

// GET /api/presets: the presets and the state of the latest preview run.
func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets.All, "preview": s.Presets.State()})
}

// POST /api/presets/preview {"profile": "day"}: take a preview photo of every
// preset with that profile's other settings (in the background; poll GET
// /api/presets). Refused shortly before a timelapse photo, which would wait.
func (s *Server) handlePresetsPreview(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct {
		Profile string `json:"profile"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "expected {\"profile\": name}")
		return
	}
	if next := s.Timelapse.State().NextRun; next > 0 && time.Until(time.Unix(next, 0)) < previewLead {
		writeError(w, http.StatusConflict, fmt.Sprintf("a timelapse photo is due at %s: try again just after it",
			time.Unix(next, 0).Format("15:04")))
		return
	}
	if err := s.Presets.Start(in.Profile); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, presets.ErrBusy) {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"preview": s.Presets.State()})
}

// previewLead: a preview run takes ~20 s and holds the camera; don't start
// one this close to a timelapse photo.
const previewLead = 60 * time.Second

// GET /api/presets/preview/<id>.jpg and <id>-thumb.jpg: the preview photos.
func (s *Server) handlePresetImage(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/presets/preview/"), ".jpg")
	id, thumb := strings.CutSuffix(name, "-thumb")
	if _, known := presets.Find(id); !ok || !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache") // replaced by every run; the URL carries the run's time
	http.ServeFile(w, r, s.Presets.Path(id, thumb))
}
