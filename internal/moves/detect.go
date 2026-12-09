// Package moves finds the moments when something in a timelapse's scene was
// moved (a pot, the camera, a plant) and keeps the owner's say over them
// (see markers.go). detect.go is the detector, a port of the approved prototype; it
// compares small normalised pictures of photos and knows nothing of files or
// HTTP. markers.go keeps the markers, runner.go runs the detector on a
// library.
//
// Only camera moves are flagged: a pot turned or a plant that
// moves changes the subject in the lower part of the picture, while the
// background at the top stays; a camera move changes the top as much as the
// bottom (see cameraMoved).
//
// A move is a lasting break in the stillness: the pictures before it agree
// with each other, the pictures after it agree with each other, and the two
// sides differ by much more than such neighbouring sides usually do. Every
// threshold is relative to the camera's own statistics (its median jump and
// the spread around it), none is a number tuned to one camera.
package moves

import (
	"fmt"
	"math"
	"sort"
)

// The method's constants. All are unit free.
const (
	K          = 3    // photos on each side of a candidate (median-ed); the stillness must last K photos
	minSide    = 2    // photos needed on each side (end of data, next to a gap)
	gapFactor  = 3.0  // a time gap above 3x the median interval starts a new run (night, outage)
	zMove      = 5.0  // robust z of the jump needed for a move
	refine     = 0.5  // a photo belongs to the new side when within half the jump of its median
	persist    = 2.0  // the jump must be 2x the spread inside each side: the sides agree with themselves
	peerRatio  = 2.0  // gap crossings are comparable when their durations are within a factor of 2
	minPeers   = 4    // peers needed for a gap baseline
	returnFrac = 0.5  // a change that is gone again K photos later (a hand, a blip) is no move
	madFloor   = 0.2  // the spread (MAD) is never below 20% of the median
	nmsRadius  = K    // only the strongest candidate within +-K photos is kept
	camRatio   = 0.85 // a camera move: the top band changes at least 0.85x as much as the bottom band
	swayR      = 5    // a camera that only sags moves the picture up or down by at most 5 small-picture pixels (8%)
	swayX      = 1    // ... and sideways by at most 1 pixel (a camera turned by hand pans sideways)
	reframe    = 1.0  // a camera move: the frame still differs by this RMS after the best sway shift

	// MinPhotos is the fewest photos of one profile worth judging.
	MinPhotos = 3 * K
)

// Frame is one photo of the series to judge.
type Frame struct {
	Name    string
	Taken   int64
	Profile string
}

// Hit is a flagged move: the first photo of the new arrangement and how far
// above the profile's usual jump it is (robust z).
type Hit struct {
	Name  string
	Score float64
}

// row is what the detector remembers about one photo, as the first photo of
// the "after" side of a candidate. It is what the cache on disk holds.
type row struct {
	J        float32 // distance between the medians of the K photos before and the K from here
	Persist  bool    // J is at least persist x the spread inside each side
	Gap      bool    // the candidate crosses a time gap
	Dt       int64   // seconds since the previous photo of the profile (gap crossings)
	Back     bool    // the change was undone in the photos after (so: not a move)
	HaveJ    bool
	HaveBack bool
	Decided  bool
	Hit      string // the first photo of the new arrangement, when flagged
	Score    float32
}

// Detector judges the photos of a series. Features are the photos' normalised
// small pictures, read by Load (LoadThumb in the program). It keeps a row per
// photo, so a series that grows is judged by its new end only; a Detector is
// used from one goroutine.
type Detector struct {
	Load func(name string) ([]float64, error)
	// Checkpoint, when set, is called every so many new rows during a long
	// pass, so that the caller can save the rows as it goes.
	Checkpoint func()
	// Abort, when set, is asked after a photo can't be read: true stops the
	// run (the program is stopping) instead of leaving the photo out.
	Abort func() bool

	rows  map[string]*row
	imgs  map[string][]float64
	order []string // imgs in load order, oldest first
	dirty bool     // rows changed since the last Saved
}

// New returns a detector with no memory.
func New(load func(name string) ([]float64, error)) *Detector {
	return &Detector{Load: load, rows: map[string]*row{}, imgs: map[string][]float64{}}
}

const imgKeep = 32 // pictures kept in memory: a window slides over the series, each is read once

func (d *Detector) img(name string) ([]float64, error) {
	if v, ok := d.imgs[name]; ok {
		return v, nil
	}
	v, err := d.Load(name)
	if err != nil {
		return nil, &badFrame{name, err}
	}
	if len(d.order) >= imgKeep {
		delete(d.imgs, d.order[0])
		d.order = d.order[1:]
	}
	d.imgs[name] = v
	d.order = append(d.order, name)
	return v, nil
}

// badFrame is a photo whose picture can't be read.
type badFrame struct {
	name string
	err  error
}

func (e *badFrame) Error() string { return fmt.Sprintf("%s: %v", e.name, e.err) }
func (e *badFrame) Unwrap() error { return e.err }

// Run judges every photo of frames that can be judged, per profile. A photo
// can be judged once K+1 photos of its profile follow it (or the data is
// final: no more photos will come; the prototype's whole-data run). Frames
// are in any order. Photos whose picture can't be read are left out and
// returned: they are the caller's to warn about.
func (d *Detector) Run(frames []Frame, final bool) (unreadable []string) {
	byProfile := map[string][]Frame{}
	for _, f := range frames {
		byProfile[f.Profile] = append(byProfile[f.Profile], f)
	}
	profiles := make([]string, 0, len(byProfile))
	for p := range byProfile {
		profiles = append(profiles, p)
	}
	sort.Strings(profiles)
	for _, p := range profiles {
		fr := byProfile[p]
		sort.Slice(fr, func(i, j int) bool {
			if fr[i].Taken != fr[j].Taken {
				return fr[i].Taken < fr[j].Taken
			}
			return fr[i].Name < fr[j].Name
		})
		for len(fr) >= MinPhotos {
			bad := d.runProfile(fr, final)
			if bad == "" {
				break
			}
			if d.Abort != nil && d.Abort() {
				return unreadable
			}
			unreadable = append(unreadable, bad)
			kept := fr[:0:0]
			for _, f := range fr {
				if f.Name != bad {
					kept = append(kept, f)
				}
			}
			fr = kept
		}
	}
	return unreadable
}

// Hits are the moves flagged so far, by the first photo of the new
// arrangement (the strongest, if two judgements name the same photo).
func (d *Detector) Hits() []Hit {
	best := map[string]float64{}
	for _, r := range d.rows {
		if r.Decided && r.Hit != "" && float64(r.Score) > best[r.Hit] {
			best[r.Hit] = float64(r.Score)
		}
	}
	hits := make([]Hit, 0, len(best))
	for n, s := range best {
		hits = append(hits, Hit{n, s})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Name < hits[j].Name })
	return hits
}

// window is the photos around candidate i: positions in the profile's
// series, the K before it (or fewer), the K from it on, and whether the
// candidate is the first photo after a time gap.
type window struct {
	bef, aft []int
	gap      bool
}

type series struct {
	fr     []Frame
	runs   [][2]int // [lo, hi) of each run
	runOf  []int
	closed func(r int) bool
}

func newSeries(fr []Frame, final bool) *series {
	s := &series{fr: fr, runOf: make([]int, len(fr))}
	dts := make([]float64, 0, len(fr))
	for i := 1; i < len(fr); i++ {
		dts = append(dts, float64(fr[i].Taken-fr[i-1].Taken))
	}
	step := 600.0
	if len(dts) > 0 {
		step = median(dts)
	}
	lo := 0
	for i := 1; i <= len(fr); i++ {
		if i == len(fr) || float64(fr[i].Taken-fr[i-1].Taken) > gapFactor*step {
			s.runs = append(s.runs, [2]int{lo, i})
			for j := lo; j < i; j++ {
				s.runOf[j] = len(s.runs) - 1
			}
			lo = i
		}
	}
	// A run followed by another is over; the last one is open (more photos
	// may come) unless the data is final.
	s.closed = func(r int) bool { return final || r < len(s.runs)-1 }
	return s
}

func (s *series) window(i int) (window, bool) {
	r := s.runOf[i]
	lo, hi := s.runs[r][0], s.runs[r][1]
	var w window
	for k := i; k < min(i+K, hi); k++ {
		w.aft = append(w.aft, k)
	}
	if i == lo {
		if r == 0 {
			return w, false
		}
		prev := s.runs[r-1]
		for k := max(prev[0], prev[1]-K); k < prev[1]; k++ {
			w.bef = append(w.bef, k)
		}
		w.gap = true
	} else {
		for k := max(lo, i-K); k < i; k++ {
			w.bef = append(w.bef, k)
		}
	}
	return w, len(w.bef) >= minSide && len(w.aft) >= minSide
}

// jReady: the window's "after" side is complete, or can't planting any more.
func (s *series) jReady(i int) bool {
	r := s.runOf[i]
	return s.closed(r) || i+K <= s.runs[r][1]
}

// extOf is the photos after the "after" side, K at most, still in the run.
func (s *series) extOf(i int) []int {
	hi := s.runs[s.runOf[i]][1]
	var ext []int
	for k := i + K; k < min(i+2*K, hi); k++ {
		ext = append(ext, k)
	}
	return ext
}

func (s *series) backReady(i int) bool {
	r := s.runOf[i]
	return s.closed(r) || i+2*K <= s.runs[r][1]
}

func (d *Detector) row(name string) *row {
	r := d.rows[name]
	if r == nil {
		r = &row{}
		d.rows[name] = r
	}
	return r
}

func (d *Detector) medianOf(fr []Frame, ids []int) ([]float64, error) {
	imgs := make([][]float64, len(ids))
	for k, id := range ids {
		v, err := d.img(fr[id].Name)
		if err != nil {
			return nil, err
		}
		imgs[k] = v
	}
	return medianImage(imgs), nil
}

// runProfile judges one profile's photos; it returns the name of a photo it
// could not read (and stops), or "".
func (d *Detector) runProfile(fr []Frame, final bool) (bad string) {
	defer func() {
		if r := recover(); r != nil {
			bf, ok := r.(*badFrame)
			if !ok {
				panic(r)
			}
			bad = bf.name
		}
	}()
	s := newSeries(fr, final)
	n := len(fr)
	fresh := 0
	// Measure: J and the return check, in order, so the pictures read for one
	// candidate serve the next ones.
	for i := 0; i < n; i++ {
		w, ok := s.window(i)
		if !ok {
			continue
		}
		r := d.row(fr[i].Name)
		if r.HaveJ && (r.HaveBack || !s.backReady(i)) {
			continue
		}
		if !r.HaveJ && !s.jReady(i) {
			continue
		}
		A := must(d.medianOf(fr, w.bef))
		B := must(d.medianOf(fr, w.aft))
		if !r.HaveJ {
			j := dist(A, B)
			spread := math.Max(medianDists(d, fr, A, w.bef), medianDists(d, fr, B, w.aft))
			r.J, r.Persist, r.Gap, r.HaveJ = float32(j), j >= persist*spread, w.gap, true
			if w.gap {
				r.Dt = fr[i].Taken - fr[i-1].Taken
			}
			d.dirty = true
			if fresh++; d.Checkpoint != nil && fresh%200 == 0 {
				d.Checkpoint()
			}
		}
		if !r.HaveBack && s.backReady(i) {
			r.Back = false
			if ext := s.extOf(i); len(ext) >= minSide {
				E := must(d.medianOf(fr, ext))
				r.Back = dist(E, B) > returnFrac*dist(E, A)
			}
			r.HaveBack, d.dirty = true, true
		}
	}
	d.decide(s)
	return ""
}

// must unwraps a picture read, passing a failure up as a panic that
// runProfile turns back into its result (the arithmetic above is full of reads).
func must(v []float64, err error) []float64 {
	if err != nil {
		panic(err)
	}
	return v
}

func medianDists(d *Detector, fr []Frame, centre []float64, ids []int) float64 {
	ds := make([]float64, len(ids))
	for k, id := range ids {
		ds[k] = dist(centre, must(d.img(fr[id].Name)))
	}
	return median(ds)
}

// decide flags the candidates that can be judged and haven't been.
func (d *Detector) decide(s *series) {
	fr := s.fr
	n := len(fr)
	// The profile's baseline: every ordinary jump, and the gap crossings with
	// their durations.
	var inn []float64
	type crossing struct {
		i  int
		j  float64
		dt int64
	}
	var gaps []crossing
	for i := 0; i < n; i++ {
		r := d.rows[fr[i].Name]
		if r == nil || !r.HaveJ {
			continue
		}
		if r.Gap {
			gaps = append(gaps, crossing{i, float64(r.J), r.Dt})
		} else {
			inn = append(inn, float64(r.J))
		}
	}
	if len(inn) == 0 {
		return
	}
	innMed, innMAD := medMAD(inn)
	z := func(i int) float64 {
		r := d.rows[fr[i].Name]
		j := float64(r.J)
		if r.Gap {
			var ref []float64
			for _, g := range gaps {
				if ratio := float64(g.dt) / float64(r.Dt); g.i != i && ratio >= 1/peerRatio && ratio <= peerRatio {
					ref = append(ref, g.j)
				}
			}
			// The candidate itself is not among its peers.
			if len(ref) >= minPeers {
				return robustZ(j, ref)
			}
		}
		return (j - innMed) / (1.4826 * math.Max(innMAD, madFloor*innMed))
	}
	has := func(i int) bool {
		r := d.rows[fr[i].Name]
		return r != nil && r.HaveJ
	}
	for i := 0; i < n; i++ {
		r := d.rows[fr[i].Name]
		if r == nil || r.Decided || !r.HaveJ || !r.HaveBack {
			continue
		}
		// Every neighbour that has a window must be measured, or the
		// strongest-in-its-neighbourhood test would be made too early.
		ready := true
		for j := max(0, i-nmsRadius); j <= min(n-1, i+nmsRadius); j++ {
			if _, ok := s.window(j); ok && !has(j) {
				ready = false
			}
		}
		if !ready {
			continue
		}
		r.Decided, d.dirty = true, true
		zi := z(i)
		if zi < zMove || !r.Persist || r.Back {
			continue
		}
		strongest := true
		for j := max(0, i-nmsRadius); j <= min(n-1, i+nmsRadius); j++ {
			if has(j) && z(j) > zi {
				strongest = false
			}
		}
		if !strongest {
			continue
		}
		w, _ := s.window(i)
		B := must(d.medianOf(fr, w.aft))
		// The move is at the first photo that really looks like the new
		// arrangement; those before it (a hand, the camera being moved) are
		// in between.
		a := w.aft[0]
		for _, k := range w.aft {
			if dist(must(d.img(fr[k].Name)), B) < refine*float64(r.J) {
				a = k
				break
			}
		}
		// The camera test compares the settled sides: the photos before and
		// those from the first one of the new arrangement on (a hand in the
		// picture would make any change look like a camera move).
		var settled []int
		for k := a; k < min(a+K, s.runs[s.runOf[i]][1]); k++ {
			settled = append(settled, k)
		}
		if !cameraMoved(must(d.medianOf(fr, w.bef)), must(d.medianOf(fr, settled))) {
			continue
		}
		r.Hit, r.Score = fr[a].Name, float32(zi)
	}
}

// cameraMoved tells a camera move from a change of the subject. The subject
// (a pot, a plant) fills the lower part of the picture; the top is the
// background. A turned pot nudges the camera a little too, so the whole
// picture changes some; but only when the camera itself was moved does the
// top quarter change about as much as the bottom quarter. On the trial's
// photos: camera moves about 0.9 to 1.1, pot turns 0.25 to 0.69.
//
// A camera that only sags (its mount settles a few pixels up or down) is no
// move either: its frame (the top band and the side strips of the upper
// half, where the background is; pots reach the lower sides) lines up again once
// shifted up or down by a few pixels. A camera turned by hand pans sideways
// too, so a sideways shift stays a move. Frame difference after the shift,
// on recorded timelapse photos: sags and pot
// moves up to 0.94, camera moves 1.07 and up.
func cameraMoved(a, b []float64) bool {
	band := SmallH / 4
	top := bandDist(a, b, 0, band)
	bottom := bandDist(a, b, SmallH-band, SmallH)
	return top >= camRatio*bottom && alignedFrameDist(a, b) >= reframe
}

// alignedFrameDist is the RMS difference of the pictures' frames (top band
// and the side strips of the upper half, inside a margin of swayR) after
// shifting b by the best of every shift up to swayR pixels up or down and
// swayX sideways.
func alignedFrameDist(a, b []float64) float64 {
	const m = swayR
	sideW := SmallW / 5
	best := math.Inf(1)
	for dy := -swayR; dy <= swayR; dy++ {
		for dx := -swayX; dx <= swayX; dx++ {
			s, n := 0.0, 0
			for y := m; y < SmallH/2; y++ {
				for x := m; x < SmallW-m; x++ {
					if y >= SmallH/4+m && x >= sideW+m && x < SmallW-sideW-m {
						continue // the middle: the subject
					}
					e := a[y*SmallW+x] - b[(y+dy)*SmallW+x+dx]
					s += e * e
					n++
				}
			}
			best = math.Min(best, s/float64(n))
		}
	}
	return math.Sqrt(best)
}

// bandDist is the RMS difference of two pictures over rows [y0, y1).
func bandDist(a, b []float64, y0, y1 int) float64 {
	return dist(a[y0*SmallW:y1*SmallW], b[y0*SmallW:y1*SmallW])
}

// dist is the RMS difference of two normalised pictures.
func dist(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		d := a[i] - b[i]
		s += d * d
	}
	return math.Sqrt(s / float64(len(a)))
}

// medianImage is the median of the pictures at every pixel.
func medianImage(imgs [][]float64) []float64 {
	if len(imgs) == 1 {
		return imgs[0]
	}
	out := make([]float64, len(imgs[0]))
	col := make([]float64, len(imgs))
	for p := range out {
		for k, im := range imgs {
			col[k] = im[p]
		}
		out[p] = median(col)
	}
	return out
}

// median of v (v is reordered).
func median(v []float64) float64 {
	sort.Float64s(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// medMAD is the median and the median absolute deviation (v is copied).
func medMAD(v []float64) (m, mad float64) {
	c := append([]float64(nil), v...)
	m = median(c)
	for i, x := range v {
		c[i] = math.Abs(x - m)
	}
	return m, median(c)
}

// robustZ is x against a reference sample's median and MAD (never below
// madFloor of the median).
func robustZ(x float64, ref []float64) float64 {
	m, mad := medMAD(ref)
	return (x - m) / (1.4826 * math.Max(mad, madFloor*m))
}
