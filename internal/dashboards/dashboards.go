// Package dashboards keeps track of the open dashboards (browser tabs): who
// they are and whether they're using the camera (live view, focus assist),
// so one dashboard can see the others and stop their camera use. A stop is
// delivered once, on that dashboard's next request; nothing is locked out.
package dashboards

import (
	"sort"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

const expiry = 30 * time.Second // not seen for this long = gone

type Dashboard struct {
	ID       string `json:"id"`
	Label    string `json:"label"` // e.g. "Safari on iPhone"
	IP       string `json:"ip"`
	Activity string `json:"activity"` // idle, live, focus, live+focus
	LastSeen int64  `json:"lastSeen"` // unix seconds
	stop     bool   // stop its live view and focus assist on its next request
}

type Registry struct {
	mu   sync.Mutex
	byID map[string]*Dashboard
}

func New() *Registry { return &Registry{byID: map[string]*Dashboard{}} }

// ValidID reports whether id looks like a dashboard id.
func ValidID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Seen records a request from a dashboard. It returns true, once, if the
// dashboard was asked to stop its camera use.
func (r *Registry) Seen(id, label, ip, activity string) (stop bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.byID[id]
	if !ok {
		d = &Dashboard{ID: id}
		r.byID[id] = d
	}
	stop, d.stop = d.stop, false
	d.Label, d.IP, d.Activity, d.LastSeen = label, ip, activity, time.Now().Unix()
	if stop {
		d.Activity = "idle"
	}
	return stop
}

// List returns the open dashboards, most recently seen first.
func (r *Registry) List() []Dashboard {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	var out []Dashboard
	for id, d := range r.byID {
		if now.Sub(time.Unix(d.LastSeen, 0)) > expiry {
			delete(r.byID, id)
		} else {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen > out[j].LastSeen })
	return out
}

// Stop asks the listed dashboards (or all except allExcept) that are using
// the camera to stop. by names who asked, for the log. It returns how many.
func (r *Registry) Stop(ids []string, allExcept, by string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for id, d := range r.byID {
		target := allExcept != "" && id != allExcept
		for _, want := range ids {
			target = target || id == want
		}
		if target && d.Activity != "" && d.Activity != "idle" && !d.stop {
			d.stop = true
			n++
			sdlog.Infof("dashboard %s (%s, %s, %s) stopped by %s", id[:8], d.Label, d.IP, d.Activity, by)
		}
	}
	return n
}
