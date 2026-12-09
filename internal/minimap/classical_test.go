package minimap

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

func newSyntheticIcon(pattern int) image.Image {
	const size = 64
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	palette := []color.NRGBA{
		{R: 30, G: 60, B: 200, A: 255},
		{R: 90, G: 40, B: 190, A: 255},
		{R: 50, G: 90, B: 220, A: 255},
		{R: 120, G: 50, B: 180, A: 255},
		{R: 210, G: 130, B: 20, A: 255},
		{R: 200, G: 90, B: 30, A: 255},
		{R: 180, G: 160, B: 40, A: 255},
		{R: 150, G: 110, B: 30, A: 255},
	}
	// Aperiodic 6 px tiles keep the template from producing a second,
	// periodic NCC peak a few pixels away.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			h := uint32(pattern+1)*374761393 + uint32(x/6)*668265263 + uint32(y/6)*2147483647
			h = (h ^ (h >> 13)) * 1274126177
			h ^= h >> 16
			img.SetNRGBA(x, y, palette[h%uint32(len(palette))])
		}
	}
	return img
}

func syntheticFrame(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 60, G: 70, B: 80, A: 255})
		}
	}
	return img
}

func drawTemplate(img *image.NRGBA, cx, cy int, tmpl *template) {
	x0 := cx - tmpl.half
	y0 := cy - tmpl.half
	for y := 0; y < tmpl.size; y++ {
		for x := 0; x < tmpl.size; x++ {
			i := y*tmpl.size + x
			img.SetNRGBA(x0+x, y0+y, color.NRGBA{
				R: uint8(tmpl.px[0][i] + 0.5),
				G: uint8(tmpl.px[1][i] + 0.5),
				B: uint8(tmpl.px[2][i] + 0.5),
				A: 255,
			})
		}
	}
}

func drawRing(img *image.NRGBA, cx, cy int, rIn, rOut float64, c color.NRGBA) {
	for y := cy - int(math.Ceil(rOut)); y <= cy+int(math.Ceil(rOut)); y++ {
		for x := cx - int(math.Ceil(rOut)); x <= cx+int(math.Ceil(rOut)); x++ {
			d := math.Hypot(float64(x-cx), float64(y-cy))
			if d >= rIn && d <= rOut {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}

func newTestDetector(t *testing.T, icons map[string]image.Image, atk, def []string, bg image.Image) *ClassicalDetector {
	t.Helper()
	d, err := NewClassicalDetector(ClassicalConfig{
		Transform:     Transform{X0: 60, Y0: 40, Size: 415},
		AgentIcons:    icons,
		AttackAgents:  atk,
		DefenseAgents: def,
		Background:    bg,
	})
	if err != nil {
		t.Fatalf("NewClassicalDetector: %v", err)
	}
	return d
}

func TestDetectFindsSyntheticMarkers(t *testing.T) {
	icons := map[string]image.Image{
		"jett": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	frame := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"jett"}, []string{"omen"}, bg)

	atkX, atkY := 180, 160
	defX, defY := 340, 300
	drawRing(frame, atkX, atkY, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
	drawTemplate(frame, atkX, atkY, d.templates["jett"])
	drawRing(frame, defX, defY, 6, 9, color.NRGBA{R: 20, G: 200, B: 160, A: 255})
	drawTemplate(frame, defX, defY, d.templates["omen"])

	roi := Transform{X0: 60, Y0: 40, Size: 415}.ROI(24)
	cands, err := d.Detect(frame, roi)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("got %d candidates, want 2: %+v", len(cands), cands)
	}
	atk := nearest(cands, "atk", atkX, atkY)
	if atk == nil {
		t.Fatalf("no atk candidate: %+v", cands)
	}
	if math.Abs(atk.PX-float64(atkX)) > 2 || math.Abs(atk.PY-float64(atkY)) > 2 {
		t.Fatalf("atk position = (%.1f, %.1f), want (%d, %d)", atk.PX, atk.PY, atkX, atkY)
	}
	if atk.Agent != "jett" {
		t.Fatalf("atk agent = %q, want jett", atk.Agent)
	}
	if atk.AgentScore < 0.9 {
		t.Fatalf("atk agent score = %.3f, want >= 0.9", atk.AgentScore)
	}
	if atk.RingScore <= minRingScore {
		t.Fatalf("atk ring score = %.3f, want > %.2f", atk.RingScore, minRingScore)
	}
	def := nearest(cands, "def", defX, defY)
	if def == nil {
		t.Fatalf("no def candidate: %+v", cands)
	}
	if math.Abs(def.PX-float64(defX)) > 2 || math.Abs(def.PY-float64(defY)) > 2 {
		t.Fatalf("def position = (%.1f, %.1f), want (%d, %d)", def.PX, def.PY, defX, defY)
	}
	if def.Agent != "omen" {
		t.Fatalf("def agent = %q, want omen", def.Agent)
	}
	if math.Hypot(def.ViewDX, def.ViewDY) < 0.99 && def.ViewConf > 0 {
		t.Fatalf("view vector is not normalized: (%.3f, %.3f) conf %.3f", def.ViewDX, def.ViewDY, def.ViewConf)
	}
}

func TestDetectRequiresRing(t *testing.T) {
	icons := map[string]image.Image{"jett": newSyntheticIcon(0)}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"jett"}, nil, bg)

	frame := syntheticFrame(560, 520)
	drawTemplate(frame, 180, 160, d.templates["jett"]) // face, no ring

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("got %d candidates, want 0 without a ring: %+v", len(cands), cands)
	}
}

func TestExtractRoleThresholds(t *testing.T) {
	d := newTestDetector(t, map[string]image.Image{"jett": newSyntheticIcon(0)}, []string{"jett"}, nil, syntheticFrame(64, 64))
	const w, h = 32, 32
	img := newRGBImage(w, h)
	baseValid := make([]bool, w*h)
	for i := range baseValid {
		baseValid[i] = true
	}
	other := make([]float32, w*h)
	white := make([]float32, w*h)
	teamMask := make([]float32, w*h)
	cone := make([]float32, w*h)

	cases := []struct {
		name string
		face float32
		ring float32
		want bool
	}{
		{"face below the 0.34 floor", 0.33, 0.20, false},
		{"ring below the 0.12 floor", 0.50, 0.11, false},
		{"weak face and weak ring", 0.35, 0.15, false},
		{"strong face, weak ring", 0.41, 0.13, true},
		{"weak face, strong ring", 0.35, 0.17, true},
		// Face just under the 0.40 strong floor with a ring under 0.16: the
		// weak-face branch rejects it, which pins StrongFaceScore too.
		{"just under the strong floor", 0.38, 0.15, false},
		// The floor values themselves: face >= 0.34 and ring > 0.12 are
		// accepted, ring == 0.12 is not.
		{"face at the floor", 0.34, 0.20, true},
		{"ring at the floor", 0.50, 0.12, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fmap := newFloatImage(w, h, tc.face)
			ring := make([]float32, w*h)
			for i := range ring {
				ring[i] = tc.ring
			}
			cands := d.extractRole(RoleAttack, []string{"jett"},
				map[string]*floatImage{"jett": fmap}, ring, other, white,
				baseValid, teamMask, cone, img, 0, 0)
			if got := len(cands) > 0; got != tc.want {
				t.Fatalf("detected=%v, want %v (%d candidates)", got, tc.want, len(cands))
			}
		})
	}
}

func TestExtractRoleSpectatedWhiteRing(t *testing.T) {
	icons := map[string]image.Image{"jett": newSyntheticIcon(0)}
	const w, h = 32, 32
	img := newRGBImage(w, h)
	fmap := newFloatImage(w, h, 0.5)
	ringTeam := make([]float32, w*h)
	ringOther := make([]float32, w*h)
	ringWhite := make([]float32, w*h)
	for i := range ringTeam {
		ringTeam[i] = 0.02
		ringOther[i] = 0.10
		ringWhite[i] = 0.20
	}
	baseValid := make([]bool, w*h)
	for i := range baseValid {
		baseValid[i] = true
	}
	teamMask := make([]float32, w*h)
	cone := make([]float32, w*h)
	faceMaps := map[string]*floatImage{"jett": fmap}

	spectated, err := NewClassicalDetector(ClassicalConfig{
		Transform:      Transform{Size: 415},
		AgentIcons:     icons,
		AttackAgents:   []string{"jett"},
		SpectatedRole:  RoleAttack,
		SpectatedAgent: "jett",
	})
	if err != nil {
		t.Fatal(err)
	}
	cands := spectated.extractRole(RoleAttack, []string{"jett"}, faceMaps, ringTeam, ringOther, ringWhite,
		baseValid, teamMask, cone, img, 0, 0)
	if len(cands) == 0 {
		t.Fatal("spectated white-ring marker was not detected")
	}

	plain, err := NewClassicalDetector(ClassicalConfig{
		Transform:    Transform{Size: 415},
		AgentIcons:   icons,
		AttackAgents: []string{"jett"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fmap = newFloatImage(w, h, 0.5)
	cands = plain.extractRole(RoleAttack, []string{"jett"}, map[string]*floatImage{"jett": fmap}, ringTeam, ringOther, ringWhite,
		baseValid, teamMask, cone, img, 0, 0)
	if len(cands) != 0 {
		t.Fatalf("non-spectated detector accepted a white-only ring: %+v", cands)
	}
}

func TestExtractRoleNMSAndMerge(t *testing.T) {
	d := newTestDetector(t, map[string]image.Image{
		"jett": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}, []string{"jett", "omen"}, nil, syntheticFrame(64, 64))

	const w, h = 64, 64
	img := newRGBImage(w, h)
	ring := make([]float32, w*h)
	white := make([]float32, w*h)
	other := make([]float32, w*h)
	for i := range ring {
		ring[i] = 0.2
	}
	baseValid := make([]bool, w*h)
	for i := range baseValid {
		baseValid[i] = true
	}
	teamMask := make([]float32, w*h)
	cone := make([]float32, w*h)

	// Same-agent NMS: two peaks 4 px apart collapse to one.
	fmapA := newFloatImage(w, h, 0)
	fmapA.px[20*w+20] = 1
	fmapA.px[20*w+24] = 1
	cands := d.extractRole(RoleAttack, []string{"jett"},
		map[string]*floatImage{"jett": fmapA}, ring, other, white,
		baseValid, teamMask, cone, img, 0, 0)
	if len(cands) != 1 {
		t.Fatalf("same-agent NMS kept %d candidates, want 1: %+v", len(cands), cands)
	}

	// Cross-agent merge: two agents peaking 2.2 px apart merge to one.
	fmapB := newFloatImage(w, h, 0)
	fmapA = newFloatImage(w, h, 0)
	fmapA.px[20*w+20] = 1
	fmapB.px[21*w+22] = 1
	cands = d.extractRole(RoleAttack, []string{"jett", "omen"},
		map[string]*floatImage{"jett": fmapA, "omen": fmapB}, ring, other, white,
		baseValid, teamMask, cone, img, 0, 0)
	if len(cands) != 1 {
		t.Fatalf("cross-agent merge kept %d candidates, want 1: %+v", len(cands), cands)
	}
}

func TestDetectSeparatedMarkers(t *testing.T) {
	// Two different agents of the same role keep one best candidate each; the
	// per-(role, agent) cap must not merge separate markers.
	icons := map[string]image.Image{
		"jett": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, []string{"jett", "omen"}, nil, bg)

	frame := syntheticFrame(560, 520)
	for _, marker := range []struct {
		cx    int
		agent string
	}{{160, "jett"}, {200, "omen"}} {
		drawRing(frame, marker.cx, 200, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
		drawTemplate(frame, marker.cx, 200, d.templates[marker.agent])
	}
	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("got %d candidates, want 2 for separated markers: %+v", len(cands), cands)
	}
	for _, want := range []struct {
		agent string
		cx    int
	}{{"jett", 160}, {"omen", 200}} {
		found := false
		for _, c := range cands {
			if c.Agent == want.agent && math.Abs(c.PX-float64(want.cx)) <= 2 && math.Abs(c.PY-200) <= 2 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no %s candidate near x=%d: %+v", want.agent, want.cx, cands)
		}
	}
}

func TestDetectEdgeCases(t *testing.T) {
	icons := map[string]image.Image{"jett": newSyntheticIcon(0)}
	bg := syntheticFrame(320, 320)
	d := newTestDetector(t, icons, []string{"jett"}, nil, bg)

	if _, err := d.Detect(nil, image.Rect(0, 0, 10, 10)); !errors.Is(err, ErrEmptyFrame) {
		t.Fatalf("nil frame error = %v, want ErrEmptyFrame", err)
	}
	empty := image.NewNRGBA(image.Rect(0, 0, 0, 0))
	if _, err := d.Detect(empty, image.Rect(0, 0, 10, 10)); !errors.Is(err, ErrEmptyFrame) {
		t.Fatalf("empty frame error = %v, want ErrEmptyFrame", err)
	}
	if _, err := d.Detect(bg, image.Rect(1000, 1000, 1100, 1100)); !errors.Is(err, ErrInvalidROI) {
		t.Fatalf("outside ROI error = %v, want ErrInvalidROI", err)
	}
	gray := image.NewGray(image.Rect(0, 0, 320, 320))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i % 255)
	}
	cands, err := d.Detect(gray, image.Rect(0, 0, 320, 320))
	if err != nil {
		t.Fatalf("grayscale Detect: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("grayscale frame produced %d candidates, want 0", len(cands))
	}
	cands, err = d.Detect(bg, image.Rect(100, 100, 104, 104))
	if err != nil {
		t.Fatalf("tiny ROI Detect: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("tiny ROI produced %d candidates, want 0", len(cands))
	}
}

// rosterIcons returns deterministic synthetic icons for n attack and n
// defense agents, in drawing order.
func rosterIcons(n int) (map[string]image.Image, []string, []string) {
	icons := make(map[string]image.Image, 2*n)
	atk := make([]string, 0, n)
	def := make([]string, 0, n)
	for i := 0; i < n; i++ {
		a := fmt.Sprintf("atk%d", i)
		d := fmt.Sprintf("def%d", i)
		icons[a] = newSyntheticIcon(i)
		icons[d] = newSyntheticIcon(i + n)
		atk = append(atk, a)
		def = append(def, d)
	}
	return icons, atk, def
}

// TestDetectCapsCandidatesPerRoleAndAgent pins the detector's output cap: a
// frame with twelve distinct markers (six per role) yields ten candidates, and
// no two candidates share a (role, agent) pair. Without the cap, one weak peak
// per wall edge per template reaches the tracker and explodes its ID space.
func TestDetectCapsCandidatesPerRoleAndAgent(t *testing.T) {
	const perRole = 6
	icons, atk, def := rosterIcons(perRole)
	bg := syntheticFrame(560, 520)
	d := newTestDetector(t, icons, atk, def, bg)

	frame := syntheticFrame(560, 520)
	positions := make(map[string][2]int, 2*perRole)
	roles := make(map[string]string, 2*perRole)
	for i := 0; i < perRole; i++ {
		x := 100 + 60*i
		drawRing(frame, x, 140, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
		drawTemplate(frame, x, 140, d.templates[atk[i]])
		drawRing(frame, x, 370, 6, 9, color.NRGBA{R: 20, G: 200, B: 160, A: 255})
		drawTemplate(frame, x, 370, d.templates[def[i]])
		positions[atk[i]] = [2]int{x, 140}
		positions[def[i]] = [2]int{x, 370}
		roles[atk[i]] = RoleAttack
		roles[def[i]] = RoleDefense
	}

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != defaultMaxCandidates {
		t.Fatalf("got %d candidates, want the %d-player cap: %+v", len(cands), defaultMaxCandidates, cands)
	}
	seen := make(map[string]bool, len(cands))
	for _, c := range cands {
		key := c.Role + "\x00" + c.Agent
		if seen[key] {
			t.Fatalf("duplicate (role, agent) candidate %q: %+v", key, cands)
		}
		seen[key] = true
		if got := roles[c.Agent]; got != c.Role {
			t.Fatalf("candidate role/agent mismatch: %+v", c)
		}
		pos, ok := positions[c.Agent]
		if !ok {
			t.Fatalf("candidate names an undrawn agent: %+v", c)
		}
		if math.Hypot(c.PX-float64(pos[0]), c.PY-float64(pos[1])) > 2 {
			t.Fatalf("candidate %+v is not on its marker (%d, %d)", c, pos[0], pos[1])
		}
	}

	// The cap is configurable for callers with a different line-up.
	small, err := NewClassicalDetector(ClassicalConfig{
		Transform:     Transform{X0: 60, Y0: 40, Size: 415},
		AgentIcons:    icons,
		AttackAgents:  atk,
		DefenseAgents: def,
		MaxCandidates: 4,
	})
	if err != nil {
		t.Fatalf("NewClassicalDetector: %v", err)
	}
	cands, err = small.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 4 {
		t.Fatalf("MaxCandidates 4 produced %d candidates", len(cands))
	}
}

// TestLimitCandidatesKeepsTwoSameAgentMarkersWhenApart pins the loosened
// per-pair cap: when both teams picked the same agent, two markers with the same
// icon are real players and both survive, but a duplicate peak of the same
// marker stays a single candidate. The pair is a hard "at most two" rule.
func TestLimitCandidatesKeepsTwoSameAgentMarkersWhenApart(t *testing.T) {
	icons, atk, def := rosterIcons(1)
	d, err := NewClassicalDetector(ClassicalConfig{
		Transform:     Transform{X0: 0, Y0: 0, Size: 400},
		AgentIcons:    icons,
		AttackAgents:  atk,
		DefenseAgents: def,
	})
	if err != nil {
		t.Fatalf("NewClassicalDetector: %v", err)
	}
	if d.sameAgentDistance <= 0 {
		t.Fatalf("sameAgentDistance = %v, want a positive separation", d.sameAgentDistance)
	}

	cands := []Candidate{
		{PX: 100, PY: 100, Role: RoleAttack, Agent: "atk0", AgentScore: 0.90},
		// A duplicate peak of the marker above: higher plausibility, but only
		// two pixels away, so it must beat that marker and not add a second
		// candidate of its own.
		{PX: 102, PY: 100, Role: RoleAttack, Agent: "atk0", AgentScore: 0.95},
		// The second real marker of the same pair, far across the minimap.
		{PX: 300, PY: 100, Role: RoleAttack, Agent: "atk0", AgentScore: 0.80},
		// The other role's candidate for the same agent is a separate pair.
		{PX: 100, PY: 300, Role: RoleDefense, Agent: "def0", AgentScore: 0.90},
	}
	kept := d.limitCandidates(cands)
	if len(kept) != 3 {
		t.Fatalf("kept %d candidates, want the two real atk0 markers and the def0 marker: %+v", len(kept), kept)
	}
	attackXs := make([]float64, 0, 2)
	for _, c := range kept {
		key := c.Role + "\x00" + c.Agent
		switch key {
		case RoleAttack + "\x00atk0":
			attackXs = append(attackXs, c.PX)
		case RoleDefense + "\x00def0":
		default:
			t.Fatalf("unexpected candidate pair %q: %+v", key, c)
		}
	}
	if len(attackXs) != 2 || math.Abs(attackXs[0]-102) > 1e-9 || math.Abs(attackXs[1]-300) > 1e-9 {
		t.Fatalf("attack candidates = %v, want the best peak at 102 and the far marker at 300", attackXs)
	}
	// The close duplicate of the best candidate must not fill the third slot.
	for _, c := range kept {
		if c.Role == RoleAttack && c.PX == 100 {
			t.Fatalf("near duplicate of the best candidate survived: %+v", kept)
		}
	}
}

// darkSpectateFrame paints a broadcast spectate minimap: a near-black floor,
// textured cyan-grey wall bands and bright map outlines. The texture is what
// the old 0.08 ring / 0.28 face floors picked up as markers; markers are drawn
// on top by the caller.
func darkSpectateFrame(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 10, G: 14, B: 18, A: 255})
		}
	}
	bands := []image.Rectangle{
		image.Rect(80, 80, 450, 88),
		image.Rect(80, 80, 88, 420),
		image.Rect(80, 410, 450, 418),
		image.Rect(442, 80, 450, 418),
		image.Rect(160, 160, 380, 168),
		image.Rect(160, 160, 168, 300),
		image.Rect(160, 292, 380, 300),
		image.Rect(372, 160, 380, 300),
		image.Rect(240, 220, 300, 228),
		image.Rect(240, 220, 248, 260),
		image.Rect(292, 220, 300, 260),
		image.Rect(240, 252, 300, 260),
	}
	for i, band := range bands {
		texturedWall(img, band, uint32(i+1))
	}
	outline := color.NRGBA{R: 190, G: 200, B: 205, A: 255}
	for _, band := range bands {
		for x := band.Min.X; x < band.Max.X; x++ {
			img.SetNRGBA(x, band.Min.Y, outline)
		}
	}
	return img
}

// texturedWall fills one wall band with deterministic cyan-grey noise. The
// noise gives the band the local contrast the detector's foreground gate looks
// for, which is what made dim wall outlines detectable in the real VOD.
func texturedWall(img *image.NRGBA, rect image.Rectangle, seed uint32) {
	rect = rect.Intersect(img.Bounds())
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			h := seed*374761393 + uint32(x/3)*668265263 + uint32(y/3)*2147483647
			h = (h ^ (h >> 13)) * 1274126177
			h ^= h >> 16
			v := uint8(40 + h%150)
			img.SetNRGBA(x, y, color.NRGBA{R: v / 2, G: v, B: v + 8, A: 255})
		}
	}
}

// TestDetectDarkSpectateMinimapNoOverDetection runs ten real markers over the
// dim spectate minimap where the old thresholds found wall outlines. Exactly
// the ten markers are reported, at their own positions: the raised floors and
// the per-(role, agent) cap keep the wall texture from displacing or diluting
// the roster.
func TestDetectDarkSpectateMinimapNoOverDetection(t *testing.T) {
	icons, atk, def := rosterIcons(5)
	// No Background: a real VOD analysis has no static background, which is
	// exactly why the wall texture reaches the foreground gate.
	d := newTestDetector(t, icons, atk, def, nil)

	frame := darkSpectateFrame(560, 520)
	type marker struct {
		agent string
		role  string
		x, y  int
	}
	markers := make([]marker, 0, 10)
	for i := 0; i < 5; i++ {
		markers = append(markers,
			marker{atk[i], RoleAttack, 110 + 70*i, 120},
			marker{def[i], RoleDefense, 110 + 70*i, 340},
		)
	}
	for _, m := range markers {
		ring := color.NRGBA{R: 220, G: 30, B: 40, A: 255}
		if m.role == RoleDefense {
			ring = color.NRGBA{R: 20, G: 200, B: 160, A: 255}
		}
		drawRing(frame, m.x, m.y, 6, 9, ring)
		drawTemplate(frame, m.x, m.y, d.templates[m.agent])
	}

	cands, err := d.Detect(frame, Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	// The same dim walls without markers must not invent a player.
	empty, err := d.Detect(darkSpectateFrame(560, 520), Transform{X0: 60, Y0: 40, Size: 415}.ROI(24))
	if err != nil {
		t.Fatalf("wall-only Detect: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("wall-only frame produced %d candidates: %+v", len(empty), empty)
	}
	if len(cands) != len(markers) {
		t.Fatalf("got %d candidates, want %d real markers: %+v", len(cands), len(markers), cands)
	}
	for _, m := range markers {
		found := false
		for _, c := range cands {
			if c.Role == m.role && c.Agent == m.agent &&
				math.Hypot(c.PX-float64(m.x), c.PY-float64(m.y)) <= 2 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("marker %s %s at (%d, %d) was not detected: %+v", m.role, m.agent, m.x, m.y, cands)
		}
	}
}

func nearest(cands []Candidate, role string, x, y int) *Candidate {
	var best *Candidate
	bestDist := math.Inf(1)
	for i := range cands {
		c := &cands[i]
		if c.Role != role {
			continue
		}
		d := math.Hypot(c.PX-float64(x), c.PY-float64(y))
		if d < bestDist {
			bestDist = d
			best = c
		}
	}
	return best
}
