package session

// Tests for the ruler as a mark: the measurement's label and geometry, the v1
// ruler slot migrating into the mark list on read, and the label surviving a
// save and reload.

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestRulerLabelCombatTimes checks the ruler label's format: the distance in
// metres and the melee/rifle travel times over it, with zero and non-finite
// measurements clamped instead of rendering NaN.
func TestRulerLabelCombatTimes(t *testing.T) {
	cases := []struct {
		name       string
		start, end [2]float64
		want       string
	}{
		{"audit example", [2]float64{0, 0}, [2]float64{1230, 0}, "12.3 m  (近接武器 1.8s / ライフル 2.3s)"},
		{"ten metres", [2]float64{0, 0}, [2]float64{1000, 0}, "10.0 m  (近接武器 1.5s / ライフル 1.9s)"},
		{"diagonal", [2]float64{0, 0}, [2]float64{3000, 4000}, "50.0 m  (近接武器 7.4s / ライフル 9.3s)"},
		{"negative coordinates", [2]float64{-250, -250}, [2]float64{-250, 250}, "5.0 m  (近接武器 0.7s / ライフル 0.9s)"},
		{"zero length", [2]float64{50, 50}, [2]float64{50, 50}, "0.0 m  (近接武器 0.0s / ライフル 0.0s)"},
		{"non-finite clamps", [2]float64{math.NaN(), 0}, [2]float64{1000, 0}, "0.0 m  (近接武器 0.0s / ライフル 0.0s)"},
	}
	for _, tc := range cases {
		if got := RulerLabel(tc.start, tc.end); got != tc.want {
			t.Errorf("%s: RulerLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestNewRulerMark checks the shape the ruler tool saves: kind "ruler", the two
// endpoints, the shared colour, the plain style and the distance read-out.
func TestNewRulerMark(t *testing.T) {
	mark := NewRulerMark([2]float64{0, 0}, [2]float64{1000, 0})
	if mark.Kind != RulerMarkKind {
		t.Errorf("kind = %q, want %q", mark.Kind, RulerMarkKind)
	}
	if mark.Color != RulerMarkColor {
		t.Errorf("color = %q, want %q", mark.Color, RulerMarkColor)
	}
	if mark.V != AnnotationVersion {
		t.Errorf("v = %d, want %d", mark.V, AnnotationVersion)
	}
	if len(mark.Points) != 2 || mark.Points[0] != [2]float64{0, 0} || mark.Points[1] != [2]float64{1000, 0} {
		t.Errorf("points = %+v, want the two endpoints", mark.Points)
	}
	if mark.Style == nil || mark.Style.Dash != DashSolid ||
		mark.Style.StartCap != CapNone || mark.Style.EndCap != CapNone {
		t.Errorf("style = %+v, want solid with no caps", mark.Style)
	}
	if want := "10.0 m  (近接武器 1.5s / ライフル 1.9s)"; mark.Label != want {
		t.Errorf("label = %q, want %q", mark.Label, want)
	}
	if mark.ID != "" || mark.PresetID != "" {
		t.Errorf("the constructor must leave the ID and preset to the caller: %+v", mark)
	}
	// The two marks never share their style pointer.
	other := NewRulerMark([2]float64{0, 0}, [2]float64{1, 0})
	other.Style.Dash = DashDotted
	if mark.Style.Dash != DashSolid {
		t.Error("two ruler marks share one style pointer")
	}

	start, end, ok := RulerMarkEnds(&mark)
	if !ok || start != [2]float64{0, 0} || end != [2]float64{1000, 0} {
		t.Errorf("RulerMarkEnds = %v, %v, %v", start, end, ok)
	}
	if _, _, ok := RulerMarkEnds(&TacticalAnnotation{Kind: "pen"}); ok {
		t.Error("RulerMarkEnds accepted a pen mark")
	}
	if _, _, ok := RulerMarkEnds(&TacticalAnnotation{Kind: RulerMarkKind, Points: [][2]float64{{0, 0}}}); ok {
		t.Error("RulerMarkEnds accepted a one-point ruler")
	}
	if _, _, ok := RulerMarkEnds(nil); ok {
		t.Error("RulerMarkEnds accepted nil")
	}
}

// TestNormalizeDrawingMigratesLegacyRuler is the backwards-compatibility test:
// a round stored with the v1 ruler slot reads as a ruler mark in the mark list,
// with the distance label filled in, and the slot is cleared so a save cannot
// write it twice.
func TestNormalizeDrawingMigratesLegacyRuler(t *testing.T) {
	d := RoundDrawing{
		Annotations: []TacticalAnnotation{
			{ID: "a1", Kind: "arrow", Color: "#facc15", Points: [][2]float64{{100, 200}, {300, 400}}},
		},
		Ruler: &RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{1240, 0}},
	}
	NormalizeDrawing(&d)
	if d.Ruler != nil {
		t.Errorf("the v1 slot was not cleared: %+v", d.Ruler)
	}
	if len(d.Annotations) != 2 {
		t.Fatalf("marks = %d, want the migrated ruler and the arrow", len(d.Annotations))
	}
	ruler := d.Annotations[0]
	if ruler.Kind != RulerMarkKind {
		t.Fatalf("the migrated mark is %q, want %q", ruler.Kind, RulerMarkKind)
	}
	if ruler.ID != LegacyRulerMarkID {
		t.Errorf("migrated ID = %q, want %q", ruler.ID, LegacyRulerMarkID)
	}
	if ruler.Points[0] != [2]float64{0, 0} || ruler.Points[1] != [2]float64{1240, 0} {
		t.Errorf("migrated points = %+v, want the old start and end", ruler.Points)
	}
	if want := RulerLabel([2]float64{0, 0}, [2]float64{1240, 0}); ruler.Label != want {
		t.Errorf("migrated label = %q, want %q", ruler.Label, want)
	}
	if ruler.Color != RulerMarkColor || ruler.V != AnnotationVersion || ruler.Style == nil {
		t.Errorf("the migrated mark was not normalized: %+v", ruler)
	}
	// The migrated measurement sorts first, which is the lowest hit priority:
	// the v1 hit test reached the ruler only after every annotation.
	if d.Annotations[0].Kind != RulerMarkKind || d.Annotations[1].ID != "a1" {
		t.Errorf("mark order = %+v, want the ruler first", d.Annotations)
	}

	// Reading it again changes nothing and never produces a second ruler.
	NormalizeDrawing(&d)
	if len(d.Annotations) != 2 {
		t.Fatalf("a second normalize changed the round: %+v", d.Annotations)
	}
}

// TestNormalizeDrawingKeepsAnExistingRulerMark checks a round that carries both
// the v1 slot and a measurement keeps the mark list as the truth: the slot is
// dropped without adding a duplicate measurement.
func TestNormalizeDrawingKeepsAnExistingRulerMark(t *testing.T) {
	d := RoundDrawing{
		Annotations: []TacticalAnnotation{NewRulerMark([2]float64{0, 0}, [2]float64{500, 0})},
		Ruler:       &RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{9000, 0}},
	}
	d.Annotations[0].ID = "drawn"
	NormalizeDrawing(&d)
	if d.Ruler != nil {
		t.Errorf("the v1 slot was not cleared: %+v", d.Ruler)
	}
	if len(d.Annotations) != 1 || d.Annotations[0].ID != "drawn" {
		t.Fatalf("marks = %+v, want the one measurement the round already had", d.Annotations)
	}
}

// TestGetMigratesAV1RulerFile checks the read path end to end: a session file
// written before the ruler became a mark loads with a ruler mark, and saving it
// back writes the mark without the v1 slot.
func TestGetMigratesAV1RulerFile(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	const id = "match.v1-ruler0001"
	raw := `{"replayId":"` + id + `","drawings":{"0":{
		"annotations":[{"id":"p","kind":"pen","color":"#38bdf8","points":[[0,0],[1,1],[2,2]]}],
		"ruler":{"start":[0,0],"end":[1000,0]}
	}}}`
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
	rd := data.Drawings["0"]
	if rd.Ruler != nil {
		t.Errorf("the v1 slot survived the read: %+v", rd.Ruler)
	}
	if len(rd.Annotations) != 2 || rd.Annotations[0].Kind != RulerMarkKind {
		t.Fatalf("marks = %+v, want the migrated ruler and the pen", rd.Annotations)
	}
	if want := "10.0 m  (近接武器 1.5s / ライフル 1.9s)"; rd.Annotations[0].Label != want {
		t.Errorf("ruler label = %q, want %q", rd.Annotations[0].Label, want)
	}

	// Saving writes the mark and no ruler key at all.
	if _, err := store.Save(id, data); err != nil {
		t.Fatalf("Save: %v", err)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "sessions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Drawings map[string]map[string]json.RawMessage `json:"drawings"`
	}
	if err := json.Unmarshal(stored, &doc); err != nil {
		t.Fatalf("stored session is not JSON: %v", err)
	}
	if _, ok := doc.Drawings["0"]["ruler"]; ok {
		t.Errorf("the saved round still writes the v1 ruler slot:\n%s", stored)
	}
	if len(doc.Drawings["0"]["annotations"]) == 0 {
		t.Errorf("the saved round has no marks:\n%s", stored)
	}
}

// TestRulerLabelSurvivesSaveAndReload checks the label is stored rather than
// recomputed: a measurement saved with a read-out reads back exactly, and a
// ruler that arrives without a label gets one from its endpoints.
func TestRulerLabelSurvivesSaveAndReload(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	const id = "match.rulerlabel01"

	mark := NewRulerMark([2]float64{0, 0}, [2]float64{1230, 0})
	mark.ID = "ruler-drawn"
	if _, err := store.Save(id, SessionData{Drawings: map[string]RoundDrawing{
		"0": {Annotations: []TacticalAnnotation{mark}},
	}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	marks := reloaded.Drawings["0"].Annotations
	if len(marks) != 1 || marks[0].ID != "ruler-drawn" {
		t.Fatalf("reloaded marks = %+v", marks)
	}
	if want := "12.3 m  (近接武器 1.8s / ライフル 2.3s)"; marks[0].Label != want {
		t.Errorf("reloaded label = %q, want the saved %q", marks[0].Label, want)
	}
	if marks[0].Style == nil || marks[0].Style.Dash != DashSolid {
		t.Errorf("reloaded style = %+v, want the saved solid style", marks[0].Style)
	}

	// A hand-written mark with no label is read with one derived from its
	// endpoints, so the painter never has to show an empty pill.
	bare := TacticalAnnotation{ID: "bare", Kind: RulerMarkKind, Points: [][2]float64{{0, 0}, {2000, 0}}}
	NormalizeAnnotation(&bare)
	if want := RulerLabel([2]float64{0, 0}, [2]float64{2000, 0}); bare.Label != want {
		t.Errorf("derived label = %q, want %q", bare.Label, want)
	}
	// A label on another kind is still dropped.
	pen := TacticalAnnotation{ID: "p", Kind: "pen", Points: [][2]float64{{0, 0}, {1, 1}}, Label: "stray"}
	NormalizeAnnotation(&pen)
	if pen.Label != "" {
		t.Errorf("a pen kept a label: %q", pen.Label)
	}
}
