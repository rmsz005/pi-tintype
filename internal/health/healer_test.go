package health

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHost records what a Healer does instead of doing it. A command listed
// in hang blocks for good (like a process stuck in the kernel: it ignores
// its context); one in fail returns an error.
type fakeHost struct {
	mu          sync.Mutex
	log         []string
	hang, fail  map[string]bool
	release     chan struct{}
	sysrqFailOn string
}

func (f *fakeHost) note(s string) { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }

func (f *fakeHost) calls() string { f.mu.Lock(); defer f.mu.Unlock(); return strings.Join(f.log, "; ") }

func (f *fakeHost) healer(t *testing.T) *Healer {
	f.release = make(chan struct{})
	t.Cleanup(func() { close(f.release) })
	// Short limits keep the tests fast; the order is what matters.
	oldR, oldG, oldS, oldF, oldP, oldK := RestartTimeout, RebootGrace, SyncTimeout, ForceTimeout, sysrqPause, killSlack
	RestartTimeout, RebootGrace, SyncTimeout, ForceTimeout, killSlack = 30*time.Millisecond, 100*time.Millisecond, 30*time.Millisecond, 30*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() {
		RestartTimeout, RebootGrace, SyncTimeout, ForceTimeout, sysrqPause, killSlack = oldR, oldG, oldS, oldF, oldP, oldK
	})
	// Noted like the root way (systemctl), so hang and fail are keyed the
	// same whichever way restart and reboot are asked for.
	systemctl := func(args ...string) func(context.Context) error {
		return func(context.Context) error {
			cmd := "systemctl " + strings.Join(args, " ")
			f.note(cmd)
			if f.hang[cmd] {
				<-f.release
			}
			if f.fail[cmd] {
				return errors.New("failed")
			}
			return nil
		}
	}
	return &Healer{
		Restart:     systemctl("restart", "ocellus"),
		CleanReboot: systemctl("reboot"),
		Reboot: func() error {
			f.note("reboot(2)")
			if f.hang["reboot(2)"] {
				<-f.release
			}
			if f.fail["reboot(2)"] {
				return errors.New("operation not permitted")
			}
			return nil
		},
		Sysrq: func(key string) error {
			f.note("sysrq " + key)
			if key == f.sysrqFailOn {
				return errors.New("denied")
			}
			return nil
		},
		Sleep: func(d time.Duration) { f.note("sleep") },
		Sync:  func() { f.note("sync") },
	}
}

// The clean reboot request is made first; the grace period is waited out
// before anything is forced (a real reboot would have killed us by then).
func TestCleanRebootThenForcedAfterGrace(t *testing.T) {
	f := &fakeHost{}
	h := f.healer(t)
	h.Do("reboot")
	want := "sync; systemctl reboot; sleep; sync; reboot(2)"
	if got := f.calls(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// A clean reboot command that hangs is given up on after the grace period.
func TestHungCleanRebootEscalates(t *testing.T) {
	f := &fakeHost{hang: map[string]bool{"systemctl reboot": true}}
	h := f.healer(t)
	start := time.Now()
	h.Do("reboot")
	if !strings.HasSuffix(f.calls(), "reboot(2)") {
		t.Fatalf("not forced: %s", f.calls())
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}

// A failing clean command still waits the grace period, then forces.
func TestFailedCleanRebootEscalates(t *testing.T) {
	f := &fakeHost{fail: map[string]bool{"systemctl reboot": true}}
	f.healer(t).Do("reboot")
	if !strings.Contains(f.calls(), "reboot(2)") {
		t.Fatalf("not forced: %s", f.calls())
	}
}

// A forced reboot that fails or hangs falls back to sysrq: s, u, b in order,
// with a pause between. A hung sync doesn't hold anything up.
func TestSysrqLastResort(t *testing.T) {
	for name, f := range map[string]*fakeHost{
		"fails": {fail: map[string]bool{"reboot(2)": true}},
		"hangs": {hang: map[string]bool{"reboot(2)": true}},
	} {
		t.Run(name, func(t *testing.T) {
			h := f.healer(t)
			syncHung := make(chan struct{})
			t.Cleanup(func() { close(syncHung) })
			h.Sync = func() { f.note("sync"); <-syncHung }
			start := time.Now()
			err := h.Do("reboot")
			got := f.calls()
			if !strings.HasSuffix(got, "reboot(2); sysrq s; sleep; sysrq u; sleep; sysrq b") {
				t.Fatalf("got %q, want it to end with the sysrq sequence s, u, b", got)
			}
			if err == nil {
				t.Fatal("no error from the failed forced reboot")
			}
			if time.Since(start) > 2*time.Second {
				t.Fatalf("took %v", time.Since(start))
			}
		})
	}
}

// A refused sysrq key doesn't stop the next ones.
func TestSysrqKeyFailureGoesOn(t *testing.T) {
	f := &fakeHost{fail: map[string]bool{"reboot(2)": true}, sysrqFailOn: "s"}
	f.healer(t).Do("reboot")
	if !strings.HasSuffix(f.calls(), "sysrq s; sleep; sysrq u; sleep; sysrq b") {
		t.Fatalf("got %q", f.calls())
	}
}

// A restart that hangs times out, is reported as a failed step, and the
// checker moves on: the next failures still lead to the reboot.
func TestHungRestartMovesOn(t *testing.T) {
	f := &fakeHost{hang: map[string]bool{"systemctl restart ocellus": true}}
	h := f.healer(t)
	c := &Checker{Heal: h.Do, StatePath: t.TempDir() + "/heal.json"}
	start := time.Now()
	for i := 0; i < 3; i++ {
		c.Record(errBroken)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("restart held us for %v", time.Since(start))
	}
	if err := h.Do("restart"); !errors.Is(err, errTimedOut) {
		t.Fatalf("restart error %v, want a timeout", err)
	}
	c.Record(errBroken)
	c.Record(errBroken)
	if st := c.Status(); st.Actions["restart"] != 1 || st.Actions["reboot"] != 1 {
		t.Fatalf("actions %v", st.Actions)
	}
}

// The hourly limit holds through the new path: a second wedge within the
// hour makes no reboot request at all, clean or forced.
func TestRebootLimitStillHoldsWithHealer(t *testing.T) {
	f := &fakeHost{}
	h := f.healer(t)
	path := t.TempDir() + "/heal.json"
	c := &Checker{Heal: h.Do, StatePath: path}
	for i := 0; i < 5; i++ {
		c.Record(errBroken)
	}
	n := strings.Count(f.calls(), "systemctl reboot")
	c2 := &Checker{Heal: h.Do, StatePath: path}
	for i := 0; i < 6; i++ {
		c2.Record(errBroken)
	}
	if got := strings.Count(f.calls(), "systemctl reboot"); got != n || !c2.Status().GaveUp {
		t.Fatalf("rebooted again: %s", f.calls())
	}
}
