package scouting

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

func decodeTestPNG(t *testing.T, data []byte) *image.RGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			rgba.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return rgba
}

func countDiffPixelsInBox(a, b *image.RGBA, x0, y0, x1, y1 int) int {
	bounds := a.Bounds()
	if x0 < bounds.Min.X {
		x0 = bounds.Min.X
	}
	if y0 < bounds.Min.Y {
		y0 = bounds.Min.Y
	}
	if x1 > bounds.Max.X {
		x1 = bounds.Max.X
	}
	if y1 > bounds.Max.Y {
		y1 = bounds.Max.Y
	}
	diffs := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diffs++
			}
		}
	}
	return diffs
}

func testWorldToUV(x, y float64) (float64, float64) {
	// Maps [-5000, 5000] x [-5000, 5000] -> [0, 1] x [0, 1].
	return (x + 5000.0) / 10000.0, (y + 5000.0) / 10000.0
}

func makeTestIcon(c color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestRenderStratBoardPNG_Valid1024AndAllElements(t *testing.T) {
	emptyBoard := &tactical.StratBoard{
		ID:      "board-empty",
		Title:   "Empty Baseline",
		MapKey:  "ascent",
		MapName: "Ascent",
		Steps: []tactical.StratStep{
			{ID: "step-0", Name: "Baseline"},
		},
	}

	opts := BoardRenderOptions{
		// Size omitted -> must default to 1024x1024.
		WorldToUV: testWorldToUV,
		CmToPx:    1024.0 / 10000.0,
		AgentIcons: map[string]image.Image{
			"omen": makeTestIcon(color.RGBA{R: 0x60, G: 0x40, B: 0xe0, A: 0xff}),
		},
	}

	baseBytes, err := RenderStratBoardPNG(emptyBoard, 0, opts)
	if err != nil {
		t.Fatalf("RenderStratBoardPNG baseline error: %v", err)
	}
	baseImg := decodeTestPNG(t, baseBytes)
	if baseImg.Bounds().Dx() != 1024 || baseImg.Bounds().Dy() != 1024 {
		t.Fatalf("expected 1024x1024 PNG, got %dx%d", baseImg.Bounds().Dx(), baseImg.Bounds().Dy())
	}

	board := &tactical.StratBoard{
		ID:      "board-full",
		Title:   "Ascent A Execute",
		MapKey:  "ascent",
		MapName: "Ascent",
		Steps: []tactical.StratStep{
			{
				ID:   "step-1",
				Name: "Execute",
				Tokens: []tactical.BoardToken{
					{
						ID:       "tok-smoke",
						Kind:     tactical.TokenSmoke,
						Shape:    tactical.ShapeCircle,
						AgentID:  "omen",
						X:        -3000,
						Y:        -3000,
						RadiusCm: tactical.DefaultSmokeRadiusCm,
						Color:    tactical.AgentColor("omen"),
					},
					{
						ID:      "tok-wall",
						Kind:    tactical.TokenWall,
						Shape:   tactical.ShapeWall,
						AgentID: "viper",
						X:       1000,
						Y:       -3500,
						EndX:    3500,
						EndY:    -2000,
						Color:   tactical.AgentColor("viper"),
					},
					{
						ID:      "tok-cone",
						Kind:    tactical.TokenCone,
						Shape:   tactical.ShapeCone,
						AgentID: "omen",
						X:       -3200,
						Y:       2200,
						EndX:    -1200,
						EndY:    2200,
						Color:   tactical.AgentColor("omen"),
					},
					{
						ID:      "tok-jett",
						Kind:    tactical.TokenAgent,
						Team:    "attacker",
						Label:   "Jett",
						AgentID: "jett",
						X:       0,
						Y:       0,
					},
					{
						ID:      "tok-omen",
						Kind:    tactical.TokenAgent,
						Team:    "defender",
						Label:   "Omen",
						AgentID: "omen",
						X:       2500,
						Y:       2500,
					},
					{
						ID:   "tok-spike",
						Kind: tactical.TokenSpike,
						X:    -1000,
						Y:    3200,
					},
				},
				Annotations: []session.TacticalAnnotation{
					{
						ID:    "ann-arrow",
						Kind:  "arrow",
						Color: "#38bdf8",
						Width: 3,
						Points: [][2]float64{
							{0, 0},
							{1200, 1200},
						},
						Style: &session.AnnotationStyle{
							Dash:   session.DashDashed,
							EndCap: session.CapArrow,
						},
					},
				},
			},
		},
	}

	pngBytes, err := RenderStratBoardPNG(board, 0, opts)
	if err != nil {
		t.Fatalf("RenderStratBoardPNG error: %v", err)
	}
	img := decodeTestPNG(t, pngBytes)
	if img.Bounds().Dx() != 1024 || img.Bounds().Dy() != 1024 {
		t.Fatalf("expected 1024x1024 PNG, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}

	checks := []struct {
		name string
		wx   float64
		wy   float64
		box  int
	}{
		{"smoke circle", -3000, -3000, 60},
		{"wall midpoint", 2250, -2750, 40},
		{"cone wedge", -2200, 2200, 50},
		{"agent jett initials", 0, 0, 35},
		{"agent omen icon", 2500, 2500, 35},
		{"spike diamond", -1000, 3200, 30},
		{"movement arrow", 600, 600, 40},
	}
	for _, tc := range checks {
		u, v := testWorldToUV(tc.wx, tc.wy)
		cx, cy := int(u*1024), int(v*1024)
		diff := countDiffPixelsInBox(baseImg, img, cx-tc.box, cy-tc.box, cx+tc.box, cy+tc.box)
		if diff == 0 {
			t.Errorf("expected non-empty rendered pixels for %s around (%d,%d), got 0 differing pixels", tc.name, cx, cy)
		}
	}
}

func TestRenderStratBoardPNG_FlaggedWarningHalo(t *testing.T) {
	board := &tactical.StratBoard{
		ID:     "board-flag",
		Title:  "Review Halo Test",
		MapKey: "bind",
		Steps: []tactical.StratStep{
			{
				ID:   "step-0",
				Name: "Step 1",
				Tokens: []tactical.BoardToken{
					{
						ID:      "tok-flagged",
						Kind:    tactical.TokenAgent,
						Team:    "attacker",
						Label:   "Sova",
						AgentID: "sova",
						X:       0,
						Y:       0,
					},
				},
			},
		},
	}

	baseOpts := BoardRenderOptions{
		Size:      512,
		WorldToUV: testWorldToUV,
		CmToPx:    512.0 / 10000.0,
	}
	unflaggedBytes, err := RenderStratBoardPNG(board, 0, baseOpts)
	if err != nil {
		t.Fatalf("unflagged render error: %v", err)
	}

	flaggedOpts := baseOpts
	flaggedOpts.FlaggedTokenIDs = map[string]bool{"tok-flagged": true}
	flaggedBytes, err := RenderStratBoardPNG(board, 0, flaggedOpts)
	if err != nil {
		t.Fatalf("flagged render error: %v", err)
	}

	unflaggedImg := decodeTestPNG(t, unflaggedBytes)
	flaggedImg := decodeTestPNG(t, flaggedBytes)

	cx, cy := 256, 256
	diff := countDiffPixelsInBox(unflaggedImg, flaggedImg, cx-40, cy-40, cx+40, cy+40)
	if diff < 20 {
		t.Fatalf("expected amber warning halo to modify at least 20 pixels, got %d", diff)
	}

	// Verify amber-colored halo pixels exist around the token.
	amberCount := 0
	for y := cy - 32; y <= cy+32; y++ {
		for x := cx - 32; x <= cx+32; x++ {
			c := flaggedImg.RGBAAt(x, y)
			if c.R > 200 && c.G > 140 && c.B < 120 {
				amberCount++
			}
		}
	}
	if amberCount == 0 {
		t.Fatalf("expected amber halo pixels around flagged token, found 0")
	}
}

func TestRenderStratBoardPNG_MapImageAndOrientation(t *testing.T) {
	// 64x64 synthetic minimap with top-left red and bottom-right blue.
	minimap := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			switch {
			case x < 32 && y < 32:
				minimap.SetRGBA(x, y, color.RGBA{R: 0xaa, G: 0x20, B: 0x20, A: 0xff})
			case x >= 32 && y >= 32:
				minimap.SetRGBA(x, y, color.RGBA{R: 0x20, G: 0x40, B: 0xbb, A: 0xff})
			default:
				minimap.SetRGBA(x, y, color.RGBA{R: 0x22, G: 0x33, B: 0x22, A: 0xff})
			}
		}
	}

	board := &tactical.StratBoard{
		ID:     "board-orient",
		Title:  "Orientation Test",
		MapKey: "haven",
		Steps: []tactical.StratStep{
			{
				ID:   "step-0",
				Name: "Step 1",
				Tokens: []tactical.BoardToken{
					{ID: "tok-a", Kind: tactical.TokenSpike, X: -2500, Y: -2500},
				},
			},
		},
	}

	// FlipVertical moves top-left red quadrant to bottom-left.
	data, err := RenderStratBoardPNG(board, 0, BoardRenderOptions{
		Size:         256,
		MapImage:     minimap,
		WorldToUV:    testWorldToUV,
		FlipVertical: true,
	})
	if err != nil {
		t.Fatalf("RenderStratBoardPNG FlipVertical error: %v", err)
	}
	img := decodeTestPNG(t, data)
	bottomLeft := img.RGBAAt(20, 236)
	if bottomLeft.R < 140 || bottomLeft.B > 60 {
		t.Fatalf("expected red quadrant at bottom-left after FlipVertical, got %+v", bottomLeft)
	}

	// Rotate90 (clockwise) moves top-left red quadrant to top-right.
	dataRot, err := RenderStratBoardPNG(board, 0, BoardRenderOptions{
		Size:      256,
		MapImage:  minimap,
		WorldToUV: testWorldToUV,
		Rotate90:  1,
	})
	if err != nil {
		t.Fatalf("RenderStratBoardPNG Rotate90 error: %v", err)
	}
	imgRot := decodeTestPNG(t, dataRot)
	topRight := imgRot.RGBAAt(236, 20)
	if topRight.R < 140 || topRight.B > 60 {
		t.Fatalf("expected red quadrant at top-right after Rotate90=1, got %+v", topRight)
	}
}

func TestRenderStratBoardPNG_AutoFitFallback(t *testing.T) {
	board := &tactical.StratBoard{
		ID:    "board-autofit",
		Title: "AutoFit",
		Steps: []tactical.StratStep{
			{
				ID:   "step-0",
				Name: "Step 1",
				Tokens: []tactical.BoardToken{
					{ID: "t1", Kind: tactical.TokenAgent, Team: "attacker", Label: "Raze", X: -1000, Y: -500},
					{ID: "t2", Kind: tactical.TokenSmoke, Shape: tactical.ShapeCircle, RadiusCm: 450, X: 1000, Y: 500},
				},
			},
		},
	}

	data, err := RenderStratBoardPNG(board, 0, BoardRenderOptions{Size: 512})
	if err != nil {
		t.Fatalf("RenderStratBoardPNG auto-fit error: %v", err)
	}
	img := decodeTestPNG(t, data)
	if img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
		t.Fatalf("expected 512x512, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}
}

func TestRenderStratBoardPNG_InvalidInputs(t *testing.T) {
	if _, err := RenderStratBoardPNG(nil, 0, BoardRenderOptions{}); err == nil {
		t.Fatal("expected error for nil board")
	}

	board := &tactical.StratBoard{
		ID:    "board-err",
		Steps: []tactical.StratStep{{ID: "s0", Name: "Step 1"}},
	}
	if _, err := RenderStratBoardPNG(board, -1, BoardRenderOptions{}); err == nil {
		t.Fatal("expected error for negative stepIdx")
	}
	if _, err := RenderStratBoardPNG(board, 1, BoardRenderOptions{}); err == nil {
		t.Fatal("expected error for out-of-range stepIdx")
	}
}
