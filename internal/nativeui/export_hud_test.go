package nativeui

// Pixel and layout tests for the burned-in export HUD (EXP-11/EXP-5/EXP-9):
// the ten player cards, the scoreboard and its team-name swap, the spike
// plant/defuse progress bar and the speed label in the pill. They render at
// 720p, 1080p and the square size and assert on the painted pixels, so the
// overlay's geometry is covered as well as its data.

import (
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// exportTestHUDSettings is the renderer settings the HUD tests use: the HUD is
// on, everything else off so the cards and scoreboard are the only overlay
// painted (the kill feed would otherwise sit at the map's top right).
func exportTestHUDSettings(width, height int) exportSettings {
	return exportSettings{width: width, height: height, fps: 30, includeHUD: true}
}

// exportTestRect converts a float32 rect to an image rectangle.
func exportTestRect(r ui.Rect) image.Rectangle {
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
}

// TestExportHUDCardLayout checks the band's geometry: five cards on each side
// of the 214 px scoreboard, all inside the band, at every export size.
func TestExportHUDCardLayout(t *testing.T) {
	for _, size := range [][2]int{{1280, 720}, {1920, 1080}, {1080, 1080}} {
		w, h := size[0], size[1]
		g := newExportHUDGeometry(w)
		k := exportOverlayScale(w)
		if got, want := g.bandH, exportHUDBandHeight(k); got != want {
			t.Errorf("%dx%d band = %v, want %v", w, h, got, want)
		}
		if g.cardW <= 0 || g.cardH <= 0 {
			t.Fatalf("%dx%d card = %v×%v, want a positive size", w, h, g.cardW, g.cardH)
		}
		scoreboard := g.scoreboard()
		lastLeft := g.playerCard(4, exportCardLeft)
		firstRight := g.playerCard(0, exportCardRight)
		lastRight := g.playerCard(4, exportCardRight)
		if lastLeft.X+lastLeft.W > scoreboard.X+0.5 {
			t.Errorf("%dx%d last left card ends at %v, past the scoreboard at %v",
				w, h, lastLeft.X+lastLeft.W, scoreboard.X)
		}
		if firstRight.X < scoreboard.X+scoreboard.W-0.5 {
			t.Errorf("%dx%d first right card starts at %v, before the scoreboard ends at %v",
				w, h, firstRight.X, scoreboard.X+scoreboard.W)
		}
		if lastRight.X+lastRight.W > float32(w)+0.5 {
			t.Errorf("%dx%d last right card ends at %v, past the frame width %d",
				w, h, lastRight.X+lastRight.W, w)
		}
		if scoreboard.Y != g.cardY || scoreboard.H != g.cardH {
			t.Errorf("%dx%d scoreboard = %+v, want the cards' row %v/%v",
				w, h, scoreboard, g.cardY, g.cardH)
		}
	}
}

// TestRenderExportFramePlayerCards checks the ten burned-in player cards are
// painted: each of the five slots on each side draws into its own box, the
// team accent colours are the teams', the agent icons come from the snapshot's
// own bitmaps, and a dead player's card differs from a live one.
func TestRenderExportFramePlayerCards(t *testing.T) {
	for _, size := range [][2]int{{1280, 720}, {1920, 1080}} {
		w, h := size[0], size[1]
		snap := exportTestSnapshot(t, exportTestHUDSettings(w, h))
		frame := exportTestFullFrame()
		img := renderExportFrame(snap, frame)
		if img == nil {
			t.Fatalf("%dx%d render returned nil", w, h)
		}
		g := newExportHUDGeometry(w)

		// A frame with no players burns no cards: the difference in each card's
		// box proves the cards (and only the cards) paint there.
		empty := exportTestFullFrame()
		empty.visual = &frameVisual{}
		base := renderExportFrame(snap, empty)
		for _, side := range []exportCardAlign{exportCardLeft, exportCardRight} {
			for i := 0; i < 5; i++ {
				box := g.playerCard(i, side)
				diff := diffPixelsIn(img, base, exportTestRect(box))
				if diff < 40 {
					t.Errorf("%dx%d %s card %d differs from an empty row in %d pixels, want the card painted",
						w, h, map[exportCardAlign]string{exportCardLeft: "left", exportCardRight: "right"}[side], i, diff)
				}
			}
		}

		// The team accent strips are that team's exact colour: the defender one
		// on the left of the band, the attacker one on the right.
		bandH := int(g.bandH)
		defPixels := countColor(img, image.Rect(0, 0, w/2, bandH), ui.Hex(colorDefender))
		atkPixels := countColor(img, image.Rect(w/2, 0, w, bandH), ui.Hex(colorAttacker))
		if defPixels < 5*int(g.cardW) {
			t.Errorf("%dx%d defender accent pixels = %d, want five cards' strips", w, h, defPixels)
		}
		if atkPixels < 5*int(g.cardW) {
			t.Errorf("%dx%d attacker accent pixels = %d, want five cards' strips", w, h, atkPixels)
		}

		// The agent icons come from the snapshot: with them removed, the card
		// icon tiles change.
		iconless := exportTestSnapshot(t, exportTestHUDSettings(w, h))
		iconless.scene.icons = map[string]*ui.Bitmap{}
		noIcons := renderExportFrame(iconless, frame)
		first := g.playerCard(0, exportCardLeft)
		iconBox := image.Rect(int(first.X+4*g.k), int(first.Y+8*g.k),
			int(first.X+34*g.k), int(first.Y+first.H-8*g.k))
		if diff := diffPixelsIn(img, noIcons, iconBox); diff < 10 {
			t.Errorf("%dx%d first card's icon area differs in %d pixels without the snapshot's bitmaps",
				w, h, diff)
		}

		// A dead player's card is dimmed and struck: making slot 3 alive again
		// changes its card.
		liveAgain := exportTestFullFrame()
		liveAgain.visual.players[3].alive = true
		liveImg := renderExportFrame(snap, liveAgain)
		deadBox := g.playerCard(3, exportCardLeft)
		if diff := diffPixelsIn(img, liveImg, exportTestRect(deadBox)); diff < 10 {
			t.Errorf("%dx%d dead card differs from a live one in %d pixels, want the dead state painted",
				w, h, diff)
		}
	}
}

// TestRenderExportFrameScoreboardTeamNames checks the scoreboard prints the
// user's team names and swaps them by the round's attacker side (EXP-9): when
// the start-defence team is attacking, the names move with the scores.
func TestRenderExportFrameScoreboardTeamNames(t *testing.T) {
	opts := exportTestHUDSettings(1280, 720)
	opts.defName = "OZE"
	opts.atkName = "CGA"
	snap := exportTestSnapshot(t, opts)
	frame := exportTestFullFrame() // attackerStart == attacker: defenders are the start-def team

	if def, atk := exportScoreboardNames(snap, frame); def != "OZE" || atk != "CGA" {
		t.Errorf("names with the start-def team defending = %q/%q, want OZE/CGA", def, atk)
	}
	swapped := exportTestFullFrame()
	swapped.attackerStart = teamDefender // the start-def team attacks now
	if def, atk := exportScoreboardNames(snap, swapped); def != "CGA" || atk != "OZE" {
		t.Errorf("names after the side switch = %q/%q, want CGA/OZE", def, atk)
	}
	// No names: React's DEF/ATK fallbacks.
	unnamed := exportTestSnapshot(t, exportTestHUDSettings(1280, 720))
	if def, atk := exportScoreboardNames(unnamed, frame); def != "DEF" || atk != "ATK" {
		t.Errorf("unnamed scoreboard = %q/%q, want DEF/ATK", def, atk)
	}

	// The rendered scoreboard changes with the names and with the side swap.
	g := newExportHUDGeometry(1280)
	scoreboard := exportTestRect(g.scoreboard())
	img := renderExportFrame(snap, frame)
	imgSwapped := renderExportFrame(snap, swapped)
	if diff := diffPixelsIn(img, imgSwapped, scoreboard); diff < 10 {
		t.Errorf("scoreboard side swap differs in %d pixels, want the names swapped", diff)
	}
	renamed := exportTestSnapshot(t, func() exportSettings {
		s := exportTestHUDSettings(1280, 720)
		s.defName, s.atkName = "Alpha", "Bravo"
		return s
	}())
	if diff := diffPixelsIn(img, renderExportFrame(renamed, frame), scoreboard); diff < 10 {
		t.Errorf("renaming the teams differs in %d scoreboard pixels, want the names painted", diff)
	}

	// The round number and the clock are burned in too: a different round or
	// clock changes the scoreboard.
	other := exportTestFullFrame()
	other.roundNumber = 9
	other.clockText = "0:33"
	if diff := diffPixelsIn(img, renderExportFrame(snap, other), scoreboard); diff < 10 {
		t.Errorf("round/clock change differs in %d scoreboard pixels", diff)
	}
}

// TestRenderExportFrameSpikeProgress checks the plant/defuse progress bar is
// painted only while the spike is being planted or defused, with the action's
// colour and a filled track.
func TestRenderExportFrameSpikeProgress(t *testing.T) {
	for _, size := range [][2]int{{1280, 720}, {1920, 1080}} {
		w, h := size[0], size[1]
		snap := exportTestSnapshot(t, exportTestHUDSettings(w, h))
		frame := exportTestFullFrame()
		r := ui.Rect{W: float32(w), H: float32(h)}
		box := exportSpikeProgressBounds(w, r)
		rect := exportTestRect(box)

		none := renderExportFrame(snap, frame)
		if got := countColor(none, rect, ui.Hex(colorSpikeDefused)); got != 0 {
			t.Errorf("%dx%d no spike progress but %d defuse-coloured pixels", w, h, got)
		}

		defusing := exportTestFullFrame()
		defusing.spikeProgress = &exportSpikeProgress{kind: "defuse", progress: 0.4, slot: 5}
		img := renderExportFrame(snap, defusing)
		if got := countColor(img, rect, ui.Hex(colorSpikeDefused)); got < 20 {
			t.Errorf("%dx%d defusing bar = %d blue pixels, want the filled track", w, h, got)
		}
		// The actor's name and percent are burned into the bar as text.
		renamed := exportTestFullFrame()
		renamed.spikeProgress = &exportSpikeProgress{kind: "defuse", progress: 0.9, slot: 5}
		if diff := diffPixelsIn(img, renderExportFrame(snap, renamed), rect); diff < 10 {
			t.Errorf("%dx%d progress change differs in %d pixels, want the percent burned in", w, h, diff)
		}

		planting := exportTestFullFrame()
		planting.spikeProgress = &exportSpikeProgress{kind: "plant", progress: 0.5, slot: 0}
		plantImg := renderExportFrame(snap, planting)
		if got := countColor(plantImg, rect, ui.Hex(colorWarn)); got < 20 {
			t.Errorf("%dx%d planting bar = %d gold pixels, want the filled track", w, h, got)
		}
		if diff := diffPixelsIn(img, plantImg, rect); diff < 10 {
			t.Errorf("%dx%d plant vs defuse bars differ in %d pixels", w, h, diff)
		}
	}
}

// TestRenderExportFrameSpeedLabel checks the export speed is burned into the
// bottom-left pill (EXP-5): the pill text carries the label, and a 2× frame's
// pill differs from a 1× one.
func TestRenderExportFrameSpeedLabel(t *testing.T) {
	frame := exportTestFullFrame()
	one := exportTestSnapshot(t, func() exportSettings {
		s := exportTestHUDSettings(1280, 720)
		s.speed = 1
		return s
	}())
	two := exportTestSnapshot(t, func() exportSettings {
		s := exportTestHUDSettings(1280, 720)
		s.speed = 2
		return s
	}())
	if pill := exportPillText(one, frame); strings.Contains(pill, "x") {
		t.Errorf("1x pill = %q, want no speed label", pill)
	}
	pill := exportPillText(two, frame)
	if !strings.Contains(pill, "2x") {
		t.Errorf("2x pill = %q, want the 2x speed label", pill)
	}
	if !strings.Contains(pill, "R3") {
		t.Errorf("2x pill = %q, want the round number", pill)
	}

	// The pill region differs between the two speeds.
	k := exportOverlayScale(1280)
	pillRect := image.Rect(0, 720-int(24*k)-int(16*k), 640, 720)
	imgOne := renderExportFrame(one, frame)
	imgTwo := renderExportFrame(two, frame)
	if diff := diffPixelsIn(imgOne, imgTwo, pillRect); diff < 10 {
		t.Errorf("the speed label differs in %d pill pixels, want it burned in", diff)
	}

	// A 1.5× export says 1.5x.
	oneAndHalf := exportTestSnapshot(t, func() exportSettings {
		s := exportTestHUDSettings(1280, 720)
		s.speed = 1.5
		return s
	}())
	if pill := exportPillText(oneAndHalf, frame); !strings.Contains(pill, "1.5x") {
		t.Errorf("1.5x pill = %q, want the 1.5x speed label", pill)
	}
}

// TestRenderExportFrameDiffersFromOldHUD checks the ported HUD is a real change
// from the previous score-band overlay: a frame with the HUD paints a large
// part of the top band, including the ten card boxes, that a HUD-less frame
// leaves as map.
func TestRenderExportFrameDiffersFromOldHUD(t *testing.T) {
	base := exportSettings{width: 1280, height: 720, fps: 30}
	noHUD := exportTestSnapshot(t, base)
	withHUD := exportTestSnapshot(t, func() exportSettings {
		s := base
		s.includeHUD = true
		return s
	}())
	frame := exportTestFullFrame()
	imgNoHUD := renderExportFrame(noHUD, frame)
	imgHUD := renderExportFrame(withHUD, frame)
	g := newExportHUDGeometry(1280)
	band := image.Rect(0, 0, 1280, int(g.bandH))
	diff := diffPixelsIn(imgNoHUD, imgHUD, band)
	if min := 1280 * int(g.bandH) / 3; diff < min {
		t.Errorf("HUD band differs in %d pixels, want at least a third of the %d-pixel band painted",
			diff, 1280*int(g.bandH))
	}
	// The map is fitted below the band when the HUD is on, as React's
	// renderExportCompositeFrame fits it to height - hudH.
	if got, want := exportMapBounds(true, exportOverlayScale(1280), ui.Rect{W: 1280, H: 720}).Y, g.bandH; got != want {
		t.Errorf("map region starts at %v, want the band height %v", got, want)
	}
	if got := exportMapBounds(false, exportOverlayScale(1280), ui.Rect{W: 1280, H: 720}).Y; got != 0 {
		t.Errorf("HUD-less map region starts at %v, want 0", got)
	}
}
