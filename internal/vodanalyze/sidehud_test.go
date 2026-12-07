package vodanalyze

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"testing"
)

var (
	hudTestTeal = color.RGBA{R: 0, G: 190, B: 160, A: 255}
	hudTestRed  = color.RGBA{R: 225, G: 40, B: 55, A: 255}
	hudTestDark = color.RGBA{R: 12, G: 14, B: 20, A: 255}
)

func hudTestFill(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func hudTestFrame() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	hudTestFill(img, 0, 0, 1920, 1080, hudTestDark)
	return img
}

func hudTestBar(img *image.RGBA, side, row, span int, c color.RGBA) {
	y0 := 588 + row*106
	y1 := 594 + row*106
	if side == 0 {
		hudTestFill(img, 74, y0, 74+span, y1, c)
		return
	}
	hudTestFill(img, 1846-span, y0, 1846, y1, c)
}

func hudTestIcon(w, h, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cx, cy := float64(w-1)/2, float64(h-1)/2
	maxR := math.Hypot(cx, cy)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var v float64
			switch seed {
			case 0:
				v = float64(x) / float64(w-1)
			case 1:
				v = float64(y) / float64(h-1)
			case 2:
				v = (float64(x) + float64(y)) / float64(w+h-2)
			case 3:
				v = (float64(x) - float64(y) + float64(h-1)) / float64(w+h-2)
			case 4:
				v = 1 - math.Hypot(float64(x)-cx, float64(y)-cy)/maxR
			case 5:
				v = math.Hypot(float64(x)-cx, float64(y)-cy) / maxR
			case 6:
				v = 0.5 + 0.5*math.Sin(float64(x)*0.35)
			case 7:
				v = 0.5 + 0.5*math.Sin(float64(y)*0.22)
			case 8:
				v = 0.5 + 0.5*math.Sin((float64(x)+float64(y))*0.18)
			default:
				v = 0.5 + 0.5*math.Sin(math.Hypot(float64(x)-cx, float64(y)-cy)*0.5)
			}
			val := uint8(math.Round(20 + 215*v))
			img.SetRGBA(x, y, color.RGBA{R: val, G: val, B: val, A: 255})
		}
	}
	return img
}

func hudTestDrawIcon(dst *image.RGBA, x0, y0 int, icon image.Image) {
	if icon == nil {
		return
	}
	b := icon.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.Set(x0+x, y0+y, icon.At(b.Min.X+x, b.Min.Y+y))
		}
	}
}

func hudTestClone(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func hudTestTenIcons() map[string]image.Image {
	icons := make(map[string]image.Image, 10)
	for seed := 0; seed < 10; seed++ {
		icons[fmt.Sprintf("a%d", seed)] = hudTestIcon(56, 32, seed)
	}
	return icons
}

func hudTestAgentNames(first, n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("a%d", first+i))
	}
	return out
}

func hudTestPortraitFrame(icons map[string]image.Image, left, right []string, flipped bool) *image.RGBA {
	img := hudTestFrame()
	leftBar, rightBar := hudTestTeal, hudTestRed
	if flipped {
		leftBar, rightBar = hudTestRed, hudTestTeal
	}
	for row := 0; row < 2; row++ {
		hudTestBar(img, 0, row, 198, leftBar)
		hudTestBar(img, 1, row, 200, rightBar)
	}
	for i := 0; i < 5; i++ {
		y := 554 + i*106
		if i < len(left) {
			hudTestDrawIcon(img, 18, y, icons[left[i]])
		}
		if i < len(right) {
			hudTestDrawIcon(img, 1846, y, icons[right[i]])
		}
	}
	return img
}

func TestMeasureHPBarUsesTheEdgeAnchoredRun(t *testing.T) {
	left := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(left, 0, 0, 100, 6, hudTestTeal)
	hudTestFill(left, 120, 0, 130, 6, hudTestTeal)
	if got := measureHPBar(left, 0, 200, 0, 6, true, hudBarTeal); got != 50 {
		t.Fatalf("left run past a ten pixel gap = %d, want 50", got)
	}

	sameColor := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(sameColor, 0, 0, 100, 6, hudTestRed)
	if got := measureHPBar(sameColor, 0, 200, 0, 6, true, hudBarTeal); got != 0 {
		t.Fatalf("red bar measured as teal = %d, want 0", got)
	}

	right := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(right, 0, 0, 100, 6, hudTestRed)
	if got := measureHPBar(right, 0, 200, 0, 6, false, hudBarRed); got != 0 {
		t.Fatalf("left anchored bar measured from the right = %d, want 0", got)
	}
	hudTestFill(right, 150, 0, 200, 6, hudTestRed)
	if got := measureHPBar(right, 0, 200, 0, 6, false, hudBarRed); got != 25 {
		t.Fatalf("right anchored bar = %d, want 25", got)
	}

	gapTwo := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(gapTwo, 0, 0, 100, 6, hudTestTeal)
	hudTestFill(gapTwo, 102, 0, 150, 6, hudTestTeal)
	if got := measureHPBar(gapTwo, 0, 200, 0, 6, true, hudBarTeal); got != 75 {
		t.Fatalf("two pixel gap run = %d, want 75", got)
	}

	gapThree := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(gapThree, 0, 0, 100, 6, hudTestTeal)
	hudTestFill(gapThree, 103, 0, 150, 6, hudTestTeal)
	if got := measureHPBar(gapThree, 0, 200, 0, 6, true, hudBarTeal); got != 50 {
		t.Fatalf("three pixel gap run = %d, want 50", got)
	}

	thin := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(thin, 0, 0, 100, 2, hudTestTeal)
	if got := measureHPBar(thin, 0, 200, 0, 6, true, hudBarTeal); got != 0 {
		t.Fatalf("two row sliver = %d, want 0", got)
	}
	hudTestFill(thin, 0, 0, 100, 3, hudTestTeal)
	if got := measureHPBar(thin, 0, 200, 0, 6, true, hudBarTeal); got != 50 {
		t.Fatalf("three row bar = %d, want 50", got)
	}
}

func TestSampleBroadcastHUDBlanksBackgroundNoise(t *testing.T) {
	img := hudTestFrame()
	for row := 0; row < 5; row++ {
		hudTestBar(img, 0, row, 198, hudTestTeal)
		hudTestBar(img, 1, row, 200, hudTestRed)
	}
	for row := 0; row < 5; row++ {
		y0 := 588 + row*106
		for x := 280; x < 322; x += 10 {
			hudTestFill(img, x, y0, x+1, y0+6, hudTestTeal)
		}
		for x := 1600; x < 1640; x += 10 {
			hudTestFill(img, x, y0, x+1, y0+6, hudTestRed)
		}
	}
	hudTestFill(img, 300, 588, 302, 594, hudTestTeal)
	hudTestFill(img, 120, 800, 121, 806, hudTestTeal)
	hudTestFill(img, 160, 800, 161, 806, hudTestTeal)
	hudTestFill(img, 200, 800, 201, 806, hudTestTeal)

	sh := sampleBroadcastHUD(img, 1234)
	if sh.TMs != 1234 {
		t.Fatalf("tMs = %d, want 1234", sh.TMs)
	}
	if sh.LeftIsAttacker {
		t.Fatal("left side reported as attacker for teal left cards")
	}
	for _, hp := range sh.HP {
		if hp != 80 {
			t.Fatalf("slot hp = %d, want 80", hp)
		}
	}
	if !sh.Visible {
		t.Fatal("full HUD reported hidden")
	}
}

func TestSampleBroadcastHUDReadsTheFirstHalfPolarity(t *testing.T) {
	img := hudTestFrame()
	for row := 0; row < 5; row++ {
		hudTestBar(img, 0, row, 198, hudTestTeal)
		hudTestBar(img, 1, row, 200, hudTestRed)
	}
	sh := sampleBroadcastHUD(img, 0)
	if sh.LeftIsAttacker {
		t.Fatal("leftIsAttacker = true, want false when the left cards are teal")
	}
	for i := 0; i < 5; i++ {
		if got := sh.HP[i]; got != 80 {
			t.Fatalf("left slot %d hp = %d, want 80", i, got)
		}
		if got := sh.HP[5+i]; got != 80 {
			t.Fatalf("right slot %d hp = %d, want 80", i, got)
		}
	}
	if !sh.Visible {
		t.Fatal("visible = false, want true")
	}
}

func TestSampleBroadcastHUDReadsTheSecondHalfPolarity(t *testing.T) {
	img := hudTestFrame()
	for row := 0; row < 5; row++ {
		hudTestBar(img, 0, row, 198, hudTestRed)
		hudTestBar(img, 1, row, 200, hudTestTeal)
	}
	sh := sampleBroadcastHUD(img, 0)
	if !sh.LeftIsAttacker {
		t.Fatal("leftIsAttacker = false, want true when the left cards are red")
	}
	for i := 0; i < 5; i++ {
		if got := sh.HP[i]; got != 80 {
			t.Fatalf("left slot %d hp = %d, want 80", i, got)
		}
		if got := sh.HP[5+i]; got != 80 {
			t.Fatalf("right slot %d hp = %d, want 80", i, got)
		}
	}
	if !sh.Visible {
		t.Fatal("visible = false, want true")
	}
}

func TestSampleBroadcastHUDRequiresTwoHealthyCards(t *testing.T) {
	img := hudTestFrame()
	hudTestBar(img, 0, 0, 25, hudTestTeal)
	sh := sampleBroadcastHUD(img, 0)
	if sh.HP[0] != 10 {
		t.Fatalf("single noisy card hp = %d, want 10", sh.HP[0])
	}
	if sh.Visible {
		t.Fatal("a single ten percent bar made the HUD visible")
	}

	hudTestBar(img, 0, 1, 50, hudTestTeal)
	sh = sampleBroadcastHUD(img, 0)
	if sh.HP[1] != 20 {
		t.Fatalf("second card hp = %d, want 20", sh.HP[1])
	}
	if sh.Visible {
		t.Fatal("one healthy card made the HUD visible")
	}

	hudTestBar(img, 1, 0, 50, hudTestRed)
	sh = sampleBroadcastHUD(img, 0)
	if !sh.Visible {
		t.Fatal("two healthy cards did not make the HUD visible")
	}
}

func TestSampleBroadcastHUDIgnoresTinyFrames(t *testing.T) {
	sh := sampleBroadcastHUD(image.NewRGBA(image.Rect(0, 0, 320, 180)), 5)
	if sh.Visible || sh.LeftIsAttacker || sh.HP != [10]int{} {
		t.Fatalf("tiny frame produced %+v", sh)
	}
	if sh := sampleBroadcastHUD(nil, 7); sh.TMs != 7 || sh.Visible {
		t.Fatalf("nil frame produced %+v", sh)
	}
}

func TestMatchSideHUDPortraitsAssignsTenCandidates(t *testing.T) {
	icons := hudTestTenIcons()
	left := hudTestAgentNames(0, 5)
	right := hudTestAgentNames(5, 5)
	img := hudTestPortraitFrame(icons, left, right, false)

	all := hudTestAgentNames(0, 10)
	got := matchSideHUDPortraits(img, icons, all, all)
	for i := 0; i < 5; i++ {
		if got[i] != left[i] {
			t.Fatalf("left slot %d = %q, want %q", i, got[i], left[i])
		}
		if got[5+i] != right[i] {
			t.Fatalf("right slot %d = %q, want %q", i, got[5+i], right[i])
		}
	}
}

func TestMatchSideHUDPortraitsFollowsTheSideSwitch(t *testing.T) {
	icons := hudTestTenIcons()
	defense := hudTestAgentNames(0, 5)
	attack := hudTestAgentNames(5, 5)

	firstHalf := hudTestPortraitFrame(icons, defense, attack, false)
	got := matchSideHUDPortraits(firstHalf, icons, defense, attack)
	for i := 0; i < 5; i++ {
		if got[i] != defense[i] {
			t.Fatalf("first half left slot %d = %q, want %q", i, got[i], defense[i])
		}
		if got[5+i] != attack[i] {
			t.Fatalf("first half right slot %d = %q, want %q", i, got[5+i], attack[i])
		}
	}

	secondHalf := hudTestPortraitFrame(icons, attack, defense, true)
	got = matchSideHUDPortraits(secondHalf, icons, defense, attack)
	for i := 0; i < 5; i++ {
		if got[i] != attack[i] {
			t.Fatalf("second half left slot %d = %q, want %q", i, got[i], attack[i])
		}
		if got[5+i] != defense[i] {
			t.Fatalf("second half right slot %d = %q, want %q", i, got[5+i], defense[i])
		}
	}
}

func TestMatchSideHUDPortraitsSkipsHiddenHUD(t *testing.T) {
	icons := hudTestTenIcons()
	all := hudTestAgentNames(0, 10)
	if got := matchSideHUDPortraits(hudTestFrame(), icons, all, all); got != [10]string{} {
		t.Fatalf("hidden HUD produced %v", got)
	}
	if got := matchSideHUDPortraits(nil, icons, all, all); got != [10]string{} {
		t.Fatalf("nil frame produced %v", got)
	}
}

func TestSideHUDPortraitMatcherAccumulatesStableFrames(t *testing.T) {
	icons := hudTestTenIcons()
	left := hudTestAgentNames(0, 5)
	right := hudTestAgentNames(5, 5)
	clean := hudTestPortraitFrame(icons, left, right, false)

	noisy := hudTestClone(clean)
	hudTestFill(noisy, 18, 554+2*106, 74, 586+2*106, color.RGBA{R: 128, G: 128, B: 128, A: 255})

	m := newSideHUDPortraitMatcher(icons)
	if m.Observe(hudTestFrame()) {
		t.Fatal("matcher accepted a frame with no HUD")
	}
	if !m.Observe(noisy) {
		t.Fatal("matcher rejected the first visible frame")
	}
	for i := 0; i < 3; i++ {
		if !m.Observe(clean) {
			t.Fatalf("matcher rejected clean frame %d", i)
		}
	}
	all := hudTestAgentNames(0, 10)
	got := m.Resolve(all, all)
	for i := 0; i < 5; i++ {
		if got[i] != left[i] {
			t.Fatalf("accumulated left slot %d = %q, want %q", i, got[i], left[i])
		}
		if got[5+i] != right[i] {
			t.Fatalf("accumulated right slot %d = %q, want %q", i, got[5+i], right[i])
		}
	}

	empty := newSideHUDPortraitMatcher(icons)
	if got := empty.Resolve(all, all); got != [10]string{} {
		t.Fatalf("matcher without frames produced %v", got)
	}
}

func TestSideHUDPortraitMatcherStopsAtFifteenFrames(t *testing.T) {
	icons := hudTestTenIcons()
	left := hudTestAgentNames(0, 5)
	right := hudTestAgentNames(5, 5)
	clean := hudTestPortraitFrame(icons, left, right, false)

	m := newSideHUDPortraitMatcher(icons)
	for i := 0; i < sideHUDStableFrameCap; i++ {
		if !m.Observe(clean) {
			t.Fatalf("frame %d rejected before the cap", i)
		}
	}
	if m.Observe(clean) {
		t.Fatalf("matcher accepted more than %d frames", sideHUDStableFrameCap)
	}
	if m.frames != sideHUDStableFrameCap {
		t.Fatalf("frames = %d, want %d", m.frames, sideHUDStableFrameCap)
	}
}

func TestSideHUDPortraitMatcherResolvesFewCandidates(t *testing.T) {
	icons := hudTestTenIcons()
	left := hudTestAgentNames(0, 3)
	right := hudTestAgentNames(7, 2)
	cfg := hudTestPortraitFrame(icons, left, right, false)

	m := newSideHUDPortraitMatcher(icons)
	if !m.Observe(cfg) {
		t.Fatal("matcher rejected the frame")
	}
	got := m.Resolve([]string{"a0", "a1", "a2"}, []string{"a7", "a8"})
	if got[0] != "a0" || got[1] != "a1" || got[2] != "a2" {
		t.Fatalf("left assignment = %v, want a0 a1 a2", got[:5])
	}
	if got[5] != "a7" || got[6] != "a8" {
		t.Fatalf("right assignment = %v, want a7 a8", got[5:])
	}
	if got[3] != "" || got[4] != "" || got[7] != "" || got[8] != "" || got[9] != "" {
		t.Fatalf("unexpected extra assignments: %v", got)
	}
	seen := map[string]bool{}
	for _, name := range got {
		if name == "" {
			continue
		}
		if seen[name] {
			t.Fatalf("agent %q assigned twice: %v", name, got)
		}
		seen[name] = true
	}
}

func TestSideHUDFrameJSONCarriesTheSideFlag(t *testing.T) {
	data, err := json.Marshal(SideHUDFrame{TMs: 5, Visible: true, LeftIsAttacker: true, HP: [10]int{1}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"leftIsAttacker":true`) {
		t.Fatalf("json = %s, want leftIsAttacker", data)
	}
	hidden, err := json.Marshal(SideHUDFrame{TMs: 5})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(hidden), "leftIsAttacker") {
		t.Fatalf("json = %s, want the false flag omitted", hidden)
	}
}
