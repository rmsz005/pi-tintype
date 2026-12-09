// Package storage copies the photo library to an S3-compatible bucket
// in the layout documented in docs/storage-layout.md: that
// layout is the whole contract with whatever reads the bucket.
//
// Copies are derived from the library on disk, so nothing is lost when the
// store is unreachable or tintype restarts: whatever isn't copied yet is
// simply still to do. What has been copied is kept in a small state file of
// its own; the library doesn't know about storage.
package storage

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/s3"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// Layout is the version of docs/storage-layout.md this writes.
const Layout = 1

// Config is where copies go. Camera is the top folder in the bucket.
type Config struct {
	Endpoint, Region, Bucket, AccessKey, SecretKey string
	Camera                                         string
}

// Ready reports whether there's enough to copy anything.
func (c Config) Ready() bool {
	return c.Endpoint != "" && c.Bucket != "" && c.AccessKey != "" && c.SecretKey != "" && c.Camera != ""
}

// Library is what the uploader needs from the photo library.
type Library interface {
	List() ([]photos.Photo, int)
	Version() int
	File(name string, thumb bool) string
	PreviewFile(name string) (path string, ok bool)
}

// Marks is the document of the move markers: the bytes to put in
// <camera>/moves.json and how many markers they hold.
type Marks interface {
	Document() (body []byte, n int)
}

// Status is what the dashboard shows.
type Status struct {
	Endpoint    string `json:"endpoint"`
	Bucket      string `json:"bucket"`
	Camera      string `json:"camera"`
	Copied      int    `json:"copied"`      // photos in the bucket (as far as tintype knows)
	Waiting     int    `json:"waiting"`     // photos (or their info) still to copy
	LastCopy    int64  `json:"lastCopy"`    // unix seconds of the last successful copy
	LastError   string `json:"lastError"`   // "" once a copy works again
	LastErrorAt int64  `json:"lastErrorAt"` //
	RetryAt     int64  `json:"retryAt"`     // when it tries again after an error
	// The daily check of the bucket against what tintype thinks it copied.
	LastCheck    int64 `json:"lastCheck"`    // unix seconds; 0 = not yet
	CheckMissing int   `json:"checkMissing"` // photos the last check found missing or different (copied again)
}

type entry struct {
	ETag string `json:"etag"` // of the JPEG
	Meta string `json:"meta"` // hash of the info last sent
	// Preview: the size of the preview copied (<name>.preview.jpg, RFD 0013);
	// 0 = none yet. Players read it from the bucket for long stretches.
	Preview int64 `json:"preview,omitempty"`
}

type Uploader struct {
	cfg       Config
	client    *s3.Client
	lib       Library
	statePath string
	version   string // tintype's, written into camera.json
	// Busy reports that someone is watching live; older photos then wait so
	// the copies don't compete with the live picture. New photos still go.
	Busy func() bool
	// Marks, when set, is copied to <camera>/moves.json each time it changes.
	Marks Marks
	// Plantings, when set, gives the settings whose days and plantings are copied to
	// <camera>/plantings.json when the uploader starts and each time they change.
	Plantings func() settings.Settings
	// Expired, when set, reports the photos removed from the camera because
	// their verified copy is kept in storage: that copy is now
	// the only one, so it's never an orphan to clean up.
	Expired func(name string) bool

	plantingsSent string // hash of the plantings document last copied ("" = none yet)
	counted       bool   // st.Waiting has been counted at least once

	mu      sync.Mutex
	done    map[string]entry
	st      Status
	dirty   bool
	savedAt time.Time
	camSent bool
	moves   string // hash of the markers document last copied ("" = none)
}

// New returns an uploader for lib; statePath remembers what was copied.
func New(cfg Config, lib Library, statePath, version string) *Uploader {
	u := &Uploader{
		cfg: cfg, lib: lib, statePath: statePath, version: version,
		client: &s3.Client{Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket,
			AccessKey: cfg.AccessKey, SecretKey: cfg.SecretKey},
		done: map[string]entry{},
		st:   Status{Endpoint: cfg.Endpoint, Bucket: cfg.Bucket, Camera: cfg.Camera},
	}
	if b, err := os.ReadFile(statePath); err == nil {
		var st stateFile
		switch err := json.Unmarshal(b, &st); {
		case err != nil:
			sdlog.Warnf("storage: %s unreadable (%v): everything will be copied again", statePath, err)
		case st.Target != u.target():
			sdlog.Infof("storage: copies used to go to %s: everything will be copied to %s", st.Target, u.target())
		default:
			u.done, u.moves = st.Done, st.Moves
		}
		if u.done == nil {
			u.done = map[string]entry{}
		}
	}
	return u
}

// stateFile is what was copied, and where to: another bucket or camera name
// starts again from nothing.
type stateFile struct {
	Target string           `json:"target"`
	Done   map[string]entry `json:"done"`
	Moves  string           `json:"moves,omitempty"` // hash of the markers document copied
}

func (u *Uploader) target() string {
	return strings.TrimRight(u.cfg.Endpoint, "/") + "/" + u.cfg.Bucket + "/" + u.cfg.Camera
}

// Status returns a copy of the current status.
func (u *Uploader) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

// Copied reports whether the photo's JPEG is in the bucket.
func (u *Uploader) Copied(name string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.done[name].ETag != ""
}

// Retry waits after consecutive failures: 1, 2, then every 5 minutes. The cap
// is short so copies resume soon after a long outage of the bucket.
var retry = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}

// retryWait is the wait after the given number of consecutive failures.
func retryWait(fails int) time.Duration {
	return retry[min(fails, len(retry)-1)]
}

const (
	idlePoll    = 15 * time.Second // how often a quiet library is checked for changes
	backfillGap = 2 * time.Second  // between copies of older photos: ~15% of the Pi's CPU
	recent      = time.Hour        // photos younger than this go even while someone watches live
)

// How often the bucket is checked against the record of what was copied:
// a store can lose objects (a wiped volume, a restored backup), and copies
// must be known to be there before anything relies on them.
const (
	checkEvery = 24 * time.Hour
	checkFirst = 10 * time.Minute // after a start, once the newest photos are out
)

// Run copies until ctx ends, then saves the record.
func (u *Uploader) Run(ctx context.Context) {
	sdlog.Infof("storage: copying photos to %s/%s/%s/", u.cfg.Endpoint, u.cfg.Bucket, u.cfg.Camera)
	fails := 0
	seen := -1
	nextCheck := time.Now().Add(checkFirst)
	if u.empty() {
		nextCheck = time.Now() // no record (first start, or lost): adopt what's already there
	}
	for ctx.Err() == nil {
		// The check runs here, between copies, never during one: a copy
		// made between its listing and its comparison would look missing.
		if !time.Now().Before(nextCheck) {
			if err := u.check(ctx); err != nil {
				sdlog.Warnf("storage: %v (checking again in an hour)", err)
				nextCheck = time.Now().Add(time.Hour)
			} else {
				nextCheck = time.Now().Add(checkEvery)
				seen = -1
			}
			u.save(true)
		}
		if v := u.lib.Version(); v == seen && !u.hasWork() && !u.marksDue() && !u.plantingsDue() {
			u.save(false)
			sleep(ctx, idlePoll)
			continue
		} else {
			seen = v
		}
		n, err := u.pass(ctx, func(old bool) bool {
			if old && u.Busy != nil && u.Busy() {
				return false
			}
			if old {
				sleep(ctx, backfillGap)
			}
			return ctx.Err() == nil
		})
		u.save(false)
		if err != nil {
			wait := retryWait(fails)
			fails++
			u.failed(err, wait)
			sleep(ctx, wait)
			seen = -1
			continue
		}
		fails = 0
		if n == 0 { // nothing done: busy, or nothing to do
			sleep(ctx, idlePoll)
		}
	}
	u.save(true)
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (u *Uploader) empty() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.done) == 0
}

// check compares the bucket with the record of what was copied:
//   - a photo whose JPEG is missing there, or differs (size, ETag), is
//     forgotten, so it's copied again; one whose info is missing gets its
//     info again;
//   - a photo found there but not in the record (the record was lost) is
//     adopted when the object is byte-identical to the photo on the Pi
//     (same MD5), instead of being uploaded again.
func (u *Uploader) check(ctx context.Context) error {
	objs, err := u.client.List(ctx, u.cfg.Camera+"/photos/")
	if err != nil {
		return fmt.Errorf("checking the bucket: %w", err)
	}
	have := make(map[string]s3.Object, len(objs))
	for _, o := range objs {
		have[o.Key] = o
	}
	if u.Marks != nil && u.moves != "" { // the markers document is copied again if it is gone
		if objs, err := u.client.List(ctx, u.cfg.Camera+"/moves.json"); err != nil {
			return fmt.Errorf("checking the bucket: %w", err)
		} else if len(objs) == 0 || objs[0].Key != u.cfg.Camera+"/moves.json" {
			u.mu.Lock()
			u.moves, u.dirty = "", true
			u.mu.Unlock()
		}
	}
	list, _ := u.lib.List()
	missing, adopted := 0, 0
	for _, p := range list {
		base := Key(u.cfg.Camera, p.Name)
		jpg, hasJPG := have[base+".jpg"]
		_, hasInfo := have[base+".json"]
		e := u.entry(p.Name)
		if prev, ok := have[base+".preview.jpg"]; e.Preview != 0 && (!ok || prev.Size != e.Preview) {
			e.Preview = 0 // copied again
			u.put(p.Name, e)
		}
		switch {
		case e.ETag != "":
			if !hasJPG || jpg.Size != p.Bytes || (e.ETag != "?" && jpg.ETag != e.ETag) {
				u.forget(p.Name)
				missing++
			} else if !hasInfo {
				e.Meta = ""
				u.put(p.Name, e)
				missing++
			}
		case hasJPG && jpg.Size == p.Bytes && hasInfo:
			if sum, err := fileMD5(u.lib.File(p.Name, false)); err == nil && sum == jpg.ETag {
				u.put(p.Name, entry{ETag: jpg.ETag}) // its info is sent again (cheap): it may be older
				adopted++
			}
		}
	}
	u.mu.Lock()
	u.st.LastCheck, u.st.CheckMissing = time.Now().Unix(), missing
	u.mu.Unlock()
	switch {
	case missing > 0:
		sdlog.Infof("storage: check: %d photos missing or different in the bucket: copying them again", missing)
	case adopted > 0:
		sdlog.Infof("storage: check: %d photos already in the bucket, not copied again", adopted)
	default:
		sdlog.Infof("storage: check: the bucket has every copied photo (%d objects)", len(objs))
	}
	return nil
}

func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (u *Uploader) forget(name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.done, name)
	u.dirty = true
}

func (u *Uploader) put(name string, e entry) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.done[name] = e
	u.dirty = true
}

// Step is one step of Test.
type Step struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Test writes, reads back, lists and deletes a small object in the camera's
// folder: everything copies and checks need. It stops at the first failure
// (still deleting what it wrote).
func (u *Uploader) Test(ctx context.Context) (steps []Step) { // named: the deferred delete adds its step
	key := u.cfg.Camera + "/.tintype-test"
	body := []byte("tintype storage test " + time.Now().Format(time.RFC3339))
	step := func(name string, err error) bool {
		s := Step{Name: name, OK: err == nil}
		if err != nil {
			s.Detail = err.Error()
		}
		steps = append(steps, s)
		return err == nil
	}
	if !step("write", func() error { _, err := u.client.Put(ctx, key, body, "text/plain"); return err }()) {
		return steps
	}
	defer func() { step("delete", u.client.Delete(ctx, key)) }()
	if !step("read back", func() error {
		b, err := u.client.Get(ctx, key)
		if err == nil && string(b) != string(body) {
			err = errors.New("read back something else than was written")
		}
		return err
	}()) {
		return steps
	}
	step("list", func() error {
		list, err := u.client.List(ctx, key)
		if err == nil && (len(list) != 1 || list[0].Key != key) {
			err = fmt.Errorf("the listing doesn't show what was written (%d objects)", len(list))
		}
		return err
	}())
	return steps
}

func (u *Uploader) hasWork() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st.Waiting > 0
}

type job struct {
	p       photos.Photo
	info    []byte
	hash    string
	photo   bool  // the JPEG
	meta    bool  // its info
	preview int64 // its preview, this size (0 = not)
}

// todo lists what isn't in the bucket yet, newest first (so today's photos
// don't wait behind a backfill).
func (u *Uploader) todo() []job {
	list, _ := u.lib.List() // newest first
	u.mu.Lock()
	defer u.mu.Unlock()
	var jobs []job
	present := make(map[string]bool, len(list))
	copied := 0
	for _, p := range list {
		present[p.Name] = true
		info := infoJSON(p)
		sum := sha256.Sum256(info)
		h := hex.EncodeToString(sum[:8])
		e := u.done[p.Name]
		if e.ETag != "" {
			copied++
		}
		var preview int64
		if path, ok := u.lib.PreviewFile(p.Name); ok {
			if fi, err := os.Stat(path); err == nil && fi.Size() != e.Preview {
				preview = fi.Size()
			}
		}
		if e.ETag == "" || e.Meta != h || preview != 0 {
			jobs = append(jobs, job{p: p, info: info, hash: h, photo: e.ETag == "", meta: e.ETag == "" || e.Meta != h, preview: preview})
		}
	}
	for name := range u.done { // deleted on the Pi: stays in the bucket, forgotten here
		if !present[name] {
			delete(u.done, name)
			u.dirty = true
		}
	}
	u.st.Copied, u.st.Waiting = copied, len(jobs)
	u.counted = true
	return jobs
}

// pass copies everything to do once. next is asked before each copy whether
// to go on (old = a photo older than an hour); it returns how many copies
// were made and the first error, which stops the pass.
func (u *Uploader) pass(ctx context.Context, next func(old bool) bool) (int, error) {
	jobs := u.todo() // first, so the status counts what waits even when the store is down
	n := 0
	if u.marksDue() {
		if err := u.sendMarks(ctx); err != nil {
			return 0, err
		}
		n++
	}
	if u.plantingsDue() {
		if err := u.sendPlantings(ctx); err != nil {
			return n, err
		}
		n++
	}
	if len(jobs) == 0 {
		return n, nil
	}
	if err := u.sendCamera(ctx); err != nil {
		return n, err
	}
	version := u.lib.Version()
	for _, j := range jobs {
		// A backfill takes long (~40 min for 900 photos): keep the record
		// on disk as it goes, and let a new photo jump the queue.
		u.save(false)
		if u.lib.Version() != version {
			return n, nil
		}
		old := time.Since(time.Unix(j.p.Taken, 0)) > recent
		if !next(old) {
			if old {
				break // the rest is older still
			}
			continue
		}
		err := u.copy(ctx, j)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errEmpty) {
			continue // deleted meanwhile, or a broken photo: nothing to copy
		}
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

var errEmpty = errors.New("empty photo")

func (u *Uploader) copy(ctx context.Context, j job) error {
	base := Key(u.cfg.Camera, j.p.Name)
	e := u.entry(j.p.Name)
	if j.photo {
		body, err := os.ReadFile(u.lib.File(j.p.Name, false))
		if err != nil {
			return err
		}
		if len(body) == 0 {
			sdlog.Warnf("storage: %s is empty, not copied", j.p.Name)
			return errEmpty
		}
		etag, err := u.client.Put(ctx, base+".jpg", body, "image/jpeg")
		if err != nil {
			return fmt.Errorf("%s.jpg: %w", j.p.Name, err)
		}
		if etag == "" {
			etag = "?"
		}
		e.ETag = etag
		u.set(j.p.Name, e, false) // the photo is safe even if its info fails next
	}
	if j.preview != 0 {
		if path, ok := u.lib.PreviewFile(j.p.Name); ok {
			body, err := os.ReadFile(path)
			if err == nil && len(body) > 0 {
				if _, err := u.client.Put(ctx, base+".preview.jpg", body, "image/jpeg"); err != nil {
					return fmt.Errorf("%s.preview.jpg: %w", j.p.Name, err)
				}
				e.Preview = int64(len(body))
				u.set(j.p.Name, e, !j.meta)
			}
		}
	}
	if !j.meta {
		return nil
	}
	if _, err := u.client.Put(ctx, base+".json", j.info, "application/json"); err != nil {
		return fmt.Errorf("%s.json: %w", j.p.Name, err)
	}
	e.Meta = j.hash
	u.set(j.p.Name, e, true)
	return nil
}

func (u *Uploader) sendCamera(ctx context.Context) error {
	if u.camSent {
		return nil
	}
	b, _ := json.MarshalIndent(map[string]any{
		"layout": Layout, "camera": u.cfg.Camera, "writer": "tintype " + u.version,
	}, "", "  ")
	if _, err := u.client.Put(ctx, u.cfg.Camera+"/camera.json", b, "application/json"); err != nil {
		return fmt.Errorf("camera.json: %w", err)
	}
	u.camSent = true
	return nil
}

// marksDue: the markers changed since they were copied. A store that never
// held a marker has nothing to copy.
func (u *Uploader) marksDue() bool {
	if u.Marks == nil {
		return false
	}
	body, n := u.Marks.Document()
	u.mu.Lock()
	defer u.mu.Unlock()
	if n == 0 && u.moves == "" {
		return false
	}
	return hashOf(body) != u.moves
}

// plantingsDoc is the plantings document: when a day starts and each planting's Day 1
// and last day, so a reader can count "Day N" like tintype does.
func (u *Uploader) plantingsDoc() []byte {
	s := u.Plantings()
	type planting struct {
		Name string `json:"name"`
		Day1 string `json:"day1"`
		End  string `json:"end"`
	}
	gs := make([]planting, 0, len(s.Plantings))
	for _, g := range s.Plantings {
		gs = append(gs, planting{g.Name, g.Day1, g.End})
	}
	b, _ := json.MarshalIndent(map[string]any{
		"version": 1, "day_start": s.Days.Start, "plantings": gs,
	}, "", "  ")
	return b
}

// plantingsDue: the plantings differ from the copy in the bucket (or none was made).
func (u *Uploader) plantingsDue() bool {
	if u.Plantings == nil {
		return false
	}
	h := hashOf(u.plantingsDoc())
	u.mu.Lock()
	defer u.mu.Unlock()
	return h != u.plantingsSent
}

func (u *Uploader) sendPlantings(ctx context.Context) error {
	if err := u.sendCamera(ctx); err != nil {
		return err
	}
	body := u.plantingsDoc()
	if _, err := u.client.Put(ctx, u.cfg.Camera+"/plantings.json", body, "application/json"); err != nil {
		return fmt.Errorf("plantings.json: %w", err)
	}
	u.mu.Lock()
	u.plantingsSent = hashOf(body)
	u.st.LastCopy = time.Now().Unix()
	u.st.LastError, u.st.LastErrorAt, u.st.RetryAt = "", 0, 0
	u.mu.Unlock()
	return nil
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// sendMarks copies the markers document (one object for all markers: a
// reader fetches one file, not one per photo).
func (u *Uploader) sendMarks(ctx context.Context) error {
	if err := u.sendCamera(ctx); err != nil {
		return err
	}
	body, _ := u.Marks.Document()
	if _, err := u.client.Put(ctx, u.cfg.Camera+"/moves.json", body, "application/json"); err != nil {
		return fmt.Errorf("moves.json: %w", err)
	}
	u.mu.Lock()
	u.moves, u.dirty = hashOf(body), true
	u.st.LastCopy = time.Now().Unix()
	u.st.LastError, u.st.LastErrorAt, u.st.RetryAt = "", 0, 0
	u.mu.Unlock()
	return nil
}

func (u *Uploader) entry(name string) entry {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.done[name]
}

func (u *Uploader) set(name string, e entry, finished bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.done[name].ETag == "" && e.ETag != "" {
		u.st.Copied++
	}
	u.done[name] = e
	u.dirty = true
	u.st.LastCopy = time.Now().Unix()
	u.st.LastError, u.st.LastErrorAt, u.st.RetryAt = "", 0, 0
	if finished && u.st.Waiting > 0 {
		u.st.Waiting--
	}
}

func (u *Uploader) failed(err error, wait time.Duration) {
	sdlog.Errorf("storage: %v (trying again in %s)", err, wait)
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	u.st.LastError, u.st.LastErrorAt, u.st.RetryAt = err.Error(), now.Unix(), now.Add(wait).Unix()
}

// save writes the state file when it changed: at most once a minute while
// copying (the SD card), at once when force is set.
func (u *Uploader) save(force bool) {
	u.mu.Lock()
	if !u.dirty || (!force && time.Since(u.savedAt) < time.Minute && u.st.Waiting > 0) {
		u.mu.Unlock()
		return
	}
	b, _ := json.Marshal(stateFile{Target: u.target(), Done: u.done, Moves: u.moves})
	u.dirty, u.savedAt = false, time.Now()
	u.mu.Unlock()
	if err := atomicfile.Write(u.statePath, b); err != nil {
		sdlog.Errorf("storage: %v", err)
	}
}

// PreviewURL is a URL a browser can read the photo's preview at, straight
// from the bucket, for an hour or more; ok false while it isn't copied.
// The URL changes once an hour, so browsers cache the picture meanwhile.
func (u *Uploader) PreviewURL(name string) (string, bool) {
	if u.entry(name).Preview == 0 {
		return "", false
	}
	now := time.Now()
	link, err := u.client.Presign(Key(u.cfg.Camera, name)+".preview.jpg", now.Truncate(time.Hour), 2*time.Hour)
	return link, err == nil
}

// Key is the photo's object name without extension:
// <camera>/photos/YYYY/MM/DD/<name>.
func Key(camera, name string) string {
	return fmt.Sprintf("%s/photos/%s/%s/%s/%s", camera, name[0:4], name[4:6], name[6:8], name)
}

// Info is a photo's .json in the bucket: a documented, stable subset of
// what tintype keeps (docs/storage-layout.md).
type Info struct {
	Layout     int     `json:"layout"`
	Name       string  `json:"name"`
	Taken      int64   `json:"taken"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Bytes      int64   `json:"bytes"`
	Source     string  `json:"source"`
	Profile    string  `json:"profile,omitempty"`
	ExposureUs float64 `json:"exposureUs,omitempty"`
	Gain       float64 `json:"gain,omitempty"`
	Lux        float64 `json:"lux,omitempty"`
	ColourTemp float64 `json:"colourTemp,omitempty"`
	Fav        bool    `json:"fav"`
	Archived   bool    `json:"archived"`
}

func infoJSON(p photos.Photo) []byte {
	b, _ := json.MarshalIndent(Info{
		Layout: Layout, Name: p.Name, Taken: p.Taken, Width: p.Width, Height: p.Height, Bytes: p.Bytes,
		Source: p.Source, Profile: p.Profile, ExposureUs: p.ExposureUs, Gain: p.Gain, Lux: p.Lux,
		ColourTemp: p.ColourTemp, Fav: p.Fav, Archived: p.Archived,
	}, "", "  ")
	return b
}

// sortedNames is for tests and logs.
func sortedNames(m map[string]entry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RemoveCopies deletes photos' copies from the bucket (the photo, its info
// and its preview) and forgets them, for "delete everywhere": the owner
// deletes a photo on the Pi and its copy too. Readers of the bucket (an
// archive viewer) see it gone. It stops at the first error, so nothing is
// deleted on the Pi for a copy still in the bucket.
func (u *Uploader) RemoveCopies(ctx context.Context, names []string) (int, error) {
	n := 0
	for _, name := range names {
		base := Key(u.cfg.Camera, name)
		for _, key := range []string{base + ".jpg", base + ".json", base + ".preview.jpg"} {
			if err := u.client.Delete(ctx, key); err != nil && !errors.Is(err, s3.ErrNotFound) {
				return n, fmt.Errorf("deleting the copy of %s: %w", name, err)
			}
		}
		u.forget(name)
		n++
	}
	return n, nil
}

// Orphans lists the photos with a copy in the bucket that are on the Pi no
// more (deleted there before "delete everywhere" existed, or with "delete
// from the Pi"), oldest first, and how many photos the bucket holds. Photos
// the camera removed after verifying their copy (Expired) are not orphans.
func (u *Uploader) Orphans(ctx context.Context) (names []string, inBucket int, err error) {
	objs, err := u.client.List(ctx, u.cfg.Camera+"/photos/")
	if err != nil {
		return nil, 0, fmt.Errorf("listing the bucket: %w", err)
	}
	list, _ := u.lib.List() // the library and its archive
	have := make(map[string]bool, len(list))
	for _, p := range list {
		have[p.Name] = true
	}
	seen := map[string]bool{}
	for _, o := range objs {
		name, ok := strings.CutSuffix(o.Key[strings.LastIndex(o.Key, "/")+1:], ".jpg")
		if !ok || strings.HasSuffix(name, ".preview") || !photos.ValidName(name) || seen[name] {
			continue
		}
		seen[name] = true
		if !have[name] && (u.Expired == nil || !u.Expired(name)) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, len(seen), nil
}

// ErrTooMany: a cleanup that would delete most of the bucket's photos (the
// library unreadable, an SD card swapped) is refused.
var ErrTooMany = errors.New("refusing: that's more than half of the photos in storage; is the photo library complete?")

// RemoveOrphans deletes the copies of photos no longer on the Pi (Orphans),
// unless they're more than half of the bucket's photos.
func (u *Uploader) RemoveOrphans(ctx context.Context) (int, error) {
	names, inBucket, err := u.Orphans(ctx)
	if err != nil {
		return 0, err
	}
	if len(names) > inBucket/2 {
		return 0, ErrTooMany
	}
	return u.RemoveCopies(ctx, names)
}
