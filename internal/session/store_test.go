package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreSaveGetAndValidation(t *testing.T) {
	tmp := t.TempDir()
	st := NewStore(tmp)

	if _, err := st.Get("../escape"); err == nil {
		t.Fatal("expected error for path-traversal replay id")
	}
	if _, err := st.Get("bad/id"); err == nil {
		t.Fatal("expected error for slash in replay id")
	}

	def, err := st.Get("match_123")
	if err != nil {
		t.Fatalf("unexpected Get error: %v", err)
	}
	if def.IconScales.Player != 1 || def.IconScales.Ability != 1 {
		t.Fatalf("expected default icon scales = 1, got %+v", def.IconScales)
	}

	def.CustomNames["slot_0"] = "Munchkin"
	def.IconScales = IconScales{Player: 1.2, Ability: 0.9}
	def.Drawings["0"] = RoundDrawing{
		Annotations: []TacticalAnnotation{
			{ID: "a1", Kind: "arrow", Color: "#38bdf8", Points: [][2]float64{{100, 200}, {300, 400}}},
		},
		Ruler: &RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{1000, 0}},
	}
	def.Hypotheses = []Hypothesis{{ID: "h1", Title: "Default A pressure", Status: "supported"}}
	def.Annotations = []NoteAnnotation{{ID: "n1", RoundNum: 1, TimeMs: 32000, Text: "Late lurk timing", Tags: []string{"lurk"}}}

	saved, err := st.Save("match_123", def)
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if saved.UpdatedAt == "" {
		t.Fatal("expected UpdatedAt to be populated")
	}

	reloaded, err := st.Get("match_123")
	if err != nil {
		t.Fatalf("reload Get failed: %v", err)
	}
	if reloaded.CustomNames["slot_0"] != "Munchkin" {
		t.Fatalf("expected persisted custom name, got %+v", reloaded.CustomNames)
	}
	// The v1 ruler slot was saved as a ruler mark, so the round carries the
	// measurement in its mark list and the slot is empty on the way back.
	rd := reloaded.Drawings["0"]
	if len(rd.Annotations) != 2 || rd.Ruler != nil {
		t.Fatalf("expected the persisted marks and no ruler slot, got %+v", rd)
	}
	if rd.Annotations[0].Kind != RulerMarkKind || rd.Annotations[0].Label == "" {
		t.Fatalf("expected the persisted ruler mark with its read-out, got %+v", rd.Annotations[0])
	}
	if got := RulerLengthCm(rd.Annotations[0].Points[0], rd.Annotations[0].Points[1]); got != 1000 {
		t.Fatalf("reloaded ruler length = %v cm, want 1000", got)
	}
	if len(reloaded.Hypotheses) != 1 || len(reloaded.Annotations) != 1 {
		t.Fatalf("expected persisted coaching notes & hypotheses")
	}
}

func TestStoreReservedIDAndCorruptJSON(t *testing.T) {
	tmp := t.TempDir()
	st := NewStore(tmp)

	if _, err := st.Get("CON"); err == nil {
		t.Fatal("expected error for Windows reserved device name CON")
	}
	if _, err := st.Get("nul"); err == nil {
		t.Fatal("expected error for Windows reserved device name nul")
	}

	sessDir := filepath.Join(tmp, "sessions")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "broken_1.json"), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get("broken_1"); err == nil {
		t.Fatal("expected error when reading corrupt session JSON instead of silent data loss")
	}
}

func TestValidateIDDottedAndUnsafe(t *testing.T) {
	valid := []string{
		"match.v1-abcdef01",
		"a.b-c_d",
		"match_123",
		"a.1.b.2",
		strings.Repeat("a", 128),
	}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"...",
		".hidden",
		"x.",
		"con",
		"CON.txt",
		"lpt1",
		"Com7.backup",
		"a/b",
		`a\b`,
		"a b",
		" a",
		"a ",
		"a\tb",
		"a..b",
		strings.Repeat("a", 129),
	}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
}

func TestStoreSaveGetDottedReplayID(t *testing.T) {
	tmp := t.TempDir()
	st := NewStore(tmp)
	id := "match.v1-abcdef01"

	if _, err := st.Get(id); err != nil {
		t.Fatalf("Get for new dotted id should return defaults, got error: %v", err)
	}
	if _, err := st.Save(id, SessionData{CustomNames: map[string]string{"slot_0": "TenZ"}}); err != nil {
		t.Fatalf("Save for dotted id failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "sessions", id+".json")); err != nil {
		t.Fatalf("expected session file for dotted id: %v", err)
	}

	got, err := st.Get(id)
	if err != nil {
		t.Fatalf("Get saved dotted id failed: %v", err)
	}
	if got.ReplayID != id || got.CustomNames["slot_0"] != "TenZ" {
		t.Fatalf("unexpected session round-trip: %+v", got)
	}
}
