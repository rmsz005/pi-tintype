package moves

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"reflect"
	"testing"
)

// A synthetic camera: a scene of soft blobs and some texture, seen with a
// little noise. Pictures are SmallW x SmallH grey values, normalised the way
// the program does it.
type scene struct {
	base []float64
	rng  *rand.Rand
}

func newScene(seed int64) *scene {
	rng := rand.New(rand.NewSource(seed))
	base := make([]float64, SmallW*SmallH)
	type blob struct{ x, y, r, a float64 }
	var blobs []blob
	for i := 0; i < 14; i++ {
		blobs = append(blobs, blob{rng.Float64() * SmallW, rng.Float64() * SmallH, 3 + rng.Float64()*9, (rng.Float64() - 0.5) * 120})
	}
	for y := 0; y < SmallH; y++ {
		for x := 0; x < SmallW; x++ {
			v := 110.0 + 6*math.Sin(float64(x)*0.9)*math.Cos(float64(y)*1.3)
			for _, b := range blobs {
				d2 := (float64(x)-b.x)*(float64(x)-b.x) + (float64(y)-b.y)*(float64(y)-b.y)
				v += b.a * math.Exp(-d2/(2*b.r*b.r))
			}
			base[y*SmallW+x] = v
		}
	}
	return &scene{base, rng}
}

// reaimed is the scene after the camera was aimed elsewhere: half a picture
// to the side and down (a shift of a few pixels is a sagging mount, no move).
func (s *scene) reaimed() *scene {
	base := make([]float64, len(s.base))
	for y := 0; y < SmallH; y++ {
		for x := 0; x < SmallW; x++ {
			base[y*SmallW+x] = s.base[((y+SmallH/2)%SmallH)*SmallW+(x+SmallW/2)%SmallW]
		}
	}
	return &scene{base, s.rng}
}

// pixels is the scene as one photo sees it: shifted right by dx pixels,
// scaled by gain with an offset, plus noise.
func (s *scene) pixels(dx int, gain, offset float64) []uint8 {
	pix := make([]uint8, len(s.base))
	for y := 0; y < SmallH; y++ {
		for x := 0; x < SmallW; x++ {
			v := s.base[y*SmallW+((x-dx)%SmallW+SmallW)%SmallW]*gain + offset + s.rng.NormFloat64()*0.6
			pix[y*SmallW+x] = uint8(math.Min(255, math.Max(0, math.Round(v))))
		}
	}
	return pix
}

func (s *scene) shot(dx int, gain, offset float64) []float64 {
	return Normalise(s.pixels(dx, gain, offset), SmallW, SmallH)
}

// timeline makes n frames ten minutes apart whose pictures come from pic(i).
func timeline(n int, profile string, from int, pic func(i int) []float64) ([]Frame, map[string][]float64) {
	frames, imgs := []Frame{}, map[string][]float64{}
	for i := 0; i < n; i++ {
		f := Frame{Name: fmt.Sprintf("20261001-%06d", from+i), Taken: 1790000000 + int64(from+i)*600, Profile: profile}
		frames = append(frames, f)
		imgs[f.Name] = pic(i)
	}
	return frames, imgs
}

func detector(imgs map[string][]float64) *Detector {
	return New(func(name string) ([]float64, error) {
		if v, ok := imgs[name]; ok {
			return v, nil
		}
		return nil, fmt.Errorf("no picture %s", name)
	})
}

func hitNames(d *Detector) []string {
	var names []string
	for _, h := range d.Hits() {
		names = append(names, h.Name)
	}
	return names
}

func TestAShiftThatStaysIsAMove(t *testing.T) {
	sc := newScene(1)
	moved := sc.reaimed()
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		if i < 30 {
			return sc.shot(0, 1, 0)
		}
		return moved.shot(0, 1, 0) // the camera was aimed elsewhere
	})
	d := detector(imgs)
	if bad := d.Run(frames, true); len(bad) > 0 {
		t.Fatal(bad)
	}
	if got := hitNames(d); !reflect.DeepEqual(got, []string{frames[30].Name}) {
		t.Fatalf("flagged %v, want just %s", got, frames[30].Name)
	}
	if h := d.Hits()[0]; h.Score < zMove {
		t.Errorf("score %.1f below the threshold", h.Score)
	}
}

func TestASubjectThatMovesIsNoMove(t *testing.T) {
	sc := newScene(1)
	turned := newScene(9)
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		pix := sc.pixels(0, 1, 0)
		if i >= 30 { // the pot was turned: the lower half changes, the background stays
			for k, v := range turned.pixels(0, 1, 0)[SmallW*SmallH/2:] {
				pix[SmallW*SmallH/2+k] = v
			}
		}
		return Normalise(pix, SmallW, SmallH)
	})
	d := detector(imgs)
	d.Run(frames, true)
	if got := hitNames(d); len(got) != 0 {
		t.Fatalf("a turned pot flagged %v", got)
	}
	// It is a strong, lasting change all the same: only the camera test drops it.
	if r := d.rows[frames[30].Name]; r == nil || !r.Persist || r.Back {
		t.Fatalf("the change at %s was not measured as lasting: %+v", frames[30].Name, r)
	}
}

func TestACameraThatSagsIsNoMove(t *testing.T) {
	sc := newScene(1)
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		pix := sc.pixels(0, 1, 0)
		if i >= 30 { // the mount settled: the whole picture is 3 pixels lower
			sagged := make([]uint8, len(pix))
			for y := 0; y < SmallH; y++ {
				copy(sagged[y*SmallW:(y+1)*SmallW], pix[((y-3+SmallH)%SmallH)*SmallW:])
			}
			pix = sagged
		}
		return Normalise(pix, SmallW, SmallH)
	})
	d := detector(imgs)
	d.Run(frames, true)
	if got := hitNames(d); len(got) != 0 {
		t.Fatalf("a sagging camera flagged %v", got)
	}
	if r := d.rows[frames[30].Name]; r == nil || !r.Persist || r.Back {
		t.Fatalf("the change at %s was not measured as lasting: %+v", frames[30].Name, r)
	}
}

func TestADisturbanceOfOneOrTwoPhotosIsNoMove(t *testing.T) {
	for _, length := range []int{1, 2} { // longer ones are a move and its undoing
		sc := newScene(2)
		other := newScene(3)
		frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
			if i >= 30 && i < 30+length {
				return other.shot(0, 1, 0) // a hand in front, a passer-by
			}
			return sc.shot(0, 1, 0)
		})
		d := detector(imgs)
		d.Run(frames, true)
		if got := hitNames(d); len(got) != 0 {
			t.Errorf("a disturbance of %d photos flagged %v", length, got)
		}
	}
}

func TestBrightnessChangeIsNoMove(t *testing.T) {
	sc := newScene(4)
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		if i < 30 {
			return sc.shot(0, 1, 0)
		}
		return sc.shot(0, 0.7, 25) // the light changed, nothing moved
	})
	d := detector(imgs)
	d.Run(frames, true)
	if got := hitNames(d); len(got) != 0 {
		t.Errorf("a brightness change flagged %v", got)
	}
}

// Day and night photos look nothing alike and are never compared; each
// profile is judged on its own, runs apart.
func TestProfileSwitchIsNoMove(t *testing.T) {
	day, night := newScene(5), newScene(6)
	var frames []Frame
	imgs := map[string][]float64{}
	add := func(fs []Frame, im map[string][]float64) {
		frames = append(frames, fs...)
		for k, v := range im {
			imgs[k] = v
		}
	}
	for block := 0; block < 4; block++ { // day, night, day, night: 30 photos each
		sc, p := day, "day"
		if block%2 == 1 {
			sc, p = night, "night"
		}
		add(timeline(30, p, block*30, func(int) []float64 { return sc.shot(0, 1, 0) }))
	}
	d := detector(imgs)
	d.Run(frames, true)
	if got := hitNames(d); len(got) != 0 {
		t.Errorf("a switch of profile flagged %v", got)
	}
}

func TestTooFewPhotosIsNoMove(t *testing.T) {
	sc := newScene(7)
	frames, imgs := timeline(MinPhotos-1, "default", 0, func(i int) []float64 {
		return sc.shot(map[bool]int{true: 0, false: 6}[i < 4], 1, 0)
	})
	d := detector(imgs)
	if d.Run(frames, true); len(hitNames(d)) != 0 {
		t.Errorf("flagged %v with %d photos", hitNames(d), len(frames))
	}
}

// A gap (the night, an outage) is where the scene may have changed: a
// crossing is judged against the other crossings, and flagged only when it
// stands out from them.
func TestGapCrossingsAreJudgedAgainstEachOther(t *testing.T) {
	sc := newScene(8)
	moved := sc.reaimed()
	build := func(movedRun int) ([]Frame, map[string][]float64) {
		var frames []Frame
		imgs := map[string][]float64{}
		for run := 0; run < 7; run++ {
			start := run * 40 // 20 photos, then 20 slots of nothing
			view := sc
			if run >= movedRun {
				view = moved
			}
			fs, im := timeline(20, "default", start, func(int) []float64 { return view.shot(0, 1, 0) })
			frames = append(frames, fs...)
			for k, v := range im {
				imgs[k] = v
			}
		}
		return frames, imgs
	}
	frames, imgs := build(99)
	d := detector(imgs)
	d.Run(frames, true)
	if got := hitNames(d); len(got) != 0 {
		t.Errorf("unchanged crossings flagged %v", got)
	}
	frames, imgs = build(5)
	d = detector(imgs)
	d.Run(frames, true)
	if got, want := hitNames(d), []string{frames[5*20].Name}; !reflect.DeepEqual(got, want) {
		t.Errorf("a move across a gap: flagged %v, want %v", got, want)
	}
}

// A photo is judged once K+2 have come after it; fewer and the move is not
// known yet (RFD 0015: about an hour late at ten minutes a photo).
func TestAMoveIsKnownAFewPhotosLate(t *testing.T) {
	sc := newScene(9)
	moved := sc.reaimed()
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		if i < 30 {
			return sc.shot(0, 1, 0)
		}
		return moved.shot(0, 1, 0)
	})
	d := detector(imgs)
	known := -1
	for n := MinPhotos; n <= len(frames); n++ {
		d.Run(frames[:n], false)
		if len(hitNames(d)) > 0 {
			known = n
			break
		}
	}
	if want := 30 + 2*K; known != want {
		t.Fatalf("known with %d photos, want %d (the move is photo 30)", known, want)
	}
	if got := hitNames(d); !reflect.DeepEqual(got, []string{frames[30].Name}) {
		t.Errorf("flagged %v", got)
	}
}

// Growing the series a photo at a time reads each picture once, and gives
// what judging it all at once gives.
func TestIncrementalRunsReadEachPictureOnce(t *testing.T) {
	sc := newScene(10)
	moved := sc.reaimed()
	frames, imgs := timeline(80, "default", 0, func(i int) []float64 {
		if i < 40 {
			return sc.shot(0, 1, 0)
		}
		return moved.shot(0, 1, 0)
	})
	reads := map[string]int{}
	d := New(func(name string) ([]float64, error) { reads[name]++; return imgs[name], nil })
	for n := MinPhotos; n <= len(frames); n++ {
		d.Run(frames[:n], false)
	}
	for name, n := range reads {
		if n > 2 { // the refinement of a move may read a few again
			t.Errorf("%s read %d times", name, n)
		}
	}
	if got := hitNames(d); !reflect.DeepEqual(got, []string{frames[40].Name}) {
		t.Errorf("flagged %v", got)
	}
}

// What was judged is remembered across a restart in the cache, and the
// pictures needn't be read again.
func TestCacheSurvivesARestart(t *testing.T) {
	sc := newScene(11)
	moved := sc.reaimed()
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		if i < 30 {
			return sc.shot(0, 1, 0)
		}
		return moved.shot(0, 1, 0)
	})
	d := detector(imgs)
	d.Run(frames, false)
	path := t.TempDir() + "/moves-cache.json"
	if err := d.Save(path); err != nil {
		t.Fatal(err)
	}
	if d.Dirty() {
		t.Error("dirty after saving")
	}
	reads := 0
	d2 := New(func(name string) ([]float64, error) { reads++; return imgs[name], nil })
	if err := d2.LoadCache(path); err != nil {
		t.Fatal(err)
	}
	d2.Run(frames, false)
	if reads != 0 {
		t.Errorf("%d pictures read again after a restart", reads)
	}
	if !reflect.DeepEqual(d2.Hits(), d.Hits()) || len(d2.Hits()) != 1 {
		t.Errorf("hits %v, want %v", d2.Hits(), d.Hits())
	}
	// A broken cache is an error to report, not a crash; the photos are judged again.
	d3 := New(func(name string) ([]float64, error) { return imgs[name], nil })
	if err := writeFile(path, "{nope"); err != nil {
		t.Fatal(err)
	}
	if err := d3.LoadCache(path); err == nil {
		t.Error("a broken cache loaded")
	}
	d3.Run(frames, false)
	if !reflect.DeepEqual(d3.Hits(), d.Hits()) {
		t.Errorf("judged again: %v, want %v", d3.Hits(), d.Hits())
	}
}

func TestAPhotoThatCantBeReadIsLeftOut(t *testing.T) {
	sc := newScene(12)
	moved := sc.reaimed()
	frames, imgs := timeline(60, "default", 0, func(i int) []float64 {
		if i < 30 {
			return sc.shot(0, 1, 0)
		}
		return moved.shot(0, 1, 0)
	})
	delete(imgs, frames[10].Name)
	d := detector(imgs)
	bad := d.Run(frames, true)
	if !reflect.DeepEqual(bad, []string{frames[10].Name}) {
		t.Fatalf("unreadable = %v", bad)
	}
	if got := hitNames(d); !reflect.DeepEqual(got, []string{frames[30].Name}) {
		t.Errorf("flagged %v", got)
	}
}

func TestNormaliseIgnoresGainAndOffset(t *testing.T) {
	sc := newScene(13)
	a, b := sc.shot(0, 1, 0), sc.shot(0, 0.6, 40)
	if d := dist(a, b); d > 0.5 {
		t.Errorf("the same scene at another exposure is %.2f apart", d)
	}
	if d := dist(a, sc.shot(6, 1, 0)); d < 0.8 {
		t.Errorf("a shifted scene is only %.2f apart", d)
	}
	if m := mean(a); math.Abs(m) > 1e-9 {
		t.Errorf("mean %v", m)
	}
}

func mean(v []float64) float64 { m, _ := meanStd(v); return m }

func writeFile(path, s string) error { return os.WriteFile(path, []byte(s), 0o644) }
