package api

import (
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
)

// The timelapse: the photos in a time range, which players draw from their
// previews.

// timelapseFPS is the player's timeline rate; it plays faster or slower
// with its playback rate.
const timelapseFPS = 10

// timelapseRange reads ?from=&to= (unix seconds; missing = no limit) and the
// timelapse photos in it, each with its period's profile (photos from before
// profiles count as the default one); ?skip=a,b leaves out those profiles'.
// profiles: the profiles of the range's photos, in the settings' order.
func (s *Server) timelapseRange(r *http.Request) (list []photos.TimelapseRef, profiles []string) {
	q := r.URL.Query()
	from, to := int64(0), int64(math.MaxInt64)
	if v, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil {
		from = v
	}
	if v, err := strconv.ParseInt(q.Get("to"), 10, 64); err == nil {
		to = v
	}
	list = s.Photos.Timelapse(from, to)
	st := s.Settings.Get()
	seen := map[string]bool{}
	for i := range list {
		if list[i].Profile == "" {
			list[i].Profile = st.DefaultProfile
		}
		seen[list[i].Profile] = true
	}
	order := append([]string{st.DefaultProfile}, sortedKeys(st.Profiles)...)
	for _, n := range order {
		if seen[n] && !slices.Contains(profiles, n) {
			profiles = append(profiles, n)
		}
	}
	for _, n := range sortedKeys(seen) { // a profile deleted since
		if !slices.Contains(profiles, n) {
			profiles = append(profiles, n)
		}
	}
	if skip := q.Get("skip"); skip != "" {
		out := strings.Split(skip, ",")
		kept := list[:0:0]
		for _, p := range list {
			if !slices.Contains(out, p.Profile) {
				kept = append(kept, p)
			}
		}
		list = kept
	}
	return list, profiles
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// GET /api/timelapse?from=&to=[&skip=] -> {"fps", "frames": [[name, taken,
// profile, day, planting], ...] oldest first (day and planting as in GET /api/photos), "profiles": the periods' profiles in the range
// (skipped ones too), "bytes": the previews' size, "moves": [{"i", "name",
// "taken", "by", "score", "label"}, ...] the move markers whose
// photo is among the frames, i its index in "frames"}. Players draw each photo's
// preview (/photos/previews/<name>.jpg, RFD 0013).
func (s *Server) handleTimelapse(w http.ResponseWriter, r *http.Request) {
	list, profiles := s.timelapseRange(r)
	rows, total := make([][]any, len(list)), int64(0)
	set := s.Settings.Get()
	for i, p := range list {
		g, day := set.PlantingIndexAt(time.Unix(p.Taken, 0))
		rows[i] = []any{p.Name, p.Taken, p.Profile, day, g}
		total += p.Bytes
	}
	out := map[string]any{"fps": timelapseFPS, "frames": rows, "profiles": profiles, "bytes": total, "moves": s.frameMoves(list)}
	w.Header().Set("Cache-Control", "no-store")
	writeJSONGz(w, r, out)
}
