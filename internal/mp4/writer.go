// Package mp4 writes MP4 boxes by hand: just what tintype's videos need (the
// live stream's fragments, the timelapse video), at next to no cost per box
// on a Pi Zero, rather than with a generic MP4 library.
package mp4

import "encoding/binary"

// Writer appends boxes to B.
type Writer struct{ B []byte }

func (w *Writer) U8(v uint8)     { w.B = append(w.B, v) }
func (w *Writer) U16(v uint16)   { w.B = binary.BigEndian.AppendUint16(w.B, v) }
func (w *Writer) U32(v uint32)   { w.B = binary.BigEndian.AppendUint32(w.B, v) }
func (w *Writer) U64(v uint64)   { w.B = binary.BigEndian.AppendUint64(w.B, v) }
func (w *Writer) Bytes(p []byte) { w.B = append(w.B, p...) }
func (w *Writer) Zeros(n int) {
	for range n {
		w.B = append(w.B, 0)
	}
}

// Box writes a box of type typ whose content is written by body.
func (w *Writer) Box(typ string, body func()) {
	start := len(w.B)
	w.U32(0)
	w.B = append(w.B, typ...)
	body()
	binary.BigEndian.PutUint32(w.B[start:], uint32(len(w.B)-start))
}

// Full writes a "full box": version and flags first.
func (w *Writer) Full(typ string, version uint8, flags uint32, body func()) {
	w.Box(typ, func() {
		w.U32(uint32(version)<<24 | flags)
		body()
	})
}

// UnityMatrix is the identity transformation of mvhd and tkhd.
var UnityMatrix = []uint32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000}
