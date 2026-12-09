package presets

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/settings"
)

type fakeCamera struct{ looks []settings.Look }

func (f *fakeCamera) PreviewLooks(profile string, looks []settings.Look, path func(int) (string, string), done func(int)) (int, int, error) {
	f.looks = looks
	for i := range looks {
		done(i + 1)
	}
	return 2592, 1936, nil
}

func TestPreviewsUseEachLookAndSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	st, err := settings.Load(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	cam := &fakeCamera{}
	p := NewPreviews(filepath.Join(dir, "previews"), cam, st)
	if err := p.Start("default"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); p.State().Taken == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if len(cam.looks) != len(All) {
		t.Fatalf("%d looks photographed, want %d", len(cam.looks), len(All))
	}
	mono, _ := Find("mono")
	for i, pr := range All {
		if pr.ID == "mono" && (cam.looks[i].Saturation != 0 || cam.looks[i].Contrast != mono.Contrast) {
			t.Errorf("mono look: %+v", cam.looks[i])
		}
		if cam.looks[i].Denoise != "hq" { // the profile's other settings stay
			t.Errorf("%s: denoise %q", pr.ID, cam.looks[i].Denoise)
		}
	}
	again := NewPreviews(filepath.Join(dir, "previews"), cam, st)
	if got := again.State(); got.Taken != p.State().Taken || got.Profile != "default" || got.Running || got.Width != 2592 || got.Height != 1936 {
		t.Errorf("after a restart: %+v", got)
	}
}
