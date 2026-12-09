// Package ocellus is the client for ocellus's Unix-socket protocol (see
// ocellus/src/main.cpp). It speaks the protocol and nothing else: what to set
// and when is decided by its callers.
package ocellus

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// ProtocolVersion is the ocellus protocol this client speaks (kProtocolVersion
// in ocellus/src/protocol.h). ocellus versions before it was introduced report none (0).
// Protocol 2 only removed FRAME, which tintype stopped using, so 1 works too.
const (
	ProtocolVersion    = 2
	MinProtocolVersion = 1
)

const (
	Socket = "/run/ocellus/ocellus.sock"
	// Written by ocellus during focus assist (see FOCUS in ocellus/src/protocol.h).
	FocusImagePath    = "/run/ocellus/focus.jpg"
	FocusOverviewPath = "/run/ocellus/focus-overview.jpg"
)

// FocusImage is the file ocellus writes the focus crop (or, with overview,
// the whole current frame) to.
func FocusImage(overview bool) string {
	path := FocusImagePath
	if overview {
		path = FocusOverviewPath
	}
	return path
}

type Client struct {
	Path string // socket path; "" = Socket

	// OnConnect returns every setting to (re)apply on each new connection,
	// e.g. after ocellus restarted. Set it before first use.
	OnConnect func() map[string]string

	mu   sync.Mutex // serialises the control connection
	conn net.Conn
	r    *bufio.Reader

	statusMu  sync.Mutex
	status    map[string]string // last STATUS reply, refreshed by Watch
	statusAt  time.Time
	statusErr error
}

// ParseKV parses "k=v k=v ..." replies.
func ParseKV(s string) map[string]string {
	m := map[string]string{}
	for _, f := range strings.Fields(s) {
		if k, v, ok := strings.Cut(f, "="); ok {
			m[k] = v
		}
	}
	return m
}

func formatSet(kv map[string]string) string {
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("SET")
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%s", k, kv[k])
	}
	return b.String()
}

// roundTrip sends one line on conn and reads one reply line.
func roundTrip(conn net.Conn, r *bufio.Reader, line string, timeout time.Duration) (string, error) {
	conn.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(conn, "%s\n", line); err != nil {
		return "", err
	}
	reply, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	reply = strings.TrimSpace(reply)
	if rest, ok := strings.CutPrefix(reply, "ERR "); ok {
		return "", &Error{rest}
	}
	return strings.TrimSpace(strings.TrimPrefix(reply, "OK")), nil
}

// Error is an error reported by ocellus itself (the connection is fine).
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Command runs a control command, reconnecting once if the connection broke.
func (c *Client) Command(line string, timeout time.Duration) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if c.conn == nil {
			if err := c.connectLocked(); err != nil {
				return "", err
			}
		}
		reply, err := roundTrip(c.conn, c.r, line, timeout)
		var ce *Error
		if err == nil || errors.As(err, &ce) {
			return reply, err
		}
		lastErr = err
		c.conn.Close()
		c.conn = nil
	}
	return "", lastErr
}

func (c *Client) connectLocked() error {
	conn, err := c.dial()
	if err != nil {
		return fmt.Errorf("camera service not running: %w", err)
	}
	c.conn, c.r = conn, bufio.NewReader(conn)
	if c.OnConnect != nil {
		if _, err := roundTrip(c.conn, c.r, formatSet(c.OnConnect()), 10*time.Second); err != nil {
			sdlog.Errorf("ocellus: applying settings after connect: %v", err)
		}
	}
	return nil
}

func (c *Client) dial() (net.Conn, error) {
	if c.Path != "" {
		return net.DialTimeout("unix", c.Path, 2*time.Second)
	}
	return net.DialTimeout("unix", Socket, 2*time.Second)
}

// Set changes settings (SET k=v ...); an empty map is a no-op.
func (c *Client) Set(kv map[string]string) error {
	if len(kv) == 0 {
		return nil
	}
	_, err := c.Command(formatSet(kv), 10*time.Second)
	return err
}

// Box is a region of the frame as fractions 0..1: centre X, Y and size W, H
// (W, H = 0: ocellus's default size).
type Box struct{ X, Y, W, H float64 }

// Still is what ocellus reports about a photo it took.
type Still struct {
	Width, Height int
	ExposureUs    float64
	Gain          float64
	Lux           float64
	ColourTemp    float64
	ColourGains   [2]float64
	Sharpness     float64 // at the requested box
	Ms            int     // total time taken
	// The preview's size as ocellus wrote it; 0 when the reply has none
	// (older ocellus, or no preview): read the file's header instead.
	PreviewWidth, PreviewHeight int
}

// Still takes a photo on its own connection, so it doesn't block the control
// connection for the second or two it takes. Its sharpness is measured in box.
// With a preview path, ocellus also writes a preview: exactly
// previewWidth x previewHeight when both are set and the live frame is that
// large, else at most previewWidth wide (older versions ignore it: check the
// file).
func (c *Client) Still(jpegPath, thumbPath, previewPath string, previewWidth, previewHeight, quality int, box Box) (Still, error) {
	line := fmt.Sprintf("STILL %s %s %d %.4f %.4f %.4f %.4f", jpegPath, thumbPath, quality, box.X, box.Y, box.W, box.H)
	if previewPath != "" {
		line += fmt.Sprintf(" preview=%s preview-width=%d", previewPath, previewWidth)
	}
	withHeight := line
	if previewPath != "" && previewHeight > 0 {
		withHeight += fmt.Sprintf(" preview-height=%d", previewHeight)
	}
	reply, err := c.stillRoundTrip(withHeight)
	// An ocellus from before preview-height refuses the whole command, before
	// touching the camera: ask again without it (a preview of its own size).
	var oe *Error
	if errors.As(err, &oe) && withHeight != line && strings.Contains(oe.msg, "unknown STILL option preview-height") {
		reply, err = c.stillRoundTrip(line)
	}
	if err != nil {
		return Still{}, err
	}
	kv := ParseKV(reply)
	st := Still{
		Width: int(num(kv, "width")), Height: int(num(kv, "height")),
		ExposureUs: num(kv, "exposure"), Gain: num(kv, "gain"), Lux: num(kv, "lux"),
		ColourTemp: num(kv, "colourtemp"), Sharpness: num(kv, "sharpness"), Ms: int(num(kv, "ms")),
		PreviewWidth: int(num(kv, "previewwidth")), PreviewHeight: int(num(kv, "previewheight")),
	}
	if r, b, ok := strings.Cut(kv["colourgains"], ","); ok {
		st.ColourGains[0], _ = strconv.ParseFloat(r, 64)
		st.ColourGains[1], _ = strconv.ParseFloat(b, 64)
	}
	return st, nil
}

func (c *Client) stillRoundTrip(line string) (string, error) {
	conn, err := c.dial()
	if err != nil {
		return "", fmt.Errorf("camera service not running: %w", err)
	}
	defer conn.Close()
	return roundTrip(conn, bufio.NewReader(conn), line, 40*time.Second)
}

// FocusReading is one focus-assist measurement (see FOCUS in ocellus/src/main.cpp).
type FocusReading struct {
	Seq           int
	Score, Mean   float64 // sharpness and mean brightness in the box
	Width, Height float64 // measured area, sensor pixels
	Motion        float64
	Stable        bool
	X, Y          float64 // where the (tracked) box is now
	Tracking      float64
	PreviewScale  float64
}

// Focus keeps focus assist running for a few seconds (a lease) on box and
// returns the latest measurement.
func (c *Client) Focus(box Box) (FocusReading, error) {
	reply, err := c.Command(fmt.Sprintf("FOCUS %.4f %.4f %.4f %.4f", box.X, box.Y, box.W, box.H), 5*time.Second)
	if err != nil {
		return FocusReading{}, err
	}
	kv := ParseKV(reply)
	return FocusReading{
		Seq: int(num(kv, "seq")), Score: num(kv, "score"), Mean: num(kv, "mean"),
		Width: num(kv, "width"), Height: num(kv, "height"), Motion: num(kv, "motion"), Stable: kv["stable"] == "1",
		X: num(kv, "x"), Y: num(kv, "y"), Tracking: num(kv, "tracking"), PreviewScale: num(kv, "preview"),
	}, nil
}

// Autofocus runs one autofocus scan (cameras with a focus motor).
// Wake starts the camera ahead of a photo (WAKE; ocellus 0.3+). An older
// ocellus answers "unknown command": then the photo just starts it, as before.
func (c *Client) Wake() error {
	_, err := c.Command("WAKE", 5*time.Second)
	return err
}

func (c *Client) Autofocus() error {
	_, err := c.Command("AF", 5*time.Second)
	return err
}

func num(kv map[string]string, k string) float64 {
	v, _ := strconv.ParseFloat(kv[k], 64)
	return v
}

// OpenStream returns a connection carrying ocellus's framed H.264 stream.
func (c *Client) OpenStream() (net.Conn, *bufio.Reader, error) {
	conn, err := c.dial()
	if err != nil {
		return nil, nil, err
	}
	r := bufio.NewReaderSize(conn, 256<<10)
	if _, err := roundTrip(conn, r, "STREAM", 5*time.Second); err != nil {
		conn.Close()
		return nil, nil, err
	}
	conn.SetDeadline(time.Time{})
	return conn, r, nil
}

// Watch polls ocellus's status every few seconds, forever. Besides feeding the dashboard,
// this keeps the control connection alive, so settings are re-applied promptly
// whenever ocellus restarts.
// onChange runs whenever ocellus reports a different camera or ocellus version
// (e.g. ocellus was upgraded or a camera was swapped).
func (c *Client) Watch(onChange func(status map[string]string)) {
	last := ""
	for {
		reply, err := c.Command("STATUS", 5*time.Second)
		st := ParseKV(reply)
		c.statusMu.Lock()
		c.status, c.statusErr, c.statusAt = st, err, time.Now()
		c.statusMu.Unlock()
		if id := st["model"] + " " + st["version"]; err == nil && st["model"] != "" && id != last {
			last = id
			onChange(st)
		}
		time.Sleep(3 * time.Second)
	}
}

// Info is what ocellus says about itself.
type Info struct {
	Version  string `json:"version"`  // "" before ocellus reported versions
	Protocol int    `json:"protocol"` // 0 before ocellus reported versions
	Expected int    `json:"expected"` // the protocol this client speaks
	Min      int    `json:"min"`      // the oldest protocol this client still works with
}

// Compatible reports whether this client can talk to ocellus: its protocol is
// between Min and the one this client speaks (Expected).
func (i Info) Compatible() bool { return i.Protocol >= i.Min && i.Protocol <= i.Expected }

// InfoFrom reads ocellus's version and protocol from a STATUS reply.
func InfoFrom(status map[string]string) Info {
	info := Info{Version: status["version"], Expected: ProtocolVersion, Min: MinProtocolVersion}
	info.Protocol, _ = strconv.Atoi(status["protocol"])
	return info
}

// FocusLimits are the focus box limits in sensor px; the largest box is the
// whole frame. ocellus owns them: it reports them in STATUS (focusminw,
// focusminh, focusdefw, focusdefh; see ocellus/src/focus.h), and nothing else
// (the dashboard included) keeps a copy.
type FocusLimits struct {
	MinW int `json:"minW"`
	MinH int `json:"minH"`
	DefW int `json:"defW"` // the box when none is chosen
	DefH int `json:"defH"`
}

// FallbackFocusLimits is the ONLY copy of these numbers outside ocellus. It is
// used when ocellus does not report them (older ocellus, protocol 1 or an early
// 2) and matches those versions' built-in limits.
var FallbackFocusLimits = FocusLimits{MinW: 96, MinH: 72, DefW: 480, DefH: 360}

// FocusLimitsFrom reads the focus box limits from a STATUS reply, using
// FallbackFocusLimits for any field ocellus did not report (or reported as
// nonsense: not positive, or a default below the minimum).
func FocusLimitsFrom(status map[string]string) FocusLimits {
	get := func(k string, fallback int) int {
		if v, err := strconv.Atoi(status[k]); err == nil && v > 0 {
			return v
		}
		return fallback
	}
	f, fb := FocusLimits{}, FallbackFocusLimits
	f.MinW, f.MinH = get("focusminw", fb.MinW), get("focusminh", fb.MinH)
	f.DefW, f.DefH = get("focusdefw", fb.DefW), get("focusdefh", fb.DefH)
	if f.DefW < f.MinW || f.DefH < f.MinH {
		return fb
	}
	return f
}

// LastStatus is the latest STATUS reply from Watch.
func (c *Client) LastStatus() (map[string]string, error) {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()
	if c.status == nil && c.statusErr == nil {
		return nil, errors.New("camera status not known yet")
	}
	return c.status, c.statusErr
}
