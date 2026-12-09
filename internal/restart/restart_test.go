package restart

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake makes the package act as root or not, with the request files in a
// temporary directory, and records the systemctl calls.
func fake(t *testing.T, root bool) (calls *[]string) {
	oldF, oldB, oldT, oldP, oldR, oldS := RequestFile, RebootFile, Taken, poll, isRoot, systemctl
	t.Cleanup(func() { RequestFile, RebootFile, Taken, poll, isRoot, systemctl = oldF, oldB, oldT, oldP, oldR, oldS })
	dir := t.TempDir()
	RequestFile, RebootFile = filepath.Join(dir, "restart-ocellus"), filepath.Join(dir, "reboot")
	Taken, poll = 2*time.Second, 5*time.Millisecond
	isRoot = func() bool { return root }
	calls = new([]string)
	systemctl = func(_ context.Context, args ...string) error {
		*calls = append(*calls, strings.Join(args, " "))
		return nil
	}
	return calls
}

// take does what the path unit's service does: it waits for file, removes
// it and hands over what it held.
func take(file string) <-chan string {
	got := make(chan string, 1)
	go func() {
		for {
			if b, err := os.ReadFile(file); err == nil {
				os.Remove(file)
				got <- string(b)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	return got
}

func checkStamp(t *testing.T, b string) {
	t.Helper()
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(b)); err != nil {
		t.Fatalf("request file holds %q, want a time: %v", b, err)
	}
}

// Without root, each request writes its file and returns once the path
// unit removed it; systemctl is never run.
func TestRequestFilesTaken(t *testing.T) {
	for _, tc := range []struct {
		name string
		file *string
		do   func(context.Context) error
	}{
		{"restart", &RequestFile, Ocellus},
		{"reboot", &RebootFile, Reboot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := fake(t, false)
			got := take(*tc.file)
			if err := tc.do(context.Background()); err != nil {
				t.Fatal(err)
			}
			checkStamp(t, <-got)
			if len(*calls) != 0 {
				t.Fatalf("systemctl called without root: %v", *calls)
			}
		})
	}
}

// A request nobody takes (path unit not installed) is an error, not a hang.
func TestRequestFileNotTaken(t *testing.T) {
	fake(t, false)
	Taken = 30 * time.Millisecond
	err := Reboot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "tintype-reboot.path") {
		t.Fatalf("error %v, want not taken", err)
	}
	if _, err := os.Stat(RebootFile); err != nil {
		t.Fatalf("request file: %v", err)
	}
}

// A request that can't be written (no /run/tintype) fails at once.
func TestRequestFileNoDir(t *testing.T) {
	fake(t, false)
	RequestFile = filepath.Join(t.TempDir(), "missing", "restart-ocellus")
	if err := Ocellus(context.Background()); err == nil {
		t.Fatal("no error for a missing directory")
	}
}

// As root, systemctl runs and no file is written.
func TestRootUsesSystemctl(t *testing.T) {
	calls := fake(t, true)
	if err := Ocellus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "; "); got != "restart ocellus; reboot" {
		t.Fatalf("systemctl calls %q", got)
	}
	for _, f := range []string{RequestFile, RebootFile} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("request file %s written as root: %v", f, err)
		}
	}
}
