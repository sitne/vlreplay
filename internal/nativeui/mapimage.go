package nativeui

import (
	"bytes"
	"image"
	"image/draw"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// loadMinimap decodes the map art and tones down the baked-in teleporter
// arrows. Those arrows are static furniture, but their saturated teal is the
// brightest thing on the map, so they compete with the players and their
// facing arrows. Muting them to slate keeps their shape as a landmark without
// making them the first thing the eye lands on.
func (a *App) loadMinimap(m *assets.MapAsset) *ui.Bitmap {
	if m == nil || m.DisplayIconPath == nil {
		return nil
	}
	rel := strings.TrimPrefix(*m.DisplayIconPath, "/assets/")
	path, err := a.assets.ResolveImagePath(rel)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return a.loadAssetBitmap(*m.DisplayIconPath)
	}
	return ui.NewBitmap(muteMapTeleporters(img))
}

// muteMapTeleporters desaturates the baked teleporter teal while preserving
// the alpha and the pixel's luminance. Non-teal map art (walls, site fills,
// callout outlines) is left untouched.
func muteMapTeleporters(src image.Image) image.Image {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	for y := 0; y < out.Rect.Dy(); y++ {
		row := out.Pix[y*out.Stride : y*out.Stride+out.Rect.Dx()*4]
		for x := 0; x < len(row); x += 4 {
			r, g, bl, a := int(row[x]), int(row[x+1]), int(row[x+2]), row[x+3]
			if a == 0 || g <= r+35 || g <= bl+8 || bl <= r+15 || g < 80 {
				continue
			}
			lum := 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(bl)
			// Keep a hint of the old hue so the arrows still read as a route,
			// but pull them far below the team and ability colours.
			row[x] = uint8(clampF(lum*0.52+10, 0, 255))
			row[x+1] = uint8(clampF(lum*0.60+12, 0, 255))
			row[x+2] = uint8(clampF(lum*0.68+16, 0, 255))
			row[x+3] = uint8(float32(a) * 0.86)
		}
	}
	return out
}
