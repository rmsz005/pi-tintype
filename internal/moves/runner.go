package moves

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Library is what the runner needs from the photo library.
type Library interface {
	List() ([]photos.Photo, int)
	File(name string, thumb bool) string
}

// Runner keeps the detection going on a library: once after start
// (catching up on photos not judged yet) and after every timelapse photo.
// It works in the background, slowly, steps aside while a photo is taken,
// and never fails a capture: its errors are warnings.
type Runner struct {
	// Enabled says whether detection is on (the setting); nil = on.
	Enabled func() bool
	// Busy says that a photo is being taken or the camera is wanted; the
	// runner waits meanwhile. nil = never.
	Busy func() bool

	lib       Library
	store     *Store
	det       *Detector
	cachePath string
	kick      chan struct{}
	warned    map[string]bool
	ctx       context.Context
}

// startDelay lets the start-up (camera, copies) settle before the catch-up.
const startDelay = 20 * time.Second

// NewRunner makes a runner whose memory is in cachePath (it may be deleted:
// the photos are then judged again).
func NewRunner(lib Library, store *Store, cachePath string) *Runner {
	r := &Runner{lib: lib, store: store, cachePath: cachePath, kick: make(chan struct{}, 1), warned: map[string]bool{}, ctx: context.Background()}
	r.det = New(r.load)
	r.det.Abort = func() bool { return r.ctx.Err() != nil }
	r.det.Checkpoint = r.saveCache
	if err := r.det.LoadCache(cachePath); err != nil {
		sdlog.Warnf("moves: %s unreadable (%v): the photos will be judged again", cachePath, err)
	}
	return r
}

// Kick asks for a pass soon (a photo was taken, or detection was switched
// on). It never blocks.
func (r *Runner) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Run works until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	r.ctx = ctx
	if !pause(ctx, startDelay) {
		return
	}
	for {
		r.pass()
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		}
	}
}

func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

var errStopped = errors.New("stopped")

// load reads a photo's thumbnail slowly: it waits while the camera is busy
// and rests twice as long as the read took (the Zero has one core), so the
// catch-up uses about a third of it.
func (r *Runner) load(name string) ([]float64, error) {
	for r.Busy != nil && r.Busy() {
		if !pause(r.ctx, 2*time.Second) {
			return nil, errStopped
		}
	}
	path := r.lib.File(name, true)
	if filepath.Base(filepath.Dir(path)) != "thumbs" {
		return nil, errors.New("no thumbnail") // File() falls back to the full-size photo: far too big
	}
	start := time.Now()
	v, err := LoadThumb(path)
	if !pause(r.ctx, 2*time.Since(start)) {
		return nil, errStopped
	}
	return v, err
}

func (r *Runner) saveCache() {
	if !r.det.Dirty() {
		return
	}
	if err := r.det.Save(r.cachePath); err != nil {
		sdlog.Warnf("moves: saving %s: %v", r.cachePath, err)
	}
}

// pass judges the photos not judged yet and records what it found. Whatever
// goes wrong in it is logged and left for the next pass.
func (r *Runner) pass() {
	defer func() {
		if p := recover(); p != nil {
			sdlog.Errorf("moves: detection failed: %v", p)
		}
	}()
	if r.Enabled != nil && !r.Enabled() {
		return
	}
	list, _ := r.lib.List()
	var frames []Frame
	taken := map[string]int64{}
	for _, p := range list {
		if p.Source != "timelapse" || p.Archived {
			continue
		}
		profile := p.Profile
		if profile == "" {
			profile = "default"
		}
		frames = append(frames, Frame{p.Name, p.Taken, profile})
		taken[p.Name] = p.Taken
	}
	start := time.Now()
	bad := r.det.Run(frames, false)
	if r.ctx.Err() != nil {
		r.saveCache()
		return
	}
	for _, name := range bad {
		if !r.warned[name] {
			r.warned[name] = true
			sdlog.Warnf("moves: photo %s skipped: its thumbnail can't be read", name)
		}
	}
	hits := map[string]Detected{}
	for _, h := range r.det.Hits() {
		hits[h.Name] = Detected{Taken: taken[h.Name], Score: h.Score}
	}
	changed, err := r.store.SetDetections(hits)
	if err != nil {
		sdlog.Warnf("moves: saving the markers: %v", err)
	}
	if changed {
		sdlog.Infof("moves: detection now flags %d photos", len(hits))
	}
	if r.det.Dirty() {
		if took := time.Since(start); took > 5*time.Second {
			sdlog.Infof("moves: caught up on %d photos in %s", len(frames), took.Round(time.Second))
		}
		r.saveCache()
	}
}
