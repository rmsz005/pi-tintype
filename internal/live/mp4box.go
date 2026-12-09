package live

import (
	"encoding/binary"

	"github.com/rmsz005/pi-tintype/internal/mp4"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
)

// A minimal fragmented-MP4 writer for one H.264 track: just the boxes Media
// Source Extensions need. Each fragment is a few appends into a reused buffer.

// mp4Init is the initialization segment (ftyp + moov) for one H.264 track.
func mp4Init(sps, pps []byte, timescale uint32) []byte {
	width, height := 0, 0
	var s h264.SPS
	if s.Unmarshal(sps) == nil {
		width, height = s.Width(), s.Height()
	}
	w := &mp4.Writer{}
	w.Box("ftyp", func() {
		w.Bytes([]byte("isom"))
		w.U32(1)
		w.Bytes([]byte("isomiso5avc1mp41"))
	})
	w.Box("moov", func() {
		w.Full("mvhd", 0, 0, func() {
			w.U32(0)
			w.U32(0)
			w.U32(1000) // timescale
			w.U32(0)    // duration: unknown (live)
			w.U32(0x10000)
			w.U16(0x100)
			w.Zeros(10)
			for _, m := range mp4.UnityMatrix {
				w.U32(m)
			}
			w.Zeros(24)
			w.U32(2) // next track id
		})
		w.Box("trak", func() {
			w.Full("tkhd", 0, 3, func() { // enabled, in movie
				w.U32(0)
				w.U32(0)
				w.U32(1) // track id
				w.U32(0)
				w.U32(0) // duration
				w.Zeros(8)
				w.U16(0)
				w.U16(0)
				w.U16(0) // volume: video
				w.U16(0)
				for _, m := range mp4.UnityMatrix {
					w.U32(m)
				}
				w.U32(uint32(width) << 16)
				w.U32(uint32(height) << 16)
			})
			w.Box("mdia", func() {
				w.Full("mdhd", 0, 0, func() {
					w.U32(0)
					w.U32(0)
					w.U32(timescale)
					w.U32(0)
					w.U16(0x55c4) // language: und
					w.U16(0)
				})
				w.Full("hdlr", 0, 0, func() {
					w.U32(0)
					w.Bytes([]byte("vide"))
					w.Zeros(12)
					w.Bytes([]byte("VideoHandler\x00"))
				})
				w.Box("minf", func() {
					w.Full("vmhd", 0, 1, func() { w.Zeros(8) })
					w.Box("dinf", func() {
						w.Full("dref", 0, 0, func() {
							w.U32(1)
							w.Full("url ", 0, 1, func() {}) // media is in this file
						})
					})
					w.Box("stbl", func() {
						w.Full("stsd", 0, 0, func() {
							w.U32(1)
							w.Box("avc1", func() {
								w.Zeros(6)
								w.U16(1) // data reference index
								w.Zeros(16)
								w.U16(uint16(width))
								w.U16(uint16(height))
								w.U32(0x480000) // 72 dpi
								w.U32(0x480000)
								w.U32(0)
								w.U16(1) // frames per sample
								w.Zeros(32)
								w.U16(0x18)   // depth
								w.U16(0xffff) // colour table: none
								w.Box("avcC", func() {
									w.U8(1)
									w.U8(sps[1]) // profile
									w.U8(sps[2]) // compatibility
									w.U8(sps[3]) // level
									w.U8(0xff)   // 4-byte NALU lengths
									w.U8(0xe1)   // one SPS
									w.U16(uint16(len(sps)))
									w.Bytes(sps)
									w.U8(1) // one PPS
									w.U16(uint16(len(pps)))
									w.Bytes(pps)
								})
							})
						})
						for _, t := range []string{"stts", "stsc", "stco"} {
							w.Full(t, 0, 0, func() { w.U32(0) })
						}
						w.Full("stsz", 0, 0, func() { w.U32(0); w.U32(0) })
					})
				})
			})
		})
		w.Box("mvex", func() {
			w.Full("trex", 0, 0, func() {
				w.U32(1) // track id
				w.U32(1) // default sample description
				w.U32(0)
				w.U32(0)
				w.U32(0)
			})
		})
	})
	return w.B
}

// Sample flags (ISO 14496-12 8.8.3.1): a keyframe depends on nothing; other
// frames depend on earlier ones and aren't sync samples.
const (
	flagsKey    = 0x02000000
	flagsNonKey = 0x01010000
)

// mp4Fragment appends one frame as moof + mdat to dst. au is the access
// unit in Annex B form; its NAL units are written with 4-byte lengths.
func mp4Fragment(dst []byte, seq uint32, dts uint64, duration uint32, key bool, au [][]byte) []byte {
	size := 0
	for _, n := range au {
		size += 4 + len(n)
	}
	w := &mp4.Writer{B: dst}
	moofStart := len(w.B)
	var dataOffsetAt int
	w.Box("moof", func() {
		w.Full("mfhd", 0, 0, func() { w.U32(seq) })
		w.Box("traf", func() {
			w.Full("tfhd", 0, 0x020000, func() { w.U32(1) }) // default-base-is-moof
			w.Full("tfdt", 1, 0, func() { w.U64(dts) })
			// sample: duration, size, flags; plus the data offset
			w.Full("trun", 0, 0x000001|0x000100|0x000200|0x000400, func() {
				w.U32(1)
				dataOffsetAt = len(w.B)
				w.U32(0)
				w.U32(duration)
				w.U32(uint32(size))
				if key {
					w.U32(flagsKey)
				} else {
					w.U32(flagsNonKey)
				}
			})
		})
	})
	// The data starts after moof and the mdat header.
	binary.BigEndian.PutUint32(w.B[dataOffsetAt:], uint32(len(w.B)-moofStart+8))
	w.U32(uint32(8 + size))
	w.B = append(w.B, "mdat"...)
	for _, n := range au {
		w.U32(uint32(len(n)))
		w.Bytes(n)
	}
	return w.B
}
