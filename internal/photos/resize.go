package photos

import (
	"image"
)

// Resizing a photo to an exact size: the largest centred region with the
// target's aspect ratio, area-averaged down (the same method as ocellus's
// resampleCentred, so a preview made here matches one made by the camera).
// Integer arithmetic only: the Zero has no fast floating point to waste.

// Positions are 16.16 fixed point; weights sum to exactly fixedOne.
const fixedOne = 1 << 16

// taps says, for each output sample, which source samples it averages
// (first .. first+len(weights)-1) and their weights, which sum to fixedOne.
type taps struct {
	first   []int
	weights [][]uint32
}

// makeTaps: output sample i covers [origin + i*step, origin + (i+1)*step) of
// the source (16.16), clipped to [0, size).
func makeTaps(n int, origin, step int64, size int) taps {
	t := taps{first: make([]int, n), weights: make([][]uint32, n)}
	limit := int64(size) << 16
	for i := 0; i < n; i++ {
		a, b := origin+int64(i)*step, origin+int64(i+1)*step
		b = min(b, limit)
		a = min(a, b-1)
		i0, i1 := int(a>>16), int((b-1)>>16)
		span := b - a
		w := make([]uint32, i1-i0+1)
		var sum uint32
		widest := 0
		for k := i0; k <= i1; k++ {
			lo, hi := max(a, int64(k)<<16), min(b, int64(k+1)<<16)
			w[k-i0] = uint32(((hi-lo)*fixedOne + span/2) / span)
			sum += w[k-i0]
			if w[k-i0] > w[widest] {
				widest = k - i0
			}
		}
		w[widest] = uint32(int64(w[widest]) + fixedOne - int64(sum)) // a flat area stays flat
		t.first[i], t.weights[i] = i0, w
	}
	return t
}

// resizePlane averages the region of src that starts at (ox, oy) (16.16 source
// samples) and spans dw*step by dh*step into dst (dw x dh, tightly packed).
func resizePlane(src []byte, stride, srcW, srcH int, ox, oy, step int64, dst []byte, dw, dh int) {
	cols, rows := makeTaps(dw, ox, step, srcW), makeTaps(dh, oy, step, srcH)
	row0 := rows.first[0]
	row1 := rows.first[dh-1] + len(rows.weights[dh-1])
	// Horizontal pass into 8.8 fixed point, for the source rows the output needs.
	mid := make([]uint16, (row1-row0)*dw)
	for r := row0; r < row1; r++ {
		s := src[r*stride:]
		m := mid[(r-row0)*dw:]
		for x := 0; x < dw; x++ {
			var acc uint32
			for k, w := range cols.weights[x] {
				acc += uint32(s[cols.first[x]+k]) * w
			}
			m[x] = uint16(acc >> 8) // at most 255*256: a lone tap of fixedOne gives exactly p<<8
		}
	}
	acc := make([]uint64, dw)
	for y := 0; y < dh; y++ {
		for x := range acc {
			acc[x] = 1 << 23 // rounding
		}
		for k, w := range rows.weights[y] {
			m := mid[(rows.first[y]+k-row0)*dw:]
			for x := 0; x < dw; x++ {
				acc[x] += uint64(m[x]) * uint64(w)
			}
		}
		d := dst[y*dw:]
		for x := 0; x < dw; x++ {
			d[x] = byte(acc[x] >> 24)
		}
	}
}

// resizeCentred returns img as exactly dw x dh (both even): the largest
// centred region with that aspect ratio, averaged down. The image must be at
// least dw x dh. Camera JPEGs decode to 4:2:0 YCbCr, resized plane by plane;
// anything else is sampled pixel by pixel (slow, and not averaged: rare).
func resizeCentred(img image.Image, dw, dh int) image.Image {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	// One scale for both axes: the largest that fits, rounded down.
	step := min(int64(sw)<<16/int64(dw), int64(sh)<<16/int64(dh))
	ox := (int64(sw)<<16 - int64(dw)*step) / 2
	oy := (int64(sh)<<16 - int64(dh)*step) / 2

	if y, ok := img.(*image.YCbCr); ok && y.SubsampleRatio == image.YCbCrSubsampleRatio420 && b.Min == (image.Point{}) {
		out := image.NewYCbCr(image.Rect(0, 0, dw, dh), image.YCbCrSubsampleRatio420)
		resizePlane(y.Y, y.YStride, sw, sh, ox, oy, step, out.Y, dw, dh)
		// A chroma sample is two luma samples wide: same step, half the origin.
		cw, ch := (sw+1)/2, (sh+1)/2
		resizePlane(y.Cb, y.CStride, cw, ch, ox/2, oy/2, step, out.Cb, dw/2, dh/2)
		resizePlane(y.Cr, y.CStride, cw, ch, ox/2, oy/2, step, out.Cr, dw/2, dh/2)
		return out
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			sx := int((ox + (int64(x)*2+1)*step/2) >> 16)
			sy := int((oy + (int64(y)*2+1)*step/2) >> 16)
			out.Set(x, y, img.At(b.Min.X+min(sx, sw-1), b.Min.Y+min(sy, sh-1)))
		}
	}
	return out
}
