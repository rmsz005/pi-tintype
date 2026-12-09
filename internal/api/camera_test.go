package api

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/ocellus"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// seqCamera is the fake camera with a reading number the test can advance.
type seqCamera struct {
	fakeCamera
	seq atomic.Int64
}

func (c *seqCamera) Focus() (ocellus.FocusReading, settings.Spot, error) {
	return ocellus.FocusReading{Seq: int(c.seq.Load()), Score: 1}, settings.Spot{}, nil
}

func TestFocusAfterWaitsForNewReading(t *testing.T) {
	oldMax, oldStep := focusWaitMax, focusWaitStep
	focusWaitMax, focusWaitStep = 400*time.Millisecond, 5*time.Millisecond
	defer func() { focusWaitMax, focusWaitStep = oldMax, oldStep }()
	cam := &seqCamera{}
	cam.seq.Store(5)
	s := newTestServer(t)
	s.Camera = cam
	h := s.Handler()
	get := func(path string) (string, time.Duration) {
		start := time.Now()
		w := do(h, "GET", path, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String(), time.Since(start)
	}

	for _, path := range []string{"/api/focus", "/api/focus?after=4", "/api/focus?after=x"} {
		if body, d := get(path); d > 100*time.Millisecond || !strings.Contains(body, `"seq":5`) {
			t.Errorf("%s: %v %s, want an immediate reading 5", path, d, body)
		}
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		cam.seq.Store(6)
	}()
	if body, d := get("/api/focus?after=5"); !strings.Contains(body, `"seq":6`) || d < 40*time.Millisecond || d > 300*time.Millisecond {
		t.Errorf("after=5: %v %s, want reading 6 once it changes", d, body)
	}

	if body, d := get("/api/focus?after=6"); !strings.Contains(body, `"seq":6`) || d < 350*time.Millisecond {
		t.Errorf("after=6: %v %s, want the same reading after the cap", d, body)
	}
}
