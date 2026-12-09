package photos

import "sort"

// FocusTrend is the drift check: the sharpness of the last timelapse photos
// at the focus spot, and whether the latest ones dropped well below the
// recent normal (the camera was bumped or sagged, or focus changed).
type FocusTrend struct {
	Values   []float64 `json:"values"`   // oldest first
	Baseline float64   `json:"baseline"` // median of the frames before the last two
	Dropped  bool      `json:"dropped"`
	DropPct  float64   `json:"dropPct"`
	Since    int64     `json:"since"` // time of the first low frame
}

const (
	trendFrames     = 48
	dropThreshold   = 0.7 // latest below 70% of the baseline...
	dropConsecutive = 2   // ...for this many frames in a row
)

// sameProfileAsLatest keeps the photos taken with the latest photo's profile:
// day and night photos look nothing alike, so they're never compared.
func sameProfileAsLatest(list []Photo) []Photo {
	if len(list) == 0 {
		return list
	}
	last := profileOf(list[len(list)-1])
	out := list[:0:0]
	for _, p := range list {
		if profileOf(p) == last {
			out = append(out, p)
		}
	}
	return out
}

// profileOf treats photos from before profiles as the "default" profile's.
func profileOf(p Photo) string {
	if p.Profile == "" {
		return "default"
	}
	return p.Profile
}

func (l *Library) FocusTrend() FocusTrend {
	list := sameProfileAsLatest(l.timelapse(func(p *Photo) bool { return p.Sharpness > 0 }))
	if len(list) > trendFrames {
		list = list[len(list)-trendFrames:]
	}
	t := FocusTrend{Values: make([]float64, len(list))}
	for i, p := range list {
		t.Values[i] = p.Sharpness
	}
	if len(list) < dropConsecutive+4 {
		return t // not enough history to judge
	}
	prev := append([]float64(nil), t.Values[:len(t.Values)-dropConsecutive]...)
	if len(prev) > 12 {
		prev = prev[len(prev)-12:]
	}
	sort.Float64s(prev)
	t.Baseline = prev[len(prev)/2]
	t.Dropped = true
	for _, p := range list[len(list)-dropConsecutive:] {
		t.Dropped = t.Dropped && p.Sharpness < t.Baseline*dropThreshold
	}
	if t.Dropped {
		last := list[len(list)-1].Sharpness
		t.DropPct = (1 - last/t.Baseline) * 100
		t.Since = list[len(list)-dropConsecutive].Taken
	}
	return t
}

// ExposureTrend is the exposure check: the brightness of the last timelapse
// photos, and whether the latest ones jumped well away from the recent normal
// (e.g. an exposure setting changed, or the light did).
type ExposureTrend struct {
	Values    []float64 `json:"values"`   // mean luma 0-255, oldest first
	Baseline  float64   `json:"baseline"` // median of the frames before the last two
	Changed   bool      `json:"changed"`
	ChangePct float64   `json:"changePct"` // + brighter, - darker
	Since     int64     `json:"since"`     // time of the first changed frame
	LastGood  int64     `json:"lastGood"`  // time of the last frame before it
}

const exposureThreshold = 0.25 // latest more than 25% brighter or darker than the baseline

func (l *Library) ExposureTrend() ExposureTrend {
	list := sameProfileAsLatest(l.timelapse(func(p *Photo) bool { return p.Brightness > 0 }))
	if len(list) > trendFrames {
		list = list[len(list)-trendFrames:]
	}
	t := ExposureTrend{Values: make([]float64, len(list))}
	for i, p := range list {
		t.Values[i] = p.Brightness
	}
	if len(list) < dropConsecutive+4 {
		return t // not enough history to judge
	}
	prev := append([]float64(nil), t.Values[:len(t.Values)-dropConsecutive]...)
	if len(prev) > 12 {
		prev = prev[len(prev)-12:]
	}
	sort.Float64s(prev)
	t.Baseline = prev[len(prev)/2]
	brighter, darker := true, true
	for _, p := range list[len(list)-dropConsecutive:] {
		r := p.Brightness / t.Baseline
		brighter = brighter && r > 1+exposureThreshold
		darker = darker && r < 1-exposureThreshold
	}
	if t.Changed = brighter || darker; t.Changed {
		t.ChangePct = (list[len(list)-1].Brightness/t.Baseline - 1) * 100
		// Walk back to the first frame of the jump.
		first := len(list) - dropConsecutive
		for first > 0 {
			r := list[first-1].Brightness / t.Baseline
			if (brighter && r > 1+exposureThreshold) || (darker && r < 1-exposureThreshold) {
				first--
			} else {
				break
			}
		}
		t.Since = list[first].Taken
		if first > 0 {
			t.LastGood = list[first-1].Taken
		}
	}
	return t
}
