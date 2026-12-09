// Package camera is the camera as the rest of tintype sees it. It keeps ocellus in
// line with the settings (pushing only what changed), loads the colour profile
// for the connected sensor, and takes photos and focus readings.
package camera

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/ocellus"
	"github.com/rmsz005/pi-tintype/internal/restart"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
)

// Model describes a camera module we know.
type Model struct {
	Label         string
	DefaultTuning string // colour profile
}

// Models we know. The Pi can't tell a NoIR module from a normal one (same
// chip), so the OV5647 default is NoIR because that is the module this
// system is used with; it can be changed.
var Models = map[string]Model{
	"imx219": {"Camera Module v2 (IMX219, 8 MP)", "imx219.json"},
	"ov5647": {"OV5647 (5 MP)", "ov5647_noir.json"},
	"imx708": {"Camera Module 3 (IMX708, 12 MP, autofocus)", "imx708.json"},
	"imx477": {"HQ Camera (IMX477, 12 MP)", "imx477.json"},
}

var (
	// Where libcamera's colour profiles (tuning files) are.
	tuningDir = "/usr/share/libcamera/ipa/rpi/vc4"
	// The colour profile's name for ocellus, one line (its unit's
	// OCELLUS_TUNING_FILE). Only a name: ocellus's environment is root's.
	// tintype-setup makes the directory tintype:ocellus 2750.
	tuningFile = "/var/lib/tintype/ocellus/tuning"
	// What tests replace.
	restartOcellus = restart.Ocellus
)

// A colour profile name: the rule ocellus applies too (its src/tuning_file.h).
const maxTuningName = 100

var tuningNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.json$`)

type Service struct {
	ocellus  *ocellus.Client
	settings *settings.Store
	now      func() time.Time // the clock (tests replace it)
	changed  chan struct{}    // settings changed: recompute the next boundary

	model     atomic.Value // string: connected camera model, "" until known
	autofocus atomic.Bool

	syncMu    sync.Mutex // one sync at a time
	appliedMu sync.Mutex
	applied   map[string]string // what ocellus has now, as far as we know
}

// New connects the camera to the settings: ocellus always has the settings of
// the profile in force (switched at period boundaries by Run); every saved
// change is pushed, and ocellus gets the full set whenever it (re)connects.
func New(c *ocellus.Client, st *settings.Store) *Service {
	s := &Service{ocellus: c, settings: st, now: time.Now, changed: make(chan struct{}, 1), applied: map[string]string{}}
	c.OnConnect = func() map[string]string {
		want := s.desired(s.now())
		s.appliedMu.Lock()
		s.applied = want
		s.appliedMu.Unlock()
		return want
	}
	st.Subscribe("camera", s.apply)
	return s
}

// Run watches ocellus and switches profiles at period boundaries, forever;
// start it on its own goroutine.
func (s *Service) Run() {
	go s.ocellus.Watch(s.onChange)
	retry := false
	for {
		wait := 5 * time.Minute // re-check now and then: clock changes, long gaps, what ocellus reports
		set := s.settings.Get()
		if next, ok := set.NextBoundary(s.now()); ok {
			wait = min(wait, time.Until(next)+time.Second)
		}
		wait = min(wait, time.Until(set.NextDayStart(s.now()))+time.Second) // the live stamp's Day N
		if retry {
			wait = min(wait, retryAfter) // e.g. ocellus was busy with a photo
		}
		select {
		case <-time.After(wait):
		case <-s.changed:
		}
		err := s.sync(s.now())
		if err != nil {
			sdlog.Warnf("camera: applying settings: %v (retrying)", err)
		}
		retry = err != nil
	}
}

const retryAfter = 3 * time.Second

// ActiveProfile is the name of the profile in force now.
func (s *Service) ActiveProfile() string { return s.settings.Get().ProfileAt(s.now()) }

// desired is everything ocellus should have at t, with the running planting's
// Day N for the live time stamp.
func (s *Service) desired(t time.Time) map[string]string {
	set := s.settings.Get()
	m := OcellusSettings(set, set.ProfileAt(t), s.autofocus.Load())
	m["stamptext"] = ""
	if _, n, ok := set.PlantingAt(t); ok {
		m["stamptext"] = stampText("Day " + strconv.Itoa(n))
	}
	return m
}

// stampText percent-encodes the live stamp's text for SET stamptext (values
// can't hold spaces) the way ocellus reports it back in STATUS, so the two
// compare equal.
func stampText(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || strings.IndexByte("-._~:", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// sync sends ocellus whatever differs from the settings in force at t.
func (s *Service) sync(t time.Time) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	want := s.desired(t)
	s.appliedMu.Lock()
	// The live stamp's text (Day N) as ocellus reports it: if it ever
	// differs from what was sent (an ocellus restarted in between, say), send
	// it again.
	if st, err := s.ocellus.LastStatus(); err == nil {
		if got, ok := st["stamptext"]; ok && got != s.applied["stamptext"] {
			delete(s.applied, "stamptext")
		}
	}
	diff := changedKeys(s.applied, want)
	s.appliedMu.Unlock()
	if len(diff) == 0 {
		return nil
	}
	if p, ok := diff["profile"]; ok {
		sdlog.Infof("camera: profile %s", p)
	}
	if err := s.ocellus.Set(diff); err != nil {
		return err
	}
	s.appliedMu.Lock()
	for k, v := range diff {
		s.applied[k] = v
	}
	s.appliedMu.Unlock()
	return nil
}

// Model is the connected camera model, "" until known.
func (s *Service) Model() string {
	m, _ := s.model.Load().(string)
	return m
}

// HasAutofocus reports whether the camera has a focus motor.
func (s *Service) HasAutofocus() bool { return s.autofocus.Load() }

// Status is ocellus's latest status report.
func (s *Service) Status() (map[string]string, error) { return s.ocellus.LastStatus() }

// FrameSize is the full-resolution photo size, 0x0 until known.
func (s *Service) FrameSize() (w, h int) {
	if st, err := s.ocellus.LastStatus(); err == nil {
		fmt.Sscanf(st["still"], "%dx%d", &w, &h)
	}
	return w, h
}

// FocusLimits are ocellus's focus box limits (a documented fallback until
// ocellus reports them).
func (s *Service) FocusLimits() ocellus.FocusLimits {
	st, _ := s.ocellus.LastStatus()
	return ocellus.FocusLimitsFrom(st)
}

// Ocellus is ocellus's version and whether it speaks our protocol.
func (s *Service) Ocellus() ocellus.Info {
	st, _ := s.ocellus.LastStatus()
	return ocellus.InfoFrom(st)
}

// onChange runs when ocellus reports a (new) camera or ocellus version: check the
// protocol and load the camera's colour profile.
func (s *Service) onChange(st map[string]string) {
	model := st["model"]
	s.model.Store(model)
	s.autofocus.Store(st["autofocus"] == "1")
	info := ocellus.InfoFrom(st)
	sdlog.Infof("camera: %s, ocellus %s (protocol %d)", model, info.Version, info.Protocol)
	if !info.Compatible() {
		sdlog.Warnf("WARNING: ocellus speaks protocol %d but tintype expects %d: install matching versions (make deploy-release)",
			info.Protocol, info.Expected)
	}
	_ = ensureTuning(model, TuningFor(s.settings.Get(), model)) // logged
}

// apply pushes a settings change to ocellus.
func (s *Service) apply(old, cur settings.Settings) error {
	select { // the schedule may have changed
	case s.changed <- struct{}{}:
	default:
	}
	if err := s.sync(s.now()); err != nil {
		// Saved anyway: ocellus gets the full set when it next (re)connects.
		sdlog.Warnf("settings: ocellus: %v", err)
		return fmt.Errorf("camera didn't apply it yet (%v); it will when it reconnects", err)
	}
	if m := s.Model(); m != "" && TuningFor(old, m) != TuningFor(cur, m) {
		if err := ensureTuning(m, TuningFor(cur, m)); err != nil {
			return fmt.Errorf("colour profile: %v", err)
		}
	}
	return nil
}

// Still takes a full-resolution photo (and its thumbnail and preview) with
// the profile in force, and says which profile that was.
func (s *Service) Still(jpegPath, thumbPath, previewPath string, previewWidth, previewHeight int) (ocellus.Still, string, error) {
	t := s.now()
	if err := s.sync(t); err != nil { // e.g. exactly at a boundary
		sdlog.Warnf("camera: before photo: %v", err)
	}
	set := s.settings.Get()
	name := set.ProfileAt(t)
	st, err := s.ocellus.Still(jpegPath, thumbPath, previewPath, previewWidth, previewHeight, set.Profiles[name].Photo.Quality, box(set.Focus.Spot))
	return st, name, err
}

// Focus keeps focus assist running on the focus box saved in the settings and
// returns the latest reading and the box it was asked for. The box is never
// taken from a dashboard: with several open, each would push its own, and
// ocellus discards a measurement whenever the box changes, so none would finish.
func (s *Service) Focus() (ocellus.FocusReading, settings.Spot, error) {
	spot := s.settings.Get().Focus.Spot
	r, err := s.ocellus.Focus(box(spot))
	return r, spot, err
}

// AutofocusScan runs one autofocus scan (cameras with a focus motor).
func (s *Service) AutofocusScan() error { return s.ocellus.Autofocus() }

// lookKeys are the ocellus settings a look or an exposure lock changes:
// what PreviewLooks varies and puts back.
var lookKeys = []string{"brightness", "contrast", "saturation", "sharpness", "ev", "awb", "metering",
	"exposure", "denoise", "flicker", "shutter", "gain", "awbgains"}

// PreviewLooks takes one photo per look: the profile's settings with that
// look, for comparing presets by eye. The camera is put back as it was
// afterwards, and the schedule's own settings changes wait meanwhile. The
// profile name isn't sent, so ocellus's exposure memory per profile isn't
// touched.
func (s *Service) PreviewLooks(profile string, looks []settings.Look, path func(i int) (jpeg, thumb string), done func(n int)) (width, height int, err error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	set := s.settings.Get()
	defer func() {
		s.appliedMu.Lock()
		restore := map[string]string{}
		for _, k := range lookKeys {
			if v, ok := s.applied[k]; ok {
				restore[k] = v
			}
		}
		s.appliedMu.Unlock()
		if err := s.ocellus.Set(restore); err != nil {
			sdlog.Errorf("camera: after previews: %v", err)
		}
	}()
	for i, l := range looks {
		v := set.Clone()
		p := v.Profiles[profile]
		p.Look = l
		v.Profiles[profile] = p
		all := OcellusSettings(v, profile, s.autofocus.Load())
		kv := make(map[string]string, len(lookKeys))
		for _, k := range lookKeys {
			kv[k] = all[k]
		}
		if err := s.ocellus.Set(kv); err != nil {
			return 0, 0, err
		}
		jpeg, thumb := path(i)
		st, err := s.ocellus.Still(jpeg, thumb, "", 0, 0, p.Photo.Quality, box(set.Focus.Spot))
		if err != nil {
			return 0, 0, err
		}
		width, height = st.Width, st.Height
		done(i + 1)
	}
	return width, height, nil
}

// Wake starts the camera now, so its exposure has settled when a photo is
// taken a few seconds later.
func (s *Service) Wake() error { return s.ocellus.Wake() }

func box(sp settings.Spot) ocellus.Box { return ocellus.Box{X: sp.X, Y: sp.Y, W: sp.W, H: sp.H} }

// OcellusSettings maps the settings, with the named profile in force, onto
// ocellus's SET keys.
func OcellusSettings(s settings.Settings, profile string, autofocus bool) map[string]string {
	p := s.Profiles[profile]
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	w := 1 / s.Framing.Zoom
	m := map[string]string{
		"brightness": f(p.Look.Brightness),
		"contrast":   f(p.Look.Contrast),
		"saturation": f(p.Look.Saturation),
		"sharpness":  f(p.Look.Sharpness),
		"ev":         f(p.Look.EV),
		"awb":        p.Look.WhiteBalance,
		"metering":   p.Look.Metering,
		"exposure":   p.Look.Exposure,
		"denoise":    p.Look.Denoise,
		"flicker":    "0",
		"fps":        f(s.Live.FPS),
		"bitrate":    strconv.Itoa(s.Live.BitrateKbps * 1000),
		"stamp":      s.Live.Timestamp,
		"live":       settings.LiveSizes[s.Live.Resolution],
		"zoom":       fmt.Sprintf("%s,%s,%s,%s", f((1-w)/2), f((1-w)/2), f(w), f(w)),
		"hflip":      b(s.Framing.HFlip),
		"vflip":      b(s.Framing.VFlip),
		"shutter":    "0",
		"gain":       "0",
		"awbgains":   "0,0",
		"profile":    profile, // lets ocellus keep a good starting exposure per profile
	}
	switch p.Look.MainsHz {
	case 50:
		m["flicker"] = "10000"
	case 60:
		m["flicker"] = "8333"
	}
	if p.Lock.Enabled {
		m["shutter"] = strconv.Itoa(p.Lock.ShutterUs)
		m["gain"] = f(p.Lock.Gain)
		m["awbgains"] = f(p.Lock.ColourGains[0]) + "," + f(p.Lock.ColourGains[1])
	}
	if autofocus {
		m["af"] = p.Lens.Mode
		m["lens"] = f(p.Lens.Lens)
	}
	return m
}

// changedKeys returns the ocellus settings that differ between two configurations,
// so unchanged reconfigure-type settings (flip, sizes) don't restart the camera.
func changedKeys(old, cur map[string]string) map[string]string {
	diff := map[string]string{}
	for k, v := range cur {
		if old[k] != v {
			diff[k] = v
		}
	}
	return diff
}

// TuningFor returns the colour profile file to use for a camera model.
func TuningFor(s settings.Settings, model string) string {
	if t, ok := s.Tuning[model]; ok && t != "" {
		return t
	}
	return Models[model].DefaultTuning
}

// TuningOptions lists the colour profiles libcamera ships for a model.
func TuningOptions(model string) []string {
	if model == "" {
		return nil
	}
	m, _ := filepath.Glob(filepath.Join(tuningDir, model+"*.json"))
	out := make([]string, 0, len(m))
	for _, p := range m {
		out = append(out, filepath.Base(p))
	}
	return out
}

// validTuningName says whether name is a safe colour profile name: at most
// maxTuningName bytes of [A-Za-z0-9_.-], not starting with ".", ending in
// ".json".
func validTuningName(name string) bool {
	return len(name) <= maxTuningName && tuningNameRE.MatchString(name) && !strings.HasPrefix(name, ".")
}

// ensureTuning makes ocellus load a colour profile (file) for a camera model:
// it writes the name, nothing else, to tuningFile. libcamera reads it only
// at startup, so a change restarts ocellus (~2 s). No profile for the model
// (file ""): the file is removed, and ocellus uses libcamera's default.
func ensureTuning(model, file string) error {
	if model == "" {
		return nil // no camera yet
	}
	want := ""
	if file != "" {
		if !validTuningName(file) || !slices.Contains(TuningOptions(model), file) {
			err := fmt.Errorf("colour profile %q is not one libcamera ships for %s", file, model)
			sdlog.Errorf("tuning: %v", err)
			return err
		}
		want = file + "\n"
	}
	cur, err := os.ReadFile(tuningFile)
	if (err == nil && string(cur) == want) || (want == "" && errors.Is(err, fs.ErrNotExist)) {
		return nil
	}
	if want == "" {
		err = os.Remove(tuningFile)
	} else {
		// Group ocellus (the directory is setgid) reads it.
		err = atomicfile.WriteMode(tuningFile, []byte(want), 0o640)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%v (make install creates %s)", err, filepath.Dir(tuningFile))
		}
		sdlog.Errorf("tuning: %v", err)
		return err
	}
	if want == "" {
		sdlog.Infof("colour profile -> libcamera's default, restarting ocellus")
	} else {
		sdlog.Infof("colour profile -> %s, restarting ocellus", file)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := restartOcellus(ctx); err != nil {
		sdlog.Errorf("restarting ocellus: %v", err)
		return fmt.Errorf("restarting the camera: %v", err)
	}
	return nil
}
