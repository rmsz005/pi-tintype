package moves

import (
	"encoding/json"
	"errors"
	"os"
	"sort"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
)

// The detector's memory on disk, so a restart doesn't read every thumbnail
// again: a few numbers per photo (about 60 bytes), not pictures. It is only a
// cache: deleting it costs one slow catch-up pass, nothing else (the markers
// are in markers.go's file).

const cacheVersion = 3 // 2: only camera moves are hits; 3: a swaying camera is no move

type cacheFile struct {
	Version int        `json:"version"`
	Rows    []cacheRow `json:"rows"`
}

// cacheRow is a row with short keys.
type cacheRow struct {
	Name  string  `json:"n"`
	J     float32 `json:"j"`
	Flags int     `json:"f"`
	Dt    int64   `json:"t,omitempty"`
	Hit   string  `json:"h,omitempty"`
	Score float32 `json:"s,omitempty"`
}

const (
	fPersist = 1 << iota
	fGap
	fBack
	fHaveJ
	fHaveBack
	fDecided
)

func (r *row) flags() int {
	f := 0
	for bit, on := range map[int]bool{fPersist: r.Persist, fGap: r.Gap, fBack: r.Back, fHaveJ: r.HaveJ, fHaveBack: r.HaveBack, fDecided: r.Decided} {
		if on {
			f |= bit
		}
	}
	return f
}

// Dirty reports whether the rows changed since they were last saved.
func (d *Detector) Dirty() bool { return d.dirty }

// Save writes the rows to path.
func (d *Detector) Save(path string) error {
	f := cacheFile{Version: cacheVersion, Rows: make([]cacheRow, 0, len(d.rows))}
	for name, r := range d.rows {
		f.Rows = append(f.Rows, cacheRow{name, r.J, r.flags(), r.Dt, r.Hit, r.Score})
	}
	sort.Slice(f.Rows, func(i, j int) bool { return f.Rows[i].Name < f.Rows[j].Name })
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, b); err != nil {
		return err
	}
	d.dirty = false
	return nil
}

// LoadCache reads rows saved by Save. A missing file is no error; one that
// can't be read is reported and ignored (the photos are judged again).
func (d *Detector) LoadCache(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f cacheFile
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	if f.Version != cacheVersion {
		return errors.New("a cache of another version")
	}
	for _, c := range f.Rows {
		d.rows[c.Name] = &row{
			J: c.J, Persist: c.Flags&fPersist != 0, Gap: c.Flags&fGap != 0, Dt: c.Dt, Back: c.Flags&fBack != 0,
			HaveJ: c.Flags&fHaveJ != 0, HaveBack: c.Flags&fHaveBack != 0, Decided: c.Flags&fDecided != 0,
			Hit: c.Hit, Score: c.Score,
		}
	}
	return nil
}
