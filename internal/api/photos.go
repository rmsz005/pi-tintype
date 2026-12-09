package api

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// The photo list's version counts from zero at every start, so its ETag also
// names this run: otherwise a browser holding "version 3" from before a
// restart gets a 304 for a different list with the same number.
var listRun = strconv.FormatInt(time.Now().UnixNano(), 36)

// GET /api/photos -> {"photos": [[name, taken, fav, source, archived, day, planting, profile], ...]},
// newest first. day and planting are the photo's planting Day number and the planting's
// place in the settings' plantings, counted from 1 (both 0 outside every planting):
// the server alone decides them. "moves" beside it lists the move
// markers (GET /api/moves, RFD 0015). This list grows by ~100 entries a
// day, so it is compact, gzipped and ETag-cached; the ETag also names the
// days and plantings, which change the numbers.
func (s *Server) handlePhotoList(w http.ResponseWriter, r *http.Request) {
	set := s.Settings.Get()
	etag := fmt.Sprintf(`"p%s-%d-%s-%d"`, listRun, s.Photos.Version(), plantingsTag(set), s.movesVersion())
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	list, version := s.Photos.List()
	w.Header().Set("ETag", fmt.Sprintf(`"p%s-%d-%s-%d"`, listRun, version, plantingsTag(set), s.movesVersion())) // in case it changed meanwhile
	rows := make([][]any, len(list))
	for i, p := range list {
		g, day := set.PlantingIndexAt(time.Unix(p.Taken, 0))
		rows[i] = []any{p.Name, p.Taken, p.Fav, p.Source, p.Archived, day, g, p.Profile}
	}
	writeJSONGz(w, r, map[string]any{"photos": rows, "moves": s.markers()})
}

// plantingsTag names the settings that decide a photo's Day number.
func plantingsTag(set settings.Settings) string {
	b, _ := json.Marshal([]any{set.Days.Start, set.Plantings})
	h := fnv.New64a()
	h.Write(b)
	return strconv.FormatUint(h.Sum64(), 36)
}

// POST /api/photos/batch {"action": "delete"|"archive"|"unarchive"|"fav"|"unfav",
// "names": [...]} applies one action to many photos -> {"done": n}. A delete
// with "storage": true deletes the copies in storage first (none deleted on
// the Pi if that fails).
func (s *Server) handlePhotoBatch(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct {
		Action  string   `json:"action"`
		Names   []string `json:"names"`
		Storage bool     `json:"storage"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Names) == 0 || len(in.Names) > 20000 {
		writeError(w, http.StatusBadRequest, "send 1 to 20000 photo names")
		return
	}
	for _, n := range in.Names {
		if !photos.ValidName(n) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("not a photo name: %q", n))
			return
		}
	}
	var done int
	var err error
	switch in.Action {
	case "delete":
		if in.Storage && !s.removeCopies(w, r, in.Names) {
			return
		}
		done = s.Photos.RemoveMany(in.Names)
	case "archive", "unarchive":
		done, err = s.Photos.SetArchived(in.Names, in.Action == "archive")
	case "fav", "unfav":
		done = s.Photos.SetFavMany(in.Names, in.Action == "fav")
	default:
		writeError(w, http.StatusBadRequest, "action must be delete, archive, unarchive, fav or unfav")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("%s stopped after %d photos: %v", in.Action, done, err))
		return
	}
	sdlog.Infof("photos: %s %d of %d by %s", in.Action, done, len(in.Names), deviceLabel(r.UserAgent()))
	s.invalidateState()
	writeJSON(w, http.StatusOK, map[string]any{"done": done})
}

// removeCopies deletes photos' copies in storage (when copies are on) and
// says so; false when it failed (the error is written).
func (s *Server) removeCopies(w http.ResponseWriter, r *http.Request, names []string) bool {
	if s.Copies == nil {
		return true
	}
	n, err := s.Copies.RemoveCopies(r.Context(), names)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("nothing deleted: the copies in storage couldn't be (%d of %d done): %v", n, len(names), err))
		return false
	}
	sdlog.Infof("photos: %d copies deleted from storage by %s", n, deviceLabel(r.UserAgent()))
	return true
}

// GET / PATCH {"fav": bool} / DELETE /api/photos/<name>[?storage=1]
func (s *Server) handlePhotoOne(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/photos/")
	if !photos.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	if !methods(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete) {
		return
	}
	p, err := s.Photos.Get(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, p)
	case http.MethodPatch:
		var in struct {
			Fav *bool `json:"fav"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Fav == nil {
			writeError(w, http.StatusBadRequest, `expected {"fav": true|false}`)
			return
		}
		if p, err = s.Photos.SetFav(name, *in.Fav); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		if r.URL.Query().Get("storage") == "1" && !s.removeCopies(w, r, []string{name}) {
			return
		}
		s.Photos.Remove(name)
		sdlog.Infof("photo %s deleted", name)
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// GET /photos/<name>.jpg, /photos/thumbs/<name>.jpg and
// /photos/previews/<name>.jpg (immutable, cached forever).
func (s *Server) handlePhotoFile(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/photos/")
	thumb, preview := false, false
	if t, ok := strings.CutPrefix(rel, "thumbs/"); ok {
		rel, thumb = t, true
	} else if p, ok := strings.CutPrefix(rel, "previews/"); ok {
		rel, preview = p, true
	}
	name, ok := strings.CutSuffix(rel, ".jpg")
	if !ok && !thumb && !preview { // /photos/2026-10-03: a screen of the dashboard, not a file
		s.page.ServeHTTP(w, r)
		return
	}
	if !ok || !photos.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	if preview {
		// ?via=store: straight from the storage bucket when it has the
		// preview, so the Pi doesn't carry the picture; the player
		// asks again without it if the bucket doesn't answer.
		if r.URL.Query().Get("via") == "store" && s.Copies != nil {
			if link, ok := s.Copies.PreviewURL(name); ok {
				w.Header().Set("Cache-Control", "private, max-age=600") // the link lasts an hour or more
				http.Redirect(w, r, link, http.StatusFound)
				return
			}
		}
		path, made := s.Photos.PreviewFile(name)
		if made {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache") // the photo, until its preview is made
		}
		http.ServeFile(w, r, path)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	if r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tintype-%s.jpg"`, name))
	}
	http.ServeFile(w, r, s.Photos.File(name, thumb))
}
