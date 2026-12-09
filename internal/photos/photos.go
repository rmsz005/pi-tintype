// Package photos is the photo library on disk: <dir>/<name>.jpg,
// <dir>/thumbs/<name>.jpg, <dir>/previews/<name>.jpg (previews.go) and
// <dir>/meta/<name>.json, where name is the capture time (20261001-201000). Archived photos have the same layout under
// <dir>/archive/: archiving moves the files, so the folders are the truth.
// It doesn't know how photos are taken.
package photos

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

var nameRe = regexp.MustCompile(`^\d{8}-\d{6}(-\d+)?$`)

// ValidName reports whether name is a photo name (and safe in a path).
func ValidName(name string) bool { return nameRe.MatchString(name) }

type Photo struct {
	Name        string     `json:"name"`
	Taken       int64      `json:"taken"` // unix seconds
	Width       int        `json:"width"`
	Height      int        `json:"height"`
	Bytes       int64      `json:"bytes"`
	Fav         bool       `json:"fav"`
	Source      string     `json:"source"` // "manual" or "timelapse"
	ExposureUs  float64    `json:"exposureUs,omitempty"`
	Gain        float64    `json:"gain,omitempty"`
	Lux         float64    `json:"lux,omitempty"`
	ColourTemp  float64    `json:"colourTemp,omitempty"`
	ColourGains [2]float64 `json:"colourGains,omitempty"`
	Sharpness   float64    `json:"sharpness,omitempty"`  // at the focus spot (drift check)
	Brightness  float64    `json:"brightness,omitempty"` // mean luma 0-255 (exposure check)
	Profile     string     `json:"profile,omitempty"`    // camera profile it was taken with ("" = before profiles)
	Archived    bool       `json:"archived,omitempty"`   // in <dir>/archive (kept out of the gallery and the checks)
	// The preview's pixel size (RFD 0013, amendment 2026-10-10); 0 for photos whose preview was made before it was recorded.
	PreviewWidth  int `json:"previewWidth,omitempty"`
	PreviewHeight int `json:"previewHeight,omitempty"`
}

// Shot is what the camera reports about a photo it just wrote.
type Shot struct {
	Width, Height int
	ExposureUs    float64
	Gain          float64
	Lux           float64
	ColourTemp    float64
	ColourGains   [2]float64
	Sharpness     float64
	Ms            int
	Profile       string
	// The preview's size if the camera said (0 = it did not: read the file).
	PreviewWidth, PreviewHeight int
}

// ShootFunc takes a photo, writing the JPEG, its thumbnail and (best effort)
// its preview to these paths.
type ShootFunc func(jpegPath, thumbPath, previewPath string) (Shot, error)

var ErrNotFound = errors.New("no such photo")

type Library struct {
	dir string

	captureMu sync.Mutex // one capture at a time

	mu        sync.Mutex
	photos    map[string]*Photo
	version   int // bumped on every change; lets clients skip unchanged lists
	capturing bool

	previewKick chan struct{}
}

func (l *Library) Dir() string { return l.dir }

// root is the folder a photo's files are in: the library, or its archive.
func (l *Library) root(archived bool) string {
	if archived {
		return filepath.Join(l.dir, "archive")
	}
	return l.dir
}

// Paths of a photo's three files, in the library or the archive. Callers
// that know the photo use its Archived flag; new photos are never archived.
func (l *Library) jpegPathIn(name string, archived bool) string {
	return filepath.Join(l.root(archived), name+".jpg")
}
func (l *Library) thumbPathIn(name string, archived bool) string {
	return filepath.Join(l.root(archived), "thumbs", name+".jpg")
}
func (l *Library) metaPathIn(name string, archived bool) string {
	return filepath.Join(l.root(archived), "meta", name+".json")
}
func (l *Library) jpegPath(name string) string  { return l.jpegPathIn(name, false) }
func (l *Library) thumbPath(name string) string { return l.thumbPathIn(name, false) }

// Open loads the library in dir, creating it if needed.
func Open(dir string) (*Library, error) {
	l := &Library{dir: dir, photos: map[string]*Photo{}, previewKick: make(chan struct{}, 1)}
	for _, d := range []string{dir, filepath.Join(dir, "thumbs"), filepath.Join(dir, "meta"), filepath.Join(dir, "previews")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	archived := 0
	for _, inArchive := range []bool{false, true} {
		entries, err := os.ReadDir(l.root(inArchive))
		if errors.Is(err, os.ErrNotExist) {
			continue // no archive yet
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".jpg")
			if !ok || !ValidName(name) {
				continue
			}
			p := &Photo{Name: name, Source: "manual"}
			if raw, err := os.ReadFile(l.metaPathIn(name, inArchive)); err == nil {
				json.Unmarshal(raw, p)
			}
			p.Archived = inArchive // the folder decides
			if p.Taken == 0 {
				if t, err := time.ParseInLocation("20060102-150405", name[:15], time.Local); err == nil {
					p.Taken = t.Unix()
				}
			}
			if fi, err := os.Stat(l.jpegPathIn(name, inArchive)); err == nil {
				p.Bytes = fi.Size()
			}
			l.photos[name] = p
			if inArchive {
				archived++
			}
		}
	}
	// The H.264 timelapse frames of earlier versions (ADR 0017, replaced by
	// previews in RFD 0013): no longer used.
	for _, d := range []string{filepath.Join(dir, "frames"), filepath.Join(dir, "archive", "frames")} {
		if _, err := os.Stat(d); err == nil {
			go func() {
				if err := os.RemoveAll(d); err != nil {
					sdlog.Warnf("photos: removing %s: %v", d, err)
				}
			}()
		}
	}
	sdlog.Infof("photos: %d in %s (%d archived)", len(l.photos), dir, archived)
	return l, nil
}

func (l *Library) saveMeta(p *Photo) error {
	js, _ := json.MarshalIndent(p, "", "  ")
	return atomicfile.Write(l.metaPathIn(p.Name, p.Archived), js)
}

// Capture takes a photo with shoot and adds it to the library.
func (l *Library) Capture(source string, shoot ShootFunc) (Photo, error) {
	l.captureMu.Lock()
	defer l.captureMu.Unlock()
	l.setCapturing(true)
	defer l.setCapturing(false)

	now := time.Now()
	name := now.Format("20060102-150405")
	for i := 2; ; i++ { // two photos in the same second
		_, inLibrary := os.Stat(l.jpegPath(name))
		_, inArchive := os.Stat(l.jpegPathIn(name, true))
		if os.IsNotExist(inLibrary) && os.IsNotExist(inArchive) {
			break
		}
		name = fmt.Sprintf("%s-%d", now.Format("20060102-150405"), i)
	}
	shot, err := shoot(l.jpegPath(name), l.thumbPath(name), l.previewPathIn(name, false))
	if err != nil {
		return Photo{}, err
	}
	p := &Photo{
		Name: name, Taken: now.Unix(), Source: source,
		Width: shot.Width, Height: shot.Height,
		ExposureUs: shot.ExposureUs, Gain: shot.Gain, Lux: shot.Lux, ColourTemp: shot.ColourTemp,
		ColourGains: shot.ColourGains, Sharpness: shot.Sharpness, Profile: shot.Profile,
	}
	if fi, err := os.Stat(l.jpegPath(name)); err == nil {
		p.Bytes = fi.Size()
	}
	p.Brightness, _ = meanLuma(l.thumbPath(name))
	p.PreviewWidth, p.PreviewHeight = shot.PreviewWidth, shot.PreviewHeight
	if p.PreviewWidth == 0 || p.PreviewHeight == 0 {
		p.PreviewWidth, p.PreviewHeight = jpegSize(l.previewPathIn(name, false)) // 0 x 0 when there is none
	}
	if err := l.saveMeta(p); err != nil {
		sdlog.Errorf("photo %s: saving metadata: %v", name, err)
	}

	l.mu.Lock()
	l.photos[name] = p
	l.version++
	out := *p
	l.mu.Unlock()
	sdlog.Infof("photo %s (%s): %dx%d in %d ms", name, source, out.Width, out.Height, shot.Ms)
	if _, err := os.Stat(l.previewPathIn(name, false)); err != nil {
		l.kickPreviews() // an older ocellus: made here instead
	}
	return out, nil
}

// Backfill measures the brightness of photos taken before it was recorded.
// It runs slowly on purpose (the Zero has one core); start it on its own goroutine.
func (l *Library) Backfill() {
	l.mu.Lock()
	var todo []string
	for name, p := range l.photos {
		if p.Brightness == 0 {
			todo = append(todo, name)
		}
	}
	l.mu.Unlock()
	if len(todo) == 0 {
		return
	}
	done := 0
	for _, name := range todo {
		b, err := meanLuma(l.thumbPath(name))
		if err != nil {
			continue
		}
		l.mu.Lock()
		p, ok := l.photos[name]
		if ok {
			p.Brightness = b
		}
		var cp Photo
		if ok {
			cp = *p
		}
		l.mu.Unlock()
		if ok && l.saveMeta(&cp) == nil {
			done++
		}
		time.Sleep(50 * time.Millisecond)
	}
	sdlog.Infof("photos: measured the brightness of %d older photos", done)
}

func (l *Library) setCapturing(v bool) {
	l.mu.Lock()
	l.capturing = v
	l.mu.Unlock()
}

// Get returns a copy of one photo's record.
func (l *Library) Get(name string) (Photo, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.photos[name]
	if !ok {
		return Photo{}, ErrNotFound
	}
	return *p, nil
}

// SetFav marks or unmarks a photo as a favourite.
func (l *Library) SetFav(name string, fav bool) (Photo, error) {
	l.mu.Lock()
	p, ok := l.photos[name]
	if !ok {
		l.mu.Unlock()
		return Photo{}, ErrNotFound
	}
	p.Fav = fav
	l.version++
	cp := *p
	l.mu.Unlock()
	return cp, l.saveMeta(&cp)
}

// Remove deletes a photo and its thumbnail and metadata.
func (l *Library) Remove(name string) { l.RemoveMany([]string{name}) }

// RemoveMany deletes photos (from the library or the archive) and returns
// how many there were.
func (l *Library) RemoveMany(names []string) int {
	return l.RemoveIf(names, func(Photo) bool { return true })
}

// RemoveIf deletes the named photos for which ok still holds, judged under
// the library's lock (so a photo marked a favourite or archived a moment
// ago is kept), and returns how many it deleted.
func (l *Library) RemoveIf(names []string, ok func(Photo) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, name := range names {
		p, found := l.photos[name]
		if !found || !ok(*p) {
			continue
		}
		for _, f := range []string{l.jpegPathIn(name, p.Archived), l.thumbPathIn(name, p.Archived), l.metaPathIn(name, p.Archived),
			l.previewPathIn(name, p.Archived)} {
			os.Remove(f)
		}
		delete(l.photos, name)
		n++
	}
	if n > 0 {
		l.version++
	}
	return n
}

// SetArchived moves photos into the archive (or back) with their thumbnail
// and metadata, and returns how many moved. Moves stay on the same
// filesystem, so they're renames: instant and nothing is copied.
func (l *Library) SetArchived(names []string, archived bool) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	to := l.root(archived)
	for _, d := range []string{to, filepath.Join(to, "thumbs"), filepath.Join(to, "meta"), filepath.Join(to, "previews")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return 0, err
		}
	}
	n := 0
	for _, name := range names {
		p, ok := l.photos[name]
		if !ok || p.Archived == archived {
			continue
		}
		if err := os.Rename(l.jpegPathIn(name, p.Archived), l.jpegPathIn(name, archived)); err != nil {
			return n, err
		}
		// The thumbnail, preview and metadata follow (any may be missing on old photos).
		os.Rename(l.thumbPathIn(name, p.Archived), l.thumbPathIn(name, archived))
		os.Rename(l.previewPathIn(name, p.Archived), l.previewPathIn(name, archived))
		os.Remove(l.metaPathIn(name, p.Archived))
		p.Archived = archived
		js, _ := json.MarshalIndent(p, "", "  ")
		atomicfile.Write(l.metaPathIn(name, archived), js)
		n++
	}
	if n > 0 {
		l.version++
	}
	return n, nil
}

// SetFavMany marks or unmarks photos as favourites and returns how many changed.
func (l *Library) SetFavMany(names []string, fav bool) int {
	l.mu.Lock()
	var changed []Photo
	for _, name := range names {
		if p, ok := l.photos[name]; ok && p.Fav != fav {
			p.Fav = fav
			changed = append(changed, *p)
		}
	}
	if len(changed) > 0 {
		l.version++
	}
	l.mu.Unlock()
	for i := range changed {
		l.saveMeta(&changed[i])
	}
	return len(changed)
}

// List returns every photo, newest first, and the library version.
func (l *Library) List() ([]Photo, int) {
	l.mu.Lock()
	list := make([]Photo, 0, len(l.photos))
	for _, p := range l.photos {
		list = append(list, *p)
	}
	version := l.version
	l.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		if list[i].Taken != list[j].Taken {
			return list[i].Taken > list[j].Taken
		}
		return list[i].Name > list[j].Name
	})
	return list, version
}

// Version changes whenever the library does.
func (l *Library) Version() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version
}

// File returns the path of a photo's JPEG, or of its thumbnail when thumb is
// set and one exists.
func (l *Library) File(name string, thumb bool) string {
	l.mu.Lock()
	archived := l.photos[name] != nil && l.photos[name].Archived
	l.mu.Unlock()
	if thumb {
		if _, err := os.Stat(l.thumbPathIn(name, archived)); err == nil {
			return l.thumbPathIn(name, archived)
		}
	}
	return l.jpegPathIn(name, archived)
}

type Stats struct {
	Version        int   `json:"version"`
	Count          int   `json:"count"`
	TimelapseCount int   `json:"timelapseCount"`
	Bytes          int64 `json:"bytes"`
	TimelapseBytes int64 `json:"timelapseBytes"`
	Capturing      bool  `json:"capturing"`
	Archived       int   `json:"archived"`
}

func (l *Library) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := Stats{Version: l.version, Capturing: l.capturing}
	for _, p := range l.photos {
		st.Bytes += p.Bytes
		if p.Archived {
			st.Archived++
			continue
		}
		st.Count++
		if p.Source == "timelapse" {
			st.TimelapseCount++
			st.TimelapseBytes += p.Bytes
		}
	}
	return st
}

// timelapse returns the timelapse photos matching keep, oldest first.
func (l *Library) timelapse(keep func(*Photo) bool) []Photo {
	l.mu.Lock()
	var list []Photo
	for _, p := range l.photos {
		if p.Source == "timelapse" && !p.Archived && keep(p) {
			list = append(list, *p)
		}
	}
	l.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Taken < list[j].Taken })
	return list
}
