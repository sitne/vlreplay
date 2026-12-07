package vodanalyze

import (
	"image"
	"image/color"
	"math"
	"testing"
)

var (
	killFeedTestRed  = color.RGBA{R: 225, G: 40, B: 55, A: 255}
	killFeedTestTeal = color.RGBA{R: 0, G: 190, B: 160, A: 255}
	killFeedTestDark = color.RGBA{R: 12, G: 14, B: 20, A: 255}
)

type killFeedTestRow struct {
	killerColor color.RGBA
	victimColor color.RGBA
	killerIcon  image.Image
	victimIcon  image.Image
	bandLeft    float64
	skipBand    bool
	skipIcons   bool
}

func killFeedTestScaled(dst *image.RGBA, x0, y0, w, h int, icon image.Image) {
	if icon == nil || w <= 0 || h <= 0 {
		return
	}
	b := icon.Bounds()
	for y := 0; y < h; y++ {
		sy := b.Min.Y + y*b.Dy()/h
		for x := 0; x < w; x++ {
			sx := b.Min.X + x*b.Dx()/w
			dst.Set(x0+x, y0+y, icon.At(sx, sy))
		}
	}
}

func killFeedTestFrame(w, h int, rows []killFeedTestRow) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	hudTestFill(img, 0, 0, w, h, killFeedTestDark)
	sx := float64(w) / 1920.0
	sy := float64(h) / 1080.0
	px := func(v float64) int { return int(math.Round(v * sx)) }
	py := func(v float64) int { return int(math.Round(v * sy)) }
	for i, row := range rows {
		y0 := py(95 + float64(i)*42)
		y1 := py(131 + float64(i)*42)
		bandLeft := row.bandLeft
		if bandLeft == 0 {
			bandLeft = 1600
		}
		if !row.skipBand {
			hudTestFill(img, px(bandLeft), y0, px(1754), y1, row.killerColor)
			hudTestFill(img, px(1756), y0, px(1838), y1, row.victimColor)
		}
		if !row.skipIcons {
			iw := int(math.Round(56 * sx))
			killFeedTestScaled(img, px(bandLeft)-iw, y0, iw, y1-y0, row.killerIcon)
			killFeedTestScaled(img, px(1840), y0, px(1899)-px(1840), y1-y0, row.victimIcon)
		}
	}
	return img
}

func killFeedTestIcons() map[string]image.Image {
	return map[string]image.Image{
		"jett": hudTestIcon(56, 36, 0),
		"sage": hudTestIcon(59, 36, 1),
		"omen": hudTestIcon(59, 36, 2),
	}
}

func TestKillFeedCollectorDetectsRedKillerAgainstTealVictim(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{{
		killerColor: killFeedTestRed,
		victimColor: killFeedTestTeal,
		killerIcon:  icons["jett"],
		victimIcon:  icons["sage"],
	}})
	c.AddFrame(1000, frame)
	got := c.Finalize()
	if len(got) != 1 {
		t.Fatalf("observations = %d, want 1", len(got))
	}
	if got[0].TMs != 1000 {
		t.Fatalf("tMs = %d, want 1000", got[0].TMs)
	}
	if got[0].KillerAgent != "jett" || got[0].KillerRole != "attack" {
		t.Fatalf("killer = %s/%s, want jett/attack", got[0].KillerAgent, got[0].KillerRole)
	}
	if got[0].VictimAgent != "sage" || got[0].VictimRole != "defense" {
		t.Fatalf("victim = %s/%s, want sage/defense", got[0].VictimAgent, got[0].VictimRole)
	}
	if got[0].Confidence < 0.9 {
		t.Fatalf("confidence = %v, want the exact icon match", got[0].Confidence)
	}
}

func TestKillFeedCollectorDetectsTealKillerAgainstRedVictim(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{{
		killerColor: killFeedTestTeal,
		victimColor: killFeedTestRed,
		killerIcon:  icons["sage"],
		victimIcon:  icons["jett"],
		bandLeft:    1520,
	}})
	c.AddFrame(0, frame)
	got := c.Finalize()
	if len(got) != 1 {
		t.Fatalf("observations = %d, want 1", len(got))
	}
	if got[0].KillerAgent != "sage" || got[0].KillerRole != "defense" {
		t.Fatalf("killer = %s/%s, want sage/defense", got[0].KillerAgent, got[0].KillerRole)
	}
	if got[0].VictimAgent != "jett" || got[0].VictimRole != "attack" {
		t.Fatalf("victim = %s/%s, want jett/attack", got[0].VictimAgent, got[0].VictimRole)
	}
}

func TestKillFeedCollectorDebouncesTheSameTuple(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{{
		killerColor: killFeedTestRed,
		victimColor: killFeedTestTeal,
		killerIcon:  icons["jett"],
		victimIcon:  icons["sage"],
	}})
	c.AddFrame(0, frame)
	c.AddFrame(3000, frame)
	c.AddFrame(6000, frame)
	if got := c.Finalize(); len(got) != 1 || got[0].TMs != 0 {
		t.Fatalf("debounced observations = %+v, want one at 0", got)
	}
	c.AddFrame(12000, frame)
	if got := c.Finalize(); len(got) != 1 {
		t.Fatalf("observations at the six second edge = %d, want 1", len(got))
	}
	c.AddFrame(18001, frame)
	got := c.Finalize()
	if len(got) != 2 {
		t.Fatalf("observations after the gap = %d, want 2", len(got))
	}
	if got[1].TMs != 18001 {
		t.Fatalf("second observation tMs = %d, want 18001", got[1].TMs)
	}
}

func TestKillFeedCollectorKeepsDistinctTuples(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage", "omen"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{
		{
			killerColor: killFeedTestRed,
			victimColor: killFeedTestTeal,
			killerIcon:  icons["jett"],
			victimIcon:  icons["sage"],
		},
		{
			killerColor: killFeedTestRed,
			victimColor: killFeedTestTeal,
			killerIcon:  icons["jett"],
			victimIcon:  icons["omen"],
		},
	})
	c.AddFrame(500, frame)
	got := c.Finalize()
	if len(got) != 2 {
		t.Fatalf("observations = %d, want 2", len(got))
	}
	if got[0].VictimAgent == got[1].VictimAgent {
		t.Fatalf("rows collapsed onto one victim: %+v", got)
	}
	if got[0].TMs != 500 || got[1].TMs != 500 {
		t.Fatalf("row times = %d, %d, want 500", got[0].TMs, got[1].TMs)
	}
}

func TestKillFeedCollectorRejectsSameColorBands(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{
		{
			killerColor: killFeedTestRed,
			victimColor: killFeedTestRed,
			killerIcon:  icons["jett"],
			victimIcon:  icons["sage"],
		},
		{
			killerColor: killFeedTestTeal,
			victimColor: killFeedTestTeal,
			killerIcon:  icons["sage"],
			victimIcon:  icons["jett"],
		},
	})
	c.AddFrame(0, frame)
	if got := c.Finalize(); len(got) != 0 {
		t.Fatalf("same color rows produced %+v", got)
	}
}

func TestKillFeedCollectorRejectsThinAndMissingBands(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{
		{skipBand: true},
		{skipBand: true, skipIcons: true},
	})
	hudTestFill(frame, 1750, 95, 1754, 131, killFeedTestRed)
	hudTestFill(frame, 1756, 95, 1838, 131, killFeedTestTeal)
	c.AddFrame(0, frame)
	if got := c.Finalize(); len(got) != 0 {
		t.Fatalf("thin band rows produced %+v", got)
	}
}

func TestKillFeedCollectorRejectsUnmatchedIcons(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{{
		killerColor: killFeedTestRed,
		victimColor: killFeedTestTeal,
		skipIcons:   true,
	}})
	c.AddFrame(0, frame)
	if got := c.Finalize(); len(got) != 0 {
		t.Fatalf("empty icon rows produced %+v", got)
	}
}

func TestKillFeedCollectorOnlyUsesTheRoleCandidates(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1920, 1080, []killFeedTestRow{{
		killerColor: killFeedTestRed,
		victimColor: killFeedTestTeal,
		killerIcon:  icons["sage"],
		victimIcon:  icons["jett"],
	}})
	c.AddFrame(0, frame)
	if got := c.Finalize(); len(got) != 0 {
		t.Fatalf("wrong role icon produced %+v", got)
	}
}

func TestKillFeedCollectorScalesTo720p(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	frame := killFeedTestFrame(1280, 720, []killFeedTestRow{{
		killerColor: killFeedTestRed,
		victimColor: killFeedTestTeal,
		killerIcon:  icons["jett"],
		victimIcon:  icons["sage"],
	}})
	c.AddFrame(0, frame)
	got := c.Finalize()
	if len(got) != 1 {
		t.Fatalf("observations = %d, want 1", len(got))
	}
	if got[0].KillerAgent != "jett" || got[0].VictimAgent != "sage" {
		t.Fatalf("720p match = %s/%s, want jett/sage", got[0].KillerAgent, got[0].VictimAgent)
	}
}

func TestKillFeedCollectorIgnoresTinyFrames(t *testing.T) {
	icons := killFeedTestIcons()
	c := newKillFeedCollector(icons, []string{"jett"}, []string{"sage"})
	c.AddFrame(0, image.NewRGBA(image.Rect(0, 0, 320, 180)))
	c.AddFrame(1000, nil)
	if got := c.Finalize(); len(got) != 0 {
		t.Fatalf("tiny frame produced %+v", got)
	}
	if got := (*killFeedCollector)(nil).Finalize(); got != nil {
		t.Fatalf("nil collector produced %+v", got)
	}
}

func TestFlipGrayPatchMirrorsThePortrait(t *testing.T) {
	patch := []float64{
		1, 2, 3,
		4, 5, 6,
		7, 8, 9,
	}
	got := flipGrayPatch(patch, 3)
	want := []float64{
		3, 2, 1,
		6, 5, 4,
		9, 8, 7,
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("flipped[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}
