package photos

import (
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func storeWith(scores ...float64) *Library {
	s := &Library{photos: map[string]*Photo{}}
	for i, v := range scores {
		name := fmt.Sprintf("20261002-%06d", i)
		s.photos[name] = &Photo{Name: name, Taken: int64(1000 + i*600), Source: "timelapse", Sharpness: v}
	}
	return s
}

func TestFocusTrend(t *testing.T) {
	steady := storeWith(30, 31, 29, 30, 32, 30, 31, 30)
	if tr := steady.FocusTrend(); tr.Dropped {
		t.Errorf("steady sharpness flagged as a drop: %+v", tr)
	}

	dropped := storeWith(30, 31, 29, 30, 32, 30, 31, 18, 17)
	tr := dropped.FocusTrend()
	if !tr.Dropped || tr.DropPct < 35 || tr.Since != 1000+7*600 {
		t.Errorf("two low frames not flagged correctly: %+v", tr)
	}

	blip := storeWith(30, 31, 29, 30, 32, 30, 31, 18, 30)
	if tr := blip.FocusTrend(); tr.Dropped {
		t.Errorf("a single dip (someone walked by) flagged as a drop: %+v", tr)
	}

	if tr := storeWith(30, 10).FocusTrend(); tr.Dropped {
		t.Error("judged a drop without enough history")
	}
}

func TestCaptureStoresPhotoAndMetadata(t *testing.T) {
	dir := t.TempDir()
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	fake := func(jpeg, thumb, _ string) (Shot, error) {
		os.WriteFile(jpeg, []byte("jpeg"), 0o644)
		return Shot{Width: 2592, Height: 1936, Lux: 3100, Sharpness: 16}, nil
	}
	p, err := lib.Capture("timelapse", fake)
	if err != nil || p.Width != 2592 || p.Bytes != 4 || p.Source != "timelapse" {
		t.Fatalf("capture = %+v, %v", p, err)
	}
	reopened, err := Open(dir) // metadata survives a restart
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Get(p.Name); err != nil || got.Lux != 3100 || got.Sharpness != 16 {
		t.Errorf("after reopening: %+v, %v", got, err)
	}
	if _, err := lib.Capture("manual", func(string, string, string) (Shot, error) { return Shot{}, errors.New("camera busy") }); err == nil {
		t.Error("a failed shot must fail the capture")
	}
	if list, _ := lib.List(); len(list) != 1 {
		t.Errorf("failed capture left a photo behind: %d photos", len(list))
	}
}

func storeWithBrightness(values ...float64) *Library {
	s := &Library{photos: map[string]*Photo{}}
	for i, v := range values {
		name := fmt.Sprintf("20261002-%06d", i)
		s.photos[name] = &Photo{Name: name, Taken: int64(1000 + i*600), Source: "timelapse", Brightness: v}
	}
	return s
}

func TestExposureTrend(t *testing.T) {
	steady := storeWithBrightness(110, 112, 108, 111, 113, 110, 109, 112)
	if tr := steady.ExposureTrend(); tr.Changed {
		t.Errorf("steady brightness flagged: %+v", tr)
	}
	// This morning: EV +1.4 from 09:50 on (frames 6, 7, 8 washed out).
	washed := storeWithBrightness(110, 112, 108, 111, 113, 110, 175, 178, 181)
	tr := washed.ExposureTrend()
	if !tr.Changed || tr.ChangePct < 50 || tr.Since != 1000+6*600 || tr.LastGood != 1000+5*600 {
		t.Errorf("washed-out photos not flagged right: %+v", tr)
	}
	dark := storeWithBrightness(110, 112, 108, 111, 113, 110, 60, 58)
	if tr := dark.ExposureTrend(); !tr.Changed || tr.ChangePct > -40 {
		t.Errorf("dark photos not flagged: %+v", tr)
	}
	oneOff := storeWithBrightness(110, 112, 108, 111, 113, 110, 170, 111)
	if tr := oneOff.ExposureTrend(); tr.Changed {
		t.Errorf("a single odd frame flagged: %+v", tr)
	}
}

func TestMeanLumaOfAThumbnail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jpg")
	img := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = 100
	}
	f, _ := os.Create(path)
	jpeg.Encode(f, img, nil)
	f.Close()
	// A grey JPEG decodes as Gray, not YCbCr: that must fail cleanly, not crash.
	if _, err := meanLuma(path); err == nil {
		t.Log("grey JPEG measured")
	}
	col := image.NewYCbCr(image.Rect(0, 0, 64, 48), image.YCbCrSubsampleRatio420)
	for i := range col.Y {
		col.Y[i] = 100
	}
	for i := range col.Cb {
		col.Cb[i], col.Cr[i] = 128, 128
	}
	f, _ = os.Create(path)
	jpeg.Encode(f, col, &jpeg.Options{Quality: 95})
	f.Close()
	if v, err := meanLuma(path); err != nil || v < 98 || v > 102 {
		t.Errorf("mean luma = %v, %v; want about 100", v, err)
	}
}

func TestTrendsCompareOnlyTheSameProfile(t *testing.T) {
	s := &Library{photos: map[string]*Photo{}}
	add := func(i int, b float64, profile string) {
		name := fmt.Sprintf("20261002-%06d", i)
		s.photos[name] = &Photo{Name: name, Taken: int64(1000 + i*600), Source: "timelapse", Brightness: b, Profile: profile}
	}
	for i := 0; i < 8; i++ {
		add(i, 110, "") // day photos from before profiles
	}
	for i := 8; i < 16; i++ {
		add(i, 40, "night") // greyscale IR frames: much darker, and that's normal
	}
	if tr := s.ExposureTrend(); tr.Changed || len(tr.Values) != 8 {
		t.Errorf("night frames compared with day frames: %+v", tr)
	}
}

func TestArchiveMovesFilesAndHidesFromChecks(t *testing.T) {
	dir := t.TempDir()
	lib, _ := Open(dir)
	shoot := func(jpeg, thumb, _ string) (Shot, error) {
		os.WriteFile(jpeg, []byte("jpeg"), 0o644)
		os.WriteFile(thumb, []byte("t"), 0o644)
		return Shot{Width: 10}, nil
	}
	a, _ := lib.Capture("timelapse", shoot)
	b, _ := lib.Capture("manual", shoot)
	if n, err := lib.SetArchived([]string{a.Name, "20990101-000000"}, true); n != 1 || err != nil {
		t.Fatalf("archived %d: %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "archive", a.Name+".jpg")); err != nil {
		t.Error("photo not moved into archive/")
	}
	if _, err := os.Stat(filepath.Join(dir, "archive", "thumbs", a.Name+".jpg")); err != nil {
		t.Error("thumbnail not moved")
	}
	if _, err := os.Stat(filepath.Join(dir, a.Name+".jpg")); err == nil {
		t.Error("photo still in the library")
	}
	if st := lib.Stats(); st.Count != 1 || st.Archived != 1 || st.TimelapseCount != 0 {
		t.Errorf("stats = %+v", st)
	}
	if lib.File(a.Name, true) != filepath.Join(dir, "archive", "thumbs", a.Name+".jpg") {
		t.Errorf("file path = %s", lib.File(a.Name, true))
	}
	// The archive survives a restart.
	again, _ := Open(dir)
	if p, err := again.Get(a.Name); err != nil || !p.Archived {
		t.Fatalf("after reopening: %+v, %v", p, err)
	}
	if n, _ := again.SetArchived([]string{a.Name}, false); n != 1 {
		t.Error("restore failed")
	}
	if p, _ := again.Get(a.Name); p.Archived {
		t.Error("still archived")
	}
	if _, err := os.Stat(filepath.Join(dir, a.Name+".jpg")); err != nil {
		t.Error("restored photo not back in the library")
	}
	if n := again.SetFavMany([]string{a.Name, b.Name}, true); n != 2 {
		t.Errorf("favourited %d", n)
	}
	if n := again.RemoveMany([]string{a.Name, b.Name}); n != 2 {
		t.Errorf("removed %d", n)
	}
	if list, _ := again.List(); len(list) != 0 {
		t.Errorf("left: %v", list)
	}
}

// RemoveIf judges each photo under the lock: one that no longer qualifies
// (here: marked a favourite) stays, with its files.
func TestRemoveIfKeepsWhatNoLongerQualifies(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"20261001-100000", "20261001-101000"} {
		os.WriteFile(filepath.Join(dir, n+".jpg"), []byte("jpeg"), 0o644)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	lib.SetFav("20261001-101000", true)
	n := lib.RemoveIf([]string{"20261001-100000", "20261001-101000", "20261001-999999"}, func(p Photo) bool { return !p.Fav })
	if n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "20261001-100000.jpg")); !os.IsNotExist(err) {
		t.Error("the removed photo's file is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "20261001-101000.jpg")); err != nil {
		t.Error("the favourite was removed")
	}
}
