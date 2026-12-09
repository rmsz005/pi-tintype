package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rmsz005/pi-tintype/internal/settings"
)

// The plantings travel as <camera>/plantings.json: written at start, again when the
// settings change, never when nothing changed.
func TestCopiesPlantings(t *testing.T) {
	s3, _, newU := setup(t)
	cur := settings.Settings{}
	u := newU()
	u.Plantings = func() settings.Settings { return cur }
	ctx := context.Background()

	if n, err := u.pass(ctx, always); err != nil || n != 1 {
		t.Fatalf("first pass: %d, %v", n, err)
	}
	if !strings.Contains(string(s3.objs["pi/plantings.json"]), `"plantings": []`) {
		t.Fatalf("plantings.json = %s", s3.objs["pi/plantings.json"])
	}
	s3.takePuts()
	if n, _ := u.pass(ctx, always); n != 0 || len(s3.takePuts()) != 0 {
		t.Fatal("unchanged plantings copied again")
	}

	cur.Days.Start = "06:30"
	cur.Plantings = []settings.Planting{{Name: "A", Day1: "2026-10-01", End: "2026-10-20"}, {Name: "B", Day1: "2026-10-21"}}
	if n, err := u.pass(ctx, always); err != nil || n != 1 {
		t.Fatalf("pass after a change: %d, %v", n, err)
	}
	if got := s3.takePuts(); len(got) != 1 || got[0] != "pi/plantings.json" {
		t.Fatalf("puts after a change: %v", got)
	}
	var doc struct {
		Version   int                                `json:"version"`
		DayStart  string                             `json:"day_start"`
		Plantings []struct{ Name, Day1, End string } `json:"plantings"`
	}
	if err := json.Unmarshal(s3.objs["pi/plantings.json"], &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 1 || doc.DayStart != "06:30" || len(doc.Plantings) != 2 ||
		doc.Plantings[0].Name != "A" || doc.Plantings[0].Day1 != "2026-10-01" || doc.Plantings[0].End != "2026-10-20" ||
		doc.Plantings[1].End != "" {
		t.Fatalf("plantings.json = %s", s3.objs["pi/plantings.json"])
	}

	// A failing store keeps it to do.
	cur.Days.Start = ""
	s3.fail = true
	if _, err := u.pass(ctx, always); err == nil || !u.plantingsDue() {
		t.Fatalf("a failed copy: %v, still due %v", err, u.plantingsDue())
	}
	s3.fail = false
	if n, err := u.pass(ctx, always); err != nil || n != 1 {
		t.Fatalf("retry: %d, %v", n, err)
	}
}
