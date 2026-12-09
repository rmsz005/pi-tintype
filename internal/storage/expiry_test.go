package storage

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
)

func (l *fakeLib) RemoveIf(names []string, ok func(photos.Photo) bool) int {
	n := 0
	for _, name := range names {
		for i, p := range l.photos {
			if p.Name == name && ok(p) {
				os.Remove(l.File(name, false))
				l.photos = append(l.photos[:i], l.photos[i+1:]...)
				n++
				break
			}
		}
	}
	if n > 0 {
		l.v++
	}
	return n
}

func (l *fakeLib) has(name string) bool {
	for _, p := range l.photos {
		if p.Name == name {
			return true
		}
	}
	return false
}

const (
	day      = 24 * time.Hour
	oldA     = "20260101-100000" // 30 days old
	oldB     = "20260102-100000" // 29 days old
	oldC     = "20260103-100000" // 28 days old
	newPhoto = "20260130-100000" // today
)

// keepSetup: three old timelapse photos and a new one, all copied and the
// bucket checked; an Expiry keeping 14 days, pacing turned off.
func keepSetup(t *testing.T) (*fakeS3, *fakeLib, *Uploader, *Expiry) {
	t.Helper()
	s3, lib, newU := setup(t)
	now := time.Now()
	lib.add(t, oldA, now.Add(-30*day), "photo A")
	lib.add(t, oldB, now.Add(-29*day), "photo B")
	lib.add(t, oldC, now.Add(-28*day), "photo C")
	lib.add(t, newPhoto, now, "new photo")
	u := newU()
	ready(t, u)
	x := NewExpiry(u, lib, filepath.Join(lib.dir, "keep.json"), func() int { return 14 })
	x.Gap, x.Batch = 0, 2
	return s3, lib, u, x
}

// ready copies everything and checks the bucket, as the uploader's loop does.
func ready(t *testing.T, u *Uploader) {
	t.Helper()
	if _, err := u.pass(context.Background(), always); err != nil {
		t.Fatal(err)
	}
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func objectCount(s *fakeS3) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objs)
}

// mustKeep runs once and fails if any photo left the camera or the bucket.
func mustKeep(t *testing.T, s3 *fakeS3, lib *fakeLib, x *Expiry, wantHeld string) {
	t.Helper()
	before, objs := len(lib.photos), objectCount(s3)
	n, _ := x.Once(context.Background())
	if n != 0 || len(lib.photos) != before {
		t.Fatalf("removed %d photos, want none", n)
	}
	if objectCount(s3) != objs || s3.deletes != 0 {
		t.Fatal("something was deleted from the bucket")
	}
	if wantHeld != "" && !strings.Contains(x.Status().Held, wantHeld) {
		t.Fatalf("held = %q, want it to say %q", x.Status().Held, wantHeld)
	}
}

func TestKeepRemovesOnlyVerifiedOldPhotosAndNeverTouchesTheBucket(t *testing.T) {
	s3, lib, u, x := keepSetup(t)
	objs := objectCount(s3)
	n, err := x.Once(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("Once = %d, %v", n, err)
	}
	if !lib.has(newPhoto) || lib.has(oldA) || lib.has(oldB) || lib.has(oldC) {
		t.Fatalf("left on the camera: %v", lib.photos)
	}
	if _, err := os.Stat(lib.File(oldA, false)); !os.IsNotExist(err) {
		t.Fatal("the file of a removed photo is still there")
	}
	if objectCount(s3) != objs || s3.deletes != 0 {
		t.Fatal("the bucket changed")
	}
	if st := x.Status(); st.Removed != 3 || st.RemovedTotal != 3 || st.Held != "" || st.KeepDays != 14 {
		t.Fatalf("status = %+v", st)
	}
	// The removed photos are not orphans: a cleanup offers and deletes none.
	names, _, err := u.Orphans(context.Background())
	if err != nil || len(names) != 0 {
		t.Fatalf("orphans = %v, %v", names, err)
	}
	if k, err := u.RemoveOrphans(context.Background()); k != 0 || err != nil || s3.deletes != 0 {
		t.Fatalf("RemoveOrphans = %d, %v (deletes %d)", k, err, s3.deletes)
	}
	// The uploader forgets them without deleting anything, and copies nothing again.
	s3.takePuts()
	ready(t, u)
	if puts := s3.takePuts(); len(puts) != 0 || s3.deletes != 0 {
		t.Fatalf("after removal the uploader sent %v", puts)
	}
	// After a restart the record still protects them from a cleanup.
	x2 := NewExpiry(u, lib, x.statePath, func() int { return 14 })
	if !x2.Expired(oldC) || !x2.Expired(oldA) || x2.Expired(newPhoto) {
		t.Fatal("the record of removed photos was not kept")
	}
	// A photo deleted by hand that is newer than any removed one still is an orphan.
	s3.objs[Key("pi", "20260120-100000")+".jpg"] = []byte("deleted by hand")
	if names, _, _ := u.Orphans(context.Background()); fmt.Sprint(names) != "[20260120-100000]" {
		t.Fatalf("orphans = %v", names)
	}
}

func TestKeepOffRemovesNothing(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	x.KeepDays = func() int { return 0 }
	mustKeep(t, s3, lib, x, "")
}

func TestKeepBelowTheMinimumRemovesNothing(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	x.KeepDays = func() int { return 3 }
	mustKeep(t, s3, lib, x, "fewer than 7 days")
}

func TestKeepWithoutStorageRemovesNothing(t *testing.T) {
	s3, lib, _, _ := keepSetup(t)
	x := NewExpiry(nil, lib, filepath.Join(lib.dir, "keep.json"), func() int { return 14 })
	mustKeep(t, s3, lib, x, "no storage")
}

func TestKeepWhileCopiesFailRemovesNothing(t *testing.T) {
	s3, lib, u, x := keepSetup(t)
	u.failed(fmt.Errorf("down"), time.Minute)
	mustKeep(t, s3, lib, x, "copying to storage fails")
}

func TestKeepWithCopiesPendingRemovesNothing(t *testing.T) {
	s3, lib, u, x := keepSetup(t)
	lib.add(t, "20260130-110000", time.Now(), "not copied yet")
	u.todo() // what the uploader counts on its next pass
	mustKeep(t, s3, lib, x, "still to be copied")
}

func TestKeepBeforeTheFirstCountOrCheckRemovesNothing(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, oldA, time.Now().Add(-30*day), "photo A")
	lib.add(t, newPhoto, time.Now(), "new photo")
	u := newU()
	u.pass(context.Background(), always)
	// A restarted tintype with the same record: not counted, not checked.
	u.save(true)
	u2 := newU()
	x := NewExpiry(u2, lib, filepath.Join(lib.dir, "keep.json"), func() int { return 14 })
	x.Gap = 0
	mustKeep(t, s3, lib, x, "not been counted")
	u2.todo()
	mustKeep(t, s3, lib, x, "not been checked")
}

func TestKeepWhenStorageIsUnreachableRemovesNothing(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	s3.failHead = true
	before := len(lib.photos)
	if n, err := x.Once(context.Background()); n != 0 || err == nil {
		t.Fatalf("Once = %d, %v", n, err)
	}
	if len(lib.photos) != before || !strings.Contains(x.Status().Held, "cannot be checked") {
		t.Fatalf("photos %d, status %+v", len(lib.photos), x.Status())
	}
}

func TestKeepWhenTheStoreFailsMidRunKeepsTheBatch(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	x.Batch = 3
	// The first photo verifies (2 HEADs), then the store goes down: none of
	// the batch is removed, also not the photo already verified.
	x.Gap = 20 * time.Millisecond
	done := make(chan struct{})
	go func() {
		for s3.headCount() < 2 {
			time.Sleep(100 * time.Microsecond)
		}
		s3.mu.Lock()
		s3.failHead = true
		s3.mu.Unlock()
		close(done)
	}()
	n, err := x.Once(context.Background())
	<-done
	if err == nil || n != 0 || !lib.has(oldA) || !lib.has(oldB) || !lib.has(oldC) {
		t.Fatalf("Once = %d, %v; photos %v", n, err, lib.photos)
	}
}

func (f *fakeS3) headCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.heads
}

func TestKeepKeepsPhotosWhoseCopyIsNotExact(t *testing.T) {
	cases := map[string]func(s *fakeS3, l *fakeLib){
		"missing": func(s *fakeS3, _ *fakeLib) { delete(s.objs, Key("pi", oldA)+".jpg") },
		"size":    func(s *fakeS3, _ *fakeLib) { s.objs[Key("pi", oldA)+".jpg"] = []byte("photo A, but longer") },
		// Same size, other bytes in storage (a new ETag).
		"content in storage": func(s *fakeS3, _ *fakeLib) { s.objs[Key("pi", oldA)+".jpg"] = []byte("photo X") },
		// Same size, the camera's file damaged since: only the MD5 of the
		// camera's file against the ETag can tell.
		"content on the camera": func(_ *fakeS3, l *fakeLib) { os.WriteFile(l.File(oldA, false), []byte("photo Z"), 0o644) },
		"multipart etag": func(s *fakeS3, _ *fakeLib) {
			s.etags = map[string]string{Key("pi", oldA) + ".jpg": md5hex("x") + "-2"}
		},
		"no etag":      func(s *fakeS3, _ *fakeLib) { s.etags = map[string]string{Key("pi", oldA) + ".jpg": ""} },
		"info missing": func(s *fakeS3, _ *fakeLib) { delete(s.objs, Key("pi", oldA)+".json") },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			s3, lib, _, x := keepSetup(t)
			damage(s3, lib)
			n, err := x.Once(context.Background())
			if err != nil || n != 2 {
				t.Fatalf("Once = %d, %v", n, err)
			}
			if !lib.has(oldA) {
				t.Fatal("a photo whose copy is not exact was removed")
			}
			if st := x.Status(); st.Kept != 1 {
				t.Fatalf("status = %+v", st)
			}
			if s3.deletes != 0 {
				t.Fatal("deleted from the bucket")
			}
		})
	}
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestKeepKeepsInfoNotYetCopiedAndPreviewsNotYetCopied(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	// A favourite flag changed and not copied yet: its info differs.
	for i := range lib.photos {
		if lib.photos[i].Name == oldB {
			lib.photos[i].Fav = false
			lib.photos[i].Profile = "night"
		}
	}
	// A preview made after the copy.
	os.WriteFile(filepath.Join(lib.dir, oldC+".preview.jpg"), []byte("late preview"), 0o644)
	n, err := x.Once(context.Background())
	if err != nil || n != 1 || !lib.has(oldB) || !lib.has(oldC) || lib.has(oldA) {
		t.Fatalf("Once = %d, %v; photos %v", n, err, lib.photos)
	}
	_ = s3
}

func TestKeepNeverRemovesFavouritesArchivedOrManualPhotos(t *testing.T) {
	s3, lib, u, x := keepSetup(t)
	for i := range lib.photos {
		switch lib.photos[i].Name {
		case oldA:
			lib.photos[i].Fav = true
		case oldB:
			lib.photos[i].Archived = true
		case oldC:
			lib.photos[i].Source = "manual"
		}
	}
	lib.v++
	ready(t, u) // their info goes again
	mustKeep(t, s3, lib, x, "")
}

func TestKeepCountsAgeFromTheNewestPhotoWhenTheClockJumpsAhead(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	x.Now = func() time.Time { return time.Now().Add(10 * 365 * day) }
	x.KeepDays = func() int { return 60 } // the old photos are 30 days older than the newest one
	mustKeep(t, s3, lib, x, "")
}

func TestKeepWithAnUnreadableRecordRemovesNothingAndOffersNoOrphans(t *testing.T) {
	s3, lib, u, _ := keepSetup(t)
	state := filepath.Join(lib.dir, "keep.json")
	os.WriteFile(state, []byte("{not json"), 0o644)
	x := NewExpiry(u, lib, state, func() int { return 14 })
	x.Gap = 0
	mustKeep(t, s3, lib, x, "unreadable")
	s3.objs[Key("pi", "20260120-100000")+".jpg"] = []byte("deleted by hand")
	if names, _, err := u.Orphans(context.Background()); err != nil || len(names) != 0 {
		t.Fatalf("orphans = %v, %v", names, err)
	}
}

func TestKeepWaitsWhileSomeoneWatchesLive(t *testing.T) {
	s3, lib, _, x := keepSetup(t)
	x.Busy = func() bool { return true }
	mustKeep(t, s3, lib, x, "watching live")
}

func TestKeepWorksInBatchesUpToItsLimit(t *testing.T) {
	_, lib, _, x := keepSetup(t)
	x.Batch, x.PerRun = 1, 2
	if n, err := x.Once(context.Background()); err != nil || n != 2 || lib.has(oldA) || lib.has(oldB) || !lib.has(oldC) {
		t.Fatalf("Once = %d, %v; photos %v", n, err, lib.photos)
	}
	if n, _ := x.Once(context.Background()); n != 1 || lib.has(oldC) || !lib.has(newPhoto) {
		t.Fatalf("second run removed %d", n)
	}
}
