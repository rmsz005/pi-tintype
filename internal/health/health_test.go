package health

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var errBroken = errors.New("camera configuration failed")

func newChecker(t *testing.T) (*Checker, *[]string) {
	var did []string
	c := &Checker{
		Heal:      func(a string) error { did = append(did, a); return nil },
		StatePath: filepath.Join(t.TempDir(), "heal.json"),
	}
	return c, &did
}

// Restart after 3 failures, reboot after 2 more, and a working camera
// starts over.
func TestHealingSteps(t *testing.T) {
	c, did := newChecker(t)
	for i := 0; i < 2; i++ {
		c.Record(errBroken)
	}
	if len(*did) != 0 {
		t.Fatalf("acted after 2 failures: %v", *did)
	}
	c.Record(errBroken)
	if strings.Join(*did, ",") != "restart" {
		t.Fatalf("after 3: %v", *did)
	}
	c.Record(errBroken)
	if len(*did) != 1 {
		t.Fatalf("after 4: %v", *did)
	}
	c.Record(errBroken)
	if strings.Join(*did, ",") != "restart,reboot" {
		t.Fatalf("after 5: %v", *did)
	}
	st := c.Status()
	if st.OK || st.Failures != 5 || st.Actions["reboot"] != 1 || st.Error == "" {
		t.Fatalf("status %+v", st)
	}
	c.Record(nil)
	if st := c.Status(); !st.OK || st.Failures != 0 || st.LastOK == 0 {
		t.Fatalf("after recovery %+v", st)
	}
}

// One reboot an hour: a second wedge within the hour only reports.
func TestRebootLimit(t *testing.T) {
	c, did := newChecker(t)
	for i := 0; i < 5; i++ {
		c.Record(errBroken)
	}
	c.Record(nil)
	// Another wedge right away (as if the reboot didn't help).
	c2 := &Checker{Heal: c.Heal, StatePath: c.StatePath} // after the reboot: a new process, the same state file
	for i := 0; i < 6; i++ {
		c2.Record(errBroken)
	}
	if strings.Count(strings.Join(*did, ","), "reboot") != 1 {
		t.Fatalf("rebooted again within the hour: %v", *did)
	}
	if !c2.Status().GaveUp {
		t.Fatal("didn't say it gave up")
	}
	// Three a day: two old ones in the last day plus one more is the limit.
	os.WriteFile(c.StatePath, []byte(`{"reboots":[`+itoa(time.Now().Add(-5*time.Hour).Unix())+`,`+itoa(time.Now().Add(-3*time.Hour).Unix())+`,`+itoa(time.Now().Add(-2*time.Hour).Unix())+`]}`), 0o644)
	c3 := &Checker{Heal: c.Heal, StatePath: c.StatePath}
	if c3.rebootAllowed() {
		t.Fatal("a 4th reboot in a day allowed")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Report only: no Heal, nothing done, the failures still counted.
func TestReportOnly(t *testing.T) {
	c := &Checker{StatePath: filepath.Join(t.TempDir(), "h.json")}
	for i := 0; i < 8; i++ {
		c.Record(errBroken)
	}
	if st := c.Status(); st.Failures != 8 || len(st.Actions) != 0 {
		t.Fatalf("status %+v", st)
	}
}

// The last photo is seeded at start, and a newer one replaces it.
func TestSeedLastPhoto(t *testing.T) {
	c := &Checker{StatePath: filepath.Join(t.TempDir(), "h.json")}
	seed := time.Now().Add(-7 * time.Minute)
	c.SeedLastPhoto(seed)
	if got := c.Status().LastPhoto; got != seed.Unix() {
		t.Fatalf("seeded %d, want %d", got, seed.Unix())
	}
	c.RecordPhoto(nil)
	c.SeedLastPhoto(seed) // too late: a photo was taken
	if got := c.Status().LastPhoto; got <= seed.Unix() {
		t.Fatalf("after a photo: %d", got)
	}
}

// A photo due soon holds routine checks, not retries after a failure: the
// third failed check (and the restart) must come before the photo.
func TestRetriesDontWaitForThePhoto(t *testing.T) {
	var mu sync.Mutex
	wakes, healed := 0, false
	c := &Checker{
		StatePath: filepath.Join(t.TempDir(), "h.json"),
		every:     20 * time.Millisecond,
		retry:     5 * time.Millisecond,
		Wake:      func() error { mu.Lock(); defer mu.Unlock(); wakes++; return errBroken },
		Busy:      func() bool { return false },
		Due:       func() bool { mu.Lock(); defer mu.Unlock(); return wakes >= 1 }, // a photo comes right after the first failure
		Heal:      func(string) error { mu.Lock(); defer mu.Unlock(); healed = true; return nil },
	}
	go c.Run()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		h := healed
		mu.Unlock()
		if h {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("not healed: %+v", c.Status())
}

// ...while a camera that works isn't woken right before a photo.
func TestRoutineChecksWaitForThePhoto(t *testing.T) {
	var mu sync.Mutex
	wakes := 0
	c := &Checker{
		StatePath: filepath.Join(t.TempDir(), "h.json"),
		every:     5 * time.Millisecond,
		retry:     5 * time.Millisecond,
		Wake:      func() error { mu.Lock(); defer mu.Unlock(); wakes++; return nil },
		Busy:      func() bool { return false },
		Due:       func() bool { return true },
	}
	go c.Run()
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if wakes != 0 {
		t.Fatalf("%d checks with a photo due", wakes)
	}
}
