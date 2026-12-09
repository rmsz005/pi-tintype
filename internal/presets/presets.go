// Package presets is a set of ready-made looks for a camera profile (the
// four everyday controls), and previews: one photo per look of the camera's
// current view, so a look is picked by eye rather than by numbers.
package presets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/settings"
)

// Preset is a look: values for the everyday controls of a profile. Other
// profile settings (exposure lock, white balance, ...) are left alone.
type Preset struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Note       string  `json:"note"`
	Contrast   float64 `json:"contrast"`
	Saturation float64 `json:"saturation"`
	Sharpness  float64 `json:"sharpness"`
	EV         float64 `json:"ev"`
}

// All are the presets, in the order they're shown.
var All = []Preset{
	{"natural", "Natural", "The camera's defaults", 1, 1, 1, 0},
	{"crisp", "Crisp", "More detail, true colour", 1.1, 1, 1.4, 0},
	{"punchy", "Punchy", "Contrast, colour and detail up a notch", 1.15, 1.15, 1.5, 0},
	{"vivid", "Vivid", "Punchy with rich colour", 1.15, 1.3, 1.5, 0},
	{"soft", "Soft", "Gentle contrast, smooth detail", 0.9, 0.95, 0.8, 0},
	{"bright", "Bright", "Lighter and airy", 0.95, 1.05, 1.1, 0.4},
	{"moody", "Moody", "Darker, deeper contrast", 1.25, 0.9, 1.2, -0.3},
	{"mono", "Black & white", "No colour, crisp", 1.2, 0, 1.4, 0},
	{"infrared", "Infrared", "For NoIR cameras in IR light: a hint of colour, sharp", 1, 0.7, 1.6, 0},
}

// Find returns the preset with this id.
func Find(id string) (Preset, bool) {
	for _, p := range All {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// Apply returns l with the preset's values.
func (p Preset) Apply(l settings.Look) settings.Look {
	l.Contrast, l.Saturation, l.Sharpness, l.EV = p.Contrast, p.Saturation, p.Sharpness, p.EV
	return l
}

// Camera takes the preview photos: for each look, one photo with the
// profile's settings and that look, then puts the camera back as it was.
type Camera interface {
	// PreviewLooks returns the photos' size.
	PreviewLooks(profile string, looks []settings.Look, path func(i int) (jpeg, thumb string), done func(n int)) (width, height int, err error)
}

// State is a preview run, for the dashboard.
type State struct {
	Running bool   `json:"running"`
	Profile string `json:"profile"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Taken   int64  `json:"taken"` // when the last complete set was taken (unix s), 0 = none
	Width   int    `json:"width"` // size of the preview photos, px
	Height  int    `json:"height"`
	Error   string `json:"error,omitempty"`
}

// Previews keeps the latest set of preview photos in dir (one profile's;
// a new run replaces it).
type Previews struct {
	dir      string
	cam      Camera
	settings *settings.Store

	mu    sync.Mutex
	state State
}

// NewPreviews keeps the previews in dir, picking up the last set taken
// (they survive a restart).
func NewPreviews(dir string, cam Camera, st *settings.Store) *Previews {
	p := &Previews{dir: dir, cam: cam, settings: st}
	if b, err := os.ReadFile(p.statePath()); err == nil {
		var s State
		if json.Unmarshal(b, &s) == nil && s.Taken > 0 {
			p.state = State{Profile: s.Profile, Done: s.Done, Total: s.Total, Taken: s.Taken, Width: s.Width, Height: s.Height}
		}
	}
	return p
}

func (p *Previews) statePath() string { return filepath.Join(p.dir, "previews.json") }

func (p *Previews) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// ErrBusy: a run is already going.
var ErrBusy = errors.New("preview photos are already being taken")

// Start takes a preview photo of every preset for profile, in the
// background.
func (p *Previews) Start(profile string) error {
	set := p.settings.Get()
	prof, ok := set.Profiles[profile]
	if !ok {
		return fmt.Errorf("no profile %q", profile)
	}
	p.mu.Lock()
	if p.state.Running {
		p.mu.Unlock()
		return ErrBusy
	}
	p.state = State{Running: true, Profile: profile, Total: len(All)}
	p.mu.Unlock()

	looks := make([]settings.Look, len(All))
	for i, pr := range All {
		looks[i] = pr.Apply(prof.Look)
	}
	go func() {
		var w, h int
		err := os.MkdirAll(p.dir, 0o755)
		if err == nil {
			w, h, err = p.cam.PreviewLooks(profile, looks,
				func(i int) (string, string) { return p.Path(All[i].ID, false), p.Path(All[i].ID, true) },
				func(n int) { p.mu.Lock(); p.state.Done = n; p.mu.Unlock() })
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.state.Running = false
		if err != nil {
			p.state.Error = err.Error()
			p.state.Taken = 0
			return
		}
		p.state.Taken = time.Now().Unix()
		p.state.Width, p.state.Height = w, h
		if b, err := json.Marshal(p.state); err == nil {
			_ = os.WriteFile(p.statePath(), b, 0o644)
		}
	}()
	return nil
}

// Path is where a preset's preview photo (or its thumbnail) is.
func (p *Previews) Path(id string, thumb bool) string {
	if thumb {
		return filepath.Join(p.dir, id+"-thumb.jpg")
	}
	return filepath.Join(p.dir, id+".jpg")
}
