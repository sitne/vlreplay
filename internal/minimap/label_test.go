package minimap

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

// perturbedPortrait flips one source pixel of an icon. After the template's
// area resize the two portraits differ by one unit in a single template pixel:
// the synthetic equivalent of two agent cards that look the same at 11 px.
func perturbedPortrait(src image.Image) image.Image {
	bounds := src.Bounds()
	dst := image.NewNRGBA(bounds)
	draw.Draw(dst, bounds, src, bounds.Min, draw.Src)
	c := dst.NRGBAAt(bounds.Min.X+bounds.Dx()/2, bounds.Min.Y+bounds.Dy()/2)
	c.R = 255 - c.R
	dst.SetNRGBA(bounds.Min.X+bounds.Dx()/2, bounds.Min.Y+bounds.Dy()/2, c)
	return dst
}

func TestDecideAgentRequiresMargin(t *testing.T) {
	cases := []struct {
		name   string
		scores []agentScore
		margin float64
		want   string
	}{
		{"clear winner", []agentScore{{"yoru", 0.90}, {"omen", 0.40}}, 0.05, "yoru"},
		{"just enough", []agentScore{{"yoru", 0.90}, {"omen", 0.85}}, 0.05, "yoru"},
		{"below the margin", []agentScore{{"yoru", 0.88}, {"omen", 0.85}}, 0.05, ""},
		{"exact tie", []agentScore{{"yoru", 0.70}, {"omen", 0.70}}, 0.05, ""},
		{"single template", []agentScore{{"yoru", 0.71}}, 0.05, "yoru"},
		{"nothing matched", []agentScore{{"yoru", -1}, {"omen", -1}}, 0.05, ""},
		{"no templates", nil, 0.05, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := decideAgent(tc.scores, tc.margin)
			if got != tc.want {
				t.Fatalf("decideAgent(%v) = %q, want %q", tc.scores, got, tc.want)
			}
		})
	}

	// The accepted winner's score is still reported when the label is refused:
	// the tracker ranks candidates by it.
	_, score := decideAgent([]agentScore{{"yoru", 0.62}, {"omen", 0.60}}, 0.05)
	if math.Abs(score-0.62) > 1e-9 {
		t.Fatalf("ambiguous best score = %v, want 0.62", score)
	}
}

// TestDetectRefusesAmbiguousAgentLabel renders Yoru's portrait with a nearly
// identical Omen template registered beside it, the shape of the real
// Yoru/Omen confusion: the two scores are inside the margin, so no template can
// win the label and the detector must refuse to guess.
func TestDetectRefusesAmbiguousAgentLabel(t *testing.T) {
	yoru := newSyntheticIcon(0)
	icons := map[string]image.Image{
		"yoru": yoru,
		"omen": perturbedPortrait(yoru),
	}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"yoru", "omen"}, nil, bg)

	const cx, cy = 200, 180
	frame := syntheticFrame(560, 520)
	drawRing(frame, cx, cy, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
	drawTemplate(frame, cx, cy, d.templates["yoru"])

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("got %d candidates, want the one marker: %+v", len(cands), cands)
	}
	if cands[0].Agent != "" {
		t.Fatalf("ambiguous marker agent = %q, want an empty label", cands[0].Agent)
	}
	if cands[0].AgentScore < 0.9 {
		t.Fatalf("ambiguous marker still reports its best score, got %.3f", cands[0].AgentScore)
	}
	diff := cands[0].AgentScores["yoru"] - cands[0].AgentScores["omen"]
	if diff >= agentMargin || cands[0].AgentScores["omen"] < 0.9 {
		t.Fatalf("fixture is not ambiguous enough: scores %v, gap %.3f", cands[0].AgentScores, diff)
	}
}

func TestDetectConfirmsClearAgentLabel(t *testing.T) {
	icons := map[string]image.Image{
		"yoru": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"yoru", "omen"}, nil, bg)

	const cx, cy = 200, 180
	frame := syntheticFrame(560, 520)
	drawRing(frame, cx, cy, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
	drawTemplate(frame, cx, cy, d.templates["yoru"])

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 1 || cands[0].Agent != "yoru" {
		t.Fatalf("candidates = %+v, want the clear yoru label", cands)
	}
	if cands[0].AgentScores["yoru"] <= cands[0].AgentScores["omen"]+agentMargin {
		t.Fatalf("yoru score profile = %v, want the winner outside the margin", cands[0].AgentScores)
	}
}

// drawInvertedTemplate paints the portrait with its colours flipped. The dark
// spectate palette does this to the card-to-minimap contrast, which makes plain
// RGB correlation rank the correct icon last.
func drawInvertedTemplate(img *image.NRGBA, cx, cy int, tmpl *template) {
	x0 := cx - tmpl.half
	y0 := cy - tmpl.half
	for y := 0; y < tmpl.size; y++ {
		for x := 0; x < tmpl.size; x++ {
			i := y*tmpl.size + x
			img.SetNRGBA(x0+x, y0+y, color.NRGBA{
				R: uint8(255 - tmpl.px[0][i]),
				G: uint8(255 - tmpl.px[1][i]),
				B: uint8(255 - tmpl.px[2][i]),
				A: 255,
			})
		}
	}
}

// TestDetectRecognisesContrastInvertedPortrait pins the luma rescue: an
// inverted Yoru marker must still be found and named Yoru, not handed to the
// unrelated Omen template whose plain RGB correlation is only near zero.
func TestDetectRecognisesContrastInvertedPortrait(t *testing.T) {
	icons := map[string]image.Image{
		"yoru": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"yoru", "omen"}, nil, bg)

	const cx, cy = 220, 190
	frame := syntheticFrame(560, 520)
	drawRing(frame, cx, cy, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
	drawInvertedTemplate(frame, cx, cy, d.templates["yoru"])

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("got %d candidates, want the inverted marker: %+v", len(cands), cands)
	}
	if cands[0].Agent != "yoru" {
		t.Fatalf("inverted Yoru marker agent = %q, want yoru (scores %v)",
			cands[0].Agent, cands[0].AgentScores)
	}
}

// TestDetectMatchesMarkerAtAlternativeTemplateScale draws the Yoru portrait at
// the size of a non-primary template scale. The label decision has to score all
// scales, because the primary window alone no longer sees the exact portrait.
func TestDetectMatchesMarkerAtAlternativeTemplateScale(t *testing.T) {
	icons := map[string]image.Image{
		"yoru": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"yoru", "omen"}, nil, bg)
	scales := d.variants["yoru"]
	if len(scales) != 3 {
		t.Fatalf("got %d template scales, want the primary plus both neighbours", len(scales))
	}

	for _, scale := range scales[1:] {
		const cx, cy = 220, 190
		frame := syntheticFrame(560, 520)
		drawRing(frame, cx, cy, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
		drawTemplate(frame, cx, cy, scale)

		cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
		if err != nil {
			t.Fatalf("Detect at scale %d: %v", scale.size, err)
		}
		if len(cands) != 1 || cands[0].Agent != "yoru" {
			t.Fatalf("scale %d: candidates = %+v, want yoru", scale.size, cands)
		}
	}
}

// TestLimitCandidatesKeepsUnlabelledMarkers pins the cap exemption: refusing a
// label must not collapse five real markers into the two-candidate pair budget.
func TestLimitCandidatesKeepsUnlabelledMarkers(t *testing.T) {
	d := newTestDetector(t, map[string]image.Image{
		"yoru": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}, []string{"yoru", "omen"}, nil, syntheticFrame(64, 64))

	cands := make([]Candidate, 0, 5)
	for i := 0; i < 5; i++ {
		cands = append(cands, Candidate{
			PX: 100 + 70*float64(i), PY: 150, Role: RoleAttack,
			AgentScore: 0.6 - 0.05*float64(i),
		})
	}
	kept := d.limitCandidates(cands)
	if len(kept) != len(cands) {
		t.Fatalf("kept %d unlabelled candidates, want all %d: %+v", len(kept), len(cands), kept)
	}
}
