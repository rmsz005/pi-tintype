package storage

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/moves"
	"github.com/rmsz005/pi-tintype/internal/photos"
)

// fakeS3 keeps objects in memory; fail makes every request fail.
type fakeS3 struct {
	mu   sync.Mutex
	objs map[string][]byte
	puts []string
	fail bool
	// For the keep-days checks: an ETag to report instead of the MD5, and
	// HEAD requests failing alone (a store that answers listings only).
	etags    map[string]string
	failHead bool
	heads    int
	deletes  int
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("<Error><Code>ServiceUnavailable</Code><Message>quorum</Message></Error>"))
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/bucket":
		prefix := r.URL.Query().Get("prefix")
		var keys []string
		for k := range f.objs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := "<ListBucketResult>"
		for _, k := range keys {
			sum := md5.Sum(f.objs[k])
			out += fmt.Sprintf(`<Contents><Key>%s</Key><Size>%d</Size><ETag>"%x"</ETag></Contents>`, k, len(f.objs[k]), sum)
		}
		w.Write([]byte(out + "<IsTruncated>false</IsTruncated></ListBucketResult>"))
		return
	case r.Method == http.MethodHead:
		f.heads++
		if f.failHead {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		b, ok := f.objs[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sum := md5.Sum(b)
		etag := hex.EncodeToString(sum[:])
		if e, ok := f.etags[key]; ok {
			etag = e
		}
		w.Header().Set("ETag", `"`+etag+`"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		w.WriteHeader(http.StatusOK)
		return
	case r.Method == http.MethodGet:
		b, ok := f.objs[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write(b)
		return
	case r.Method == http.MethodDelete:
		f.deletes++
		delete(f.objs, key)
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method != http.MethodPut:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.objs[key] = b
	f.puts = append(f.puts, key)
	sum := md5.Sum(b)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
}

func (f *fakeS3) takePuts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.puts
	f.puts = nil
	return p
}

type fakeLib struct {
	dir    string
	photos []photos.Photo // newest first
	v      int
}

func (l *fakeLib) List() ([]photos.Photo, int)     { return append([]photos.Photo(nil), l.photos...), l.v }
func (l *fakeLib) Version() int                    { return l.v }
func (l *fakeLib) File(name string, _ bool) string { return filepath.Join(l.dir, name+".jpg") }
func (l *fakeLib) PreviewFile(name string) (string, bool) {
	p := filepath.Join(l.dir, name+".preview.jpg")
	_, err := os.Stat(p)
	return p, err == nil
}

func (l *fakeLib) add(t *testing.T, name string, taken time.Time, body string) {
	if err := os.WriteFile(l.File(name, false), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	l.photos = append([]photos.Photo{{Name: name, Taken: taken.Unix(), Source: "timelapse", Bytes: int64(len(body))}}, l.photos...)
	l.v++
}

func setup(t *testing.T) (*fakeS3, *fakeLib, func() *Uploader) {
	s3 := &fakeS3{objs: map[string][]byte{}}
	srv := httptest.NewServer(s3)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	lib := &fakeLib{dir: dir}
	cfg := Config{Endpoint: srv.URL, Region: "garage", Bucket: "bucket", AccessKey: "k", SecretKey: "s", Camera: "pi"}
	return s3, lib, func() *Uploader { return New(cfg, lib, filepath.Join(dir, "storage.json"), "test") }
}

var always = func(bool) bool { return true }

func TestCopiesPhotosAndInfoInTheLayout(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261006-180200", time.Now().Add(-25*time.Hour), "old photo")
	lib.add(t, "20261007-114200", time.Now(), "new photo")
	u := newU()
	n, err := u.pass(context.Background(), always)
	if err != nil || n != 2 {
		t.Fatalf("pass = %d, %v", n, err)
	}
	want := []string{"pi/camera.json",
		"pi/photos/2026/10/07/20261007-114200.jpg", "pi/photos/2026/10/07/20261007-114200.json",
		"pi/photos/2026/10/06/20261006-180200.jpg", "pi/photos/2026/10/06/20261006-180200.json"}
	if got := s3.takePuts(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("puts\n got %v\nwant %v", got, want)
	}
	if string(s3.objs["pi/photos/2026/10/07/20261007-114200.jpg"]) != "new photo" {
		t.Fatal("photo content differs")
	}
	var info Info
	json.Unmarshal(s3.objs["pi/photos/2026/10/07/20261007-114200.json"], &info)
	if info.Layout != 1 || info.Name != "20261007-114200" || info.Source != "timelapse" || info.Bytes != 9 {
		t.Fatalf("info = %+v", info)
	}
	if st := u.Status(); st.Copied != 2 || st.Waiting != 0 || st.LastError != "" {
		t.Fatalf("status = %+v", st)
	}
	if !u.Copied("20261007-114200") || u.Copied("nope") {
		t.Fatal("Copied")
	}

	// Nothing to do: nothing sent.
	if n, _ := u.pass(context.Background(), always); n != 0 || len(s3.takePuts()) != 0 {
		t.Fatal("a second pass copied again")
	}
	// A favourite changes only the info.
	lib.photos[0].Fav = true
	lib.v++
	u.pass(context.Background(), always)
	if got := s3.takePuts(); len(got) != 1 || got[0] != "pi/photos/2026/10/07/20261007-114200.json" {
		t.Fatalf("after fav: %v", got)
	}
	// After a restart, the state file remembers.
	u.save(true)
	u2 := newU()
	if n, _ := u2.pass(context.Background(), always); n != 0 {
		t.Fatalf("restart copied %d again", n)
	}
	if got := s3.takePuts(); len(got) != 0 {
		t.Fatalf("after restart: %v", got)
	}
	// Another camera name (or bucket) starts again.
	u3 := New(Config{Endpoint: u.cfg.Endpoint, Region: "garage", Bucket: "bucket", AccessKey: "k", SecretKey: "s", Camera: "kitchen"},
		lib, u.statePath, "test")
	if n, _ := u3.pass(context.Background(), always); n != 2 {
		t.Fatalf("new camera name copied %d", n)
	}
	if got := s3.takePuts(); got[0] != "kitchen/camera.json" {
		t.Fatalf("new camera name: %v", got)
	}
}

func TestFailuresKeepEverythingToDo(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261007-114200", time.Now(), "photo")
	u := newU()
	s3.fail = true
	if _, err := u.pass(context.Background(), always); err == nil || !strings.Contains(err.Error(), "ServiceUnavailable") {
		t.Fatalf("err = %v", err)
	}
	u.failed(errors.New("down"), time.Minute)
	if st := u.Status(); st.Waiting != 1 || st.LastError != "down" || st.RetryAt == 0 {
		t.Fatalf("status = %+v", st)
	}
	s3.fail = false
	if n, err := u.pass(context.Background(), always); n != 1 || err != nil {
		t.Fatalf("after recovery: %d, %v", n, err)
	}
	if st := u.Status(); st.LastError != "" || st.Waiting != 0 || st.Copied != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestBusyHoldsOnlyOlderPhotos(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261001-100000", time.Now().Add(-6*24*time.Hour), "old")
	lib.add(t, "20261007-114200", time.Now(), "new")
	u := newU()
	n, _ := u.pass(context.Background(), func(old bool) bool { return !old })
	if n != 1 || u.Copied("20261001-100000") || !u.Copied("20261007-114200") {
		t.Fatalf("copied %d: %v", n, s3.takePuts())
	}
}

func TestSkipsDeletedAndEmptyPhotos(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261006-180200", time.Now(), "")
	lib.add(t, "20261007-114200", time.Now(), "x")
	os.Remove(lib.File("20261007-114200", false))
	u := newU()
	if n, err := u.pass(context.Background(), always); n != 0 || err != nil {
		t.Fatalf("pass = %d, %v", n, err)
	}
	if got := s3.takePuts(); len(got) != 1 {
		t.Fatalf("puts %v", got)
	}
}

func TestDeletedPhotosAreForgottenNotDeleted(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261007-114200", time.Now(), "x")
	u := newU()
	u.pass(context.Background(), always)
	lib.photos, lib.v = nil, lib.v+1
	u.pass(context.Background(), always)
	if _, ok := s3.objs["pi/photos/2026/10/07/20261007-114200.jpg"]; !ok {
		t.Fatal("deleting on the Pi deleted in the bucket")
	}
	if len(sortedNames(u.done)) != 0 || u.Status().Copied != 0 {
		t.Fatal("the state still lists a deleted photo")
	}
}

func TestBackfillKeepsItsRecordAndLetsNewPhotosFirst(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261001-100000", time.Now().Add(-6*24*time.Hour), "a")
	lib.add(t, "20261001-110000", time.Now().Add(-6*24*time.Hour), "b")
	lib.add(t, "20261001-120000", time.Now().Add(-6*24*time.Hour), "c")
	u := newU()
	calls := 0
	n, err := u.pass(context.Background(), func(old bool) bool {
		if calls++; calls == 2 { // a photo is taken during the backfill
			lib.add(t, "20261007-114200", time.Now(), "new")
		}
		return true
	})
	if err != nil || n != 2 {
		t.Fatalf("pass = %d, %v (want it to stop for the new photo)", n, err)
	}
	// The record was saved during the pass: a restart (no clean stop) keeps it.
	if !newU().Copied("20261001-120000") {
		t.Fatal("the record of a pass in progress wasn't on disk")
	}
	s3.takePuts()
	u.pass(context.Background(), always)
	if got := s3.takePuts(); len(got) < 2 || got[0] != "pi/photos/2026/10/07/20261007-114200.jpg" {
		t.Fatalf("next pass didn't start with the new photo: %v", got)
	}
}

func TestCheckFindsWhatTheBucketLost(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261007-100000", time.Now(), "one")
	lib.add(t, "20261007-110000", time.Now(), "two")
	lib.add(t, "20261007-120000", time.Now(), "three")
	u := newU()
	u.pass(context.Background(), always)
	s3.takePuts()

	delete(s3.objs, "pi/photos/2026/10/07/20261007-100000.jpg")       // lost
	s3.objs["pi/photos/2026/10/07/20261007-110000.jpg"] = []byte("x") // damaged
	delete(s3.objs, "pi/photos/2026/10/07/20261007-120000.json")      // info lost
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := u.Status(); st.CheckMissing != 3 || st.LastCheck == 0 {
		t.Fatalf("status = %+v", st)
	}
	u.pass(context.Background(), always)
	got := s3.takePuts()
	sort.Strings(got)
	want := []string{"pi/photos/2026/10/07/20261007-100000.jpg", "pi/photos/2026/10/07/20261007-100000.json",
		"pi/photos/2026/10/07/20261007-110000.jpg", "pi/photos/2026/10/07/20261007-110000.json",
		"pi/photos/2026/10/07/20261007-120000.json"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("copied again\n got %v\nwant %v", got, want)
	}
	if string(s3.objs["pi/photos/2026/10/07/20261007-110000.jpg"]) != "two" {
		t.Fatal("the damaged copy wasn't replaced")
	}
	// All there now: the next check finds nothing.
	u.check(context.Background())
	if u.Status().CheckMissing != 0 {
		t.Fatal("a complete bucket reported missing photos")
	}
}

func TestCheckAdoptsIdenticalCopiesWhenTheRecordIsLost(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261007-100000", time.Now(), "one")
	lib.add(t, "20261007-110000", time.Now(), "two")
	u := newU()
	u.pass(context.Background(), always)
	s3.takePuts()
	os.Remove(u.statePath)
	// The second photo on the Pi differs from its copy: not adopted.
	os.WriteFile(lib.File("20261007-110000", false), []byte("TWO"), 0o644)

	u2 := newU()
	if !u2.empty() {
		t.Fatal("expected no record")
	}
	u2.check(context.Background())
	u2.pass(context.Background(), always)
	got := s3.takePuts()
	sort.Strings(got)
	want := []string{"pi/camera.json", "pi/photos/2026/10/07/20261007-100000.json",
		"pi/photos/2026/10/07/20261007-110000.jpg", "pi/photos/2026/10/07/20261007-110000.json"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("after a lost record\n got %v\nwant %v", got, want)
	}
}

func TestTestSteps(t *testing.T) {
	s3, _, newU := setup(t)
	u := newU()
	steps := u.Test(context.Background())
	var names []string
	for _, st := range steps {
		if !st.OK {
			t.Fatalf("step %+v", st)
		}
		names = append(names, st.Name)
	}
	if strings.Join(names, ",") != "write,read back,list,delete" || len(s3.objs) != 0 {
		t.Fatalf("steps %v, left %v", names, s3.objs)
	}
	s3.fail = true
	steps = u.Test(context.Background())
	if len(steps) != 1 || steps[0].OK || !strings.Contains(steps[0].Detail, "ServiceUnavailable") {
		t.Fatalf("failing steps %+v", steps)
	}
}

// Previews go next to their photo, also when they're made after
// it was copied; the bucket's copy has a presigned address; a check that
// finds one missing copies it again.
func TestCopiesPreviews(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261008-140200", time.Now().Add(-2*time.Hour), "older")
	lib.add(t, "20261008-145200", time.Now(), "new")
	os.WriteFile(filepath.Join(lib.dir, "20261008-145200.preview.jpg"), []byte("preview new"), 0o644)
	u := newU()
	if n, err := u.pass(context.Background(), always); err != nil || n != 2 {
		t.Fatalf("pass = %d, %v", n, err)
	}
	if string(s3.objs["pi/photos/2026/10/08/20261008-145200.preview.jpg"]) != "preview new" {
		t.Fatalf("preview not copied: %v", s3.takePuts())
	}
	if _, ok := u.PreviewURL("20261008-140200"); ok {
		t.Fatal("an address for a preview not copied")
	}
	link, ok := u.PreviewURL("20261008-145200")
	if !ok || !strings.Contains(link, "/bucket/pi/photos/2026/10/08/20261008-145200.preview.jpg?X-Amz-Algorithm=AWS4-HMAC-SHA256&") {
		t.Fatalf("address %q", link)
	}
	// The older photo's preview, made later (the backfill): copied alone.
	os.WriteFile(filepath.Join(lib.dir, "20261008-140200.preview.jpg"), []byte("preview older"), 0o644)
	s3.takePuts()
	if n, err := u.pass(context.Background(), always); err != nil || n != 1 {
		t.Fatalf("pass = %d, %v", n, err)
	}
	if puts := s3.takePuts(); fmt.Sprint(puts) != "[pi/photos/2026/10/08/20261008-140200.preview.jpg]" {
		t.Fatalf("puts %v, want the preview alone", puts)
	}
	if u.Status().Waiting != 0 {
		t.Fatalf("still waiting: %+v", u.Status())
	}
	// Lost from the bucket: the check notices, it goes again.
	delete(s3.objs, "pi/photos/2026/10/08/20261008-140200.preview.jpg")
	if err := u.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, err := u.pass(context.Background(), always); err != nil || n != 1 || string(s3.objs["pi/photos/2026/10/08/20261008-140200.preview.jpg"]) != "preview older" {
		t.Fatalf("after the check: %d, %v", n, err)
	}
}

// Delete everywhere: the photo, its info and its preview leave the bucket,
// and the uploader forgets them (it doesn't copy them back).
func TestRemoveCopies(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261008-145200", time.Now(), "new")
	os.WriteFile(filepath.Join(lib.dir, "20261008-145200.preview.jpg"), []byte("preview"), 0o644)
	u := newU()
	if _, err := u.pass(context.Background(), always); err != nil {
		t.Fatal(err)
	}
	if n, err := u.RemoveCopies(context.Background(), []string{"20261008-145200"}); err != nil || n != 1 {
		t.Fatalf("RemoveCopies = %d, %v", n, err)
	}
	for k := range s3.objs {
		if strings.Contains(k, "20261008-145200") {
			t.Errorf("%s still in the bucket", k)
		}
	}
	if u.Copied("20261008-145200") {
		t.Error("still remembered as copied")
	}
	s3.fail = true
	if _, err := u.RemoveCopies(context.Background(), []string{"20261008-145200"}); err == nil {
		t.Error("a store that refuses: no error")
	}
}

// Copies of photos deleted on the Pi are found and removed; one the Pi
// still has (or archived) stays; most of the bucket is never removed.
func TestOrphans(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261008-140200", time.Now().Add(-2*time.Hour), "kept")
	lib.add(t, "20261008-145200", time.Now(), "kept too")
	u := newU()
	if _, err := u.pass(context.Background(), always); err != nil {
		t.Fatal(err)
	}
	s3.objs["pi/photos/2026/10/01/20261001-120000.jpg"] = []byte("gone from the Pi")
	s3.objs["pi/photos/2026/10/01/20261001-120000.json"] = []byte("{}")
	s3.objs["pi/photos/2026/10/01/20261001-120000.preview.jpg"] = []byte("p")
	names, n, err := u.Orphans(context.Background())
	if err != nil || n != 3 || fmt.Sprint(names) != "[20261001-120000]" {
		t.Fatalf("Orphans = %v, %d, %v", names, n, err)
	}
	if k, err := u.RemoveOrphans(context.Background()); err != nil || k != 1 {
		t.Fatalf("RemoveOrphans = %d, %v", k, err)
	}
	for k := range s3.objs {
		if strings.Contains(k, "20261001-120000") {
			t.Errorf("%s left", k)
		}
	}
	if _, ok := s3.objs["pi/photos/2026/10/08/20261008-140200.jpg"]; !ok {
		t.Error("a photo still on the Pi was removed")
	}
	// The library looks empty: refused.
	lib.photos = nil
	if _, err := u.RemoveOrphans(context.Background()); !errors.Is(err, ErrTooMany) {
		t.Fatalf("empty library: %v", err)
	}
}

// The move markers travel as one object, <camera>/moves.json:
// copied when they change, never when nothing was ever marked, and copied
// again if the bucket lost it.
func TestCopiesMovesAsOneObject(t *testing.T) {
	s3, lib, newU := setup(t)
	lib.add(t, "20261007-114200", time.Now(), "photo")
	marks := moves.Open(filepath.Join(t.TempDir(), "moves.json"))
	u := newU()
	u.Marks = marks
	ctx := context.Background()
	if _, err := u.pass(ctx, always); err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.objs["pi/moves.json"]; ok {
		t.Fatal("moves.json written though nothing was ever marked")
	}
	s3.takePuts()

	if _, err := marks.Mark("20261007-114200", 1791366120); err != nil {
		t.Fatal(err)
	}
	if _, err := marks.SetLabel("20261007-114200", 0, "pot"); err != nil {
		t.Fatal(err)
	}
	if n, err := u.pass(ctx, always); err != nil || n != 1 {
		t.Fatalf("pass after a marker: %d, %v", n, err)
	}
	if got := s3.takePuts(); len(got) != 1 || got[0] != "pi/moves.json" {
		t.Fatalf("puts after a marker: %v", got)
	}
	var doc struct {
		Layout int `json:"layout"`
		Moves  []struct {
			Name  string  `json:"name"`
			Taken int64   `json:"taken"`
			By    string  `json:"by"`
			Score float64 `json:"score"`
			Label string  `json:"label"`
		} `json:"moves"`
	}
	if err := json.Unmarshal(s3.objs["pi/moves.json"], &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Layout != 1 || len(doc.Moves) != 1 || doc.Moves[0].Name != "20261007-114200" || doc.Moves[0].Taken != 1791366120 ||
		doc.Moves[0].By != "hand" || doc.Moves[0].Label != "pot" {
		t.Fatalf("moves.json = %s", s3.objs["pi/moves.json"])
	}

	// Unchanged: not sent again, also after a restart.
	if n, _ := u.pass(ctx, always); n != 0 || len(s3.takePuts()) != 0 {
		t.Fatal("unchanged markers copied again")
	}
	u.save(true)
	u2 := newU()
	u2.Marks = marks
	if n, _ := u2.pass(ctx, always); n != 0 || len(s3.takePuts()) != 0 {
		t.Fatal("a restart copied the markers again")
	}

	// A failing store keeps it to do; the bucket losing it is found by the check.
	s3.mu.Lock()
	delete(s3.objs, "pi/moves.json")
	s3.mu.Unlock()
	if err := u2.check(ctx); err != nil {
		t.Fatal(err)
	}
	if !u2.marksDue() {
		t.Fatal("the check didn't notice moves.json was gone")
	}
	s3.fail = true
	if _, err := u2.pass(ctx, always); err == nil || !u2.marksDue() {
		t.Fatalf("a failed copy: %v, still due %v", err, u2.marksDue())
	}
	s3.fail = false
	if n, err := u2.pass(ctx, always); err != nil || n != 1 || s3.objs["pi/moves.json"] == nil {
		t.Fatalf("retry: %d, %v", n, err)
	}

	// Removing the last marker is copied too: the document says there are none.
	marks.Unmark("20261007-114200", 0)
	if n, err := u2.pass(ctx, always); err != nil || n != 1 {
		t.Fatalf("pass after removing: %d, %v", n, err)
	}
	if !strings.Contains(string(s3.objs["pi/moves.json"]), `"moves": []`) {
		t.Fatalf("moves.json = %s", s3.objs["pi/moves.json"])
	}
}

// The photos' own info is not touched by markers: an older reader sees what
// it always saw.
func TestInfoHasNoMarkerFields(t *testing.T) {
	b := infoJSON(photos.Photo{Name: "20261007-114200", Taken: 1})
	for _, field := range []string{"move", "marker", "label"} {
		if strings.Contains(string(b), field) {
			t.Errorf("info has %q: %s", field, b)
		}
	}
}
