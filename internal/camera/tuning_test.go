package camera

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidTuningName(t *testing.T) {
	for _, name := range []string{"ov5647_noir.json", "imx708_wide-v2.json", strings.Repeat("a", maxTuningName-5) + ".json"} {
		if !validTuningName(name) {
			t.Errorf("%q refused", name)
		}
	}
	for _, name := range []string{
		"", ".json", ".hidden.json", "../x.json", "/etc/x.json", "a/b.json", `a\b.json`,
		"ov5647_noir", "ov5647_noir.json.bak", "ov5647_noir.JSON", "ov5647_noir.json\n",
		"ov5647_noir.json\nLD_PRELOAD=/x.so", "ov5647\x00_noir.json", " ov5647_noir.json",
		strings.Repeat("a", maxTuningName-4) + ".json",
	} {
		if validTuningName(name) {
			t.Errorf("%q accepted", name)
		}
	}
}

// fakeTuning points the colour profile files at a temp directory and counts
// ocellus restarts.
func fakeTuning(t *testing.T) (dir string, restarts *int) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "ocellus")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	shipped := filepath.Join(root, "vc4")
	if err := os.Mkdir(shipped, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ov5647.json", "ov5647_noir.json", "imx219.json"} {
		if err := os.WriteFile(filepath.Join(shipped, f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldDir, oldFile, oldRestart := tuningDir, tuningFile, restartOcellus
	t.Cleanup(func() { tuningDir, tuningFile, restartOcellus = oldDir, oldFile, oldRestart })
	tuningDir, tuningFile = shipped, filepath.Join(dir, "tuning")
	n := 0
	restartOcellus = func(context.Context) error { n++; return nil }
	return dir, &n
}

func TestEnsureTuningWritesOnlyTheName(t *testing.T) {
	dir, restarts := fakeTuning(t)
	if err := ensureTuning("ov5647", "ov5647_noir.json"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(tuningFile)
	if err != nil || string(got) != "ov5647_noir.json\n" {
		t.Fatalf("tuning file = %q, %v", got, err)
	}
	if fi, _ := os.Stat(tuningFile); fi.Mode().Perm()&0o007 != 0 || fi.Mode().Perm()&0o040 == 0 {
		t.Errorf("mode %v: want group-readable, nothing for others", fi.Mode().Perm())
	}
	if *restarts != 1 {
		t.Errorf("%d restarts, want 1", *restarts)
	}
	// The same again: no write, no restart.
	if err := ensureTuning("ov5647", "ov5647_noir.json"); err != nil || *restarts != 1 {
		t.Errorf("unchanged: err %v, %d restarts", err, *restarts)
	}
	// Another profile: written, restarted.
	if err := ensureTuning("ov5647", "ov5647.json"); err != nil || *restarts != 2 {
		t.Errorf("changed: err %v, %d restarts", err, *restarts)
	}
	// No camera model yet: nothing.
	if err := ensureTuning("", "ov5647.json"); err != nil || *restarts != 2 {
		t.Errorf("no model: err %v, %d restarts", err, *restarts)
	}
	// A model with no profile: the file goes, ocellus restarts once.
	if err := ensureTuning("imx296", ""); err != nil || *restarts != 3 {
		t.Errorf("no profile: err %v, %d restarts", err, *restarts)
	}
	if _, err := os.Stat(tuningFile); !os.IsNotExist(err) {
		t.Errorf("tuning file still there: %v", err)
	}
	if err := ensureTuning("imx296", ""); err != nil || *restarts != 3 {
		t.Errorf("no profile again: err %v, %d restarts", err, *restarts)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left in the directory: %v", entries)
	}
}

func TestEnsureTuningRefusesBadNames(t *testing.T) {
	_, restarts := fakeTuning(t)
	if err := os.WriteFile(tuningFile, []byte("ov5647.json\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{
		"../ov5647.json", "/etc/ov5647.json", "ov5647/x.json", ".json", "ov5647_noir",
		"ov5647.json\nLD_PRELOAD=/x.so", "ov5647\x00.json",
		"ov5647_missing.json", // valid, but libcamera doesn't ship it
		"imx219.json",         // shipped, but for another model
	} {
		if err := ensureTuning("ov5647", file); err == nil {
			t.Errorf("%q accepted", file)
		}
	}
	if got, _ := os.ReadFile(tuningFile); string(got) != "ov5647.json\n" || *restarts != 0 {
		t.Errorf("after refusals: file %q, %d restarts", got, *restarts)
	}
}

func TestEnsureTuningWithoutItsDirectory(t *testing.T) {
	dir, restarts := fakeTuning(t)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	err := ensureTuning("ov5647", "ov5647.json")
	if err == nil || !strings.Contains(err.Error(), "make install") || *restarts != 0 {
		t.Errorf("err %v, %d restarts", err, *restarts)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("created the directory: only tintype-setup may (owner and group)")
	}
}
