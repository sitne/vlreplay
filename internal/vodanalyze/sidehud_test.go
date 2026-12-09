package vodanalyze

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"reflect"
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
		hudTestBar(img, 0, row, 200, leftBar)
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
	if got := measureHPBar(left, 0, 200, 0, 6, true, hudBarTeal, 3); got != 50 {
		t.Fatalf("left run past a ten pixel gap = %d, want 50", got)
	}

	sameColor := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(sameColor, 0, 0, 100, 6, hudTestRed)
	if got := measureHPBar(sameColor, 0, 200, 0, 6, true, hudBarTeal, 3); got != 0 {
		t.Fatalf("red bar measured as teal = %d, want 0", got)
	}

	right := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(right, 0, 0, 100, 6, hudTestRed)
	if got := measureHPBar(right, 0, 200, 0, 6, false, hudBarRed, 3); got != 0 {
		t.Fatalf("left anchored bar measured from the right = %d, want 0", got)
	}
	hudTestFill(right, 150, 0, 200, 6, hudTestRed)
	if got := measureHPBar(right, 0, 200, 0, 6, false, hudBarRed, 3); got != 25 {
		t.Fatalf("right anchored bar = %d, want 25", got)
	}

	gapTwo := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(gapTwo, 0, 0, 100, 6, hudTestTeal)
	hudTestFill(gapTwo, 102, 0, 150, 6, hudTestTeal)
	if got := measureHPBar(gapTwo, 0, 200, 0, 6, true, hudBarTeal, 3); got != 75 {
		t.Fatalf("two pixel gap run = %d, want 75", got)
	}

	gapThree := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(gapThree, 0, 0, 100, 6, hudTestTeal)
	hudTestFill(gapThree, 103, 0, 150, 6, hudTestTeal)
	if got := measureHPBar(gapThree, 0, 200, 0, 6, true, hudBarTeal, 3); got != 50 {
		t.Fatalf("three pixel gap run = %d, want 50", got)
	}

	thin := image.NewRGBA(image.Rect(0, 0, 200, 6))
	hudTestFill(thin, 0, 0, 100, 2, hudTestTeal)
	if got := measureHPBar(thin, 0, 200, 0, 6, true, hudBarTeal, 3); got != 0 {
		t.Fatalf("two row sliver = %d, want 0", got)
	}
	hudTestFill(thin, 0, 0, 100, 3, hudTestTeal)
	if got := measureHPBar(thin, 0, 200, 0, 6, true, hudBarTeal, 3); got != 50 {
		t.Fatalf("three row bar = %d, want 50", got)
	}
}

func TestSampleBroadcastHUDBlanksBackgroundNoise(t *testing.T) {
	img := hudTestFrame()
	for row := 0; row < 5; row++ {
		hudTestBar(img, 0, row, 200, hudTestTeal)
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
		hudTestBar(img, 0, row, 200, hudTestTeal)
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
		hudTestBar(img, 0, row, 200, hudTestRed)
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

func TestSampleBroadcastHUDKeepsOneVisibleCardAlive(t *testing.T) {
	img := hudTestFrame()
	hudTestBar(img, 0, 0, 25, hudTestTeal)
	sh := sampleBroadcastHUD(img, 0)
	if sh.HP[0] != 10 {
		t.Fatalf("single noisy card hp = %d, want 10", sh.HP[0])
	}
	if !sh.Visible {
		t.Fatal("a single ten percent bar left the HUD hidden")
	}

	// A card with only a few pixels of health is alive, not absent.
	clutch := hudTestFrame()
	hudTestBar(clutch, 1, 2, 1, hudTestRed)
	sh = sampleBroadcastHUD(clutch, 0)
	if sh.HP[5+2] != 1 {
		t.Fatalf("one pixel bar hp = %d, want the alive floor 1", sh.HP[5+2])
	}
	if !sh.Visible {
		t.Fatal("a one pixel bar left the HUD hidden")
	}
}

// TestSampleBroadcastHUDReadsSymmetricFullBars pins the equal left and right
// card width: a full bar reads 100 on either side.
func TestSampleBroadcastHUDReadsSymmetricFullBars(t *testing.T) {
	img := hudTestFrame()
	hudTestBar(img, 0, 0, 250, hudTestTeal)
	hudTestBar(img, 1, 0, 250, hudTestRed)
	sh := sampleBroadcastHUD(img, 0)
	if sh.HP[0] != 100 {
		t.Fatalf("left full bar hp = %d, want 100", sh.HP[0])
	}
	if sh.HP[5] != 100 {
		t.Fatalf("right full bar hp = %d, want 100", sh.HP[5])
	}
}

// TestSideHUDStaysVisibleInAClutchAtTwelveHP is the clutch regression: a 1v1
// clutch at 12 HP used to fall below the visible floor and the two-card
// threshold, freezing vodreplay's HP and kill timeline.
func TestSideHUDStaysVisibleInAClutchAtTwelveHP(t *testing.T) {
	img := hudTestFrame()
	hudTestBar(img, 0, 0, 30, hudTestTeal) // 30 of 250 px is 12 HP

	sh := sampleBroadcastHUD(img, 42_000)
	if !sh.Visible {
		t.Fatalf("1v1 clutch at 12 HP reported hidden: %+v", sh)
	}
	if got := sh.HP[0]; got != 12 {
		t.Fatalf("clutch slot hp = %d, want 12", got)
	}
	for i := 1; i < len(sh.HP); i++ {
		if sh.HP[i] != 0 {
			t.Fatalf("slot %d hp = %d, want no bar", i, sh.HP[i])
		}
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

func hudTestUltROI(img *image.RGBA, card int, c color.RGBA) {
	x0 := 21
	if card >= 5 {
		x0 = 1853
	}
	y0 := 596 + (card%5)*106
	hudTestFill(img, x0, y0, x0+46, y0+46, c)
}

func hudTestUltFrame(tMs int64, ready map[int]bool) SideHUDFrame {
	frame := SideHUDFrame{TMs: tMs, Visible: true}
	for i := range frame.HP {
		frame.HP[i] = 100
	}
	for card, value := range ready {
		frame.UltObserved[card] = true
		frame.UltReady[card] = value
	}
	return frame
}

// TestSampleBroadcastHUDReadsUltReadyState pins the ultimate indicator read:
// a lit card icon is ready, a dim one is charging, and a card whose health is
// gone is not observed at all.
func TestSampleBroadcastHUDReadsUltReadyState(t *testing.T) {
	bright := color.RGBA{R: 235, G: 215, B: 120, A: 255}
	dark := color.RGBA{R: 38, G: 38, B: 38, A: 255}
	img := hudTestFrame()
	for row := 0; row < 2; row++ {
		hudTestBar(img, 0, row, 200, hudTestTeal)
		hudTestBar(img, 1, row, 200, hudTestRed)
	}
	hudTestUltROI(img, 0, bright)
	hudTestUltROI(img, 1, dark)
	hudTestUltROI(img, 5, bright)
	hudTestUltROI(img, 6, dark)

	sh := sampleBroadcastHUD(img, 1000)
	if !sh.UltObserved[0] || !sh.UltReady[0] {
		t.Errorf("lit left card = observed %v ready %v, want true/true", sh.UltObserved[0], sh.UltReady[0])
	}
	if !sh.UltObserved[1] || sh.UltReady[1] {
		t.Errorf("dim left card = observed %v ready %v, want true/false", sh.UltObserved[1], sh.UltReady[1])
	}
	if !sh.UltObserved[5] || !sh.UltReady[5] {
		t.Errorf("lit right card = observed %v ready %v, want true/true", sh.UltObserved[5], sh.UltReady[5])
	}
	if !sh.UltObserved[6] || sh.UltReady[6] {
		t.Errorf("dim right card = observed %v ready %v, want true/false", sh.UltObserved[6], sh.UltReady[6])
	}
	for _, card := range []int{2, 3, 4, 7, 8, 9} {
		if sh.UltObserved[card] {
			t.Errorf("card %d with no health was observed", card)
		}
	}
}

// TestUltConsumptionsReportsReadyToSpentTransitions pins the consumption
// extractor: only an observed ready streak that drops to charging is a cast,
// while a single-frame flicker and an unseen frame are ignored.
func TestUltConsumptionsReportsReadyToSpentTransitions(t *testing.T) {
	frames := []SideHUDFrame{
		hudTestUltFrame(0, map[int]bool{0: true}),
		hudTestUltFrame(500, map[int]bool{0: true}),
		hudTestUltFrame(1000, map[int]bool{0: false}),
		hudTestUltFrame(1500, map[int]bool{0: false}),
		hudTestUltFrame(2000, map[int]bool{0: true}),
		hudTestUltFrame(2500, map[int]bool{0: true}),
		hudTestUltFrame(3000, map[int]bool{0: false}),
	}
	got := UltConsumptions(frames)
	want := []UltConsumption{{Card: 0, TMs: 1000}, {Card: 0, TMs: 3000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("consumptions = %+v, want %+v", got, want)
	}

	flicker := []SideHUDFrame{
		hudTestUltFrame(0, map[int]bool{0: false}),
		hudTestUltFrame(500, map[int]bool{0: true}),
		hudTestUltFrame(1000, map[int]bool{0: false}),
	}
	if got := UltConsumptions(flicker); len(got) != 0 {
		t.Fatalf("single-frame ready flicker produced %+v, want none", got)
	}

	unseen := []SideHUDFrame{
		hudTestUltFrame(0, map[int]bool{0: true}),
		{TMs: 500, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		hudTestUltFrame(1000, map[int]bool{0: true}),
	}
	if got := UltConsumptions(unseen); len(got) != 0 {
		t.Fatalf("unobserved middle frame produced %+v, want none", got)
	}
}
