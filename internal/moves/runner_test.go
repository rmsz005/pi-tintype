package moves

import (
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
)

// fakeLibrary is a photo library of thumbnails on disk.
type fakeLibrary struct {
	dir    string
	photos []photos.Photo
	reads  atomic.Int64
	boom   bool
}

func (l *fakeLibrary) List() ([]photos.Photo, int) {
	if l.boom {
		panic("the library fell over")
	}
	return append([]photos.Photo(nil), l.photos...), 0
}

func (l *fakeLibrary) File(name string, thumb bool) string {
	l.reads.Add(1)
	return filepath.Join(l.dir, "thumbs", name+".jpg")
}

func (l *fakeLibrary) remove(name string) {
	kept := l.photos[:0:0]
	for _, p := range l.photos {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	l.photos = kept
}

// timelapseLibrary has n timelapse photos ten minutes apart, whose scene is
// shifted from photo moveAt on; each has a JPEG thumbnail.
func timelapseLibrary(t *testing.T, n, moveAt int) *fakeLibrary {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "thumbs"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := &fakeLibrary{dir: dir}
	sc := newScene(20)
	moved := sc.reaimed()
	for i := 0; i < n; i++ {
		view := sc
		if i >= moveAt {
			view = moved
		}
		g := &image.Gray{Pix: view.pixels(0, 1, 0), Stride: SmallW, Rect: image.Rect(0, 0, SmallW, SmallH)}
		name := fmt.Sprintf("20261001-%06d", i)
		f, err := os.Create(filepath.Join(dir, "thumbs", name+".jpg"))
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(f, g, &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		f.Close()
		l.photos = append(l.photos, photos.Photo{Name: name, Taken: 1790000000 + int64(i)*600, Source: "timelapse"})
	}
	return l
}

// quick makes a runner that doesn't rest between pictures.
func quick(l Library, s *Store, cache string) *Runner {
	r := NewRunner(l, s, cache)
	r.ctx = context.Background()
	return r
}

func marked(s *Store) []string { return names(s.Markers()) }

func TestRunnerFindsAMoveInTheThumbnails(t *testing.T) {
	lib := timelapseLibrary(t, 60, 30)
	store, _ := newStore(t)
	r := quick(lib, store, filepath.Join(lib.dir, "moves-cache.json"))
	r.pass()
	want := []string{lib.photos[30].Name}
	if got := marked(store); !reflect.DeepEqual(got, want) {
		t.Fatalf("markers %v, want %v", got, want)
	}
	if m := store.Markers()[0]; m.By != ByDetected || m.Taken != lib.photos[30].Taken || m.Score < zMove {
		t.Errorf("marker = %+v", m)
	}
}

// Photos come one at a time: the move shows once enough have come after it.
func TestRunnerJudgesAsPhotosArrive(t *testing.T) {
	full := timelapseLibrary(t, 60, 30)
	lib := &fakeLibrary{dir: full.dir}
	store, _ := newStore(t)
	r := quick(lib, store, filepath.Join(full.dir, "moves-cache.json"))
	for _, p := range full.photos {
		lib.photos = append(lib.photos, p)
		r.pass()
		if len(lib.photos) < 30+2*K && len(marked(store)) > 0 {
			t.Fatalf("flagged with %d photos", len(lib.photos))
		}
	}
	if got := marked(store); !reflect.DeepEqual(got, []string{full.photos[30].Name}) {
		t.Fatalf("markers %v", got)
	}
}

// The owner's removal survives a re-run, a restart and a lost cache; and the
// restart with the cache reads no thumbnail again.
func TestRemovedMarkerStaysRemovedAcrossRerunsAndRestarts(t *testing.T) {
	lib := timelapseLibrary(t, 60, 30)
	store, storePath := newStore(t)
	cache := filepath.Join(lib.dir, "moves-cache.json")
	r := quick(lib, store, cache)
	r.pass()
	name := lib.photos[30].Name
	if _, err := store.Unmark(name, 0); err != nil {
		t.Fatal(err)
	}
	r.pass() // a re-run, nothing new
	if len(marked(store)) != 0 {
		t.Fatalf("a removed marker came back: %v", marked(store))
	}

	// A restart with the cache: nothing is read again.
	lib.reads.Store(0)
	store2 := Open(storePath)
	r2 := quick(lib, store2, cache)
	r2.pass()
	if lib.reads.Load() != 0 {
		t.Errorf("a restart read %d thumbnails again", lib.reads.Load())
	}
	if len(marked(store2)) != 0 || store2.State(name).Edit != EditRemove {
		t.Fatalf("after a restart: %+v", store2.State(name))
	}

	// A lost cache: everything is judged again and flags it again, and still it does not come back.
	os.Remove(cache)
	store3 := Open(storePath)
	r3 := quick(lib, store3, cache)
	r3.pass()
	if lib.reads.Load() == 0 {
		t.Error("a lost cache was not rebuilt")
	}
	if st := store3.State(name); st.Marker || !st.Detected || st.Edit != EditRemove {
		t.Fatalf("after a lost cache: %+v", st)
	}
	// And Reset gives it back to detection.
	if st, _ := store3.Reset(name); !st.Marker || st.By != ByDetected {
		t.Fatalf("Reset = %+v", st)
	}
}

func TestRunnerIgnoresArchivedAndManualPhotosAndSurvivesRemovals(t *testing.T) {
	lib := timelapseLibrary(t, 60, 30)
	store, _ := newStore(t)
	r := quick(lib, store, filepath.Join(lib.dir, "moves-cache.json"))
	// Photos that aren't timelapse photos in the library are not looked at.
	for i := 0; i < 5; i++ {
		lib.photos[10+i].Source = "manual"
	}
	for i := 0; i < 5; i++ {
		lib.photos[50+i].Archived = true
	}
	lib.reads.Store(0)
	r.pass()
	if got := lib.reads.Load(); got > 50 {
		t.Errorf("%d thumbnails read for 50 photos", got)
	}
	if got := marked(store); !reflect.DeepEqual(got, []string{lib.photos[30].Name}) {
		t.Fatalf("markers %v", got)
	}
	// Photos deleted, even the marked one and its neighbours: no crash, and the marker stays
	// (the owner may keep what the bucket still holds).
	for _, i := range []int{29, 30, 31, 5} {
		lib.remove(fmt.Sprintf("20261001-%06d", i))
	}
	r.pass()
	if got := marked(store); !reflect.DeepEqual(got, []string{"20261001-000030"}) {
		t.Fatalf("after removals: %v", got)
	}
}

func TestRunnerSkipsThumbnailsItCantReadAndNeverPanics(t *testing.T) {
	lib := timelapseLibrary(t, 60, 30)
	store, _ := newStore(t)
	os.Remove(filepath.Join(lib.dir, "thumbs", lib.photos[10].Name+".jpg"))
	os.WriteFile(filepath.Join(lib.dir, "thumbs", lib.photos[12].Name+".jpg"), []byte("not a jpeg"), 0o644)
	r := quick(lib, store, filepath.Join(lib.dir, "moves-cache.json"))
	r.pass()
	if got := marked(store); !reflect.DeepEqual(got, []string{lib.photos[30].Name}) {
		t.Errorf("markers %v with two unreadable thumbnails", got)
	}
	lib.boom = true
	r.pass() // recovers: a capture must never be hurt
}

func TestRunnerDoesNothingWhenSwitchedOff(t *testing.T) {
	lib := timelapseLibrary(t, 60, 30)
	store, _ := newStore(t)
	r := quick(lib, store, filepath.Join(lib.dir, "moves-cache.json"))
	on := false
	r.Enabled = func() bool { return on }
	r.pass()
	if lib.reads.Load() != 0 || len(marked(store)) != 0 {
		t.Fatal("detection ran while off")
	}
	// The owner's own markers are there regardless, and turning it on catches up.
	store.Mark(lib.photos[5].Name, lib.photos[5].Taken)
	on = true
	r.pass()
	if got := marked(store); len(got) != 2 {
		t.Errorf("markers %v", got)
	}
}

func TestRunnerAThumbnailIsNeverTheFullPhoto(t *testing.T) {
	lib := timelapseLibrary(t, 10, 5)
	r := quick(&noThumbs{lib}, nil, "")
	if _, err := r.load(lib.photos[0].Name); err == nil {
		t.Error("read a full-size photo as a thumbnail")
	}
}

// noThumbs is a library whose File() falls back to the photo itself.
type noThumbs struct{ *fakeLibrary }

func (n *noThumbs) File(name string, thumb bool) string { return filepath.Join(n.dir, name+".jpg") }

// Run stops with its context, also while it rests.
func TestRunStopsWithItsContext(t *testing.T) {
	lib := timelapseLibrary(t, 20, 10)
	store, _ := newStore(t)
	r := NewRunner(lib, store, filepath.Join(lib.dir, "moves-cache.json"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	r.Kick()
	r.Kick() // never blocks
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't stop")
	}
}
