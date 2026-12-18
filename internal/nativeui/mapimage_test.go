package nativeui

import (
	"image"
	"image/color"
	"testing"
)

func TestMuteMapTeleporters(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 25, G: 164, B: 131, A: 255})  // teleporter teal
	img.SetNRGBA(1, 0, color.NRGBA{R: 118, G: 118, B: 118, A: 255}) // wall grey
	img.SetNRGBA(2, 0, color.NRGBA{R: 151, G: 152, B: 118, A: 255}) // site olive
	out := muteMapTeleporters(img).(*image.NRGBA)

	teal := out.NRGBAAt(0, 0)
	if teal.A >= 255 {
		t.Errorf("teleporter alpha = %d, want it dimmed", teal.A)
	}
	spread := max(int(teal.R), max(int(teal.G), int(teal.B))) - min(int(teal.R), min(int(teal.G), int(teal.B)))
	if spread > 35 {
		t.Errorf("teleporter still saturated: %+v (spread %d)", teal, spread)
	}
	if got := out.NRGBAAt(1, 0); got != (color.NRGBA{R: 118, G: 118, B: 118, A: 255}) {
		t.Errorf("wall grey changed to %+v", got)
	}
	if got := out.NRGBAAt(2, 0); got != (color.NRGBA{R: 151, G: 152, B: 118, A: 255}) {
		t.Errorf("site olive changed to %+v", got)
	}
}
