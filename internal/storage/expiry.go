package storage

// Keeping N days of timelapse photos on the camera: older ones
// are removed from the camera, one by one, only when their copy in the
// bucket is verified at that moment. Nothing is ever removed from the
// bucket here; when anything is unsure, nothing is removed at all.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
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

// md5ETag: an ETag that is the MD5 of the object (a single PUT on Garage,
// MinIO, SeaweedFS, AWS without KMS). Multipart ("…-N") and encrypted
// objects have other ETags: their copies can't be verified this way.
var md5ETag = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// expiryHold says why no photo may be removed now ("" = copies are in a
// state where single photos can be verified).
func (u *Uploader) expiryHold() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.st.LastError != "":
		return "copying to storage fails (" + u.st.LastError + ")"
	case !u.counted:
		return "the copies have not been counted since tintype started"
	case u.st.Waiting > 0:
		return fmt.Sprintf("%d photos are still to be copied", u.st.Waiting)
	case u.st.LastCheck == 0:
		return "the bucket has not been checked since tintype started"
	}
	return ""
}

// VerifyCopy checks, now, that the bucket holds an exact copy of the photo:
// the JPEG exists with the photo's size and an MD5 ETag equal to the MD5
// of the file on the camera, its info exists and is up to date, and its
// preview (if the camera has one) was copied. ok false gives the reason;
// a copy found missing or different is forgotten, so it's copied again.
// err is a failure to ask the bucket (unreachable, refused): stop there.
func (u *Uploader) VerifyCopy(ctx context.Context, p photos.Photo) (ok bool, why string, err error) {
	e := u.entry(p.Name)
	switch {
	case e.ETag == "":
		return false, "not copied", nil
	case e.Meta != hashOf(infoJSON(p)):
		return false, "its info is not copied yet", nil
	}
	path := u.lib.File(p.Name, false)
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 || fi.Size() != p.Bytes {
		return false, "the file on the camera is missing, empty or changed", nil //nolint:nilerr // keep this photo
	}
	if pv, has := u.lib.PreviewFile(p.Name); has {
		if pfi, err := os.Stat(pv); err != nil || pfi.Size() != e.Preview {
			return false, "its preview is not copied yet", nil //nolint:nilerr // keep this photo
		}
	}
	base := Key(u.cfg.Camera, p.Name)
	size, etag, err := u.client.Head(ctx, base+".jpg")
	if errors.Is(err, s3.ErrNotFound) {
		u.forget(p.Name)
		return false, "missing in storage (copied again)", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("checking %s.jpg: %w", p.Name, err)
	}
	if size != fi.Size() {
		u.forget(p.Name)
		return false, "a different size in storage (copied again)", nil
	}
	if !md5ETag.MatchString(etag) {
		return false, "storage's ETag is not an MD5: the copy cannot be verified", nil
	}
	if e.ETag != "?" && !strings.EqualFold(etag, e.ETag) {
		u.forget(p.Name)
		return false, "changed in storage since it was copied (copied again)", nil
	}
	sum, err := fileMD5(path)
	if err != nil {
		// Not the bucket's failure: keep this photo, go on with the others.
		return false, "the file on the camera is unreadable (" + err.Error() + ")", nil //nolint:nilerr // keep this photo
	}
	if !strings.EqualFold(sum, etag) {
		// Not forgotten: the camera's file may be the damaged one, and a
		// copy again would overwrite the good copy in storage.
		return false, "differs from the photo on the camera", nil
	}
	if _, _, err := u.client.Head(ctx, base+".json"); errors.Is(err, s3.ErrNotFound) {
		e.Meta = ""
		u.put(p.Name, e)
		return false, "its info is missing in storage (copied again)", nil
	} else if err != nil {
		return false, "", fmt.Errorf("checking %s.json: %w", p.Name, err)
	}
	return true, "", nil
}

// ExpiryLibrary is what Expiry needs from the photo library.
type ExpiryLibrary interface {
	List() ([]photos.Photo, int)
	RemoveIf(names []string, ok func(photos.Photo) bool) int
}

// ExpiryStatus is what the dashboard shows.
type ExpiryStatus struct {
	KeepDays     int    `json:"keepDays"`     // 0 = off
	LastRun      int64  `json:"lastRun"`      // unix seconds; 0 = not yet
	Removed      int    `json:"removed"`      // by the last run
	Kept         int    `json:"kept"`         // old enough, kept by the last run: copy not verified
	RemovedTotal int    `json:"removedTotal"` // since tintype started
	Held         string `json:"held"`         // why the last run removed nothing at all ("" = it ran)
}

// Expiry removes old timelapse photos from the camera.
type Expiry struct {
	Copies   *Uploader // nil: no storage is set up, nothing is ever removed
	Lib      ExpiryLibrary
	KeepDays func() int  // the setting; 0 = keep everything
	Busy     func() bool // someone watches live: wait (nil = never)
	Now      func() time.Time

	// How it paces itself on a one-core Pi.
	Every  time.Duration // between runs
	First  time.Duration // after a start
	Batch  int           // photos verified, then removed, at a time
	PerRun int           // photos looked at in one run at most
	Gap    time.Duration // between two photos' checks

	statePath string
	mu        sync.Mutex
	upTo      string // the newest photo ever removed here ("" = none)
	broken    bool   // the state file exists but can't be read: every copy counts as the only one
	st        ExpiryStatus
}

// expiryState is the small file that remembers up to which photo the
// camera has removed photos, so their copies are never taken for orphans.
type expiryState struct {
	UpTo string `json:"upTo"`
}

// NewExpiry returns the job; statePath keeps what it removed.
func NewExpiry(copies *Uploader, lib ExpiryLibrary, statePath string, keepDays func() int) *Expiry {
	x := &Expiry{Copies: copies, Lib: lib, KeepDays: keepDays, statePath: statePath,
		Every: time.Hour, First: 15 * time.Minute, Batch: 20, PerRun: 500, Gap: time.Second}
	if b, err := os.ReadFile(statePath); err == nil {
		var st expiryState
		if err := json.Unmarshal(b, &st); err != nil {
			sdlog.Errorf("keep: %s unreadable (%v): no copy in storage is offered as an orphan until it's fixed", statePath, err)
			x.broken = true
		} else {
			x.upTo = st.UpTo
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		sdlog.Errorf("keep: %s: %v: no copy in storage is offered as an orphan until it's fixed", statePath, err)
		x.broken = true
	}
	if copies != nil {
		copies.Expired = x.Expired
	}
	return x
}

// Expired reports whether the camera may have removed this photo itself
// after verifying its copy (any photo up to the newest it ever removed).
func (x *Expiry) Expired(name string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.broken || (x.upTo != "" && name <= x.upTo)
}

// Status returns a copy of the current status.
func (x *Expiry) Status() ExpiryStatus {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.st
}

// Run removes old photos every hour until ctx ends.
func (x *Expiry) Run(ctx context.Context) {
	sleep(ctx, x.First)
	for ctx.Err() == nil {
		x.Once(ctx)
		sleep(ctx, x.Every)
	}
}

func (x *Expiry) now() time.Time {
	if x.Now != nil {
		return x.Now()
	}
	return time.Now()
}

// hold ends a run that removes nothing, logging the reason when it changes.
func (x *Expiry) hold(why string) {
	x.mu.Lock()
	changed := x.st.Held != why
	x.st.Held, x.st.Removed, x.st.Kept, x.st.LastRun = why, 0, 0, x.now().Unix()
	x.mu.Unlock()
	if changed && why != "" {
		sdlog.Infof("keep: nothing removed from the camera: %s", why)
	}
}

// Once is one run: it returns how many photos it removed, and the error
// that stopped it (the bucket unreachable or refusing).
func (x *Expiry) Once(ctx context.Context) (int, error) {
	days := 0
	if x.KeepDays != nil {
		days = x.KeepDays()
	}
	x.mu.Lock()
	x.st.KeepDays = days
	x.mu.Unlock()
	switch {
	case days == 0:
		x.hold("")
		return 0, nil
	case days < settings.MinKeepDays:
		x.hold(fmt.Sprintf("keeping fewer than %d days is not allowed", settings.MinKeepDays))
		return 0, nil
	case x.Copies == nil:
		x.hold("no storage is set up: photos are only removed once their copy in storage is verified")
		return 0, nil
	case x.broken:
		x.hold("its record " + x.statePath + " is unreadable")
		return 0, nil
	}
	if why := x.Copies.expiryHold(); why != "" {
		x.hold(why)
		return 0, nil
	}
	if x.Busy != nil && x.Busy() {
		x.hold("someone is watching live")
		return 0, nil
	}
	list, _ := x.Lib.List() // newest first
	if len(list) == 0 {
		x.hold("")
		return 0, nil
	}
	// Ages count from the newest photo when the clock is later than it: a
	// clock that jumped ahead (no real-time clock on a Pi) makes nothing old.
	ref := min(x.now().Unix(), list[0].Taken)
	cutoff := ref - int64(days)*24*3600
	expired := func(p photos.Photo) bool {
		return p.Source == "timelapse" && !p.Fav && !p.Archived && p.Taken > 0 && p.Taken < cutoff
	}
	var todo []photos.Photo
	for i := len(list) - 1; i >= 0 && len(todo) < x.PerRun; i-- { // oldest first
		if expired(list[i]) {
			todo = append(todo, list[i])
		}
	}
	removed, kept := 0, 0
	reasons := map[string]int{}
	finish := func(held string) {
		x.mu.Lock()
		x.st.Removed, x.st.Kept, x.st.RemovedTotal, x.st.Held, x.st.LastRun = removed, kept, x.st.RemovedTotal+removed, held, x.now().Unix()
		x.mu.Unlock()
		if removed > 0 || kept > 0 {
			sdlog.Infof("keep: removed %d photos older than %d days from the camera (copies in storage verified), kept %d whose copy was not verified%s",
				removed, days, kept, describe(reasons))
		}
		if held != "" {
			sdlog.Warnf("keep: stopped: %s", held)
		}
	}
	for start := 0; start < len(todo); start += x.Batch {
		batch := todo[start:min(start+x.Batch, len(todo))]
		if ctx.Err() != nil {
			finish("")
			return removed, nil //nolint:nilerr // stopping is not a failure
		}
		var ok []string
		for i, p := range batch {
			if i > 0 {
				sleep(ctx, x.Gap)
			}
			good, why, err := x.Copies.VerifyCopy(ctx, p)
			if err != nil { // unreachable: nothing of this batch is removed
				finish("storage cannot be checked: " + err.Error())
				return removed, err
			}
			if !good {
				kept++
				reasons[why]++
				continue
			}
			ok = append(ok, p.Name)
		}
		if len(ok) == 0 {
			continue
		}
		// Copies may have started failing meanwhile.
		if why := x.Copies.expiryHold(); why != "" {
			kept += len(ok)
			finish(why)
			return removed, nil
		}
		// Recorded before anything is removed: a crash in between leaves a
		// copy protected, never one that looks like an orphan.
		if err := x.record(ok); err != nil {
			kept += len(ok)
			finish("saving its record: " + err.Error())
			return removed, err
		}
		removed += x.Lib.RemoveIf(ok, expired)
		sleep(ctx, x.Gap)
	}
	finish("")
	return removed, nil
}

// record moves the high-water mark up to the newest of names and saves it.
func (x *Expiry) record(names []string) error {
	newest := names[0]
	for _, n := range names {
		newest = max(newest, n)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if newest <= x.upTo {
		return nil
	}
	b, _ := json.Marshal(expiryState{UpTo: newest})
	if err := atomicfile.Write(x.statePath, b); err != nil {
		return err
	}
	x.upTo = newest
	return nil
}

func describe(reasons map[string]int) string {
	if len(reasons) == 0 {
		return ""
	}
	keys := make([]string, 0, len(reasons))
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%d %s", reasons[k], k)
	}
	return " (" + strings.Join(parts, "; ") + ")"
}
