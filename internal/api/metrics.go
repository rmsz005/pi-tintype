package api

import (
	"fmt"
	"net/http"
	"strings"
)

// The camera's health and the rest, for Prometheus or anything that reads
// its text format. Written by hand: a handful of gauges don't
// need a client library.

func (s *Server) healthStatus() any {
	if s.Health == nil {
		return nil
	}
	return s.Health.Status()
}

// GET /metrics
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	seen := map[string]bool{}
	gauge := func(name, help string, v float64, labels ...string) {
		if !seen[name] {
			seen[name] = true
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
		}
		l := ""
		if len(labels) > 0 {
			l = "{" + strings.Join(labels, ",") + "}"
		}
		fmt.Fprintf(&b, "%s%s %g\n", name, l, v)
	}
	b01 := func(v bool) float64 {
		if v {
			return 1
		}
		return 0
	}
	gauge("tintype_info", "tintype is running (the version as a label).", 1, fmt.Sprintf("version=%q", s.Version))
	if s.Health != nil {
		h := s.Health.Status()
		gauge("tintype_camera_ok", "1 when the camera's last check or photo worked.", b01(h.OK && h.Known))
		gauge("tintype_camera_checked", "1 once the camera has been checked since tintype started.", b01(h.Known))
		gauge("tintype_camera_last_ok_seconds", "When the camera last worked (unix seconds).", float64(h.LastOK))
		gauge("tintype_camera_failures", "Failed camera checks in a row.", float64(h.Failures))
		gauge("tintype_photo_last_success_seconds", "When the last photo was saved (unix seconds; at start, the newest in the library, else the start time).", float64(h.LastPhoto))
		for _, a := range []string{"restart", "reboot"} {
			gauge("tintype_heal_actions", "Self-healing actions since tintype started.", float64(h.Actions[a]), fmt.Sprintf("action=%q", a))
		}
		gauge("tintype_heal_gave_up", "1 when self-healing reached its limits and only reports.", b01(h.GaveUp))
	}
	if s.Timelapse != nil {
		gauge("tintype_photos_scheduled", "1 while the schedule has a photo coming.", b01(s.Timelapse.State().NextRun > 0))
	}
	if s.Copies != nil {
		c := s.Copies.Status()
		gauge("tintype_copies_waiting", "Photos (or their info) waiting to be copied to storage.", float64(c.Waiting))
		gauge("tintype_copies_error", "1 while copying to storage fails.", b01(c.LastError != ""))
	}
	if s.Keep != nil {
		k := s.Keep.Status()
		gauge("tintype_keep_days", "Days of timelapse photos kept on the camera (0 = all).", float64(k.KeepDays))
		gauge("tintype_keep_removed", "Photos removed from the camera since tintype started, each after its copy in storage was verified.", float64(k.RemovedTotal))
		gauge("tintype_keep_held", "1 when the last run removed nothing because something was unsure.", b01(k.Held != ""))
	}
	if s.Hook != nil {
		gauge("tintype_hook_last_status", "The before-photo hook's last HTTP status (0 = no answer).", float64(s.Hook.Info().Last.Status))
	}
	// No label from the refused names: free text would planting the series without limit.
	if g := s.guard; g != nil && g.mode != HostOff {
		b.WriteString("# HELP tintype_host_refused_total Requests with a Host name not on the list.\n# TYPE tintype_host_refused_total counter\n")
		fmt.Fprintf(&b, "tintype_host_refused_total{mode=%q} %d\n", g.mode, g.refused.Load())
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.Write([]byte(b.String()))
}
