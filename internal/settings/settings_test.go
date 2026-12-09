package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultSettingsValid(t *testing.T) {
	s := Defaults()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(*Settings){
		"zoom":            func(s *Settings) { s.Framing.Zoom = 1.7 },
		"brightness":      func(s *Settings) { edit(s, func(p *Profile) { p.Look.Brightness = 2 }) },
		"wb":              func(s *Settings) { edit(s, func(p *Profile) { p.Look.WhiteBalance = "purple" }) },
		"mains":           func(s *Settings) { edit(s, func(p *Profile) { p.Look.MainsHz = 55 }) },
		"lock":            func(s *Settings) { edit(s, func(p *Profile) { p.Lock.Enabled = true }) }, // enabled without values
		"fps":             func(s *Settings) { s.Live.FPS = 60 },
		"timestamp":       func(s *Settings) { s.Live.Timestamp = "middle" },
		"live resolution": func(s *Settings) { s.Live.Resolution = "4k" },
		"interval":        func(s *Settings) { s.Periods[0].IntervalMin = 0 },
		"hours":           func(s *Settings) { s.Periods[0].Start = "25:00" },
		"overlap":         func(s *Settings) { s.Periods[1].Start = "11:00" },
		"unknown profile": func(s *Settings) { s.Periods[0].Profile = "night" },
		"no default":      func(s *Settings) { s.DefaultProfile = "night" },
		"profile name":    func(s *Settings) { s.Profiles["night time!"] = DefaultProfile() },
		"no profiles":     func(s *Settings) { s.Profiles = map[string]Profile{} },
		"too many periods": func(s *Settings) {
			s.Periods = nil
			for _, h := range []string{"00", "01", "02", "03", "04", "05"} {
				s.Periods = append(s.Periods, Period{Start: h + ":00", End: h + ":30", Profile: "default", IntervalMin: 10})
			}
		},
		"whole day plus another": func(s *Settings) { s.Periods[0].End = s.Periods[0].Start },
		"tuning":                 func(s *Settings) { s.Tuning["ov5647"] = "../../etc/passwd" },
		"keep days too few":      func(s *Settings) { s.Retention.KeepDays = MinKeepDays - 1 },
		"keep days one":          func(s *Settings) { s.Retention.KeepDays = 1 },
		"keep days negative":     func(s *Settings) { s.Retention.KeepDays = -5 },
		"keep days too many":     func(s *Settings) { s.Retention.KeepDays = MaxKeepDays + 1 },
	}
	for name, mutate := range cases {
		s := Defaults()
		mutate(&s)
		if s.Validate() == nil {
			t.Errorf("%s: invalid settings accepted", name)
		}
	}
}

// Keeping photos on the camera is off by default; 0 and the allowed range
// are valid, and a change of it is recorded in the history (so it can be
// undone like any other setting).
func TestRetentionSetting(t *testing.T) {
	if Defaults().Retention.KeepDays != 0 {
		t.Fatal("keeping photos must be off (0) by default")
	}
	for _, k := range []int{0, MinKeepDays, 30, MaxKeepDays} {
		s := Defaults()
		s.Retention.KeepDays = k
		if err := s.Validate(); err != nil {
			t.Errorf("keepDays %d refused: %v", k, err)
		}
	}
	st, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Update(Author{Device: "test"}, func(s *Settings) error { s.Retention.KeepDays = 30; return nil })
	if err != nil || res.Change == nil || len(res.Change.Fields) != 1 || res.Change.Fields[0].Path != "retention.keepDays" ||
		res.Change.Fields[0].Old != "0" || res.Change.Fields[0].New != "30" {
		t.Fatalf("change = %+v, %v", res.Change, err)
	}
	if _, err := st.Undo(Author{Device: "test"}, res.Change.ID); err != nil || st.Get().Retention.KeepDays != 0 {
		t.Fatalf("undo: %v, keepDays %d", err, st.Get().Retention.KeepDays)
	}
	if _, err := st.Update(Author{Device: "test"}, func(s *Settings) error { s.Retention.KeepDays = 2; return nil }); err == nil {
		t.Fatal("2 days accepted")
	}
}

// edit changes the default profile in place (map values aren't addressable).
func edit(s *Settings, fn func(*Profile)) {
	p := s.Profiles["default"]
	fn(&p)
	s.Profiles["default"] = p
}

func TestSettingsStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.Brightness = 0.5 }); return nil }); err == nil {
		t.Fatal("invalid update was saved")
	}
	if _, err := st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.Brightness = 0.1 }); return nil }); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get().Profiles["default"].Look.Brightness; got != 0.1 {
		t.Errorf("reloaded brightness = %v", got)
	}
}

func TestInvalidSettingsFileFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	bad := `{"live":{"fps":99},"profiles":{"night":` + defaultProfileJSON + `},"defaultProfile":"night",
		"periods":[{"start":"18:00","end":"12:00","profile":"night","photos":true,"intervalMin":15}]}`
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil {
		t.Fatalf("an invalid file must not stop startup: %v", err)
	}
	s := st.Get()
	if s.Live.FPS != Defaults().Live.FPS {
		t.Errorf("fps = %v, want default", s.Live.FPS)
	}
	if len(s.Periods) != 1 || s.Periods[0].IntervalMin != 15 || s.Periods[0].Profile != "night" {
		t.Errorf("schedule and profiles lost: %+v", s.Periods)
	}
	if _, err := os.Stat(path + ".invalid"); err != nil {
		t.Errorf("invalid file not kept for inspection: %v", err)
	}
}

var defaultProfileJSON = func() string { b, _ := json.Marshal(DefaultProfile()); return string(b) }()

func TestSettingsDiff(t *testing.T) {
	old := Defaults()
	cur := old.Clone()
	edit(&cur, func(p *Profile) { p.Look.EV = 1.4 })
	cur.Live.FPS = 5
	got := fmt.Sprint(Diff(old, cur))
	if got != "[live.fps 8 -> 5 profiles.default.look.ev 0 -> 1.4]" {
		t.Errorf("diff = %q", got)
	}
	if d := Diff(old, old); len(d) != 0 {
		t.Errorf("no change gave %v", d)
	}
}

func TestSubscribersSeeEveryChangeOnlyOnce(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	st.Subscribe("test", func(old, cur Settings) error {
		for _, f := range Diff(old, cur) {
			seen = append(seen, f.String())
		}
		return nil
	})
	st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = 1 }); return nil })
	st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = 9 }); return nil }) // invalid: no notification
	st.Update(tester, func(s *Settings) error { return nil })                                              // no change: no notification
	if strings.Join(seen, ";") != "profiles.default.look.ev 0 -> 1" {
		t.Errorf("subscriber saw %v", seen)
	}
}

var tester = Author{Device: "test", IP: "127.0.0.1"}

func TestUndoRestoresOnlyThatChange(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	// An accidental change, then an unrelated one made later.
	r1, _ := st.Update(tester, func(s *Settings) error {
		edit(s, func(p *Profile) { p.Look.EV, p.Look.Contrast = 1.7, 1.8 })
		return nil
	})
	st.Update(tester, func(s *Settings) error { s.Periods[0].IntervalMin = 5; return nil })
	if r1.Change == nil || len(r1.Change.Fields) != 2 {
		t.Fatalf("change not recorded: %+v", r1.Change)
	}
	r, err := st.Undo(Author{Device: "phone"}, r1.Change.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.New; got.Profiles["default"].Look.EV != 0 || got.Profiles["default"].Look.Contrast != 1 || got.Periods[0].IntervalMin != 5 {
		t.Errorf("after undo: ev %v contrast %v interval %v", got.Profiles["default"].Look.EV, got.Profiles["default"].Look.Contrast, got.Periods[0].IntervalMin)
	}
	h := st.History()
	if len(h) != 3 || h[0].By.Device != "phone" || h[0].ID != r.Change.ID {
		t.Errorf("history = %+v", h)
	}
	if _, err := st.Undo(tester, 999); err == nil {
		t.Error("undoing an unknown change should fail")
	}
}

func TestUndoOfAddedColourProfileRemovesIt(t *testing.T) {
	st, _ := Load(filepath.Join(t.TempDir(), "settings.json"))
	r, _ := st.Update(tester, func(s *Settings) error { s.Tuning["ov5647"] = "ov5647_noir.json"; return nil })
	st.Undo(tester, r.Change.ID)
	if _, ok := st.Get().Tuning["ov5647"]; ok {
		t.Error("undo kept the added colour profile")
	}
}

func TestHistoryIsBounded(t *testing.T) {
	st, _ := Load(filepath.Join(t.TempDir(), "settings.json"))
	for i := 0; i < historySize+10; i++ {
		v := float64(i%2) / 10
		st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = v + 0.1 }); return nil })
		st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = 0 }); return nil })
	}
	if n := len(st.History()); n != historySize {
		t.Errorf("history holds %d changes, want %d", n, historySize)
	}
}

func TestHistorySurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st, _ := Load(path)
	r, _ := st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = 1.4 }); return nil })
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if h := again.History(); len(h) != 1 || h[0].ID != r.Change.ID {
		t.Fatalf("history after restart = %+v", h)
	}
	if _, err := again.Undo(tester, r.Change.ID); err != nil || again.Get().Profiles["default"].Look.EV != 0 {
		t.Errorf("undo after restart: %v, ev %v", err, again.Get().Profiles["default"].Look.EV)
	}
	if h := again.History(); h[0].ID <= r.Change.ID {
		t.Errorf("ids reused after restart: %+v", h)
	}
}

func TestUpdateReportsHowEachSubscriberApplied(t *testing.T) {
	st, _ := Load(filepath.Join(t.TempDir(), "settings.json"))
	st.Subscribe("camera", func(old, cur Settings) error { return errors.New("camera offline") })
	st.Subscribe("timelapse", func(old, cur Settings) error { return nil })
	r, err := st.Update(tester, func(s *Settings) error { edit(s, func(p *Profile) { p.Look.EV = 0.5 }); return nil })
	if err != nil || st.Get().Profiles["default"].Look.EV != 0.5 {
		t.Fatalf("a failing subscriber must not undo the save: %v", err)
	}
	if fmt.Sprint(r.Applied) != "[{camera camera offline} {timelapse }]" {
		t.Errorf("applied = %v", r.Applied)
	}
}

func at(h, m int) time.Time { return time.Date(2026, 10, 2, h, m, 0, 0, time.Local) }

func TestScheduleAcrossMidnight(t *testing.T) {
	s := Defaults() // 18:00-12:00 and 12:00-18:00
	s.Profiles["night"] = DefaultProfile()
	s.Periods[0].Photos, s.Periods[0].IntervalMin = true, 10
	s.Periods[1].Profile, s.Periods[1].Photos, s.Periods[1].IntervalMin = "night", true, 30
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		h, m    int
		profile string
	}{{2, 0, "default"}, {11, 59, "default"}, {12, 0, "night"}, {17, 59, "night"}, {18, 0, "default"}, {23, 59, "default"}} {
		if got := s.ProfileAt(at(c.h, c.m)); got != c.profile {
			t.Errorf("%02d:%02d: profile %s, want %s", c.h, c.m, got, c.profile)
		}
	}
	// Interval photos are counted from each period's start.
	for _, c := range []struct {
		from, want time.Time
	}{
		{at(11, 55), at(12, 0)}, // last day slot is 11:50, the night period starts at 12:00
		{at(12, 0), at(12, 30)}, // night: every 30 min
		{at(17, 31), at(18, 0)}, // back to day
		{at(23, 55), at(0, 0).Add(24 * time.Hour)},
	} {
		if got, _, ok := s.NextShot(c.from); !ok || !got.Equal(c.want) {
			t.Errorf("NextShot(%s) = %s, want %s", c.from.Format("15:04"), got.Format("Jan 2 15:04"), c.want.Format("Jan 2 15:04"))
		}
	}
	if b, ok := s.NextBoundary(at(13, 0)); !ok || !b.Equal(at(18, 0)) {
		t.Errorf("next boundary after 13:00 = %s", b.Format("15:04"))
	}
}

func TestGapsUseTheDefaultProfileWithoutPhotos(t *testing.T) {
	s := Defaults()
	s.Profiles["night"] = DefaultProfile()
	s.DefaultProfile = "night"
	s.Periods = []Period{{Start: "08:00", End: "20:00", Profile: "default", Photos: true, IntervalMin: 60}}
	if s.ProfileAt(at(22, 0)) != "night" || s.PeriodAt(at(22, 0)) != -1 {
		t.Error("outside every period: want the default profile")
	}
	if _, ok := s.ShotDue(at(22, 0)); ok {
		t.Error("no photos outside periods")
	}
	if got, _, _ := s.NextShot(at(20, 30)); !got.Equal(at(8, 0).Add(24 * time.Hour)) {
		t.Errorf("next shot = %s", got)
	}
	none := Defaults() // photos off everywhere
	if _, _, ok := none.NextShot(at(9, 0)); ok {
		t.Error("photos off: no next shot")
	}
}

func TestLegacySettingsMigrate(t *testing.T) {
	for name, c := range map[string]struct {
		legacy  string
		periods string
	}{
		"all day": {`{"look":{"brightness":0,"contrast":1.2,"saturation":1,"sharpness":1,"ev":0.3,"whiteBalance":"auto","metering":"matrix","exposure":"normal","denoise":"hq","mainsHz":50},
			"photo":{"quality":95},"focus":{"mode":"auto","lens":0,"spot":{"x":0.4,"y":0.6,"w":0.2,"h":0.3}},
			"timelapse":{"enabled":true,"intervalMin":10,"activeFrom":"","activeTo":"","minLux":0}}`,
			"[{00:00 00:00 default true 10 0}]"},
		"light hours": {`{"timelapse":{"enabled":true,"intervalMin":15,"activeFrom":"18:00","activeTo":"12:00","minLux":40}}`,
			"[{18:00 12:00 default true 15 40} {12:00 18:00 default false 15 0}]"},
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		os.WriteFile(path, []byte(c.legacy), 0o644)
		st, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		s := st.Get()
		if got := fmt.Sprint(s.Periods); got != c.periods {
			t.Errorf("%s: periods %s, want %s", name, got, c.periods)
		}
		if name == "all day" {
			p := s.Profiles["default"]
			if p.Look.Contrast != 1.2 || p.Look.EV != 0.3 || p.Photo.Quality != 95 || s.Focus.Spot.X != 0.4 {
				t.Errorf("%s: settings not carried over: %+v, spot %+v", name, p, s.Focus.Spot)
			}
		}
		if _, err := os.Stat(path + ".pre-profiles"); err != nil {
			t.Errorf("%s: old file not kept", name)
		}
		if again, _ := Load(path); fmt.Sprint(again.Get().Periods) != c.periods {
			t.Errorf("%s: not stable after a second load", name)
		}
	}
}

// Detection of moves is on unless the owner turned it off: files
// from before the setting existed have it on, and turning it off is a change
// in the history, undone like the others.
func TestMoveDetectionIsOnByDefaultAndUndoable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if raw, err := json.Marshal(Defaults()); err != nil {
		t.Fatal(err)
	} else {
		var tree map[string]any
		json.Unmarshal(raw, &tree)
		delete(tree, "moves") // a file written before the setting
		raw, _ = json.Marshal(tree)
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Get().Moves.Detect {
		t.Fatal("an older settings file turned move detection off")
	}
	res, err := st.Update(tester, func(s *Settings) error { s.Moves.Detect = false; return nil })
	if err != nil || st.Get().Moves.Detect || res.Change == nil || res.Change.Fields[0].Path != "moves.detect" {
		t.Fatalf("turning it off: %v, %+v", err, res.Change)
	}
	if _, err := st.Undo(tester, res.Change.ID); err != nil || !st.Get().Moves.Detect {
		t.Fatalf("undo: %v, detect %v", err, st.Get().Moves.Detect)
	}
	reloaded, err := Load(path)
	if err != nil || !reloaded.Get().Moves.Detect {
		t.Fatalf("reloaded: %v", err)
	}
}
