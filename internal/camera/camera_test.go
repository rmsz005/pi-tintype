package camera

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rmsz005/pi-tintype/internal/settings"
)

func TestOcellusSettings(t *testing.T) {
	s := settings.Defaults()
	s.Framing.Zoom = 2
	p := s.Profiles["default"]
	p.Look.MainsHz = 60
	s.Profiles["default"] = p
	m := OcellusSettings(s, "default", false)
	if m["zoom"] != "0.25,0.25,0.5,0.5" {
		t.Errorf("zoom 2x = %q", m["zoom"])
	}
	if m["flicker"] != "8333" || m["profile"] != "default" {
		t.Errorf("60 Hz flicker = %q, profile = %q", m["flicker"], m["profile"])
	}
	if _, ok := m["af"]; ok {
		t.Error("af sent to a camera without autofocus")
	}
	if m["shutter"] != "0" || m["awbgains"] != "0,0" {
		t.Error("unlocked settings should be automatic")
	}
	if m["live"] != "1280x960" {
		t.Errorf("standard live resolution = %q", m["live"])
	}
	s.Live.Resolution = "high"
	if m := OcellusSettings(s, "default", false); m["live"] != "1440x1088" {
		t.Errorf("high live resolution = %q", m["live"])
	}

	// A second profile with a locked exposure: the camera gets its values.
	night := settings.DefaultProfile()
	night.Look.EV = 1
	night.Lock = settings.Lock{Enabled: true, ShutterUs: 8000, Gain: 1.5, ColourGains: [2]float64{1.4, 1.6}}
	s.Profiles["night"] = night
	m = OcellusSettings(s, "night", true)
	if m["shutter"] != "8000" || m["gain"] != "1.5" || m["awbgains"] != "1.4,1.6" || m["af"] != "auto" || m["ev"] != "1" || m["profile"] != "night" {
		t.Errorf("night profile: %v", m)
	}
	if m["zoom"] != "0.25,0.25,0.5,0.5" {
		t.Error("framing is shared by every profile")
	}
}

func TestSwitchingProfileSendsOnlyWhatDiffers(t *testing.T) {
	s := settings.Defaults()
	night := settings.DefaultProfile()
	night.Look.EV = 1
	s.Profiles["night"] = night
	diff := changedKeys(OcellusSettings(s, "default", false), OcellusSettings(s, "night", false))
	if len(diff) != 2 || diff["ev"] != "1" || diff["profile"] != "night" {
		t.Errorf("diff = %v, want only ev and profile (no flip/size change: no camera restart)", diff)
	}
}

// The live stamp's Day N goes as ocellus's generic stamp text (ocellus RFD
// 0004), percent-encoded as ocellus reports it back; none outside a planting.
func TestDesiredStampText(t *testing.T) {
	st, err := settings.Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(settings.Author{}, func(s *settings.Settings) error {
		s.Plantings = []settings.Planting{{Name: "Planting 1", Day1: "2026-09-18"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s := &Service{settings: st}
	if got := s.desired(time.Date(2026, 10, 9, 12, 0, 0, 0, time.Local))["stamptext"]; got != "Day%2022" {
		t.Errorf("in the planting: stamptext = %q, want Day%%2022", got)
	}
	if got, ok := s.desired(time.Date(2026, 9, 1, 12, 0, 0, 0, time.Local))["stamptext"]; !ok || got != "" {
		t.Errorf("before it: stamptext = %q (sent %v), want empty", got, ok)
	}
	if _, ok := s.desired(time.Now())["stampday"]; ok {
		t.Error("stampday sent: ocellus refuses it since RFD 0004")
	}
	if got := stampText("a b/c%"); got != "a%20b%2Fc%25" {
		t.Errorf("stampText = %q", got)
	}
}
