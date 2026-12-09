package api

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rmsz005/pi-tintype/internal/health"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rmsz005/pi-tintype/internal/dashboards"
	"github.com/rmsz005/pi-tintype/internal/ocellus"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/presets"
	"github.com/rmsz005/pi-tintype/internal/settings"
	"github.com/rmsz005/pi-tintype/internal/timelapse"
)

type fakeCamera struct{}

func (fakeCamera) Model() string      { return "ov5647" }
func (fakeCamera) HasAutofocus() bool { return false }
func (fakeCamera) Status() (map[string]string, error) {
	return map[string]string{"model": "ov5647"}, nil
}
func (fakeCamera) FrameSize() (int, int) { return 2592, 1936 }
func (fakeCamera) FocusLimits() ocellus.FocusLimits {
	return ocellus.FocusLimits{MinW: 96, MinH: 72, DefW: 480, DefH: 360}
}
func (fakeCamera) AutofocusScan() error { return nil }
func (fakeCamera) Ocellus() ocellus.Info {
	return ocellus.Info{Version: "v0.1.0", Protocol: 1, Expected: 2, Min: 1}
}
func (fakeCamera) Focus() (ocellus.FocusReading, settings.Spot, error) {
	return ocellus.FocusReading{Seq: 7, Score: 12.5}, settings.Spot{X: 0.5, Y: 0.5}, nil
}

type fakeSchedule struct{ next int64 }

func (f fakeSchedule) State() timelapse.State { return timelapse.State{NextRun: f.next} }

// fakePreviewCamera writes a small file per look, named after its saturation.
type fakePreviewCamera struct{}

func (fakePreviewCamera) PreviewLooks(profile string, looks []settings.Look, path func(int) (string, string), done func(int)) (int, int, error) {
	for i, l := range looks {
		jpeg, thumb := path(i)
		for _, p := range []string{jpeg, thumb} {
			if err := os.WriteFile(p, []byte(fmt.Sprintf("%s saturation %g", profile, l.Saturation)), 0o644); err != nil {
				return 0, 0, err
			}
		}
		done(i + 1)
	}
	return 2592, 1936, nil
}

func newTestServer(t *testing.T) *Server {
	dir := t.TempDir()
	st, err := settings.Load(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := photos.Open(filepath.Join(dir, "photos"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Deps{
		Settings: st, Camera: fakeCamera{}, Photos: lib, Timelapse: fakeSchedule{}, Dashboards: dashboards.New(),
		Presets: presets.NewPreviews(filepath.Join(dir, "previews"), fakePreviewCamera{}, st),
		Capture: func(source string) (photos.Photo, error) { return photos.Photo{Name: "x", Source: source}, nil },
		Web: fstest.MapFS{
			"index.html":       {Data: []byte("<!doctype html><title>Pi Camera</title>" + strings.Repeat("<p>dashboard</p>", 100))},
			"fonts/plex.woff2": {Data: []byte("wOF2 already compressed")},
		},
		Guard: Guard{Tailscale: func() string { return "" }},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func do(h http.Handler, method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method != "GET" && method != "HEAD" {
		r.Header.Set("Content-Type", "application/json") // as the dashboard sends
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// profileJSON is a whole "profiles" patch with the default profile changed by fn.
func profileJSON(fn func(*settings.Profile)) string {
	p := settings.DefaultProfile()
	fn(&p)
	b, _ := json.Marshal(map[string]any{"profiles": map[string]settings.Profile{"default": p}})
	return string(b)
}

func TestSettingsPatchValidatesAndMerges(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	if w := do(h, "PATCH", "/api/settings", `{"live":{"fps":5}}`); w.Code != 200 {
		t.Fatalf("valid patch: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PATCH", "/api/settings", profileJSON(func(p *settings.Profile) { p.Look.EV = 0.7 })); !strings.Contains(w.Body.String(), `"applied":[`) {
		t.Errorf("save reply doesn't say how it was applied: %s", w.Body)
	}
	if w := do(h, "PATCH", "/api/settings", profileJSON(func(p *settings.Profile) { p.Look.EV = 9 })); w.Code != 400 {
		t.Errorf("out-of-range patch: %d", w.Code)
	}
	if w := do(h, "PATCH", "/api/settings", `{"live":{"nonsense":1}}`); w.Code != 400 {
		t.Errorf("unknown field: %d", w.Code)
	}
	got := s.Settings.Get()
	if got.Profiles["default"].Look.EV != 0.7 || got.Live.FPS != 5 || got.Live.BitrateKbps != 2000 {
		t.Errorf("after patches: %+v", got)
	}
	if w := do(h, "DELETE", "/api/settings", ""); w.Code != 405 {
		t.Errorf("DELETE /api/settings: %d", w.Code)
	}
}

func TestProfilesAndPeriodsAreReplacedWhole(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	night := settings.DefaultProfile()
	night.Look.EV = 1
	body, _ := json.Marshal(map[string]any{
		"profiles":       map[string]settings.Profile{"day": settings.DefaultProfile(), "night": night},
		"defaultProfile": "day",
		"periods": []settings.Period{
			{Start: "18:00", End: "12:00", Profile: "day", Photos: true, IntervalMin: 10},
			{Start: "12:00", End: "18:00", Profile: "night", Photos: true, IntervalMin: 30, MinLux: 5},
		},
	})
	if w := do(h, "PATCH", "/api/settings", string(body)); w.Code != 200 {
		t.Fatalf("schedule patch: %d %s", w.Code, w.Body)
	}
	got := s.Settings.Get()
	if _, ok := got.Profiles["default"]; ok || len(got.Profiles) != 2 {
		t.Errorf("profiles merged instead of replaced: %v", got.Profiles)
	}
	// Fewer periods: no leftovers of the removed ones or of their fields.
	one := `{"periods":[{"start":"06:00","end":"22:00","profile":"night","photos":false,"intervalMin":60}]}`
	if w := do(h, "PATCH", "/api/settings", one); w.Code != 200 {
		t.Fatalf("one period: %d %s", w.Code, w.Body)
	}
	if p := s.Settings.Get().Periods; len(p) != 1 || p[0].MinLux != 0 || p[0].Profile != "night" {
		t.Errorf("periods = %+v", p)
	}
	overlap := `{"periods":[{"start":"06:00","end":"22:00","profile":"day","intervalMin":10},{"start":"21:00","end":"23:00","profile":"day","intervalMin":10}]}`
	if w := do(h, "PATCH", "/api/settings", overlap); w.Code != 400 || !strings.Contains(w.Body.String(), "overlap") {
		t.Errorf("overlapping periods: %d %s", w.Code, w.Body)
	}
	if st := do(h, "GET", "/api/state", ""); !strings.Contains(st.Body.String(), `"activeProfile":`) {
		t.Errorf("state doesn't report the active profile: %s", st.Body)
	}
}

func TestDashboardStopIsDeliveredOnce(t *testing.T) {
	h := newTestServer(t).Handler()
	phone := []string{"X-Dashboard-Id", "phone-tab-1234", "X-Dashboard-Activity", "focus"}
	do(h, "GET", "/api/state", "", phone...)
	if w := do(h, "POST", "/api/dashboards/stop", `{"ids":["phone-tab-1234"]}`); !strings.Contains(w.Body.String(), `"stopped":1`) {
		t.Fatalf("stop: %s", w.Body)
	}
	if w := do(h, "GET", "/api/state", "", phone...); w.Code != http.StatusGone {
		t.Errorf("stopped dashboard got %d, want 410", w.Code)
	}
	if w := do(h, "GET", "/api/state", "", phone...); w.Code != 200 {
		t.Errorf("stopped dashboard locked out: %d", w.Code)
	}
}

func TestPageIsGzippedAndRevalidated(t *testing.T) {
	h := newTestServer(t).Handler()
	w := do(h, "GET", "/", "", "Accept-Encoding", "gzip")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page: %d %v", w.Code, w.Header())
	}
	zr, _ := gzip.NewReader(w.Body)
	if body, _ := io.ReadAll(zr); !strings.Contains(string(body), "Pi Camera") {
		t.Errorf("page body %q", body)
	}
	if w := do(h, "GET", "/fonts/plex.woff2", "", "Accept-Encoding", "gzip"); w.Header().Get("Content-Encoding") != "" || w.Body.String() != "wOF2 already compressed" {
		t.Errorf("a file gzip can't shrink is sent as is: %v %q", w.Header(), w.Body)
	}
	if w2 := do(h, "GET", "/", "", "If-None-Match", w.Header().Get("ETag")); w2.Code != http.StatusNotModified {
		t.Errorf("revalidation: %d", w2.Code)
	}
	if w := do(h, "GET", "/nope.js", ""); w.Code != 404 {
		t.Errorf("unknown file: %d", w.Code)
	}
	// The dashboard's own addresses get the page; files and unknown paths don't.
	for _, p := range []string{"/live", "/photos", "/photos/2026-10-03", "/photo/20261003-120000", "/play/last-24h", "/settings/camera"} {
		if w := do(h, "GET", p, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Pi Camera") {
			t.Errorf("%s: %d, want the page", p, w.Code)
		}
	}
	for _, p := range []string{"/photos/20261003-120000.jpg", "/nowhere"} {
		if w := do(h, "GET", p, ""); w.Code != 404 {
			t.Errorf("%s: %d, want 404 (no such photo / no such screen)", p, w.Code)
		}
	}
}

func TestFocusReportsCameraReading(t *testing.T) {
	w := do(newTestServer(t).Handler(), "GET", "/api/focus", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"score":12.5`) || !strings.Contains(w.Body.String(), `"frameWidth":2592`) {
		t.Errorf("focus: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"limits":{"minW":96,"minH":72,"defW":480,"defH":360}`) {
		t.Errorf("focus limits missing: %s", w.Body)
	}
}

func TestPhotoNamesAreChecked(t *testing.T) {
	h := newTestServer(t).Handler()
	for _, p := range []string{"/photos/../settings.json", "/photos/x.jpg", "/api/photos/../../etc"} {
		// 404, or the router's redirect to the cleaned path: never a file.
		if w := do(h, "GET", p, ""); w.Code != 404 && w.Code != http.StatusTemporaryRedirect {
			t.Errorf("%s: %d, want 404 or a redirect", p, w.Code)
		}
	}
}

func TestDeviceLabel(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0 Safari/537.36": "Chrome on Mac",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 HeadlessChrome/131.0":       "Headless Chrome on Mac",
		"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36":          "Chrome on Android",
		"tintype-agent/picam":     "picam (agent)",
		"tintype-agent/":          "Browser",
		"tintype-agent/Bad Name!": "Browser",
		"curl/8.5.0":              "Browser",
	}
	for ua, want := range cases {
		if got := deviceLabel(ua); got != want {
			t.Errorf("deviceLabel(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestEveryChangeCanBeUndoneFromAnyDashboard(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	phone := []string{"X-Dashboard-Id", "phone-tab-1234", "User-Agent", "Mozilla/5.0 (Linux; Android 14) Chrome/131.0 Mobile"}
	w := do(h, "PATCH", "/api/settings", profileJSON(func(p *settings.Profile) { p.Look.EV, p.Look.Contrast = 1.7, 1.8 }), phone...)
	var view struct {
		Change struct {
			ID int
			By struct{ Device, Dashboard string }
		}
	}
	json.Unmarshal(w.Body.Bytes(), &view)
	if view.Change.ID == 0 || view.Change.By.Device != "Chrome on Android" || view.Change.By.Dashboard != "phone-tab-1234" {
		t.Fatalf("PATCH reply doesn't describe the change: %s", w.Body)
	}
	// Another dashboard sees it in the state and undoes it.
	if st := do(h, "GET", "/api/state", ""); !strings.Contains(st.Body.String(), `"dashboard":"phone-tab-1234"`) {
		t.Errorf("state doesn't list the change: %s", st.Body)
	}
	w = do(h, "POST", "/api/settings/undo", fmt.Sprintf(`{"id":%d}`, view.Change.ID), "X-Dashboard-Id", "mac-tab-123456")
	if w.Code != 200 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if l := s.Settings.Get().Profiles["default"].Look; l.EV != 0 || l.Contrast != 1 {
		t.Errorf("after undo: ev %v contrast %v", l.EV, l.Contrast)
	}
	if w := do(h, "POST", "/api/settings/undo", `{"id":12345}`); w.Code != 400 {
		t.Errorf("undo of an unknown change: %d", w.Code)
	}
}

func TestPhotoBatch(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	var names []string
	for i := 0; i < 3; i++ {
		p, err := s.Photos.Capture("timelapse", func(jpeg, thumb, _ string) (photos.Shot, error) {
			return photos.Shot{}, os.WriteFile(jpeg, []byte("x"), 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, p.Name)
	}
	body := func(action string, ns ...string) string {
		b, _ := json.Marshal(map[string]any{"action": action, "names": ns})
		return string(b)
	}
	if w := do(h, "POST", "/api/photos/batch", body("archive", names[0], names[1])); !strings.Contains(w.Body.String(), `"done":2`) {
		t.Fatalf("archive: %s", w.Body)
	}
	w := do(h, "GET", "/api/photos", "")
	if !strings.Contains(w.Body.String(), `"`+names[0]+`",`) || !strings.Contains(w.Body.String(), `true,0,0,""]`) {
		t.Errorf("list doesn't flag archived photos: %s", w.Body)
	}
	if w := do(h, "GET", "/photos/"+names[0]+".jpg", ""); w.Code != 200 {
		t.Errorf("archived photo not served: %d", w.Code)
	}
	if w := do(h, "POST", "/api/photos/batch", body("unarchive", names[0])); !strings.Contains(w.Body.String(), `"done":1`) {
		t.Errorf("unarchive: %s", w.Body)
	}
	if w := do(h, "POST", "/api/photos/batch", body("delete", names...)); !strings.Contains(w.Body.String(), `"done":3`) {
		t.Errorf("delete: %s", w.Body)
	}
	for _, bad := range []string{body("archive", "../../etc/passwd"), body("explode", "20261002-101010"), `{"action":"delete","names":[]}`} {
		if w := do(h, "POST", "/api/photos/batch", bad); w.Code != 400 {
			t.Errorf("%s: %d, want 400", bad, w.Code)
		}
	}
}

func TestPresetPreviews(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	w := do(h, "GET", "/api/presets", "")
	var list struct {
		Presets []presets.Preset `json:"presets"`
		Preview presets.State    `json:"preview"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Presets) != len(presets.All) || list.Preview.Taken != 0 {
		t.Fatalf("list: %v %s", err, w.Body)
	}
	if w := do(h, "POST", "/api/presets/preview", `{"profile":"nope"}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown profile: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/presets/preview", `{"profile":"default"}`); w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for srv.Presets.State().Taken == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := srv.Presets.State(); st.Taken == 0 || st.Done != len(presets.All) || st.Running {
		t.Fatalf("after the run: %+v", st)
	}
	// The black-and-white preset's photo was taken with saturation 0.
	if w := do(h, "GET", "/api/presets/preview/mono.jpg", ""); w.Code != 200 || w.Body.String() != "default saturation 0" {
		t.Errorf("mono preview: %d %q", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/presets/preview/mono-thumb.jpg", ""); w.Code != 200 {
		t.Errorf("thumbnail: %d", w.Code)
	}
	if w := do(h, "GET", "/api/presets/preview/..%2Fsettings.jpg", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown preset image: %d", w.Code)
	}
}

func TestPresetPreviewsWaitForTheTimelapse(t *testing.T) {
	srv := newTestServer(t)
	srv.Timelapse = fakeSchedule{next: time.Now().Add(20 * time.Second).Unix()}
	if w := do(srv.Handler(), "POST", "/api/presets/preview", `{"profile":"default"}`); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), "timelapse photo is due") {
		t.Errorf("close to a timelapse photo: %d %s", w.Code, w.Body)
	}
}

// A browser's copy of the photo list from before a restart is never "not
// modified": the list's version counts from zero again at every start.
func TestPhotoListETagNamesTheRun(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	w := do(h, "GET", "/api/photos", "")
	etag := w.Header().Get("ETag")
	if w := do(h, "GET", "/api/photos", "", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Fatalf("same list, same run: %d, want 304", w.Code)
	}
	old := fmt.Sprintf(`"p%d"`, s.Photos.Version()) // the same version, from an earlier run
	if w := do(h, "GET", "/api/photos", "", "If-None-Match", old); w.Code != http.StatusOK {
		t.Errorf("ETag %s from another run: %d, want 200", old, w.Code)
	}
}

// Each frame carries its period's profile (none = the default one); skip=
// leaves periods out of the list. Photos are listed whether or not they
// have an H.264 frame (players draw previews: RFD 0013).
func TestTimelapsePeriods(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	for _, prof := range []string{"", "night", "default"} {
		if _, err := s.Photos.Capture("timelapse", func(jpeg, thumb, preview string) (photos.Shot, error) {
			os.WriteFile(preview, []byte("preview"), 0o644)
			return photos.Shot{Width: 2592, Height: 1936, Profile: prof}, os.WriteFile(jpeg, []byte("x"), 0o644)
		}); err != nil {
			t.Fatal(err)
		}
	}
	type list struct {
		Frames   [][]any
		Profiles []string
		Bytes    int64
	}
	get := func(q string) list {
		var l list
		if err := json.Unmarshal(do(h, "GET", "/api/timelapse?"+q, "").Body.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	all := get("")
	if all.Bytes != 3*int64(len("preview")) {
		t.Errorf("previews' size: %+v", all)
	}
	if len(all.Frames) != 3 || fmt.Sprint(all.Profiles) != "[default night]" || all.Frames[0][2] != "default" || all.Frames[1][2] != "night" {
		t.Fatalf("all: %v, profiles %v", all.Frames, all.Profiles)
	}
	day := get("skip=night")
	if len(day.Frames) != 2 || fmt.Sprint(day.Profiles) != "[default night]" {
		t.Errorf("skip=night: %d frames, profiles %v", len(day.Frames), day.Profiles)
	}
}

// Days and plantings are settings like the others.
func TestPlantingSettings(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	w := do(h, "PATCH", "/api/settings", `{"days":{"start":"18:02","scope":"all"},"plantings":[{"name":"Tomatoes","day1":"2026-09-26"}]}`)
	if w.Code != 200 {
		t.Fatalf("PATCH: %d %s", w.Code, w.Body)
	}
	st := s.Settings.Get()
	if st.Days.Start != "18:02" || len(st.Plantings) != 1 || st.Plantings[0].Day1 != "2026-09-26" {
		t.Errorf("saved %+v %+v", st.Days, st.Plantings)
	}
	if w := do(h, "PATCH", "/api/settings", `{"plantings":[{"name":"a","day1":"2026-09-01"},{"name":"b","day1":"2026-10-01"}]}`); w.Code != 400 || !strings.Contains(w.Body.String(), "only one planting") {
		t.Errorf("two running plantings: %d %s", w.Code, w.Body)
	}
	// A planting sent replaces the list: a new one doesn't inherit an old one's end.
	if w := do(h, "PATCH", "/api/settings", `{"plantings":[{"name":"Tomatoes","day1":"2026-09-26","end":"2026-10-01"},{"name":"Next","day1":"2026-10-02"}]}`); w.Code != 200 {
		t.Fatalf("end and start: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PATCH", "/api/settings", `{"plantings":[{"name":"Next","day1":"2026-10-02"}]}`); w.Code != 200 || len(s.Settings.Get().Plantings) != 1 || s.Settings.Get().Plantings[0].End != "" {
		t.Errorf("replace: %d %+v", w.Code, s.Settings.Get().Plantings)
	}
	if w := do(h, "PATCH", "/api/settings", `{"plantings":[{"name":"Tomatoes","day1":"2026-09-26"}]}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	var got struct{ Settings settings.Settings }
	if err := json.Unmarshal(do(h, "GET", "/api/settings", "").Body.Bytes(), &got); err != nil || got.Settings.Days.Start != "18:02" ||
		len(got.Settings.Plantings) != 1 || got.Settings.Plantings[0].Name != "Tomatoes" {
		t.Errorf("GET: %v %+v %+v", err, got.Settings.Days, got.Settings.Plantings)
	}
}

func TestStorageWithoutCopies(t *testing.T) {
	h := newTestServer(t).Handler()
	if w := do(h, "POST", "/api/storage/test", ""); w.Code != 404 {
		t.Fatalf("test without storage: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/storage/test", ""); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	var st map[string]any
	json.Unmarshal(do(h, "GET", "/api/state", "").Body.Bytes(), &st)
	if v, ok := st["copies"]; !ok || v != nil {
		t.Fatalf("state copies = %v (present %v), want null", v, ok)
	}
}

func TestMetrics(t *testing.T) {
	s := newTestServer(t)
	s.Health = &health.Checker{StatePath: filepath.Join(t.TempDir(), "h.json")}
	s.Health.Record(errors.New("camera configuration failed"))
	s.Health.Record(errors.New("camera configuration failed"))
	w := do(s.Handler(), "GET", "/metrics", "")
	body := w.Body.String()
	for _, want := range []string{
		"# TYPE tintype_info gauge", `tintype_info{version=`,
		"tintype_camera_ok 0", "tintype_camera_checked 1", "tintype_camera_failures 2",
		`tintype_heal_actions{action="reboot"} 0`, "tintype_heal_gave_up 0",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Count(body, "# TYPE tintype_heal_actions gauge") != 1 {
		t.Errorf("TYPE repeated for a labelled metric:\n%s", body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content type %q", ct)
	}
}

// The server numbers the photos' days: the photo list and the
// timelapse frames carry each one's Day and planting, the list's ETag changes
// with the plantings, and the state says today's Day.
func TestPhotosCarryTheirPlantingDay(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	if _, err := s.Photos.Capture("timelapse", func(jpeg, thumb, preview string) (photos.Shot, error) {
		os.WriteFile(preview, []byte("preview"), 0o644)
		return photos.Shot{Width: 2592, Height: 1936}, os.WriteFile(jpeg, []byte("x"), 0o644)
	}); err != nil {
		t.Fatal(err)
	}
	rows := func() ([][]any, [][]any) {
		var p struct{ Photos [][]any }
		var f struct{ Frames [][]any }
		if err := json.Unmarshal(do(h, "GET", "/api/photos", "").Body.Bytes(), &p); err != nil || len(p.Photos) != 1 {
			t.Fatalf("photos: %v %v", err, p)
		}
		if err := json.Unmarshal(do(h, "GET", "/api/timelapse?from=0", "").Body.Bytes(), &f); err != nil || len(f.Frames) != 1 {
			t.Fatalf("frames: %v %v", err, f)
		}
		return p.Photos, f.Frames
	}
	p, f := rows()
	if len(p[0]) != 8 || p[0][7] != "" || p[0][5] != 0.0 || p[0][6] != 0.0 || len(f[0]) != 5 || f[0][3] != 0.0 || f[0][4] != 0.0 {
		t.Errorf("no planting: %v %v", p[0], f[0])
	}
	var st struct{ PlantingNow any }
	json.Unmarshal(do(h, "GET", "/api/state", "").Body.Bytes(), &st)
	if st.PlantingNow != nil {
		t.Errorf("no planting running: plantingNow %v", st.PlantingNow)
	}
	etag := do(h, "GET", "/api/photos", "").Header().Get("ETag")

	start := func(ago int) {
		day1 := s.Settings.Get().DayOf(time.Now().AddDate(0, 0, -ago))
		if w := do(h, "PATCH", "/api/settings", fmt.Sprintf(`{"plantings":[{"name":"Basil","day1":%q}]}`, day1)); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	start(2)
	if w := do(h, "GET", "/api/photos", "", "If-None-Match", etag); w.Code != 200 {
		t.Errorf("a new planting renumbers the list: %d, want 200", w.Code)
	}
	p, f = rows()
	if p[0][5] != 3.0 || p[0][6] != 1.0 || f[0][3] != 3.0 || f[0][4] != 1.0 {
		t.Errorf("Day 3 of planting 1: %v %v", p[0], f[0])
	}
	json.Unmarshal(do(h, "GET", "/api/state", "").Body.Bytes(), &st)
	if now, _ := st.PlantingNow.(map[string]any); now["name"] != "Basil" || now["day"] != 3.0 {
		t.Errorf("plantingNow: %v", st.PlantingNow)
	}
	var v struct{ PlantingNow map[string]any }
	json.Unmarshal(do(h, "GET", "/api/settings", "").Body.Bytes(), &v)
	if v.PlantingNow["day"] != 3.0 {
		t.Errorf("settings plantingNow: %v", v.PlantingNow)
	}
	// A planting that starts tomorrow: nothing in it yet, and today is not its Day.
	start(-1)
	p, _ = rows()
	json.Unmarshal(do(h, "GET", "/api/state", "").Body.Bytes(), &st)
	if now, _ := st.PlantingNow.(map[string]any); p[0][5] != 0.0 || now["day"] != 0.0 || now["name"] != "Basil" {
		t.Errorf("planting not started: %v, plantingNow %v", p[0], st.PlantingNow)
	}
}
