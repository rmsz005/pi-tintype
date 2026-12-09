package health

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/rmsz005/pi-tintype/internal/restart"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Timeouts of the healing commands (RFD 0012, amendment 2026-10-11). A
// kernel fault can leave processes stuck for good, so no command here may be
// waited on without a limit.
var (
	RestartTimeout = 30 * time.Second // restarting ocellus (internal/restart)
	RebootGrace    = 90 * time.Second // clean reboot asked; forced one after this if still running
	SyncTimeout    = 3 * time.Second  // sync before a forced reboot; it can hang too
	ForceTimeout   = 5 * time.Second  // the forced reboot (reboot(2))
	sysrqPause     = time.Second      // between the sysrq keys, for sync and remount to finish
	killSlack      = time.Second      // after a command's timeout, to let it be killed before giving up on it
)

const sysrqPath = "/proc/sysrq-trigger"

var errTimedOut = errors.New("timed out")

// Healer carries out the healing actions. Its fields are what tests
// replace, so no test runs a real command or reboots anything.
type Healer struct {
	// Restart restarts ocellus, until ctx ends (restart.Ocellus: systemctl
	// as root, else a request file a root path unit acts on).
	Restart func(ctx context.Context) error
	// CleanReboot asks systemd for a normal reboot, until ctx ends
	// (restart.Reboot: systemctl reboot as root, else a request file).
	CleanReboot func(ctx context.Context) error
	// Reboot reboots at once, without stopping any service: reboot(2),
	// what `systemctl reboot --force --force` does, but it needs only
	// CAP_SYS_BOOT, not root (the sandboxed unit runs as its own user).
	Reboot func() error
	// Sysrq writes one key to /proc/sysrq-trigger.
	Sysrq func(key string) error
	// Sleep waits (a fake clock in tests).
	Sleep func(time.Duration)
	// Sync flushes file systems (syscall.Sync).
	Sync func()
}

// NewHealer returns a Healer that runs the real commands.
func NewHealer() *Healer {
	return &Healer{
		Restart:     restart.Ocellus,
		CleanReboot: restart.Reboot,
		Reboot:      rebootNow,
		Sysrq: func(key string) error {
			f, err := os.OpenFile(sysrqPath, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString(key)
			return err
		},
		Sleep: time.Sleep,
		Sync:  syscall.Sync,
	}
}

// Do is a Checker's Heal: "restart" restarts ocellus, "reboot" reboots the Pi.
func (h *Healer) Do(action string) error {
	if action == "reboot" {
		return h.reboot()
	}
	return h.bounded(RestartTimeout, h.Restart)
}

// within calls f and gives up after d, whatever f is stuck on (a command that
// can't be killed, a fork that is slow). A timeout is an error, so the
// caller moves on to the next step.
func within(d time.Duration, f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return errTimedOut
	}
}

// bounded gives f a context that ends after d, and gives up on f a little
// later if it does not return.
func (h *Healer) bounded(d time.Duration, f func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return within(d+killSlack, func() error { return f(ctx) })
}

// reboot asks for a normal reboot. If the Pi is still running after
// RebootGrace (systemd waits for stuck processes that can never exit), it
// forces one, which is unclean like a power cut. If a reboot works, this
// process is killed and nothing below runs.
func (h *Healer) reboot() error {
	start := time.Now()
	h.syncDisks()
	if err := h.bounded(RebootGrace, h.CleanReboot); err != nil {
		sdlog.Errorf("health: clean reboot did not complete: %v", err)
	}
	// Whether the command failed or returned, give the shutdown its time.
	if rest := RebootGrace - time.Since(start); rest > 0 {
		h.Sleep(rest)
	}
	return h.force()
}

// syncDisks flushes file systems, without ever blocking on a stuck one.
func (h *Healer) syncDisks() {
	if err := within(SyncTimeout, func() error { h.Sync(); return nil }); err != nil {
		sdlog.Warnf("health: sync %v; going on", err)
	}
}

// force reboots without waiting for any process. Each step is logged before
// it is taken: nothing can be logged after the machine is gone.
func (h *Healer) force() error {
	sdlog.Errorf("health: still running %s after the reboot request; forcing a reboot (unclean, like a power cut)", RebootGrace)
	h.syncDisks()
	err := within(ForceTimeout, h.Reboot)
	if err == nil {
		return nil
	}
	sdlog.Errorf("health: forced reboot failed: %v; last resort: sysrq s, u, b", err)
	for i, key := range []string{"s", "u", "b"} {
		if i > 0 {
			h.Sleep(sysrqPause)
		}
		sdlog.Errorf("health: sysrq %s", key)
		if serr := within(ForceTimeout, func() error { return h.Sysrq(key) }); serr != nil {
			sdlog.Errorf("health: sysrq %s failed: %v", key, serr)
		}
	}
	return err
}
