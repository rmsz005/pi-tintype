package photos

import (
	"errors"
	"image"
	"image/jpeg"
	"os"
)

// meanLuma is the average brightness (0-255) of a JPEG, read from its Y
// plane: for the ~30 KB thumbnails that's a few milliseconds.
func meanLuma(path string) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return 0, err
	}
	yc, ok := img.(*image.YCbCr)
	if !ok {
		return 0, errors.New("not a YCbCr JPEG")
	}
	b := yc.Rect
	var sum uint64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := yc.Y[(y-b.Min.Y)*yc.YStride : (y-b.Min.Y)*yc.YStride+b.Dx()]
		for _, v := range row {
			sum += uint64(v)
		}
	}
	n := uint64(b.Dx() * b.Dy())
	if n == 0 {
		return 0, errors.New("empty image")
	}
	return float64(sum) / float64(n), nil
}
