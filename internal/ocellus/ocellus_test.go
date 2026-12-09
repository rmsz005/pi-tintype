package ocellus

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOcellus answers ocellus's protocol on a Unix socket and records what it got.
type fakeOcellus struct {
	mu      sync.Mutex
	lines   []string
	ln      net.Listener
	dropped bool
	// STILL behaviour: what ocellus before preview-height does (refuse the
	// option), and the preview size a newer one reports.
	refuseHeight bool
	previewSize  string
}

func startFake(t *testing.T) (*fakeOcellus, string) {
	dir, err := os.MkdirTemp("/tmp", "ocellus") // short: macOS limits socket paths to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ocellus.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeOcellus{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f, path
}

func (f *fakeOcellus) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		f.mu.Lock()
		f.lines = append(f.lines, line)
		drop := line == "DROP" && !f.dropped
		f.dropped = f.dropped || drop
		f.mu.Unlock()
		switch {
		case drop: // ocellus restarted mid-command, once
			return
		case strings.HasPrefix(line, "SET bogus"):
			conn.Write([]byte("ERR unknown setting bogus\n"))
		case strings.HasPrefix(line, "SET"):
			conn.Write([]byte("OK\n"))
		case strings.HasPrefix(line, "STILL") && f.refuseHeight && strings.Contains(line, "preview-height="):
			conn.Write([]byte("ERR unknown STILL option preview-height\n"))
		case strings.HasPrefix(line, "STILL"):
			conn.Write([]byte("OK width=2592 height=1936 exposure=5688 gain=2 lux=3150 colourtemp=4500 colourgains=1.36,1.42 sharpness=16.5 ms=2875" + f.previewSize + "\n"))
		default:
			conn.Write([]byte("OK model=ov5647\n"))
		}
	}
}

func (f *fakeOcellus) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.lines...)
}

func TestClientReappliesSettingsAndReconnects(t *testing.T) {
	f, path := startFake(t)
	c := &Client{Path: path, OnConnect: func() map[string]string { return map[string]string{"ev": "0", "awb": "auto"} }}
	if reply, err := c.Command("STATUS", time.Second); err != nil || ParseKV(reply)["model"] != "ov5647" {
		t.Fatalf("STATUS: %q %v", reply, err)
	}
	// The connection breaks mid-command: the client reconnects and retries.
	if _, err := c.Command("DROP", time.Second); err != nil {
		t.Fatalf("no reconnect: %v", err)
	}
	sets := 0
	for _, l := range f.got() {
		if l == "SET awb=auto ev=0" {
			sets++
		}
	}
	if sets != 2 {
		t.Errorf("settings applied %d times, want once per connection (2): %v", sets, f.got())
	}
	var ce *Error
	if err := c.Set(map[string]string{"bogus": "1"}); err == nil || !asError(err, &ce) {
		t.Errorf("ocellus's own error not reported as *Error: %v", err)
	}
}

func TestStillParsesTheReply(t *testing.T) {
	_, path := startFake(t)
	c := &Client{Path: path}
	st, err := c.Still("/p/a.jpg", "/p/thumbs/a.jpg", "", 0, 0, 93, Box{0.5, 0.6, 0.2, 0.3})
	if err != nil {
		t.Fatal(err)
	}
	want := Still{Width: 2592, Height: 1936, ExposureUs: 5688, Gain: 2, Lux: 3150, ColourTemp: 4500,
		ColourGains: [2]float64{1.36, 1.42}, Sharpness: 16.5, Ms: 2875}
	if st != want {
		t.Errorf("still = %+v\nwant    %+v", st, want)
	}
}

// The fixed preview size is asked for, and the size ocellus reports is read.
func TestStillPreviewSize(t *testing.T) {
	f, path := startFake(t)
	f.previewSize = " previewwidth=1280 previewheight=960"
	c := &Client{Path: path}
	st, err := c.Still("/p/a.jpg", "/p/t/a.jpg", "/p/p/a.jpg", 1280, 960, 93, Box{})
	if err != nil || st.PreviewWidth != 1280 || st.PreviewHeight != 960 {
		t.Fatalf("still = %+v, %v", st, err)
	}
	if l := f.got(); len(l) != 1 || !strings.HasSuffix(l[0], " preview=/p/p/a.jpg preview-width=1280 preview-height=960") {
		t.Errorf("sent %q", l)
	}
	// A reply without the size (older ocellus): zero, for the caller to read the file.
	f.previewSize = ""
	if st, err = c.Still("/p/a.jpg", "/p/t/a.jpg", "/p/p/a.jpg", 1280, 960, 93, Box{}); err != nil || st.PreviewWidth != 0 || st.PreviewHeight != 0 {
		t.Errorf("no size in the reply: %+v, %v", st, err)
	}
	// No preview asked for: no preview options sent.
	f2, path2 := startFake(t)
	if _, err := (&Client{Path: path2}).Still("/p/a.jpg", "-", "", 1280, 960, 93, Box{}); err != nil || strings.Contains(f2.got()[0], "preview") {
		t.Errorf("sent %q (%v)", f2.got(), err)
	}
}

// An ocellus that refuses preview-height (it refuses before touching the
// camera) is asked again without it: the photo is still taken.
func TestStillWithOlderOcellus(t *testing.T) {
	f, path := startFake(t)
	f.refuseHeight = true
	c := &Client{Path: path}
	st, err := c.Still("/p/a.jpg", "/p/t/a.jpg", "/p/p/a.jpg", 1280, 960, 93, Box{})
	if err != nil || st.Width != 2592 || st.PreviewWidth != 0 {
		t.Fatalf("still = %+v, %v", st, err)
	}
	l := f.got()
	if len(l) != 2 || !strings.Contains(l[0], "preview-height=960") || strings.Contains(l[1], "preview-height") || !strings.HasSuffix(l[1], "preview-width=1280") {
		t.Errorf("sent %q", l)
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	*target = e
	return ok
}

func TestInfoFromStatus(t *testing.T) {
	if i := InfoFrom(ParseKV("version=v0.2.0 protocol=1 model=ov5647")); !i.Compatible() || i.Version != "v0.2.0" {
		t.Errorf("current ocellus: %+v", i)
	}
	if i := InfoFrom(ParseKV("version=v0.9.0 protocol=2")); !i.Compatible() {
		t.Errorf("protocol 2 should be compatible: %+v", i)
	}
	if i := InfoFrom(ParseKV("version=v9.0.0 protocol=3")); i.Compatible() {
		t.Errorf("a newer protocol than tintype speaks should not be compatible: %+v", i)
	}
	if i := InfoFrom(ParseKV("model=ov5647 running=0")); i.Compatible() || i.Protocol != 0 {
		t.Errorf("a ocellus from before versions must not look compatible: %+v", i)
	}
}

func TestFocusLimitsFromStatus(t *testing.T) {
	got := FocusLimitsFrom(ParseKV("version=v0.9.0 protocol=2 focusminw=64 focusminh=48 focusdefw=320 focusdefh=240"))
	if want := (FocusLimits{MinW: 64, MinH: 48, DefW: 320, DefH: 240}); got != want {
		t.Errorf("reported limits: %+v, want %+v", got, want)
	}
	// Older ocellus (no fields), garbage, or a default below the minimum: the fallback.
	for _, st := range []string{"version=v0.2.0 protocol=1 model=ov5647", "focusminw=x focusminh=0 focusdefw=-1", "focusminw=500 focusminh=400 focusdefw=480 focusdefh=360"} {
		if got := FocusLimitsFrom(ParseKV(st)); got != FallbackFocusLimits {
			t.Errorf("%q: %+v, want the fallback %+v", st, got, FallbackFocusLimits)
		}
	}
	if got := FocusLimitsFrom(nil); got != FallbackFocusLimits {
		t.Errorf("no status: %+v", got)
	}
}
