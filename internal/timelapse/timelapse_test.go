package timelapse

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// The schedule itself (periods, intervals, midnight) is tested in settings.

func TestFrameDropsDarkPhotos(t *testing.T) {
	st, err := settings.Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	lux, discarded := 0.0, ""
	sched := New(st,
		func() (photos.Photo, error) { return photos.Photo{Name: "p1", Lux: lux}, nil },
		func(name string) { discarded = name })

	lux = 20
	if got := sched.frame(50); got != "skipped, too dark (20 lux)" || discarded != "p1" {
		t.Errorf("dark frame: %q, discarded %q", got, discarded)
	}
	lux, discarded = 3000, ""
	if got := sched.frame(50); got != "saved p1" || discarded != "" {
		t.Errorf("bright frame: %q, discarded %q", got, discarded)
	}
	sched.capture = func() (photos.Photo, error) { return photos.Photo{}, errors.New("camera busy") }
	if got := sched.frame(50); got != "failed: camera busy" {
		t.Errorf("failed capture: %q", got)
	}
}

// The scheduler's loop with callbacks before the photo: each is called its
// lead ahead, longest first, and the photo is still taken on its slot.
// Takes up to a minute (photos every minute), so not with -short.
func TestBeforePhotoCallbacks(t *testing.T) {
	if testing.Short() {
		t.Skip("takes up to a minute")
	}
	st, err := settings.Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(settings.Author{Device: "test"}, func(s *settings.Settings) error {
		s.Periods = []settings.Period{{Start: "00:00", End: "00:00", Profile: s.DefaultProfile, Photos: true, IntervalMin: 1}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	type event struct {
		what string
		at   time.Time
	}
	events := make(chan event, 10)
	sched := New(st,
		func() (photos.Photo, error) {
			events <- event{"photo", time.Now()}
			return photos.Photo{Name: "p"}, nil
		},
		func(string) {})
	sched.WarmUp(4*time.Second, func() { events <- event{"warm", time.Now()} })
	sched.Before(15*time.Second, func() { events <- event{"hook", time.Now()} })
	next, _, _ := st.Get().NextShot(time.Now())
	if time.Until(next) < 16*time.Second { // too close for the 15 s lead: test the slot after
		next = next.Add(time.Minute)
	}
	go sched.Run()
	var got []event
	deadline := time.After(time.Until(next) + 10*time.Second)
	for len(got) < 3 {
		select {
		case e := <-events:
			if e.what == "photo" && e.at.Before(next.Add(-time.Second)) {
				continue // the slot before ours
			}
			if len(got) == 0 && e.what != "hook" && e.at.Before(next.Add(-15*time.Second)) {
				continue
			}
			got = append(got, e)
		case <-deadline:
			t.Fatalf("by the slot: %v", got)
		}
	}
	if got[0].what != "hook" || got[1].what != "warm" || got[2].what != "photo" {
		t.Fatalf("order %v", got)
	}
	near := func(e event, lead time.Duration) {
		if d := next.Add(-lead).Sub(e.at); d > 500*time.Millisecond || d < -500*time.Millisecond {
			t.Errorf("%s at %s before the slot, want %s", e.what, next.Sub(e.at).Round(time.Millisecond), lead)
		}
	}
	near(got[0], 15*time.Second)
	near(got[1], 4*time.Second)
	near(got[2], 0)
}
