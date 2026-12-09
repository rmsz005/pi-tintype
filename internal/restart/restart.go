// Package restart restarts ocellus and reboots the Pi cleanly. As root,
// tintype runs systemctl itself. In its sandboxed unit (its own user, no
// polkit on the Pi) it writes a request file instead: a path unit starts a
// unit, also without root, that removes the file, and systemd itself restarts
// ocellus or reboots (deploy/pi/systemd/ocellus-restart.* and tintype-reboot.*).
package restart

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"time"
)

var (
	// RequestFile is the file ocellus-restart.path waits for.
	RequestFile = "/run/tintype/restart-ocellus"
	// RebootFile is the file tintype-reboot.path waits for.
	RebootFile = "/run/tintype/reboot"
	// Taken is how long a path unit may take to pick a request up.
	Taken = 10 * time.Second
	poll  = 100 * time.Millisecond
	// What tests replace.
	isRoot    = func() bool { return os.Geteuid() == 0 }
	systemctl = func(ctx context.Context, args ...string) error {
		cmd := exec.CommandContext(ctx, "systemctl", args...)
		cmd.WaitDelay = time.Second // return even if the process can't be killed
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %v: %v: %s", args, err, out)
		}
		return nil
	}
)

// Ocellus restarts ocellus. Without root it returns once the request was
// taken (the restart itself takes about 2 s more).
func Ocellus(ctx context.Context) error {
	if isRoot() {
		return systemctl(ctx, "restart", "ocellus")
	}
	return request(ctx, RequestFile, "ocellus restart", "ocellus-restart.path")
}

// Reboot asks systemd for a clean reboot. Without root it returns once the
// request was taken; the shutdown then stops this process.
func Reboot(ctx context.Context) error {
	if isRoot() {
		return systemctl(ctx, "reboot")
	}
	return request(ctx, RebootFile, "reboot", "tintype-reboot.path")
}

// request writes file and waits until the path unit removed it.
func request(ctx context.Context, file, what, unit string) error {
	stamp := time.Now().UTC().Format(time.RFC3339) + "\n"
	if err := os.WriteFile(file, []byte(stamp), 0o644); err != nil {
		return fmt.Errorf("asking for a %s: %w", what, err)
	}
	ctx, cancel := context.WithTimeout(ctx, Taken)
	defer cancel()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s request not taken within %s (is %s enabled?)", what, Taken, unit)
		case <-tick.C:
		}
	}
}
