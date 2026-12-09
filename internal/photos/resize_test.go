package photos

import (
	"image"
	"testing"
)

// A 4:2:0 frame whose luma is f(x, y); chroma is flat (Cb 90, Cr 200).
func frame(w, h int, f func(x, y int) byte) *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Y[y*img.YStride+x] = f(x, y)
		}
	}
	for i := range img.Cb {
		img.Cb[i], img.Cr[i] = 90, 200
	}
	return img
}

func TestResizeCentredExactSize(t *testing.T) {
	for _, s := range [][2]int{{1296, 968}, {1440, 1088}, {2592, 1936}, {1281, 961}, {1280, 960}, {1920, 1080}, {1000, 1400}} {
		w, h := 1280, 960
		if s[0] < w || s[1] < h {
			w, h = 960, 960 // portrait/small sources: a smaller square target
		}
		out := resizeCentred(frame(s[0], s[1], func(x, y int) byte { return byte(x + y) }), w, h)
		if b := out.Bounds(); b.Dx() != w || b.Dy() != h {
			t.Errorf("%dx%d -> %dx%d, want %dx%d", s[0], s[1], b.Dx(), b.Dy(), w, h)
		}
		y := out.(*image.YCbCr)
		if len(y.Cb) != w/2*h/2 || len(y.Y) != w*h {
			t.Errorf("%dx%d: planes %d %d", s[0], s[1], len(y.Y), len(y.Cb))
		}
	}
}

// The margin of a wider or taller source is cut from both sides alike.
func TestResizeCentredCrops(t *testing.T) {
	for _, c := range []struct{ w, h, mx, my int }{{1296, 968, 2, 0}, {1440, 1088, 0, 4}, {2592, 1936, 5, 0}} {
		img := frame(c.w, c.h, func(x, y int) byte {
			if x < c.mx || x >= c.w-c.mx || y < c.my || y >= c.h-c.my {
				return 255
			}
			return 0
		})
		out := resizeCentred(img, 1280, 960).(*image.YCbCr)
		for i, v := range out.Y {
			if v != 0 {
				t.Fatalf("%dx%d: margin leaked into pixel %d (%d)", c.w, c.h, i, v)
			}
		}
	}
	// Not over-cropped: content that touches the region's first row reaches the output's edge.
	img := frame(1440, 1088, func(x, y int) byte {
		if y == 4 {
			return 255
		}
		return 0
	})
	if v := resizeCentred(img, 1280, 960).(*image.YCbCr).Y[100]; v < 200 {
		t.Errorf("top edge lost: %d", v)
	}
}

func TestResizeCentredFlatAndGradient(t *testing.T) {
	flat := resizeCentred(frame(1440, 1088, func(x, y int) byte { return 77 }), 1280, 960).(*image.YCbCr)
	for i, v := range flat.Y {
		if v != 77 {
			t.Fatalf("flat luma changed at %d: %d", i, v)
		}
	}
	for i := range flat.Cb {
		if flat.Cb[i] != 90 || flat.Cr[i] != 200 {
			t.Fatalf("flat chroma changed at %d: %d %d", i, flat.Cb[i], flat.Cr[i])
		}
	}
	for _, s := range [][2]int{{1296, 968}, {1440, 1088}, {2592, 1936}} {
		w, h := s[0], s[1]
		gx := resizeCentred(frame(w, h, func(x, y int) byte { return byte(x * 255 / (w - 1)) }), 1280, 960).(*image.YCbCr)
		gy := resizeCentred(frame(w, h, func(x, y int) byte { return byte(y * 255 / (h - 1)) }), 1280, 960).(*image.YCbCr)
		for r := 0; r < 960; r++ {
			for c := 1; c < 1280; c++ {
				if gx.Y[r*gx.YStride+c] < gx.Y[r*gx.YStride+c-1] {
					t.Fatalf("%dx%d: horizontal gradient decreases at %d,%d", w, h, c, r)
				}
			}
		}
		for c := 0; c < 1280; c++ {
			for r := 1; r < 960; r++ {
				if gy.Y[r*gy.YStride+c] < gy.Y[(r-1)*gy.YStride+c] {
					t.Fatalf("%dx%d: vertical gradient decreases at %d,%d", w, h, c, r)
				}
			}
		}
		// Centred: the ends of a linear ramp mirror each other.
		for c := 0; c < 1280; c++ {
			if sum := int(gx.Y[c]) + int(gx.Y[1279-c]); sum < 253 || sum > 257 {
				t.Fatalf("%dx%d: ramp not symmetric at %d (%d)", w, h, c, sum)
			}
		}
	}
}

// Averaging, not picking one sample.
func TestResizeCentredAverages(t *testing.T) {
	out := resizeCentred(frame(64, 64, func(x, y int) byte { return byte((x + y) & 1 * 255) }), 32, 32).(*image.YCbCr)
	for i, v := range out.Y {
		if v < 126 || v > 129 {
			t.Fatalf("checkerboard pixel %d = %d, want grey", i, v)
		}
	}
	// The same size is a copy.
	src := frame(1280, 960, func(x, y int) byte { return byte(x*7 + y*13) })
	cp := resizeCentred(src, 1280, 960).(*image.YCbCr)
	for i := range src.Y {
		if src.Y[i] != cp.Y[i] {
			t.Fatalf("1:1 differs at %d", i)
		}
	}
}

// Not 4:2:0 (a grey or full-colour JPEG): still the exact size.
func TestResizeCentredOtherFormats(t *testing.T) {
	g := image.NewGray(image.Rect(0, 0, 1500, 1100))
	for i := range g.Pix {
		g.Pix[i] = 100
	}
	out := resizeCentred(g, 1280, 960)
	if b := out.Bounds(); b.Dx() != 1280 || b.Dy() != 960 {
		t.Fatalf("grey -> %v", b)
	}
}
