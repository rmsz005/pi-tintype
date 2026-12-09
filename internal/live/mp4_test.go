package live

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A tiny but real H.264 stream: SPS and PPS of a 640x480 Baseline stream,
// then IDR / non-IDR slices (their content doesn't matter to the muxer).
var (
	testSPS = []byte{0x67, 0x42, 0xc0, 0x1e, 0xda, 0x02, 0x80, 0xf6, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x58, 0xb9, 0x20}
	testPPS = []byte{0x68, 0xce, 0x3c, 0x80}
)

func annexB(nalus ...[]byte) []byte {
	var b []byte
	for _, n := range nalus {
		b = append(b, 0, 0, 0, 1)
		b = append(b, n...)
	}
	return b
}

type box struct {
	typ  string
	body []byte
}

// boxes splits b into its top-level boxes, failing on any size that doesn't add up.
func boxes(t *testing.T, b []byte) []box {
	t.Helper()
	var out []box
	for len(b) > 0 {
		if len(b) < 8 {
			t.Fatalf("%d stray bytes", len(b))
		}
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			t.Fatalf("box %q size %d of %d bytes", b[4:8], n, len(b))
		}
		out = append(out, box{string(b[4:8]), b[8:n]})
		b = b[n:]
	}
	return out
}

func find(t *testing.T, b []byte, path ...string) []byte {
	t.Helper()
	for _, typ := range path {
		found := false
		for _, x := range boxes(t, b) {
			if x.typ == typ {
				b, found = x.body, true
				break
			}
		}
		if !found {
			t.Fatalf("no %s box", typ)
		}
	}
	return b
}

func TestMP4InitAndFragmentsAreWellFormed(t *testing.T) {
	init := mp4Init(testSPS, testPPS, mp4TimeScale)
	top := boxes(t, init)
	if len(top) != 2 || top[0].typ != "ftyp" || top[1].typ != "moov" {
		t.Fatalf("init boxes %v", top)
	}
	tkhd := find(t, init, "moov", "trak", "tkhd")
	if w, h := binary.BigEndian.Uint32(tkhd[76:])>>16, binary.BigEndian.Uint32(tkhd[80:])>>16; w != 640 || h != 480 {
		t.Errorf("track size %dx%d, want 640x480", w, h)
	}
	find(t, init, "moov", "mvex", "trex")

	slice := []byte{0x65, 1, 2, 3, 4, 5}
	frag := mp4Fragment(nil, 7, 11250, 11250, true, [][]byte{testSPS, testPPS, slice})
	parts := boxes(t, frag)
	if len(parts) != 2 || parts[0].typ != "moof" || parts[1].typ != "mdat" {
		t.Fatalf("fragment boxes %v", parts)
	}
	trun := find(t, frag, "moof", "traf", "trun")
	dataOffset := binary.BigEndian.Uint32(trun[8:])
	sampleSize := binary.BigEndian.Uint32(trun[16:])
	moofSize := len(parts[0].body) + 8
	if int(dataOffset) != moofSize+8 {
		t.Errorf("data offset %d, want the mdat payload at %d", dataOffset, moofSize+8)
	}
	if int(sampleSize) != len(parts[1].body) {
		t.Errorf("sample size %d, mdat holds %d", sampleSize, len(parts[1].body))
	}
	if seq := binary.BigEndian.Uint32(find(t, frag, "moof", "mfhd")[4:]); seq != 7 {
		t.Errorf("sequence %d", seq)
	}
}

// fakeOcellus serves frames in ocellus's STREAM format on every OpenStream.
type fakeOcellus struct{ frames chan []byte }

func (f *fakeOcellus) OpenStream() (net.Conn, *bufio.Reader, error) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		for p := range f.frames {
			if _, err := b.Write(p); err != nil {
				return
			}
		}
	}()
	return a, bufio.NewReader(a), nil
}

func ocellusFrame(data []byte, tsUs int64, key bool) []byte {
	p := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
	p = binary.LittleEndian.AppendUint64(p, uint64(tsUs))
	if key {
		p = append(p, 1)
	} else {
		p = append(p, 0)
	}
	return append(p, data...)
}

func TestServeMP4StreamsFromTheFirstKeyframe(t *testing.T) {
	src := &fakeOcellus{frames: make(chan []byte, 16)}
	b, err := Start("127.0.0.1:0", src)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(b.ServeMP4))
	defer srv.Close()

	go func() {
		src.frames <- ocellusFrame(annexB([]byte{0x41, 9}), 0, false) // joined mid-GOP: skipped
		src.frames <- ocellusFrame(annexB(testSPS, testPPS, []byte{0x65, 1}), 1_000_000, true)
		src.frames <- ocellusFrame(annexB([]byte{0x41, 2}), 1_125_000, false)
		src.frames <- ocellusFrame(annexB([]byte{0x41, 3}), 1_250_000, false)
	}()
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if c := res.Header.Get("X-Codec"); c != "avc1.42c01e" {
		t.Errorf("codec %q", c)
	}
	// init + the keyframe and the next frame (the last waits for its successor)
	got := make([]byte, 0, 4096)
	deadline := time.Now().Add(5 * time.Second)
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) {
		n, err := res.Body.Read(buf)
		got = append(got, buf[:n]...)
		if countMoof(got) >= 2 || err == io.EOF {
			break
		}
	}
	top := boxes(t, trimPartial(got))
	var types []string
	for _, x := range top {
		types = append(types, x.typ)
	}
	want := []string{"ftyp", "moov", "moof", "mdat", "moof", "mdat"}
	if len(types) < len(want) {
		t.Fatalf("boxes %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("boxes %v, want %v", types, want)
		}
	}
	trun := find(t, u32box("moof", top[2].body), "moof", "traf", "trun")
	if d := binary.BigEndian.Uint32(trun[12:]); d != 11250 { // 125 ms at 90 kHz: the real gap to the next frame
		t.Errorf("first frame lasts %d ticks, want 11250", d)
	}
	if flags := binary.BigEndian.Uint32(trun[20:]); flags != flagsKey {
		t.Errorf("first frame flags %#x, want a keyframe", flags)
	}
}

func u32box(typ string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

func countMoof(b []byte) int {
	n := 0
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b))
		if size < 8 || size > len(b) {
			break
		}
		if string(b[4:8]) == "moof" {
			n++
		}
		b = b[size:]
	}
	return n
}

// trimPartial drops a trailing incomplete box.
func trimPartial(b []byte) []byte {
	i := 0
	for i+8 <= len(b) {
		size := int(binary.BigEndian.Uint32(b[i:]))
		if size < 8 || i+size > len(b) {
			break
		}
		i += size
	}
	return b[:i]
}

// A new picture size (another SPS) ends the stream, so the player reconnects
// and gets an initialization segment that matches.
func TestServeMP4EndsWhenThePictureSizeChanges(t *testing.T) {
	src := &fakeOcellus{frames: make(chan []byte, 16)}
	b, err := Start("127.0.0.1:0", src)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(b.ServeMP4))
	defer srv.Close()

	otherSPS := append([]byte(nil), testSPS...)
	otherSPS[5] ^= 0x10 // another size
	go func() {
		src.frames <- ocellusFrame(annexB(testSPS, testPPS, []byte{0x65, 1}), 1_000_000, true)
		src.frames <- ocellusFrame(annexB([]byte{0x41, 2}), 1_125_000, false)
		src.frames <- ocellusFrame(annexB(testSPS, testPPS, []byte{0x65, 3}), 1_250_000, true) // same size: goes on
		src.frames <- ocellusFrame(annexB(otherSPS, testPPS, []byte{0x65, 4}), 100_000, true)
	}()
	client := &http.Client{Timeout: 5 * time.Second} // fails the read if the stream doesn't end
	res, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("the stream didn't end on a new picture size: %v", err)
	}
	if n := countMoof(got); n != 2 {
		t.Errorf("%d fragments before the end, want 2", n)
	}
}
