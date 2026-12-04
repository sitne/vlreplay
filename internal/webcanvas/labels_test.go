package webcanvas

import (
	"math"
	"strings"
	"testing"
)

// TestLabelSizesNeverDropBelowTheWebFloor pins W-08 for the canvas: every
// painted label is at least 12 px at every stage size, the sizes scale with the
// map and stop growing at the cap, and the player disc is large enough for a
// 12 px agent initial.
func TestLabelSizesNeverDropBelowTheWebFloor(t *testing.T) {
	sizes := []float64{0, 1, 120, 320, 449, 560, 584, 800, 1200, 2400, 10000}
	var previous LabelSizes
	for i, mapSize := range sizes {
		got := Labels(mapSize)
		for _, field := range []struct {
			name string
			px   float64
		}{
			{"name", got.Name},
			{"hp", got.HP},
			{"ruler", got.Ruler},
			{"spike", got.Spike},
			{"scale bar", got.ScaleBar},
			{"callout", got.Callout},
			{"site letter", got.SiteLetter},
		} {
			if field.px < MinTextPx {
				t.Errorf("Labels(%v).%s = %.2f px, want >= %.0f px", mapSize, field.name, field.px, MinTextPx)
			}
		}
		if got.Name < 13 {
			t.Errorf("Labels(%v).Name = %.2f px, want >= 13 px", mapSize, got.Name)
		}
		if got.Ruler < 13 {
			t.Errorf("Labels(%v).Ruler = %.2f px, want >= 13 px", mapSize, got.Ruler)
		}
		if got.IconRadius < 14 || got.IconRadius > 24 {
			t.Errorf("Labels(%v).IconRadius = %.2f, want 14..24", mapSize, got.IconRadius)
		}
		if i > 0 {
			if got.Name < previous.Name || got.HP < previous.HP || got.Ruler < previous.Ruler {
				t.Errorf("Labels(%v) shrank from %+v to %+v: labels must scale with the stage", mapSize, previous, got)
			}
		}
		previous = got
	}

	// The scale is capped so a 4K stage does not produce billboard labels.
	if big := Labels(4000); big.Name > 13*maxTextScale+0.001 {
		t.Errorf("Labels(4000).Name = %.2f px, want <= %.2f (the %.2fx cap)", big.Name, 13*maxTextScale, maxTextScale)
	}
	// The reference stage is the comfortable 13 px tier the audit asks for.
	if ref := Labels(referenceMapSize); ref.Name < 13 || ref.Name > 14 {
		t.Errorf("Labels(%v).Name = %.2f px, want 13..14 px at the reference stage", referenceMapSize, ref.Name)
	}
}

// TestFontUsesTheDeliveredStack pins W-23 for the canvas: no "Inter" (there is
// no webfont), and a requested size below the floor is raised, never honoured.
func TestFontUsesTheDeliveredStack(t *testing.T) {
	font := Font(600, 13)
	if !strings.Contains(font, "13.0px") {
		t.Errorf("Font(600, 13) = %q, want the 13px size", font)
	}
	if strings.Contains(strings.ToLower(font), "inter") {
		t.Errorf("Font() still names the undelivered Inter webfont: %q", font)
	}
	if !strings.Contains(font, "Segoe UI") || !strings.Contains(font, "system-ui") {
		t.Errorf("Font() does not name the --font-ui fallback stack: %q", font)
	}
	if tiny := Font(600, 4); !strings.Contains(tiny, "12.0px") {
		t.Errorf("Font(600, 4) = %q, want the 12px floor", tiny)
	}
	if weight := Font(0, 13); !strings.HasPrefix(weight, "600 ") {
		t.Errorf("Font(0, 13) = %q, want the default 600 weight", weight)
	}
}

// TestDeathMarkerShapeEncodesTheTeam pins the non-colour death cue: the two
// teams paint different outlines and the unknown team a third one.
func TestDeathMarkerShapeEncodesTheTeam(t *testing.T) {
	def := MarkerShape("defender")
	atk := MarkerShape("attacker")
	unknown := MarkerShape("")
	if def == atk {
		t.Fatalf("defender and attacker markers share the shape %q: the team is colour-only", def)
	}
	if unknown == def || unknown == atk {
		t.Errorf("unknown marker shape %q must differ from %q and %q", unknown, def, atk)
	}
	if def != "circle" || atk != "triangle" {
		t.Errorf("MarkerShape = circle/triangle expected, got %q/%q", def, atk)
	}
}

func TestSpikeLabel(t *testing.T) {
	cases := []struct {
		status, progress, want string
	}{
		{"planted", "", "SPIKE"},
		{"planted", "defuse", "解除中"},
		{"dropped", "plant", "設置中"},
		{"planted", "plant", "設置中"},
		{"dropped", "", ""},
		{"carried", "", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := SpikeLabel(tc.status, tc.progress); got != tc.want {
			t.Errorf("SpikeLabel(%q, %q) = %q, want %q", tc.status, tc.progress, got, tc.want)
		}
	}
}

func TestHPText(t *testing.T) {
	if got := HPText(100, 0); got != "100" {
		t.Errorf("HPText(100, 0) = %q, want 100", got)
	}
	if got := HPText(100, 50); got != "100+50" {
		t.Errorf("HPText(100, 50) = %q, want 100+50", got)
	}
	if got := HPText(0, 0); got != "0" {
		t.Errorf("HPText(0, 0) = %q, want 0", got)
	}
}

// TestClampTextCentreAndTop pins the no-clipping rule: a label near a canvas
// edge is pulled back inside the margin, and one wider than the canvas is
// centred instead of overflowing.
func TestClampTextCentreAndTop(t *testing.T) {
	// A 60 px label centred at the left edge must move to margin + 30.
	if got := ClampTextCenter(-40, 60, 600, 8); got != 38 {
		t.Errorf("ClampTextCenter(-40, 60, 600, 8) = %v, want 38", got)
	}
	if got := ClampTextCenter(640, 60, 600, 8); got != 562 {
		t.Errorf("ClampTextCenter(640, 60, 600, 8) = %v, want 562", got)
	}
	if got := ClampTextCenter(300, 60, 600, 8); got != 300 {
		t.Errorf("ClampTextCenter(300, 60, 600, 8) = %v, want an unchanged 300", got)
	}
	if got := ClampTextCenter(300, 900, 600, 8); got != 300 {
		t.Errorf("ClampTextCenter with an over-wide label = %v, want the canvas centre", got)
	}
	if got := ClampTextCenter(300, 60, 0, 8); got != 300 {
		t.Errorf("ClampTextCenter on a zero-width canvas = %v, want the input", got)
	}

	// 21 px line in a 400 px canvas: top is clamped to 8 and to 400-8-21.
	if got := ClampTextTop(-5, 21, 400, 8); got != 8 {
		t.Errorf("ClampTextTop(-5) = %v, want 8", got)
	}
	if got := ClampTextTop(500, 21, 400, 8); got != 371 {
		t.Errorf("ClampTextTop(500) = %v, want 371", got)
	}
	if got := ClampTextTop(200, 21, 400, 8); got != 200 {
		t.Errorf("ClampTextTop(200) = %v, want an unchanged 200", got)
	}
	if got := ClampTextTop(math.NaN(), 21, 400, 8); got != 0 {
		t.Errorf("ClampTextTop(NaN) = %v, want 0", got)
	}
}
