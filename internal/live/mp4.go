package live

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

// Live view for browsers: the H.264 frames ocellus encodes, wrapped as
// fragmented MP4 (one fragment per frame) and streamed over plain HTTP, played
// with Media Source Extensions. No re-encoding and no encryption: the Pi only
// adds a few dozen bytes of boxes per frame.

const (
	viewerQueue  = 32               // frames a slow viewer may fall behind before it skips to the next keyframe
	firstFrameIn = 15 * time.Second // the camera may need to start
	mp4TimeScale = 90000
)

// viewer is one browser playing the MP4 stream.
type viewer struct {
	frames  chan *Frame
	needKey bool // fell behind: drop frames until the next keyframe
}

// offer queues f (with a reference of its own) without ever blocking the
// pump; b.mu is held.
func (v *viewer) offer(f *Frame) {
	if v.needKey && !f.Key {
		return
	}
	f.refs.Add(1)
	select {
	case v.frames <- f:
		v.needKey = false
	default:
		f.release()
		v.needKey = true // too slow: skip to the next keyframe
	}
}

func (b *Bridge) addViewer() *viewer {
	v := &viewer{frames: make(chan *Frame, viewerQueue), needKey: true}
	b.mu.Lock()
	b.viewers[v] = struct{}{}
	b.startLocked()
	b.mu.Unlock()
	return v
}

func (b *Bridge) removeViewer(v *viewer) {
	b.mu.Lock()
	delete(b.viewers, v)
	b.stopIfIdleLocked()
	b.mu.Unlock()
	for { // no more offers: let go of what's still queued
		select {
		case f := <-v.frames:
			f.release()
		default:
			return
		}
	}
}

// ServeMP4 streams live video as fragmented MP4 until the client goes away.
// The X-Codec header carries the RFC 6381 codec string for MediaSource.
func (b *Bridge) ServeMP4(w http.ResponseWriter, r *http.Request) {
	v := b.addViewer()
	defer b.removeViewer(v)
	rc := http.NewResponseController(w)

	// The first keyframe carries SPS and PPS (ocellus repeats them).
	var held *Frame // the frame this stream holds a reference to
	defer func() {
		if held != nil {
			held.release()
		}
	}()
	var sps, pps []byte
	timeout := time.After(firstFrameIn)
	for sps == nil || pps == nil {
		select {
		case f := <-v.frames:
			if held != nil {
				held.release()
			}
			held = f
			sps, pps = paramSets(f.Data)
		case <-timeout:
			http.Error(w, "the camera sent no video", http.StatusGatewayTimeout)
			return
		case <-r.Context().Done():
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", "video/mp4")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Codec", codecString(sps))
	// A stream outlives the server's write timeout: each write gets its own
	// deadline instead, so a vanished client is noticed within seconds.
	write := func(p []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := w.Write(p)
		return err
	}
	if err := write(mp4Init(sps, pps, mp4TimeScale)); err != nil {
		return
	}
	_ = rc.Flush()

	// Each frame is sent when the next one arrives, so its duration is exact:
	// with MediaSource, a frame that ends late overlaps the next one (which
	// the browser then drops) and one that ends early leaves a gap it stalls on.
	base := held.TsUs
	var buf []byte
	pending := held
	for seq := uint32(1); ; seq++ {
		var next *Frame
		select {
		case next = <-v.frames:
		case <-r.Context().Done():
			return
		}
		// A new picture size (the live resolution changed) needs a new
		// initialization segment: end the stream, the player reconnects.
		if next.Key {
			if nsps, _ := paramSets(next.Data); nsps != nil && !bytes.Equal(nsps, sps) {
				next.release()
				return
			}
		}
		if next.TsUs <= pending.TsUs { // a restart of the camera: a new timeline
			base += next.TsUs - pending.TsUs - frameGuessUs
		}
		duration := uint32((next.TsUs - pending.TsUs) * mp4TimeScale / 1e6)
		if next.TsUs <= pending.TsUs {
			duration = frameGuessUs * mp4TimeScale / 1e6
		}
		var au h264.AnnexB
		if au.Unmarshal(pending.Data) == nil {
			buf = mp4Fragment(buf[:0], seq, uint64((pending.TsUs-base)*mp4TimeScale/1e6), duration, pending.Key, au)
			if err := write(buf); err != nil {
				return
			}
			_ = rc.Flush()
		}
		pending.release()
		pending, held = next, next
	}
}

const frameGuessUs = 125000 // a frame's length when the real one can't be known

// paramSets returns the SPS and PPS of an Annex B access unit (nil if absent).
func paramSets(data []byte) (sps, pps []byte) {
	var au h264.AnnexB
	if au.Unmarshal(data) != nil {
		return nil, nil
	}
	for _, n := range au {
		if len(n) == 0 {
			continue
		}
		switch h264.NALUType(n[0] & 0x1f) {
		case h264.NALUTypeSPS:
			sps = append([]byte(nil), n...)
		case h264.NALUTypePPS:
			pps = append([]byte(nil), n...)
		}
	}
	return sps, pps
}

// codecString is the RFC 6381 name of the stream, e.g. "avc1.42c01f".
func codecString(sps []byte) string {
	if len(sps) < 4 {
		return "avc1.42e01f"
	}
	return fmt.Sprintf("avc1.%02x%02x%02x", sps[1], sps[2], sps[3])
}
