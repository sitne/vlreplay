package tactical

import (
	"testing"

	"github.com/sitne/vlreplay/internal/session"
)

func TestNormalizeHexColorAndColorList(t *testing.T) {
	if got, ok := NormalizeHexColor("  #F5B642 "); !ok || got != "#f5b642" {
		t.Fatalf("NormalizeHexColor = (%q, %v), want (#f5b642, true)", got, ok)
	}
	if got, ok := NormalizeHexColor("38bdf8"); !ok || got != "#38bdf8" {
		t.Fatalf("NormalizeHexColor(no hash) = (%q, %v)", got, ok)
	}
	if _, ok := NormalizeHexColor("#xyz123"); ok {
		t.Fatal("invalid hex should fail")
	}

	list := NormalizeColorList([]string{"#FFF111", "#fff111", "bad", "#112233"})
	if len(list) != 2 || list[0] != "#fff111" || list[1] != "#112233" {
		t.Fatalf("NormalizeColorList = %v", list)
	}
}

func TestNormalizePalettesAndPresets(t *testing.T) {
	pals := NormalizePalettes(nil)
	if len(pals) != 3 || pals[0].ID != PaletteTacticalID {
		t.Fatalf("default palettes = %+v", pals)
	}
	if got := NormalizeActivePalette("missing", pals); got != PaletteTacticalID {
		t.Fatalf("NormalizeActivePalette(missing) = %q", got)
	}

	presets := NormalizePresets([]Preset{
		{ID: PresetArrowID, Name: "dup-builtin", Color: "#ffffff"}, // rejected
		{ID: "u-1", Name: "Smoke Line", Kind: KindArrow, Color: "1de9b6", Style: session.AnnotationStyle{Dash: session.DashDashed}},
		{ID: "u-bad", Name: "Bad", Color: "not-a-hex"},
	})
	if len(presets) != 1 || presets[0].ID != "u-1" || presets[0].Color != "#1de9b6" {
		t.Fatalf("NormalizePresets = %+v", presets)
	}
}

func TestNormalizePalettesUpgradesLegacyTactical(t *testing.T) {
	legacy := []Palette{{
		ID:     PaletteTacticalID,
		Name:   "タクティカル",
		Colors: []string{"#facc15", "#38bdf8", "#ef4444", "#ffffff"},
	}}
	got := NormalizePalettes(legacy)
	if len(got[0].Colors) <= len(legacy[0].Colors) {
		t.Fatalf("legacy tactical palette stayed at %d colours, want the expanded default", len(got[0].Colors))
	}
	edited := []Palette{{
		ID:     PaletteTacticalID,
		Name:   "タクティカル",
		Colors: []string{"#111111", "#222222"},
	}}
	if kept := NormalizePalettes(edited); len(kept[0].Colors) != 2 || kept[0].Colors[0] != "#111111" {
		t.Fatalf("user-edited tactical palette = %v, want it kept verbatim", kept[0].Colors)
	}
}
