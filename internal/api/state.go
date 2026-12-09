package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/rmsz005/pi-tintype/internal/camera"
	"github.com/rmsz005/pi-tintype/internal/host"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// GET /api/state: everything the dashboard polls, in one small response,
// built at most once per stateTTL however many dashboards are open.
const stateTTL = 2 * time.Second

func (s *Server) invalidateState() {
	s.stateMu.Lock()
	s.stateAt = time.Time{}
	s.stateMu.Unlock()
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	s.stateMu.Lock()
	if time.Since(s.stateAt) > stateTTL {
		s.stateRaw, _ = json.Marshal(s.buildState())
		s.stateAt = time.Now()
	}
	body := s.stateRaw
	s.stateMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(body)
}

func (s *Server) buildState() map[string]any {
	cam := map[string]any{"connected": false}
	if st, err := s.Camera.Status(); err != nil {
		cam["error"] = err.Error()
	} else {
		cam["connected"] = true
		cam["model"] = st["model"]
		cam["label"] = camera.Models[st["model"]].Label
		cam["running"] = st["running"] == "1"
		cam["viewers"] = st["viewers"]
		cam["autofocus"] = st["autofocus"] == "1"
		for _, k := range []string{"exposure", "gain", "lux", "colourtemp", "focusfom", "lens"} {
			cam[k] = st[k]
		}
		if e := st["error"]; e != "" {
			cam["error"] = strings.ReplaceAll(e, "_", " ")
		}
	}
	set := s.Settings.Get()
	var copies, beforePhoto, keep any
	if s.Copies != nil {
		copies = s.Copies.Status()
	}
	if s.Keep != nil {
		keep = s.Keep.Status()
	}
	if s.Hook != nil {
		beforePhoto = s.Hook.Info()
	}
	return map[string]any{
		"copies":   copies,       // null: not copying
		"keep":     keep,         // null: photos are never removed from the camera
		"hook":     beforePhoto,  // null: no hook set
		"archive":  s.ArchiveURL, // "": no archive viewer
		"health":   s.healthStatus(),
		"versions": map[string]any{"tintype": s.Version, "ocellus": s.Camera.Ocellus()},
		"camera":   cam,
		"host":     host.Stats(s.Photos.Dir()),
		"photos":   s.Photos.Stats(),
		"schedule": map[string]any{
			"state":         s.Timelapse.State(),
			"activeProfile": set.ProfileAt(time.Now()),
			"activePeriod":  set.PeriodAt(time.Now()), // -1 = outside every period
		},
		"plantingNow":   plantingNow(set, time.Now()),
		"lock":          set.Profiles[set.ProfileAt(time.Now())].Lock,
		"focusTrend":    s.Photos.FocusTrend(),
		"exposureTrend": s.exposureCheck(),
		"changes":       recent(s.Settings.History(), 10),
	}
}

// plantingNow is the running planting's name and Day number at t, or its start date
// when it has not begun; nil when no planting is running.
func plantingNow(set settings.Settings, t time.Time) map[string]any {
	for _, g := range set.Plantings {
		if g.End != "" {
			continue
		}
		if i, day := set.PlantingIndexAt(t); i > 0 && set.Plantings[i-1].Day1 == g.Day1 {
			return map[string]any{"name": g.Name, "day1": g.Day1, "day": day}
		}
		return map[string]any{"name": g.Name, "day1": g.Day1, "day": 0}
	}
	return nil
}

func recent(h []settings.Change, n int) []settings.Change {
	if len(h) > n {
		return h[:n]
	}
	return h
}

// exposureCheck is the photos' exposure trend plus, when it jumped, the most
// likely cause: the last change to a setting that affects exposure made
// between the last normal photo and the first changed one.
func (s *Server) exposureCheck() map[string]any {
	t := s.Photos.ExposureTrend()
	out := map[string]any{"trend": t}
	if !t.Changed {
		return out
	}
	for _, ch := range s.Settings.History() { // newest first
		if ch.Time > t.Since || (t.LastGood != 0 && ch.Time < t.LastGood) {
			continue
		}
		for _, f := range ch.Fields {
			if affectsExposure(f.Path) {
				out["cause"] = ch
				return out
			}
		}
	}
	return out
}

func affectsExposure(path string) bool {
	for _, p := range []string{"profiles.", "periods", "defaultProfile", "framing.zoom", "tuning."} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}
