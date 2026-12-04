package session

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestNormalizeAnnotationFillsV2FromV1 pins the migration: a v1 mark (no style,
// no version) is drawn with the v2 parameters its kind implies — an arrow keeps
// its arrowhead, a pen stays a plain freehand line.
func TestNormalizeAnnotationFillsV2FromV1(t *testing.T) {
	arrow := TacticalAnnotation{ID: "a", Kind: "arrow", Color: "#facc15", Points: [][2]float64{{0, 0}, {1, 1}}}
	NormalizeAnnotation(&arrow)
	if arrow.V != AnnotationVersion {
		t.Errorf("arrow v = %d, want %d", arrow.V, AnnotationVersion)
	}
	if arrow.Style == nil || arrow.Style.EndCap != CapArrow || arrow.Style.StartCap != CapNone {
		t.Errorf("arrow style = %+v, want end=arrow start=none", arrow.Style)
	}
	if arrow.Style.Dash != DashSolid {
		t.Errorf("arrow dash = %q, want solid", arrow.Style.Dash)
	}

	pen := TacticalAnnotation{ID: "p", Kind: "pen", Points: [][2]float64{{0, 0}, {1, 1}, {2, 0}}}
	NormalizeAnnotation(&pen)
	if pen.Style.EndCap != CapNone {
		t.Errorf("pen end cap = %q, want none", pen.Style.EndCap)
	}
	if pen.Kind != "pen" {
		t.Errorf("kind = %q: the v1 straight/free hint must survive", pen.Kind)
	}
}

// TestNormalizeAnnotationIsIdempotent keeps a second read from moving a v2 mark.
func TestNormalizeAnnotationIsIdempotent(t *testing.T) {
	a := TacticalAnnotation{
		ID: "x", Kind: "arrow", Color: "#fff", Points: [][2]float64{{0, 0}, {1, 1}},
		V: 2, Width: 2, Style: &AnnotationStyle{Dash: DashDashed, StartCap: CapDot, EndCap: CapBar},
	}
	first := a
	NormalizeAnnotation(&a)
	NormalizeAnnotation(&a)
	if a.Width != first.Width || a.Style == nil || *a.Style != *first.Style {
		t.Fatalf("normalizing twice changed the mark: %+v -> %+v", first, a)
	}
}

// TestNormalizeAnnotationClampsAndDefaults checks the hand-written-file case: an
// unknown enum or an absurd width falls back instead of reaching a painter.
func TestNormalizeAnnotationClampsAndDefaults(t *testing.T) {
	a := TacticalAnnotation{
		ID: "bad", Kind: "arrow", Points: [][2]float64{{0, 0}, {1, 1}},
		V: 2, Width: math.Inf(1),
		Style: &AnnotationStyle{Dash: "wavy", StartCap: "spike", EndCap: "triangle"},
	}
	NormalizeAnnotation(&a)
	if a.Width != 0 {
		t.Errorf("non-finite width = %v, want 0 (the renderer default)", a.Width)
	}
	if a.Style.Dash != DashSolid || a.Style.StartCap != CapNone || a.Style.EndCap != CapArrow {
		t.Errorf("style = %+v, want dash=solid start=none end=arrow (the kind default)", a.Style)
	}

	a.Width = 100
	a.Style.EndCap = CapArrow
	NormalizeAnnotation(&a)
	if a.Width != annotationMaxWidth {
		t.Errorf("width = %v, want the %.1f cap", a.Width, annotationMaxWidth)
	}
	if a.Style.EndCap != CapArrow {
		t.Errorf("a valid cap was overwritten: %q", a.Style.EndCap)
	}
}

// TestGetMigratesAV1Session checks the read path: a session file written before
// the model change loads with v2 marks, and the label of a non-ruler mark is
// dropped rather than rendered nowhere.
func TestGetMigratesAV1Session(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	const id = "match.v1-abcdef01"
	raw := `{"replayId":"` + id + `","drawings":{"0":{"annotations":[
		{"id":"a","kind":"arrow","color":"#facc15","points":[[0,0],[10,10]],"label":"stray"},
		{"id":"p","kind":"pen","color":"#38bdf8","points":[[0,0],[1,1],[2,2]]}
	]}}}`
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions", id+".json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	data, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	marks := data.Drawings["0"].Annotations
	if len(marks) != 2 {
		t.Fatalf("marks = %d, want 2", len(marks))
	}
	for i := range marks {
		if marks[i].V != AnnotationVersion || marks[i].Style == nil {
			t.Errorf("mark %d was not migrated: %+v", i, marks[i])
		}
	}
	if marks[0].Label != "" {
		t.Errorf("a non-ruler mark kept a label: %q", marks[0].Label)
	}
	if marks[0].Style.EndCap != CapArrow {
		t.Errorf("the arrow lost its head: %+v", marks[0].Style)
	}
	if marks[1].Style.EndCap != CapNone {
		t.Errorf("the pen grew a cap: %+v", marks[1].Style)
	}
}

// TestSaveWritesV2 checks the write half: a migrated session is stored with the
// v2 fields, so the file converges on the new shape.
func TestSaveWritesV2(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	const id = "match.v1-abcdef02"

	data := SessionData{Drawings: map[string]RoundDrawing{"0": {Annotations: []TacticalAnnotation{
		{ID: "a", Kind: "arrow", Color: "#facc15", Points: [][2]float64{{0, 0}, {1, 1}}},
	}}}}
	saved, err := store.Save(id, data)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Drawings["0"].Annotations[0].V != AnnotationVersion {
		t.Errorf("Save did not normalize the mark: %+v", saved.Drawings["0"].Annotations[0])
	}

	raw, err := os.ReadFile(filepath.Join(dir, "sessions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded SessionData
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("stored session is not JSON: %v", err)
	}
	mark := decoded.Drawings["0"].Annotations[0]
	if mark.V != AnnotationVersion || mark.Style == nil || mark.Style.EndCap != CapArrow {
		t.Errorf("stored mark = %+v, want a v2 arrow", mark)
	}
}
