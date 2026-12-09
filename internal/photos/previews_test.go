package photos

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A photo-sized JPEG, as the camera writes them (4:2:0).
func cameraJPEG(t *testing.T, path string) {
	img := image.NewYCbCr(image.Rect(0, 0, 2592, 1936), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = byte(i % 251)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func shootReal(t *testing.T) ShootFunc {
	return func(jpegPath, _, _ string) (Shot, error) {
		cameraJPEG(t, jpegPath)
		return Shot{Width: 2592, Height: 1936}, nil
	}
}

// Photos without a preview get one (1280x960), newest timelapse first; it
// is served instead of the photo, and follows the photo to the archive and
// to the bin.
func TestPreviews(t *testing.T) {
	lib, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, _ := lib.Capture("manual", shootReal(t))
	a, _ := lib.Capture("timelapse", shootReal(t))
	b, _ := lib.Capture("timelapse", shootReal(t))
	if got, ok := lib.PreviewFile(a.Name); ok || got != lib.jpegPath(a.Name) {
		t.Fatalf("no preview yet: served %s, want the photo", got)
	}

	lib.mu.Lock()
	todo := lib.previewsToDo()
	lib.mu.Unlock()
	if len(todo) != 3 || todo[0].Name != b.Name || todo[1].Name != a.Name || todo[2].Name != m.Name {
		t.Fatalf("order %v %v %v, want newest timelapse first, then manual", todo[0].Name, todo[1].Name, todo[2].Name)
	}
	for _, p := range todo {
		if _, _, err := makePreview(lib.jpegPath(p.Name), lib.previewPathIn(p.Name, false)); err != nil {
			t.Fatal(err)
		}
	}
	path, _ := lib.PreviewFile(a.Name)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != PreviewWidth || cfg.Height != PreviewHeight {
		t.Fatalf("preview %dx%d (%v), want %dx%d", cfg.Width, cfg.Height, err, PreviewWidth, PreviewHeight)
	}

	if _, err := lib.SetArchived([]string{a.Name}, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := lib.PreviewFile(a.Name); got != lib.previewPathIn(a.Name, true) {
		t.Fatalf("archived: served %s", got)
	}
	lib.RemoveMany([]string{a.Name, b.Name})
	for _, p := range []string{lib.previewPathIn(a.Name, true), lib.previewPathIn(b.Name, false)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", p)
		}
	}
}

// A preview written by ocellus with the photo needs nothing more.
func TestPreviewFromCamera(t *testing.T) {
	lib, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := lib.Capture("timelapse", func(jpegPath, _, previewPath string) (Shot, error) {
		cameraJPEG(t, jpegPath)
		return Shot{}, os.WriteFile(previewPath, []byte("preview"), 0o644)
	})
	lib.mu.Lock()
	n := len(lib.previewsToDo())
	lib.mu.Unlock()
	if got, ok := lib.PreviewFile(p.Name); n != 0 || !ok || got != lib.previewPathIn(p.Name, false) {
		t.Fatalf("%d to do, served %s", n, got)
	}
}

// A photo smaller than the preview is not enlarged: it keeps the old
// behaviour (shrunk by a whole factor, here 1: as it is).
func TestPreviewOfASmallPhoto(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.jpg"), filepath.Join(dir, "p", "a.jpg")
	writeJPEG(t, src, image.NewYCbCr(image.Rect(0, 0, 1000, 800), image.YCbCrSubsampleRatio420))
	w, h, err := makePreview(src, dst)
	if gw, gh := jpegSize(dst); err != nil || w != 1000 || h != 800 || gw != 1000 || gh != 800 {
		t.Fatalf("made %dx%d, file %dx%d (%v), want 1000x800 both", w, h, gw, gh, err)
	}
	// Wide enough but too short: not stretched to 960 high, nor cropped.
	writeJPEG(t, src, image.NewYCbCr(image.Rect(0, 0, 2000, 900), image.YCbCrSubsampleRatio420))
	if w, h, err = makePreview(src, dst); err != nil || w != 2000 || h != 900 {
		t.Fatalf("2000x900 made %dx%d (%v)", w, h, err)
	}
}

// The record of a photo keeps the preview's size: from the camera's reply
// when it gave one, else from the preview file's header, else nothing.
func TestPreviewSizeIsRecorded(t *testing.T) {
	lib, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	withPreview := func(w, h int, shot Shot) ShootFunc {
		return func(jpegPath, _, previewPath string) (Shot, error) {
			cameraJPEG(t, jpegPath)
			if w > 0 {
				writeJPEG(t, previewPath, image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420))
			}
			return shot, nil
		}
	}
	reported, _ := lib.Capture("timelapse", withPreview(1280, 960, Shot{PreviewWidth: 1280, PreviewHeight: 960}))
	header, _ := lib.Capture("timelapse", withPreview(1296, 968, Shot{})) // an ocellus that does not say
	none, _ := lib.Capture("timelapse", withPreview(0, 0, Shot{}))        // an ocellus without previews
	for _, c := range []struct {
		p    Photo
		w, h int
	}{{reported, 1280, 960}, {header, 1296, 968}, {none, 0, 0}} {
		if c.p.PreviewWidth != c.w || c.p.PreviewHeight != c.h {
			t.Errorf("%s: recorded %dx%d, want %dx%d", c.p.Name, c.p.PreviewWidth, c.p.PreviewHeight, c.w, c.h)
		}
	}
	// It is in the JSON on disk, under these names, and survives a reopen.
	raw, err := os.ReadFile(lib.metaPathIn(reported.Name, false))
	if err != nil || !strings.Contains(string(raw), `"previewWidth": 1280`) || !strings.Contains(string(raw), `"previewHeight": 960`) {
		t.Fatalf("meta: %s (%v)", raw, err)
	}
	// A photo without a preview has no such fields in its record.
	raw, _ = os.ReadFile(lib.metaPathIn(none.Name, false))
	if strings.Contains(string(raw), "previewWidth") {
		t.Errorf("empty size written: %s", raw)
	}

	// Made here, the size is recorded too.
	if _, _, err := makePreview(lib.jpegPath(none.Name), lib.previewPathIn(none.Name, false)); err != nil {
		t.Fatal(err)
	}
	lib.recordPreview(none.Name, PreviewWidth, PreviewHeight)
	re, err := Open(lib.dir)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := re.Get(none.Name); err != nil || p.PreviewWidth != PreviewWidth || p.PreviewHeight != PreviewHeight {
		t.Errorf("after reopen: %+v (%v)", p, err)
	}
}

// Records written before the fields existed still load, with no preview size.
func TestOldRecordWithoutPreviewSize(t *testing.T) {
	dir := t.TempDir()
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := lib.Capture("manual", shootReal(t))
	old := `{"name": "` + p.Name + `", "taken": 1760000000, "width": 2592, "height": 1936, "bytes": 5, "fav": true, "source": "manual", "sharpness": 12.5}`
	if err := os.WriteFile(lib.metaPathIn(p.Name, false), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	re, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := re.Get(p.Name)
	if err != nil || got.Width != 2592 || !got.Fav || got.Sharpness != 12.5 || got.PreviewWidth != 0 || got.PreviewHeight != 0 {
		t.Fatalf("old record: %+v (%v)", got, err)
	}
}

func writeJPEG(t *testing.T, path string, img image.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
