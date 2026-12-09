package api

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"github.com/rmsz005/pi-tintype/internal/dashboards"
)

// Every dashboard sends its id and what it's doing with each API request.
const (
	dashboardHeader = "X-Dashboard-Id"
	activityHeader  = "X-Dashboard-Activity"
)

// trackDashboards records each dashboard's API requests and, once, tells a
// dashboard that was stopped from another one (410 Gone, {"stopped": true}).
func (s *Server) trackDashboards(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(dashboardHeader)
		if !strings.HasPrefix(r.URL.Path, "/api/") || !dashboards.ValidID(id) {
			next.ServeHTTP(w, r)
			return
		}
		activity := r.Header.Get(activityHeader)
		if len(activity) > 32 {
			activity = activity[:32]
		}
		if s.Dashboards.Seen(id, deviceLabel(r.UserAgent()), clientIP(r), activity) {
			writeJSON(w, http.StatusGone, map[string]any{"error": "live view and focus assist were stopped from another dashboard", "stopped": true})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// GET /api/dashboards
func (s *Server) handleDashboards(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"dashboards": s.Dashboards.List()})
}

// POST /api/dashboards/stop {"ids": [...]} or {"allExcept": "<id>"} stops the
// live view and focus assist of those dashboards that are using them.
func (s *Server) handleDashboardsStop(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct {
		IDs       []string `json:"ids"`
		AllExcept string   `json:"allExcept"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	n := s.Dashboards.Stop(in.IDs, in.AllExcept, deviceLabel(r.UserAgent()))
	writeJSON(w, http.StatusOK, map[string]any{"stopped": n, "dashboards": s.Dashboards.List()})
}

func clientIP(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return ip
}

// agentUA is the User-Agent prefix of a script or agent that changes
// settings for its owner: "tintype-agent/<name>" shows as "<name> (agent)".
const agentUA = "tintype-agent/"

// agentName is the plain name after agentUA (a-z, 0-9, '-', at most 32), or "".
func agentName(ua string) string {
	name, ok := strings.CutPrefix(ua, agentUA)
	if !ok || name == "" || len(name) > 32 {
		return ""
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return ""
		}
	}
	return name
}

// deviceLabel turns a User-Agent into something a person recognises.
func deviceLabel(ua string) string {
	if name := agentName(ua); name != "" {
		return name + " (agent)"
	}
	browser := "Browser"
	switch {
	case strings.Contains(ua, "HeadlessChrome"):
		browser = "Headless Chrome"
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		browser = "Firefox"
	case strings.Contains(ua, "CriOS/"), strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	device := ""
	switch {
	case strings.Contains(ua, "iPhone"):
		device = "iPhone"
	case strings.Contains(ua, "iPad"):
		device = "iPad"
	case strings.Contains(ua, "Android"):
		device = "Android"
	case strings.Contains(ua, "Mac OS X"):
		device = "Mac"
	case strings.Contains(ua, "Windows"):
		device = "Windows"
	case strings.Contains(ua, "Linux"):
		device = "Linux"
	}
	if device == "" {
		return browser
	}
	return browser + " on " + device
}
