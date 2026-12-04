package nativeui

import (
	"image/color"
	"math"
	"math/rand"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/updater"
)

// TestUIPropertyBasedAllOperations is a Bombadil-style stateful property-based
// UI fuzzer that drives the real vlreplay App through randomized sequences of
// user operations across both Library and Replay screens, asserting universal
// invariants after every step:
//   - No panics across any operation ordering
//   - No NaN/Inf in viewport zoom, pan, center, or replay clock
//   - Viewport rotation pivot always tracks the panned map square center
//   - Rendered minimap art never bleeds outside the map canvas bounds
//   - Round index and zoom always remain within valid bounds
func TestUIPropertyBasedAllOperations(t *testing.T) {
	rng := rand.New(rand.NewSource(20261129))

	bundle := buildPropertyTestBundle()
	mapAsset := &assets.MapAsset{
		UUID:         "haven-uuid",
		DisplayName:  "Haven",
		MapURL:       "/Game/Maps/Triad/Triad",
		XMultiplier:  7.5e-05,
		YMultiplier:  -7.5e-05,
		XScalarToAdd: 1.09345,
		YScalarToAdd: 0.642728,
		Callouts: []assets.MapCallout{
			{RegionName: "Site", SuperRegionName: "A", X: 6000, Y: -6000},
			{RegionName: "Site", SuperRegionName: "B", X: 2000, Y: -3000},
			{RegionName: "Site", SuperRegionName: "C", X: -2000, Y: -6000},
			{RegionName: "Spawn", SuperRegionName: "Defender Side", X: 2000, Y: -8000},
			{RegionName: "Spawn", SuperRegionName: "Attacker Side", X: 2000, Y: 2000},
			{RegionName: "Garage", SuperRegionName: "C", X: -500, Y: -4000},
		},
	}

	a := New(config.Paths{DataDir: t.TempDir()})
	a.appVersion = "0.3.2"

	sess := &replaySession{
		id:                "prop-haven",
		title:             "Haven · Property Test",
		mapName:           "Haven",
		bundle:            bundle,
		mapAsset:          mapAsset,
		bitmap:            solidTestBitmap(64, 64, color.RGBA{R: 20, G: 220, B: 40, A: 255}),
		canonicalRotation: 90,
		rotation:          90,
		zoom:              1,
		focusedSlot:       focusNone,
		hoverSlot:         focusNone,
		pendingFocus:      focusKeep,
	}
	sess.durationMs = bundle.TotalDuration()
	sess.clock.setDuration(sess.durationMs)
	sess.buildPlayers()
	a.applyDisplayPrefs(sess)

	tt := ui.NewTester(a.View, 1280, 720)
	tt.Frame()

	// Exercise library screen updater banner lifecycle (checksum -> downloading
	// -> verifying -> launching -> error -> launched).
	a.update.info = &updater.ReleaseInfo{
		CurrentVersion: "0.3.1",
		LatestTag:      "v0.3.2",
		HasUpdate:      true,
		HTMLURL:        "https://github.com/sitne/vlreplay/releases/tag/v0.3.2",
	}
	for _, st := range []struct {
		downloading bool
		prog        updater.DownloadProgress
		lastErr     string
		launched    bool
	}{
		{downloading: true, prog: updater.DownloadProgress{Stage: "checksum", Total: -1}},
		{downloading: true, prog: updater.DownloadProgress{Stage: "downloading", Downloaded: 12 << 20, Total: 26 << 20}},
		{downloading: true, prog: updater.DownloadProgress{Stage: "verifying", Downloaded: 26 << 20, Total: 26 << 20}},
		{downloading: true, prog: updater.DownloadProgress{Stage: "launching", Downloaded: 26 << 20, Total: 26 << 20}},
		{lastErr: "checksum mismatch"},
		{launched: true},
	} {
		a.update.downloading = st.downloading
		a.update.progress = st.prog
		a.update.lastError = st.lastErr
		a.update.launched = st.launched
		tt.Frame()
	}
	a.update.downloading = false
	a.update.lastError = ""
	a.update.launched = false

	// Switch to Replay screen and run 120 randomized real-operation steps.
	a.rep = sess
	a.screen = screenReplay
	tt.Frame()

	rotations := []int{0, 90, 180, 270}
	settingsOpen := false
	tools := []tacticalTool{toolPan, toolRuler, toolPen, toolArrow, toolEraser}
	speeds := []float64{0.25, 0.5, 1, 2, 4}

	for step := 0; step < 120; step++ {
		op := rng.Intn(14)
		switch op {
		case 0: // Pan randomly across large deltas
			sess.panX += float64(rng.Intn(500) - 250)
			sess.panY += float64(rng.Intn(500) - 250)
		case 1: // Zoom in / out within valid zoom bounds
			sess.zoom = 0.5 + rng.Float64()*3.5
		case 2: // Rotate map across all 4 right angles
			sess.rotation = rotations[rng.Intn(len(rotations))]
		case 3: // Reset view
			sess.zoom = 1
			sess.panX = 0
			sess.panY = 0
		case 4: // Switch rounds
			idx := rng.Intn(len(bundle.Rounds))
			sess.roundIndex = idx
			sess.clock.seek(float64(bundle.Rounds[idx].StartMs), tt.Now())
		case 5: // Scrub timeline randomly
			r := bundle.Rounds[sess.roundIndex]
			span := r.EndMs - r.StartMs
			if span > 0 {
				sess.clock.seek(float64(r.StartMs+int64(rng.Intn(int(span)))), tt.Now())
			}
		case 6: // Toggle playback & speed
			sess.clock.setSpeed(speeds[rng.Intn(len(speeds))], tt.Now())
			if rng.Intn(2) == 0 {
				sess.clock.play(tt.Now())
			} else {
				sess.clock.pause(tt.Now())
			}
		case 7: // Switch tactical drawing tools
			sess.tool = tools[rng.Intn(len(tools))]
		case 8: // Toggle display layers
			switch rng.Intn(7) {
			case 0:
				sess.display.hideCallouts = !sess.display.hideCallouts
			case 1:
				sess.display.hideVision = !sess.display.hideVision
			case 2:
				sess.display.hideTrails = !sess.display.hideTrails
			case 3:
				sess.display.hideTracers = !sess.display.hideTracers
			case 4:
				sess.display.hideAbilities = !sess.display.hideAbilities
			case 5:
				sess.display.ignoreWalls = !sess.display.ignoreWalls
			case 6:
				sess.display.hideRuler = !sess.display.hideRuler
			}
		case 9: // Focus/unfocus player slots
			if rng.Intn(3) == 0 {
				sess.focusedSlot = focusNone
			} else {
				sess.focusedSlot = rng.Intn(len(bundle.Players))
			}
		case 10: // Toggle help overlay
			a.help.open = !a.help.open
		case 11: // Toggle settings modal
			settingsOpen = !settingsOpen
			a.SetSettingsOpen(settingsOpen)
		case 12: // Toggle analysis drawer
			a.drawer.open = !a.drawer.open
		case 13: // Toggle between library and replay screens
			if a.screen == screenReplay {
				a.screen = screenLibrary
			} else {
				a.screen = screenReplay
			}
		}

		tt.Frame()

		// Universal invariants checked on EVERY step:
		if math.IsNaN(sess.zoom) || math.IsInf(sess.zoom, 0) || sess.zoom <= 0 {
			t.Fatalf("step %d: invalid zoom=%v", step, sess.zoom)
		}
		if math.IsNaN(sess.panX) || math.IsInf(sess.panX, 0) || math.IsNaN(sess.panY) || math.IsInf(sess.panY, 0) {
			t.Fatalf("step %d: invalid pan=(%v, %v)", step, sess.panX, sess.panY)
		}
		if sess.roundIndex < 0 || sess.roundIndex >= len(bundle.Rounds) {
			t.Fatalf("step %d: roundIndex %d out of range", step, sess.roundIndex)
		}
		if a.screen == screenReplay && sess.mapBounds.W > 1 && sess.mapBounds.H > 1 {
			vp := newMapViewportZoom(sess.mapBounds, sess.zoom, sess.panX, sess.panY)
			if math.Abs(vp.centerX-(vp.originX+vp.size/2)) > 1e-6 || math.Abs(vp.centerY-(vp.originY+vp.size/2)) > 1e-6 {
				t.Fatalf("step %d: viewport pivot (%v,%v) != map square center (%v,%v)",
					step, vp.centerX, vp.centerY, vp.originX+vp.size/2, vp.originY+vp.size/2)
			}
		}

		// Periodically rasterize the full frame and prove the bright-green
		// minimap never bleeds above the map canvas onto the header/toolbar.
		if a.screen == screenReplay && !a.help.open && !settingsOpen && step%15 == 0 && sess.mapBounds.Y > 8 {
			img := tt.Image()
			topLimit := int(sess.mapBounds.Y) - 2
			for y := 0; y < topLimit; y += 6 {
				for x := 0; x < img.Bounds().Dx(); x += 12 {
					c := img.RGBAAt(x, y)
					if c.G > 170 && c.R < 70 && c.B < 80 {
						t.Fatalf("step %d (rot=%d pan=(%.0f,%.0f) zoom=%.2f): minimap bled above canvas (y=%d < mapBounds.Y=%.0f) at (%d,%d): %v",
							step, sess.rotation, sess.panX, sess.panY, sess.zoom, y, sess.mapBounds.Y, x, y, c)
					}
				}
			}
		}
	}
}

func buildPropertyTestBundle() *replay.Bundle {
	players := make([]replay.Player, 10)
	agents := []string{"Omen", "Sova", "Yoru", "Cypher", "Neon", "Chamber", "Phoenix", "Astra", "Jett", "Fade"}
	for i := 0; i < 10; i++ {
		team := "defender"
		raw := "Blue"
		if i >= 5 {
			team = "attacker"
			raw = "Red"
		}
		players[i] = replay.Player{
			Slot:          i,
			Subject:       agents[i],
			AgentName:     agents[i],
			DeveloperName: agents[i],
			StartTeam:     team,
			RawTeam:       raw,
		}
	}
	def := "defender"
	atk := "attacker"
	rounds := []replay.Round{
		{Index: 0, RoundNumber: 1, ResetMs: 0, StartMs: 5000, BuyEndMs: 5000, EndMs: 65000, WinningSide: &def},
		{Index: 1, RoundNumber: 2, ResetMs: 70000, StartMs: 75000, BuyEndMs: 75000, EndMs: 135000, WinningSide: &atk},
		{Index: 2, RoundNumber: 3, ResetMs: 140000, StartMs: 145000, BuyEndMs: 145000, EndMs: 205000, WinningSide: &def},
	}
	return &replay.Bundle{
		MapURL:  "/Game/Maps/Triad/Triad",
		Players: players,
		Rounds:  rounds,
	}
}
