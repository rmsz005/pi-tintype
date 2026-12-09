package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rmsz005/pi-tintype/internal/camera"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// author is who made a request: device, address and dashboard (browser tab).
func author(r *http.Request) settings.Author {
	return settings.Author{Device: deviceLabel(r.UserAgent()), IP: clientIP(r), Dashboard: r.Header.Get(dashboardHeader)}
}

// update changes the settings, logging what changed and who changed it.
func (s *Server) update(r *http.Request, fn func(*settings.Settings) error) (settings.Result, error) {
	res, err := s.Settings.Update(author(r), fn)
	if err != nil {
		return res, err
	}
	logChange(res.Change, "")
	s.invalidateState()
	return res, nil
}

func logChange(ch *settings.Change, what string) {
	if ch == nil {
		return
	}
	fields := make([]string, len(ch.Fields))
	for i, f := range ch.Fields {
		fields[i] = f.String()
	}
	sdlog.Infof("settings %schanged by %s: %s", what, ch.By, strings.Join(fields, ", "))
}

// settingsView is what the dashboard needs to render the settings page,
// plus the change that produced it (if any), so the dashboard can offer Undo.
func (s *Server) settingsView(res settings.Result) map[string]any {
	set := res.New
	model := s.Camera.Model()
	return map[string]any{
		"change":   res.Change,
		"applied":  res.Applied, // per part: applied, or why not (the change is saved either way)
		"active":   set.ProfileAt(time.Now()),
		"settings": set,
		"defaults": settings.Defaults(),
		"camera": map[string]any{
			"model":         model,
			"label":         camera.Models[model].Label,
			"autofocus":     s.Camera.HasAutofocus(),
			"tuning":        camera.TuningFor(set, model),
			"defaultTuning": camera.Models[model].DefaultTuning,
			"tuningOptions": camera.TuningOptions(model),
		},
		"zoomLevels":  settings.ZoomLevels,
		"plantingNow": plantingNow(set, time.Now()),
	}
}

// GET /api/settings, PATCH /api/settings (partial JSON, e.g. {"look":{"ev":0.3}})
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodGet, http.MethodPatch) {
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.settingsView(settings.Result{New: s.Settings.Get()}))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.update(r, func(set *settings.Settings) error {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(set); err != nil { // merges into the current values
			return err
		}
		// Profiles, periods and plantings are replaced as a whole when sent: merging
		// would keep deleted profiles and leftovers of removed periods or plantings
		// (a new planting inheriting an old one's end, say).
		var whole struct {
			Profiles  map[string]settings.Profile `json:"profiles"`
			Periods   *[]settings.Period          `json:"periods"`
			Plantings *[]settings.Planting        `json:"plantings"`
		}
		if err := json.Unmarshal(body, &whole); err != nil {
			return err
		}
		if whole.Profiles != nil {
			set.Profiles = whole.Profiles
		}
		if whole.Periods != nil {
			set.Periods = *whole.Periods
		}
		if whole.Plantings != nil {
			set.Plantings = *whole.Plantings
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.settingsView(res))
}

// POST /api/settings/undo {"id": <change id>}: puts back what that change replaced.
func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct{ ID int }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.Settings.Undo(author(r), in.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	logChange(res.Change, fmt.Sprintf("(undo of #%d) ", in.ID))
	s.invalidateState()
	writeJSON(w, http.StatusOK, s.settingsView(res))
}

// POST /api/settings/reset {"section": "profile" (the active one) | "framing" | "live" | "camera"}
func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct{ Section string }
	json.NewDecoder(r.Body).Decode(&in)
	d := settings.Defaults()
	res, err := s.update(r, func(set *settings.Settings) error {
		switch in.Section {
		case "profile":
			set.Profiles[set.ProfileAt(time.Now())] = settings.DefaultProfile()
		case "framing":
			set.Framing = d.Framing
		case "live":
			set.Live = d.Live
		case "camera": // what all profiles share, keeping profiles, schedule and photos
			set.Framing, set.Live, set.Tuning = d.Framing, d.Live, d.Tuning
		default:
			return fmt.Errorf("unknown section %q", in.Section)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.settingsView(res))
}

// POST /api/lock: take a photo with auto exposure and colour, then keep its
// values for every frame of the active profile. DELETE /api/lock: back to
// automatic.
func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost, http.MethodDelete) {
		return
	}
	name := s.Settings.Get().ProfileAt(time.Now())
	setLock := func(l settings.Lock) func(*settings.Settings) error {
		return func(set *settings.Settings) error {
			p := set.Profiles[name]
			p.Lock = l
			set.Profiles[name] = p
			return nil
		}
	}
	res, err := s.update(r, setLock(settings.Lock{}))
	if err == nil && r.Method == http.MethodPost {
		var p photos.Photo
		if p, err = s.Capture("manual"); err == nil {
			res, err = s.update(r, setLock(settings.Lock{Enabled: true, ShutterUs: int(p.ExposureUs), Gain: max(p.Gain, 1), ColourGains: p.ColourGains}))
		}
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.settingsView(res))
}
