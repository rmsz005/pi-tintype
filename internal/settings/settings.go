// Package settings is the configuration model: one JSON file is the single
// source of truth. Every change is validated and saved at once, then
// announced to subscribers, which apply it. Camera settings live in named
// profiles; a daily schedule of periods says which profile is in force and
// when interval photos are taken (schedule.go).
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Settings struct {
	Framing Framing `json:"framing"`
	Focus   Focus   `json:"focus"`
	Live    Live    `json:"live"`
	// Named camera profiles ("day", "night IR", ...) and the daily schedule of
	// periods that use them.
	Profiles       map[string]Profile `json:"profiles"`
	DefaultProfile string             `json:"defaultProfile"` // used outside every period
	Periods        []Period           `json:"periods"`
	// Colour profile (libcamera tuning file) per sensor model, e.g. "ov5647" -> "ov5647_noir.json".
	Tuning map[string]string `json:"tuning"`
	// When a new day starts, and plantings with their Day 1 (RFD 0008, days.go).
	Days      Days       `json:"days"`
	Plantings []Planting `json:"plantings"`
	// Which photos call the before-photo hook, when one is set on the Pi
	Hook HookWhen `json:"hook"`
	// Detecting moves of the scene in the timelapse.
	Moves MovesWhen `json:"moves"`
	// How long timelapse photos stay on the camera once their copy in
	// storage is verified.
	Retention Retention `json:"retention"`
}

// Retention: timelapse photos older than KeepDays days are removed from the
// camera, but only those whose copy in storage is verified at that moment.
// 0 (the default) keeps every photo. Nothing is ever removed from storage.
type Retention struct {
	KeepDays int `json:"keepDays"`
}

// The shortest and longest KeepDays (besides 0). A week leaves time to
// notice a storage problem before any photo exists only in the bucket.
const (
	MinKeepDays = 7
	MaxKeepDays = 3650
)

// MovesWhen says whether tintype looks for moves in the timelapse photos.
// Off stops new detection; markers found earlier and the owner's own stay.
type MovesWhen struct {
	Detect bool `json:"detect"` // on by default
}

// HookWhen says which photos call the before-photo hook.
type HookWhen struct {
	Timelapse bool `json:"timelapse"` // scheduled photos (the default)
	Manual    bool `json:"manual"`    // Take photo: waits the hook's lead time first
	Focus     bool `json:"focus"`     // while focus assist runs, every 20 s
}

// Profile is what can differ between periods of the day: everything that
// changes the picture without restarting the camera pipeline.
type Profile struct {
	Look  Look      `json:"look"`
	Lock  Lock      `json:"lock"`
	Photo Photo     `json:"photo"`
	Lens  LensFocus `json:"lens"`
}

// Period is a daily time range [Start, End) with its camera profile and
// interval photos. End before Start crosses midnight; Start == End is the
// whole day (only allowed for a single period).
type Period struct {
	Start       string  `json:"start"` // "HH:MM"
	End         string  `json:"end"`
	Profile     string  `json:"profile"`
	Photos      bool    `json:"photos"` // interval photos on
	IntervalMin int     `json:"intervalMin"`
	MinLux      float64 `json:"minLux"` // drop photos darker than this; 0 = keep all
}

const (
	MaxPeriods  = 5
	MaxProfiles = 8
)

type Framing struct {
	Zoom  float64 `json:"zoom"` // 1 = full view
	HFlip bool    `json:"hflip"`
	VFlip bool    `json:"vflip"`
}

type Look struct {
	Brightness   float64 `json:"brightness"`   // -0.2..0.2
	Contrast     float64 `json:"contrast"`     // 0..4, 1 = neutral
	Saturation   float64 `json:"saturation"`   // 0..4, 1 = neutral
	Sharpness    float64 `json:"sharpness"`    // 0..4, 1 = neutral
	EV           float64 `json:"ev"`           // -4..4
	WhiteBalance string  `json:"whiteBalance"` // auto, daylight, ...
	Metering     string  `json:"metering"`     // matrix, centre, spot
	Exposure     string  `json:"exposure"`     // normal, short, long
	Denoise      string  `json:"denoise"`      // off, fast, hq
	MainsHz      int     `json:"mainsHz"`      // 50, 60, 0 = no anti-flicker
}

// Lock fixes exposure and colour so every timelapse frame looks the same.
type Lock struct {
	Enabled     bool       `json:"enabled"`
	ShutterUs   int        `json:"shutterUs"`
	Gain        float64    `json:"gain"`
	ColourGains [2]float64 `json:"colourGains"`
}

// LensFocus is for cameras with a focus motor.
type LensFocus struct {
	Mode string  `json:"mode"` // auto, continuous, manual
	Lens float64 `json:"lens"` // dioptres, manual mode
}

type Focus struct {
	// The subject in the frame: where focus assist measures and
	// where every photo's sharpness is recorded for the drift check.
	Spot Spot `json:"spot"`
}

// Spot is a box in the frame, as fractions 0..1 of its width and height.
type Spot struct {
	X float64 `json:"x"` // centre
	Y float64 `json:"y"`
	W float64 `json:"w"` // size; 0 = ocellus's default
	H float64 `json:"h"`
}

type Live struct {
	FPS         float64 `json:"fps"`
	BitrateKbps int     `json:"bitrateKbps"`
	Timestamp   string  `json:"timestamp"` // corner for the burned-in date/time, or "off"
	// "standard" (1280×960) or "high" (1440×1088, the largest 4:3 picture the
	// Pi's H.264 encoder takes).
	Resolution string `json:"resolution"`
	// Autoplay starts live view when the Live tab is opened (on every dashboard).
	Autoplay bool `json:"autoplay"`
}

// LiveSizes are the live picture sizes by name.
var LiveSizes = map[string]string{"standard": "1280x960", "high": "1440x1088"}

type Photo struct {
	Quality int `json:"quality"`
}

// ZoomLevels are the digital zoom steps the dashboard offers.
var ZoomLevels = []float64{1, 1.5, 2, 3}

// DefaultProfile is a neutral, fully automatic profile.
func DefaultProfile() Profile {
	var p Profile
	p.Look.Contrast, p.Look.Saturation, p.Look.Sharpness = 1, 1, 1
	p.Look.WhiteBalance, p.Look.Metering, p.Look.Exposure, p.Look.Denoise = "auto", "matrix", "normal", "hq"
	p.Look.MainsHz = 50
	p.Photo.Quality = 93
	p.Lens.Mode = "auto"
	return p
}

func Defaults() Settings {
	var s Settings
	s.Framing.Zoom = 1
	s.Focus.Spot.X, s.Focus.Spot.Y = 0.5, 0.5
	s.Live.FPS, s.Live.BitrateKbps = 8, 2000
	s.Live.Timestamp = "bottom-left"
	s.Live.Resolution = "standard"
	s.Profiles = map[string]Profile{"default": DefaultProfile()}
	s.DefaultProfile = "default"
	s.Periods = []Period{
		{Start: "18:00", End: "12:00", Profile: "default", IntervalMin: 10},
		{Start: "12:00", End: "18:00", Profile: "default", IntervalMin: 10},
	}
	s.Tuning = map[string]string{}
	s.Days = Days{Start: "00:00", Scope: "all"}
	s.Plantings = []Planting{}
	s.Hook.Timelapse = true
	s.Moves.Detect = true
	return s
}

// Clone returns a deep copy.
func (s Settings) Clone() Settings {
	c := s
	c.Tuning = make(map[string]string, len(s.Tuning))
	for k, v := range s.Tuning {
		c.Tuning[k] = v
	}
	c.Profiles = make(map[string]Profile, len(s.Profiles))
	for k, v := range s.Profiles {
		c.Profiles[k] = v
	}
	c.Periods = append([]Period(nil), s.Periods...)
	c.Plantings = append([]Planting{}, s.Plantings...)
	return c
}

func oneOf(v string, opts ...string) bool {
	for _, o := range opts {
		if v == o {
			return true
		}
	}
	return false
}

func inRange(name string, v, lo, hi float64) error {
	if math.IsNaN(v) || v < lo || v > hi {
		return fmt.Errorf("%s must be between %g and %g", name, lo, hi)
	}
	return nil
}

var profileNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)

// ValidProfileName reports whether name can name a profile (also sent to
// ocellus, so letters, digits, - and _ only).
func ValidProfileName(name string) bool { return profileNameRe.MatchString(name) }

func (s *Settings) Validate() error {
	var errs []error
	add := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	zoomOK := false
	for _, z := range ZoomLevels {
		zoomOK = zoomOK || s.Framing.Zoom == z
	}
	if !zoomOK {
		add(errors.New("zoom must be 1, 1.5, 2 or 3"))
	}
	add(inRange("focus spot x", s.Focus.Spot.X, 0, 1))
	add(inRange("focus spot y", s.Focus.Spot.Y, 0, 1))
	add(inRange("focus box width", s.Focus.Spot.W, 0, 1))
	add(inRange("focus box height", s.Focus.Spot.H, 0, 1))
	add(inRange("live frame rate", s.Live.FPS, 1, 15))
	add(inRange("live bitrate (kbps)", float64(s.Live.BitrateKbps), 300, 8000))
	if _, ok := LiveSizes[s.Live.Resolution]; !ok {
		add(errors.New("live resolution must be standard or high"))
	}
	if !oneOf(s.Live.Timestamp, "off", "top-left", "top-right", "bottom-left", "bottom-right") {
		add(errors.New("timestamp must be off, top-left, top-right, bottom-left or bottom-right"))
	}
	if len(s.Profiles) == 0 || len(s.Profiles) > MaxProfiles {
		add(fmt.Errorf("there must be 1 to %d profiles", MaxProfiles))
	}
	names := make([]string, 0, len(s.Profiles))
	for name := range s.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !ValidProfileName(name) {
			add(fmt.Errorf("profile name %q: use 1-24 letters, digits, - or _", name))
			continue
		}
		p := s.Profiles[name]
		if err := p.Validate(); err != nil {
			add(fmt.Errorf("profile %s: %w", name, err))
		}
	}
	if _, ok := s.Profiles[s.DefaultProfile]; !ok {
		add(fmt.Errorf("default profile %q doesn't exist", s.DefaultProfile))
	}
	add(s.validatePeriods())
	for model, file := range s.Tuning {
		if !strings.HasPrefix(file, model) || !strings.HasSuffix(file, ".json") || strings.ContainsAny(file, "/\\") {
			add(fmt.Errorf("invalid colour profile %q for %s", file, model))
		}
	}
	errs = append(errs, s.validateDays()...)
	if k := s.Retention.KeepDays; k != 0 && (k < MinKeepDays || k > MaxKeepDays) {
		add(fmt.Errorf("keep photos on the camera: 0 (all) or %d to %d days", MinKeepDays, MaxKeepDays))
	}
	return errors.Join(errs...)
}

func (p *Profile) Validate() error {
	var errs []error
	add := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	add(inRange("brightness offset", p.Look.Brightness, -0.2, 0.2))
	add(inRange("contrast", p.Look.Contrast, 0, 4))
	add(inRange("saturation", p.Look.Saturation, 0, 4))
	add(inRange("sharpness", p.Look.Sharpness, 0, 4))
	add(inRange("exposure compensation", p.Look.EV, -4, 4))
	if !oneOf(p.Look.WhiteBalance, "auto", "incandescent", "tungsten", "fluorescent", "indoor", "daylight", "cloudy") {
		add(errors.New("unknown white balance"))
	}
	if !oneOf(p.Look.Metering, "matrix", "centre", "spot") {
		add(errors.New("metering must be matrix, centre or spot"))
	}
	if !oneOf(p.Look.Exposure, "normal", "short", "long") {
		add(errors.New("exposure mode must be normal, short or long"))
	}
	if !oneOf(p.Look.Denoise, "off", "fast", "hq") {
		add(errors.New("noise reduction must be off, fast or hq"))
	}
	if p.Look.MainsHz != 0 && p.Look.MainsHz != 50 && p.Look.MainsHz != 60 {
		add(errors.New("mains frequency must be 50, 60 or 0"))
	}
	if p.Lock.Enabled {
		add(inRange("locked shutter (µs)", float64(p.Lock.ShutterUs), 100, 1e6))
		add(inRange("locked gain", p.Lock.Gain, 1, 16))
		add(inRange("locked red gain", p.Lock.ColourGains[0], 0.1, 16))
		add(inRange("locked blue gain", p.Lock.ColourGains[1], 0.1, 16))
	}
	if !oneOf(p.Lens.Mode, "auto", "continuous", "manual") {
		add(errors.New("focus mode must be auto, continuous or manual"))
	}
	add(inRange("lens position", p.Lens.Lens, 0, 32))
	add(inRange("photo quality", float64(p.Photo.Quality), 70, 100))
	return errors.Join(errs...)
}

// ParseHHMM returns "HH:MM" as minutes after midnight.
func ParseHHMM(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// Field is one changed value: its JSON path and old and new JSON values
// ("" = absent, e.g. a colour profile that wasn't set).
type Field struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func (f Field) String() string {
	old, cur := f.Old, f.New
	if old == "" {
		old = "(unset)"
	}
	if cur == "" {
		cur = "(unset)"
	}
	return fmt.Sprintf("%s %s -> %s", f.Path, old, cur)
}

// Diff lists every changed value, sorted by path.
func Diff(old, cur Settings) []Field {
	o, c := flatten(old), flatten(cur)
	var diff []Field
	for k, v := range c {
		if o[k] != v {
			diff = append(diff, Field{Path: k, Old: o[k], New: v})
		}
	}
	for k, v := range o {
		if _, ok := c[k]; !ok {
			diff = append(diff, Field{Path: k, Old: v})
		}
	}
	sort.Slice(diff, func(i, j int) bool { return diff[i].Path < diff[j].Path })
	return diff
}

// withValues returns s with the given paths set to JSON values ("" = remove).
func withValues(s Settings, values map[string]string) (Settings, error) {
	raw, _ := json.Marshal(s)
	var tree map[string]any
	json.Unmarshal(raw, &tree)
	for path, value := range values {
		keys := strings.Split(path, ".")
		node := tree
		for _, k := range keys[:len(keys)-1] {
			child, ok := node[k].(map[string]any)
			if !ok {
				child = map[string]any{}
				node[k] = child
			}
			node = child
		}
		last := keys[len(keys)-1]
		if value == "" {
			delete(node, last)
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			return s, fmt.Errorf("%s: %w", path, err)
		}
		node[last] = v
	}
	raw, _ = json.Marshal(tree)
	var out Settings
	if err := json.Unmarshal(raw, &out); err != nil {
		return s, err
	}
	if out.Tuning == nil {
		out.Tuning = map[string]string{}
	}
	return out, nil
}

// flatten maps every leaf value to its JSON path, e.g. "look.ev" -> "1.4".
func flatten(s Settings) map[string]string {
	raw, _ := json.Marshal(s)
	var tree any
	json.Unmarshal(raw, &tree)
	out := map[string]string{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		if m, ok := v.(map[string]any); ok {
			for k, child := range m {
				walk(strings.TrimPrefix(prefix+"."+k, "."), child)
			}
			return
		}
		b, _ := json.Marshal(v)
		out[prefix] = string(b)
	}
	walk("", tree)
	return out
}
