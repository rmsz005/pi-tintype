package photos

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Previews: every photo also has <dir>/previews/<name>.jpg, about
// 1280 px wide, which timelapse players draw frame after frame instead of
// video made on the Pi. ocellus writes it with the photo; photos taken
// before (or by an older ocellus) get theirs here, in the background. A
// preview lives and dies with its photo, like its thumbnail.

// ErrBadPhoto: the photo's file can't be read as a JPEG.
var ErrBadPhoto = errors.New("not a readable JPEG")

// PreviewWidth and PreviewHeight are the size asked of ocellus, and made by
// makePreview from a photo that is at least that large in both directions
// (RFD 0013, amendment 2026-10-10): the same on every camera and live resolution, so previews are
// comparable pixel for pixel. A source smaller than that is not enlarged.
const (
	PreviewWidth  = 1280
	PreviewHeight = 960
)

// jpegSize reads a JPEG's size from its header; 0, 0 if it can't.
func jpegSize(path string) (w, h int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// recordPreview stores a preview's size in its photo's record.
func (l *Library) recordPreview(name string, w, h int) {
	l.mu.Lock()
	p, ok := l.photos[name]
	var cp Photo
	if ok {
		p.PreviewWidth, p.PreviewHeight = w, h
		cp = *p
	}
	l.mu.Unlock()
	if ok {
		if err := l.saveMeta(&cp); err != nil {
			sdlog.Errorf("photo %s: saving metadata: %v", name, err)
		}
	}
}

func (l *Library) previewPathIn(name string, archived bool) string {
	return filepath.Join(l.root(archived), "previews", name+".jpg")
}

// PreviewFile returns the path of a photo's preview, or of the photo itself
// (ok false) while it has none.
func (l *Library) PreviewFile(name string) (path string, ok bool) {
	l.mu.Lock()
	archived := l.photos[name] != nil && l.photos[name].Archived
	l.mu.Unlock()
	if _, err := os.Stat(l.previewPathIn(name, archived)); err == nil {
		return l.previewPathIn(name, archived), true
	}
	return l.jpegPathIn(name, archived), false
}

// previewsToDo lists the photos without a preview: timelapse photos in the
// library first, newest first, then the rest. Call with l.mu held.
func (l *Library) previewsToDo() []*Photo {
	var todo []*Photo
	for name, p := range l.photos {
		if _, err := os.Stat(l.previewPathIn(name, p.Archived)); err != nil {
			todo = append(todo, p)
		}
	}
	rank := func(p *Photo) int {
		if p.Source == "timelapse" && !p.Archived {
			return 0
		}
		return 1
	}
	sort.Slice(todo, func(i, j int) bool {
		if a, b := rank(todo[i]), rank(todo[j]); a != b {
			return a < b
		}
		if todo[i].Taken != todo[j].Taken {
			return todo[i].Taken > todo[j].Taken
		}
		return todo[i].Name > todo[j].Name
	})
	return todo
}

func (l *Library) kickPreviews() {
	select {
	case l.previewKick <- struct{}{}:
	default:
	}
}

// MakePreviews makes the missing previews, slowly on purpose (the Zero has
// one core: it rests twice as long as each takes), then waits for a photo
// without one. Start it on its own goroutine.
func (l *Library) MakePreviews() {
	for {
		l.mu.Lock()
		todo := l.previewsToDo()
		l.mu.Unlock()
		start, made := time.Now(), 0
		for _, p := range todo {
			l.mu.Lock()
			cur, ok := l.photos[p.Name]
			archived := ok && cur.Archived
			l.mu.Unlock()
			if !ok {
				continue // deleted meanwhile
			}
			t0 := time.Now()
			if w, h, err := makePreview(l.jpegPathIn(p.Name, archived), l.previewPathIn(p.Name, archived)); err != nil {
				sdlog.Errorf("photos: preview of %s: %v", p.Name, err)
			} else {
				l.recordPreview(p.Name, w, h)
				made++
			}
			time.Sleep(2 * time.Since(t0))
		}
		if made > 0 {
			sdlog.Infof("photos: made %d previews in %s", made, time.Since(start).Round(time.Second))
		}
		select {
		case <-l.previewKick:
		case <-time.After(time.Hour): // e.g. photos put back from the archive
		}
	}
}

// makePreview writes a PreviewWidth x PreviewHeight copy of a JPEG (the photo
// centre-cropped to that aspect ratio, then scaled) and returns its size. A
// photo smaller than that in either direction is not enlarged: it is shrunk by
// the whole factor that brings it closest to PreviewWidth, as before that amendment.
func makePreview(src, dst string) (w, h int, err error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, 0, err
	}
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", ErrBadPhoto, err)
	}
	var small image.Image
	if b := img.Bounds(); b.Dx() >= PreviewWidth && b.Dy() >= PreviewHeight {
		small = resizeCentred(img, PreviewWidth, PreviewHeight)
	} else {
		small = shrink(img, max(1, b.Dx()/PreviewWidth))
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, small, &jpeg.Options{Quality: 85}); err != nil {
		return 0, 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, 0, err
	}
	if err := atomicfile.Write(dst, buf.Bytes()); err != nil {
		return 0, 0, err
	}
	return small.Bounds().Dx(), small.Bounds().Dy(), nil
}

// shrink averages factor×factor blocks. Camera JPEGs decode to 4:2:0 YCbCr,
// shrunk plane by plane; anything else goes through the generic (slow) path.
func shrink(img image.Image, factor int) image.Image {
	if factor == 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx()/factor&^1, b.Dy()/factor&^1
	if y, ok := img.(*image.YCbCr); ok && y.SubsampleRatio == image.YCbCrSubsampleRatio420 {
		out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		shrinkPlane(y.Y, y.YStride, out.Y, out.YStride, w, h, factor)
		shrinkPlane(y.Cb, y.CStride, out.Cb, out.CStride, w/2, h/2, factor)
		shrinkPlane(y.Cr, y.CStride, out.Cr, out.CStride, w/2, h/2, factor)
		return out
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.Set(x, y, img.At(b.Min.X+x*factor, b.Min.Y+y*factor))
		}
	}
	return out
}

func shrinkPlane(src []byte, srcStride int, dst []byte, dstStride, w, h, f int) {
	area := f * f
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum := 0
			for j := 0; j < f; j++ {
				row := src[(y*f+j)*srcStride+x*f:]
				for i := 0; i < f; i++ {
					sum += int(row[i])
				}
			}
			dst[y*dstStride+x] = byte(sum / area)
		}
	}
}

// TimelapseRef is a timelapse photo as players list it.
type TimelapseRef struct {
	Name    string
	Taken   int64
	Profile string
	Bytes   int64 // its preview's size (0 = not made yet)
}

// Timelapse lists the timelapse photos in the library (not the archive)
// taken in [from, to], oldest first.
func (l *Library) Timelapse(from, to int64) []TimelapseRef {
	l.mu.Lock()
	var list []TimelapseRef
	for _, p := range l.photos {
		if p.Source == "timelapse" && !p.Archived && p.Taken >= from && p.Taken <= to {
			list = append(list, TimelapseRef{Name: p.Name, Taken: p.Taken, Profile: p.Profile})
		}
	}
	l.mu.Unlock()
	for i := range list {
		if fi, err := os.Stat(l.previewPathIn(list[i].Name, false)); err == nil {
			list[i].Bytes = fi.Size()
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Taken != list[j].Taken {
			return list[i].Taken < list[j].Taken
		}
		return list[i].Name < list[j].Name
	})
	return list
}
