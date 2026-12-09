package moves

import (
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
)

// What a photo is reduced to before it is compared: its thumbnail as a
// SmallW x SmallH grey picture, local contrast normalised, so that exposure,
// colour and slow changes of light drop out and only the arrangement of the
// scene is left.
const (
	SmallW = 80
	SmallH = 60
	lcnR   = 3    // local-contrast window radius, in small-picture pixels
	lcnEps = 0.03 // fraction of the picture's contrast added to the local one (flat or dark areas aren't amplified)
)

// LoadThumb reads a JPEG thumbnail and returns its normalised small picture
// (SmallW*SmallH values, zero mean, unit variance).
func LoadThumb(path string) ([]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return nil, err
	}
	return Normalise(grey(img)), nil
}

// grey returns the picture's luma, row by row (bounds' origin first).
func grey(img image.Image) (pix []uint8, w, h int) {
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	switch im := img.(type) {
	case *image.YCbCr: // a JPEG: its Y plane is the luma, no colour conversion
		pix = make([]uint8, w*h)
		for y := 0; y < h; y++ {
			copy(pix[y*w:(y+1)*w], im.Y[y*im.YStride:y*im.YStride+w])
		}
	case *image.Gray:
		pix = make([]uint8, w*h)
		for y := 0; y < h; y++ {
			copy(pix[y*w:(y+1)*w], im.Pix[y*im.Stride:y*im.Stride+w])
		}
	default:
		pix = make([]uint8, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				pix[y*w+x] = color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y
			}
		}
	}
	return pix, w, h
}

// Normalise is the whole reduction, from luma pixels of any size.
func Normalise(pix []uint8, w, h int) []float64 {
	return lcn(boxResize(pix, w, h, SmallW, SmallH))
}

// boxCoeffs gives, for each output pixel, the first input pixel and the
// weights of those it averages: the input pixels whose centres lie inside
// the output pixel's footprint, equally weighted (the box filter of image
// libraries such as Pillow, which the approved prototype used).
func boxCoeffs(in, out int) (first []int, weights [][]float64) {
	scale := float64(in) / float64(out)
	fs := math.Max(scale, 1)
	support := 0.5 * fs
	first, weights = make([]int, out), make([][]float64, out)
	for o := 0; o < out; o++ {
		center := (float64(o) + 0.5) * scale
		lo := int(center - support + 0.5)
		hi := int(center + support + 0.5)
		lo, hi = max(lo, 0), min(hi, in)
		var ws []float64
		sum := 0.0
		for x := lo; x < hi; x++ {
			v := (float64(x) - center + 0.5) / fs
			wgt := 0.0
			if v > -0.5 && v <= 0.5 {
				wgt = 1
			}
			ws = append(ws, wgt)
			sum += wgt
		}
		for i := range ws {
			ws[i] /= sum
		}
		first[o], weights[o] = lo, ws
	}
	return first, weights
}

// boxResize shrinks a grey picture to ow x oh, rounding to whole grey levels
// after each direction (as 8-bit image libraries do).
func boxResize(pix []uint8, w, h, ow, oh int) []float64 {
	fx, wx := boxCoeffs(w, ow)
	fy, wy := boxCoeffs(h, oh)
	// Horizontal pass, only for the rows the vertical pass reads.
	need := make([]bool, h)
	for o := range fy {
		for i := range wy[o] {
			need[fy[o]+i] = true
		}
	}
	mid := make([]float64, h*ow)
	for y := 0; y < h; y++ {
		if !need[y] {
			continue
		}
		row := pix[y*w : (y+1)*w]
		for o := 0; o < ow; o++ {
			s := 0.0
			for i, wgt := range wx[o] {
				s += wgt * float64(row[fx[o]+i])
			}
			mid[y*ow+o] = round8(s)
		}
	}
	out := make([]float64, ow*oh)
	for o := 0; o < oh; o++ {
		for x := 0; x < ow; x++ {
			s := 0.0
			for i, wgt := range wy[o] {
				s += wgt * mid[(fy[o]+i)*ow+x]
			}
			out[o*ow+x] = round8(s)
		}
	}
	return out
}

func round8(v float64) float64 { return math.Min(255, math.Max(0, math.Floor(v+0.5))) }

// boxMean is the mean over a (2r+1)-wide square around every pixel, the
// edge pixels repeated beyond the picture.
func boxMean(a []float64, w, h, r int) []float64 {
	pw, ph := w+2*r, h+2*r
	// Summed-area table of the padded picture, with a zero row and column first.
	c := make([]float64, (pw+1)*(ph+1))
	for y := 0; y < ph; y++ {
		sy := min(max(y-r, 0), h-1)
		run := 0.0
		for x := 0; x < pw; x++ {
			sx := min(max(x-r, 0), w-1)
			run += a[sy*w+sx]
			c[(y+1)*(pw+1)+x+1] = c[y*(pw+1)+x+1] + run
		}
	}
	k := 2*r + 1
	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s := c[(y+k)*(pw+1)+x+k] - c[y*(pw+1)+x+k] - c[(y+k)*(pw+1)+x] + c[y*(pw+1)+x]
			out[y*w+x] = s / float64(k*k)
		}
	}
	return out
}

// lcn is local contrast normalisation, then zero mean and unit variance:
// the same picture whatever the gain, offset or slow lighting gradient.
func lcn(a []float64) []float64 {
	w, h := SmallW, SmallH
	mean := boxMean(a, w, h, lcnR)
	d := make([]float64, len(a))
	d2 := make([]float64, len(a))
	for i := range a {
		d[i] = a[i] - mean[i]
		d2[i] = d[i] * d[i]
	}
	local := boxMean(d2, w, h, lcnR)
	eps := lcnEps * std(d)
	z := make([]float64, len(a))
	for i := range a {
		z[i] = d[i] / (math.Sqrt(math.Max(local[i], 0)) + eps)
	}
	m, s := meanStd(z)
	for i := range z {
		z[i] = (z[i] - m) / (s + 1e-9)
	}
	return z
}

func meanStd(v []float64) (m, s float64) {
	for _, x := range v {
		m += x
	}
	m /= float64(len(v))
	for _, x := range v {
		s += (x - m) * (x - m)
	}
	return m, math.Sqrt(s / float64(len(v)))
}

func std(v []float64) float64 { _, s := meanStd(v); return s }
