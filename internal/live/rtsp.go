// Package live is the live view. One reader of ocellus's H.264 stream feeds
// every viewer: RTSP clients (rtsp.go) and browsers playing fragmented MP4
// over HTTP (mp4.go). The stream is read only while someone watches; when the
// last viewer leaves it's closed, and ocellus turns the camera off after its
// idle delay.
package live

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"

	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

const maxFrameBytes = 4 << 20

// Source is where the video comes from: ocellus's framed H.264 stream.
type Source interface {
	OpenStream() (net.Conn, *bufio.Reader, error)
}

type Bridge struct {
	src    Source
	server *gortsplib.Server
	stream *gortsplib.ServerStream
	media  *description.Media
	format *format.H264

	mu      sync.Mutex
	playing map[*gortsplib.ServerSession]bool
	viewers map[*viewer]struct{} // MP4 viewers
	stop    chan struct{}        // closed to stop the running pump
}

// Frame is one encoded H.264 access unit (Annex B) from ocellus. Frames are
// recycled: each viewer holding one has a reference, and the last to let go
// returns it to the pool, so streaming allocates nothing per frame.
type Frame struct {
	Data []byte
	TsUs int64
	Key  bool
	refs atomic.Int32
}

var framePool = sync.Pool{New: func() any { return new(Frame) }}

// newFrame copies data into a recycled frame holding one reference.
func newFrame(data []byte, tsUs int64, key bool) *Frame {
	f := framePool.Get().(*Frame)
	f.Data = append(f.Data[:0], data...)
	f.TsUs, f.Key = tsUs, key
	f.refs.Store(1)
	return f
}

// release drops a reference; the last one recycles the frame.
func (f *Frame) release() {
	if f.refs.Add(-1) == 0 {
		framePool.Put(f)
	}
}

// watchersLocked counts everyone watching; b.mu must be held.
func (b *Bridge) watchersLocked() int { return len(b.playing) + len(b.viewers) }

// startLocked starts the pump if it isn't running; b.mu must be held.
func (b *Bridge) startLocked() {
	if b.stop == nil {
		b.stop = make(chan struct{})
		go b.pump(b.stop)
	}
}

// stopIfIdleLocked stops the pump when nobody watches; b.mu must be held.
func (b *Bridge) stopIfIdleLocked() {
	if b.watchersLocked() == 0 && b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
}

// Start serves the stream from src as rtsp://addr/ (any path).
func Start(addr string, src Source) (*Bridge, error) {
	b := &Bridge{src: src, playing: map[*gortsplib.ServerSession]bool{}, viewers: map[*viewer]struct{}{}}
	b.format = &format.H264{PayloadTyp: 96, PacketizationMode: 1}
	b.media = &description.Media{Type: description.MediaTypeVideo, Formats: []format.Format{b.format}}
	b.server = &gortsplib.Server{Handler: b, RTSPAddress: addr} // RTP over TCP (players fall back to it): no UDP ports to open
	if err := b.server.Start(); err != nil {
		return nil, err
	}
	b.stream = &gortsplib.ServerStream{Server: b.server, Desc: &description.Session{Medias: []*description.Media{b.media}}}
	if err := b.stream.Initialize(); err != nil {
		b.server.Close()
		return nil, err
	}
	return b, nil
}

func (b *Bridge) OnDescribe(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, b.stream, nil
}

func (b *Bridge) OnSetup(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, b.stream, nil
}

func (b *Bridge) OnPlay(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.playing[ctx.Session] = true
	b.startLocked()
	return &base.Response{StatusCode: base.StatusOK}, nil
}

func (b *Bridge) OnSessionClose(ctx *gortsplib.ServerHandlerOnSessionCloseCtx) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.playing, ctx.Session)
	b.stopIfIdleLocked()
}

// pump copies ocellus's stream into the RTSP stream until stop is closed,
// reconnecting to ocellus if it restarts.
func (b *Bridge) pump(stop chan struct{}) {
	enc, err := b.format.CreateEncoder()
	if err != nil {
		sdlog.Errorf("rtsp: %v", err)
		return
	}
	rtpBase := rand.Uint32()
	for {
		conn, r, err := b.src.OpenStream()
		if err == nil {
			done := make(chan struct{})
			go func() { // closing the connection unblocks the reader on stop
				select {
				case <-stop:
				case <-done:
				}
				conn.Close()
			}()
			err = b.copyFrames(r, enc, rtpBase)
			close(done)
		}
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
			sdlog.Warnf("rtsp: camera stream interrupted (%v), reconnecting", err)
		}
	}
}

// copyFrames forwards frames until the ocellus connection ends. RTP
// packetization only runs while an RTSP client plays.
func (b *Bridge) copyFrames(r *bufio.Reader, enc *rtph264.Encoder, rtpBase uint32) error {
	var buf []byte
	for {
		data, tsUs, key, err := readFrame(r, buf)
		if err != nil {
			return err
		}
		buf = data
		b.mu.Lock()
		rtsp := len(b.playing) > 0
		if len(b.viewers) > 0 {
			f := newFrame(data, tsUs, key) // buf is reused for the next frame
			for v := range b.viewers {
				v.offer(f)
			}
			f.release() // the viewers hold their own references
		}
		b.mu.Unlock()
		if !rtsp {
			continue
		}
		var au h264.AnnexB
		if err := au.Unmarshal(data); err != nil {
			continue // skip a malformed frame rather than drop the stream
		}
		pkts, err := enc.Encode(au)
		if err != nil {
			continue
		}
		ts := rtpBase + uint32(tsUs*90/1000) // 90 kHz RTP clock
		for _, p := range pkts {
			p.Timestamp = ts
			b.stream.WritePacketRTP(b.media, p)
		}
	}
}

// readFrame reads one ocellus frame: [u32 len][i64 ts_us][u8 keyframe][data].
func readFrame(r io.Reader, buf []byte) (data []byte, tsUs int64, key bool, err error) {
	var hdr [13]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return nil, 0, false, err
	}
	n := binary.LittleEndian.Uint32(hdr[0:4])
	if n == 0 || n > maxFrameBytes {
		return nil, 0, false, fmt.Errorf("bad frame length %d", n)
	}
	tsUs = int64(binary.LittleEndian.Uint64(hdr[4:12]))
	if cap(buf) < int(n) {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	_, err = io.ReadFull(r, buf)
	return buf, tsUs, hdr[12] != 0, err
}
