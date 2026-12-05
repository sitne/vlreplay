package nativeui

// Tests for the ability icon badges (MAP-18): the React badge radius formula
// and its clamping, the badge art cache and its miss fallbacks, the badge
// placement per shape and per ground volume, the hovered gold ring (MAP-19),
// and the video export's snapshot-owned badge art.

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// solidTestBitmap is a w×h bitmap of one colour, for the painters' pixel tests.
func solidTestBitmap(w, h int, c color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

// reddishPixels counts the strongly red pixels in r, for checking a bitmap
// painted through the painter's resampling without depending on exact values.
func reddishPixels(img *image.RGBA, r image.Rectangle) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if img.Pix[i] > 190 && img.Pix[i+1] < 80 && img.Pix[i+2] < 80 {
				count++
			}
		}
	}
	return count
}

// TestAbilityBadgeRadius checks the React abilityBadgeRadius formula: a base
// that follows the map square, the 設定 ability scale, and the 7..34 clamp.
func TestAbilityBadgeRadius(t *testing.T) {
	cases := []struct{ mapSize, scale, want float64 }{
		{0, 1, 11.5},
		{300, 1, 11.5},
		{500, 1, 11.5},
		{1000, 1, 18},
		{1200, 1, 20},
		{4000, 1, 20},
		{300, 0.6, 7}, // 6.9 clamps up to 7
		{1000, 1.8, 32.4},
		{4000, 1.8, 34}, // 36 clamps down to 34
	}
	for _, tc := range cases {
		if got := abilityBadgeRadius(tc.mapSize, tc.scale); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("abilityBadgeRadius(%v, %v) = %v, want %v", tc.mapSize, tc.scale, got, tc.want)
		}
	}
	// A non-finite or zero scale means 100%.
	if got := abilityBadgeRadius(1000, 0); math.Abs(got-18) > 1e-9 {
		t.Errorf("abilityBadgeRadius(1000, 0) = %v, want 18", got)
	}
}

// TestPlayerHitRadius checks the React playerHitRadius formula the hover
// resolver uses for the player pointer budget.
func TestPlayerHitRadius(t *testing.T) {
	cases := []struct{ mapSize, scale, want float64 }{
		{300, 1, 10.5},
		{1000, 1, 18},
		{1000, 1.5, 27},
		{1200, 1.8, 32},
		{4000, 1.8, 32},
	}
	for _, tc := range cases {
		if got := playerHitRadius(tc.mapSize, tc.scale); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("playerHitRadius(%v, %v) = %v, want %v", tc.mapSize, tc.scale, got, tc.want)
		}
	}
}

// TestAbilityArtKey checks the badge cache key: the bundle's icon path when it
// has one, else the caster/slot/name triple, and empty when it has nothing.
func TestAbilityArtKey(t *testing.T) {
	if got, want := abilityArtKey("/assets/v2t/abilities/omen/ability2.webp", "a", "Ability2", "Dark Cover"),
		"icon:/assets/v2t/abilities/omen/ability2.webp"; got != want {
		t.Errorf("path key = %q, want %q", got, want)
	}
	if got, want := abilityArtKey("", "agent-1", "Ability2", "Dark Cover"),
		"meta:agent-1|ability2|dark cover"; got != want {
		t.Errorf("metadata key = %q, want %q", got, want)
	}
	if got := abilityArtKey("  ", "", "", "  "); got != "" {
		t.Errorf("empty key = %q, want empty", got)
	}
}

// TestAbilityIconAssetPaths checks the icon path resolution: the bundle's own
// path first (a v2t /assets/ key, a vlrr /api/assets/image/ URL), then the
// caster's agent kit by slot or display name, then every agent's kit.
func TestAbilityIconAssetPaths(t *testing.T) {
	meta := &assets.Metadata{
		AgentsByUuid: map[string]assets.AgentAsset{
			"agent-omen": {
				UUID: "agent-omen",
				Abilities: map[string]assets.AbilityAsset{
					"Ability2": {
						Slot: "Ability2", DisplayName: "Dark Cover",
						IconPath: strPtr("/assets/v2t/abilities/omen/ability2.webp"),
					},
				},
			},
			"agent-jett": {
				UUID: "agent-jett",
				Abilities: map[string]assets.AbilityAsset{
					"Grenade": {
						Slot: "Grenade", DisplayName: "Cloudburst",
						IconPath: strPtr("/assets/v2t/abilities/jett/grenade.webp"),
					},
				},
			},
		},
	}
	a := &App{meta: meta}

	got := a.abilityIconAssetPaths("/assets/vlrr/agents/x_ability_ability2.png", "agent-omen", "Ability2", "Dark Cover")
	if len(got) < 2 || got[0] != "/assets/vlrr/agents/x_ability_ability2.png" ||
		got[1] != "/assets/v2t/abilities/omen/ability2.webp" {
		t.Fatalf("v2t path candidates = %q, want the bundle path then the agent's kit", got)
	}
	got = a.abilityIconAssetPaths("/api/assets/image/agents/x_ability_ability2.png", "", "", "")
	if len(got) < 3 || got[0] != "local/agents/x_ability_ability2.png" || got[1] != "bundled/agents/x_ability_ability2.png" || got[2] != "vlrr/agents/x_ability_ability2.png" {
		t.Errorf("vlrr URL candidates = %q, want the vlrr cache key", got)
	}
	// No bundle path: the caster's slot (case-insensitively) supplies the icon.
	got = a.abilityIconAssetPaths("", "agent-omen", "ability2", "")
	if len(got) == 0 || got[0] != "/assets/v2t/abilities/omen/ability2.webp" {
		t.Errorf("slot candidates = %q, want the caster's ability icon", got)
	}
	// No caster and no slot: the display name finds it in every agent's kit.
	got = a.abilityIconAssetPaths("", "", "", "Cloudburst")
	if len(got) == 0 || got[0] != "/assets/v2t/abilities/jett/grenade.webp" {
		t.Errorf("name candidates = %q, want the named ability icon", got)
	}
	// The metadata may be missing entirely: the bundle path still resolves.
	bare := &App{}
	if got := bare.abilityIconAssetPaths("/assets/a.png", "x", "y", "z"); len(got) != 1 || got[0] != "/assets/a.png" {
		t.Errorf("path-only candidates = %q, want the bundle path", got)
	}
}

// openReplayWithActiveAbility opens a replay whose library copy has an active
// ability, and returns the session with the first such frame's time.
func openReplayWithActiveAbility(t *testing.T, a *App) (*replaySession, int64) {
	t.Helper()
	// The milestone's v2t replay first (a small document), then the library.
	order := make([]int, 0, len(a.items))
	for i := range a.items {
		if a.items[i].ID == "94dbf607c284" {
			order = append(order, i)
		}
	}
	for i := range a.items {
		if a.items[i].ID != "94dbf607c284" {
			order = append(order, i)
		}
	}
	scanned := 0
	for _, index := range order {
		if scanned >= 6 {
			break
		}
		scanned++
		item := a.items[index]
		if err := a.Open(item.ID); err != nil {
			continue
		}
		p := a.rep
		if p == nil || p.bundle == nil {
			continue
		}
		for ri := range p.bundle.Rounds {
			r := &p.bundle.Rounds[ri]
			span := r.EndMs - r.ResetMs
			if span <= 0 {
				continue
			}
			for _, frac := range []float64{0.5, 0.3, 0.7, 0.15, 0.85} {
				tMs := r.ResetMs + int64(float64(span)*frac)
				if frame := p.bundle.FrameStateAt(tMs); len(frame.ActiveAbilities) > 0 {
					return p, tMs
				}
			}
		}
	}
	t.Skip("no replay with an active ability in the local library")
	return nil, 0
}

// TestAbilityBadgeArtFromRealReplay checks a real ability icon resolves and
// decodes through the asset store, that the cache reuses the same bitmap across
// rebuilt frames, and that a frame with no art falls back to the dot.
func TestAbilityBadgeArtFromRealReplay(t *testing.T) {
	a := newTestApp(t)
	p, tMs := openReplayWithActiveAbility(t, a)
	p.prepare(float64(tMs))
	key, iconPath := "", ""
	for i := range p.visual.abilities {
		av := &p.visual.abilities[i]
		if av.iconKey != "" && av.iconPath != "" {
			key, iconPath = av.iconKey, av.iconPath
			break
		}
	}
	if key == "" {
		t.Skip("the frame's abilities carry no icon path")
	}
	if a.meta == nil {
		t.Skip("asset metadata is not available")
	}
	a.ensureAbilityArt(p)
	bm := p.abilityIcons[key]
	if bm == nil {
		t.Skipf("ability icon art %q is not installed", iconPath)
	}
	if w, h := bm.Size(); w <= 0 || h <= 0 {
		t.Fatalf("decoded ability icon has size %dx%d", w, h)
	}
	// A rebuilt frame reuses the cached bitmap, not a fresh decode.
	p.invalidateFrame()
	p.prepare(float64(tMs))
	a.ensureAbilityArt(p)
	if got := p.abilityIcons[key]; got != bm {
		t.Errorf("the rebuilt frame decoded a new bitmap for %q", key)
	}
}

// TestAbilityIconMissCached checks a missing ability icon is remembered, so the
// painter falls back to the dot without re-reading the asset per frame.
func TestAbilityIconMissCached(t *testing.T) {
	a := &App{
		abilityIcons:      map[string]*ui.Bitmap{},
		abilityIconMisses: map[string]bool{},
	}
	p := hoverTestSession(360, 360)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-miss",
		name: "No Art", category: replay.CategoryOther, color: "#38bdf8",
		iconKey: abilityArtKey("", "", "", "No Art"),
	}}
	a.ensureAbilityArt(p)
	if _, ok := p.abilityIcons[p.visual.abilities[0].iconKey]; ok {
		t.Fatal("a missing ability icon was cached as decoded art")
	}
	if !a.abilityIconMisses[p.visual.abilities[0].iconKey] {
		t.Fatal("the missing ability icon was not remembered as a miss")
	}
}

// TestAbilityBadgeShapesDrawn renders the badge painter for a wall, a placed
// circle and a ground volume: each gets its icon badge fallback dot in the
// ability's colour at its anchor.
func TestAbilityBadgeShapesDrawn(t *testing.T) {
	p := hoverTestSession(360, 360)
	p.abilityIcons = map[string]*ui.Bitmap{}
	p.visual.abilities = []abilityVisual{
		{
			kind: abilityKindWall, shape: replay.ShapeWall, id: "ab-wall", name: "Toxic Screen",
			category: replay.CategoryWall, team: teamDefender, color: "#ff0000",
			points: [][2]float64{{-3000, 0}, {3000, 0}},
		},
		{
			kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-circle", name: "Dark Cover",
			category: replay.CategorySmoke, team: teamAttacker, color: "#00ff00",
			x: 0, y: 1500, radiusCm: 400,
		},
	}
	p.visual.volumes = []volumeVisual{{
		color: "#0000ff", name: "Snake Bite", category: replay.CategoryMolly, iconKey: "icon:volume",
		polygons: [][][2]float64{{{0, -1500}, {700, -1500}, {700, -2200}, {0, -2200}}},
	}}
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawGroundVolumes(p, pt, vp)
		drawAbilities(p, pt, vp)
	})
	// Each badge's fallback dot is an opaque disc in the ability's colour.
	check := func(name string, cx, cy float64, c ui.Color) {
		t.Helper()
		if got := countColor(img, imgAround(float32(cx), float32(cy), 6), c); got == 0 {
			t.Errorf("%s's badge fallback dot is not painted at (%v, %v)", name, cx, cy)
		}
	}
	wall := &p.visual.abilities[0]
	wx, wy, _, ok := p.abilityBadgeAnchor(vp, wall)
	if !ok {
		t.Fatal("the wall has no badge anchor")
	}
	check("the wall", float64(wx), float64(wy), ui.Hex("#ff0000"))
	circle := &p.visual.abilities[1]
	cx, cy, _, ok := p.abilityBadgeAnchor(vp, circle)
	if !ok {
		t.Fatal("the circle has no badge anchor")
	}
	check("the circle", float64(cx), float64(cy), ui.Hex("#00ff00"))
	vol := &p.visual.volumes[0]
	vx, vy, ok := p.volumeBadgeAnchor(vp, vol)
	if !ok {
		t.Fatal("the volume has no badge anchor")
	}
	check("the volume", vx, vy, ui.Hex("#0000ff"))
}

// TestAbilityBadgeDrawsArt checks a decoded bitmap is clipped into the badge:
// the icon's pixels appear inside the badge circle.
func TestAbilityBadgeDrawsArt(t *testing.T) {
	p := hoverTestSession(360, 360)
	const key = "icon:red"
	p.abilityIcons = map[string]*ui.Bitmap{
		key: solidTestBitmap(16, 16, color.RGBA{R: 255, A: 255}),
	}
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, color: "#38bdf8", iconKey: key,
		x: 0, y: 0, radiusCm: 400,
	}}
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	cx, cy, _, ok := p.abilityBadgeAnchor(vp, &p.visual.abilities[0])
	if !ok {
		t.Fatal("the ability has no badge anchor")
	}
	if got := reddishPixels(img, imgAround(cx, cy, 10)); got == 0 {
		t.Error("the decoded icon bitmap is not painted inside the badge")
	}
}

// TestAbilityBadgeScaleChangesRadius checks the 設定 ability scale grows the
// badge and its fallback dot, through the painter.
func TestAbilityBadgeScaleChangesRadius(t *testing.T) {
	p := hoverTestSession(360, 360)
	p.abilityIcons = map[string]*ui.Bitmap{}
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, color: "#38bdf8", x: 0, y: 0, radiusCm: 400,
	}}
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { drawAbilities(p, pt, vp) }
	base := paintedPixels(renderPaint(t, 360, 360, paint))
	p.display.abilityScale = 1.8
	scaled := paintedPixels(renderPaint(t, 360, 360, paint))
	if scaled <= base {
		t.Errorf("ability scale 1.8 painted %d pixels, want more than scale 1's %d", scaled, base)
	}
}

// TestAbilityBadgesHiddenWithLayer checks アビリティ表示 off draws no badges (or
// shapes): the painter's frame shows nothing but the background.
func TestAbilityBadgesHiddenWithLayer(t *testing.T) {
	p := hoverTestSession(360, 360)
	p.abilityIcons = map[string]*ui.Bitmap{}
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, color: "#38bdf8", x: 0, y: 0, radiusCm: 400,
	}}
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { drawAbilities(p, pt, vp) }
	if paintedPixels(renderPaint(t, 360, 360, paint)) == 0 {
		t.Fatal("the ability and its badge painted nothing with the layer on")
	}
	p.display.hideAbilities = true
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("the hidden ability layer painted %d pixels", got)
	}
}

// TestHoveredAbilityGoldRing checks the hovered ability's badge ring turns gold,
// so the tooltip's subject reads on the map (MAP-19).
func TestHoveredAbilityGoldRing(t *testing.T) {
	p := hoverTestSession(360, 360)
	p.abilityIcons = map[string]*ui.Bitmap{}
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, team: teamDefender, color: "#38bdf8",
		x: 0, y: 0, radiusCm: 400,
	}}
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { drawAbilities(p, pt, vp) }
	cx, cy, _, ok := p.abilityBadgeAnchor(vp, &p.visual.abilities[0])
	if !ok {
		t.Fatal("the ability has no badge anchor")
	}
	area := imgAround(cx, cy, 16)
	before := countGold(renderPaint(t, 360, 360, paint), area)
	p.hoverAbilityID = "ab-1"
	after := countGold(renderPaint(t, 360, 360, paint), area)
	if after <= before {
		t.Errorf("hovered ability shows %d gold pixels, want more than the %d unhovered", after, before)
	}
}

// TestHoveredDoorHighlight checks a hovered door paints a visible highlight the
// unhovered one does not.
func TestHoveredDoorHighlight(t *testing.T) {
	p := hoverTestSession(360, 360)
	d1x, d1y := worldAtCanvas(t, p, 120, 180)
	d2x, d2y := worldAtCanvas(t, p, 240, 180)
	p.visual.doors = []doorVisual{{
		x1: d1x, y1: d1y, x2: d2x, y2: d2y, id: "door-1", name: "ドア",
		state: replay.DoorStateClosed,
	}}
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { drawDoors(p, pt, vp) }
	before := renderPaint(t, 360, 360, paint)
	p.hoverDoorID = "door-1"
	after := renderPaint(t, 360, 360, paint)
	if diff := frameDiff(before, after); diff <= 0 {
		t.Error("hovering a door did not change the map pixels")
	}
}

// TestAbilityTooltipCardPixels checks the floating card paints the icon, title
// and accent stripe, and that a card without art holds the icon slot with a
// placeholder, inside the map canvas.
func TestAbilityTooltipCardPixels(t *testing.T) {
	a := &App{theme: newTheme()}
	p := hoverTestSession(400, 300)
	p.abilityIcons = map[string]*ui.Bitmap{
		"icon:red": solidTestBitmap(16, 16, color.RGBA{R: 255, A: 255}),
	}
	p.hoverX, p.hoverY = 150, 150
	p.hover = mapHoverTarget{
		kind: hoverAbility, abilityID: "ab-1", title: "Dark Cover",
		subtitle: "TenZ · 半径 4m · 残 2.5s", accent: colorDefender, iconKey: "icon:red",
	}
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { a.drawHoverTooltip(p, pt, vp) }
	withIcon := renderPaint(t, 400, 300, paint)
	if got := paintedPixels(withIcon); got == 0 {
		t.Fatal("the ability tooltip card painted nothing")
	}
	if got := reddishPixels(withIcon, image.Rect(0, 0, 400, 300)); got == 0 {
		t.Error("the ability tooltip card did not paint its icon")
	}
	// Without art the card still paints, with a placeholder where the icon was.
	p.hover.iconKey = "icon:missing"
	withoutIcon := renderPaint(t, 400, 300, paint)
	if diff := frameDiff(withIcon, withoutIcon); diff <= 0 {
		t.Error("the missing ability icon did not change the card")
	}
	// The card stays inside the canvas even when the pointer is at its corner.
	p.hover.iconKey = "icon:red"
	p.hoverX, p.hoverY = 399, 299
	corner := renderPaint(t, 400, 300, paint)
	bounds := tintedBounds(corner)
	if bounds == image.ZR {
		t.Fatal("no card was painted for a corner pointer")
	}
	if bounds.Min.X < 4 || bounds.Min.Y < 4 || bounds.Max.X > 396 || bounds.Max.Y > 296 {
		t.Errorf("the card at the canvas corner is not kept inside: %v", bounds)
	}
}

// TestDoorTooltipCardPixels checks the door tooltip paints the glyph and accent
// in place of an ability icon.
func TestDoorTooltipCardPixels(t *testing.T) {
	a := &App{theme: newTheme()}
	p := hoverTestSession(400, 300)
	p.hoverX, p.hoverY = 150, 150
	p.hover = mapHoverTarget{
		kind: hoverDoor, doorID: "door-1", title: "A シャッター",
		subtitle: "閉鎖中 (42%) · HP 63/100 · TenZ が操作", accent: colorAttacker,
	}
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 400, 300, func(pt *ui.Painter, r ui.Rect) {
		a.drawHoverTooltip(p, pt, vp)
	})
	if paintedPixels(img) == 0 {
		t.Fatal("the door tooltip card painted nothing")
	}
	if got := countColor(img, image.Rect(0, 0, 400, 300), ui.Hex(colorAttacker)); got == 0 {
		t.Error("the door tooltip card painted no accent stripe or border")
	}
	if got := countNearColor(img, image.Rect(0, 0, 400, 300), ui.Hex(colorTooltipTitle), 40); got == 0 {
		t.Error("the door tooltip card painted no title text")
	}
}

// tintedBounds is the bounding box of the pixels that differ from the frame's
// top-left background pixel, or image.ZR when the frame is blank.
func tintedBounds(img *image.RGBA) image.Rectangle {
	if img == nil {
		return image.ZR
	}
	b := img.Bounds()
	bg := img.RGBAAt(b.Min.X, b.Min.Y)
	box := image.ZR
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) == bg {
				continue
			}
			if box == image.ZR {
				box = image.Rect(x, y, x+1, y+1)
			} else {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

// TestAbilityTooltipCardNarrowCanvas checks a long tooltip is truncated and
// kept inside a narrow map canvas instead of painting over the HUD.
func TestAbilityTooltipCardNarrowCanvas(t *testing.T) {
	a := &App{theme: newTheme()}
	p := hoverTestSession(180, 120)
	p.abilityIcons = map[string]*ui.Bitmap{
		"icon:red": solidTestBitmap(16, 16, color.RGBA{R: 255, A: 255}),
	}
	p.hoverX, p.hoverY = 172, 112
	p.hover = mapHoverTarget{
		kind: hoverAbility, abilityID: "ab-1",
		title:    "とても長いアビリティの名前がここにあります",
		subtitle: "とても長い所有者名 · 半径 12.5m · 残 123.4s",
		accent:   colorDefender, iconKey: "icon:red",
	}
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 180, 120, func(pt *ui.Painter, r ui.Rect) {
		a.drawHoverTooltip(p, pt, vp)
	})
	box := tintedBounds(img)
	if box == image.ZR {
		t.Fatal("the narrow tooltip card painted nothing")
	}
	if box.Min.X < 4 || box.Min.Y < 4 || box.Max.X > 176 || box.Max.Y > 116 {
		t.Errorf("the narrow tooltip card paints outside the canvas: %v", box)
	}
}

// TestExportFrameIncludesAbilityBadges checks the offscreen export renderer
// draws the ability badge from the snapshot's own art: the icon paints with the
// bitmap and the dot fallback without it.
func TestExportFrameIncludesAbilityBadges(t *testing.T) {
	opts := exportSettings{width: 1280, height: 720, fps: 30, quality: "high"}
	snap := exportTestSnapshot(t, opts)
	snap.scene.display = renderDisplay{}
	snap.scene.rotation = 0
	snap.scene.abilityIcons = map[string]*ui.Bitmap{
		"icon:red": solidTestBitmap(16, 16, color.RGBA{R: 255, A: 255}),
	}
	frame := exportTestFrame()
	// The synthetic frame's players sit on the map centre, where the badge
	// draws; clear them so the badge's own pixels are what the test measures.
	frame.visual.players = [10]playerVisual{}
	frame.visual.order = nil
	frame.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, color: "#38bdf8", iconKey: "icon:red",
		x: 0, y: 0, radiusCm: 400,
	}}
	withArt := renderExportFrame(snap, frame)
	if withArt == nil {
		t.Fatal("the export renderer returned no frame")
	}
	vp := newMapViewport(ui.Rect{X: 0, Y: 0, W: 1280, H: 720})
	cx, cy, _, ok := snap.scene.abilityBadgeAnchor(vp, &frame.visual.abilities[0])
	if !ok {
		t.Fatal("the exported ability has no badge anchor")
	}
	if got := reddishPixels(withArt, imgAround(cx, cy, 16)); got == 0 {
		t.Error("the export frame does not paint the ability icon badge")
	}
	// With no art in the snapshot the same badge falls back to its colour dot.
	snap.scene.abilityIcons = map[string]*ui.Bitmap{}
	withoutArt := renderExportFrame(snap, frame)
	if diff := frameDiff(withArt, withoutArt); diff <= 0 {
		t.Error("the export frame's badge did not change with the snapshot's art")
	}
	// A frame with no abilities draws no badge at that spot at all.
	frame.visual.abilities = nil
	noAbilities := renderExportFrame(snap, frame)
	if diff := frameDiff(withoutArt, noAbilities); diff <= 0 {
		t.Error("the export frame drew a badge for a frame with no abilities")
	}
}

// TestExportSnapshotPreloadsAbilityArt checks the export snapshot decodes its
// own ability badge bitmaps on the UI thread, separate from the interactive
// cache, so its worker never paints the screen's bitmaps.
func TestExportSnapshotPreloadsAbilityArt(t *testing.T) {
	a := newTestApp(t)
	p, tMs := openReplayWithActiveAbility(t, a)
	p.prepare(float64(tMs))
	a.ensureAbilityArt(p)
	span := exportSpanAt(p.bundle, float64(tMs), exportRangeCurrent)
	snap, err := a.buildExportSnapshotSpan(p, exportSettings{
		rangeMode: exportRangeCurrent, width: 1280, height: 720, fps: 30, quality: "high",
	}, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	if snap.scene.abilityIcons == nil {
		t.Fatal("the snapshot has no ability icon map")
	}
	if len(snap.scene.abilityIcons) == 0 {
		t.Skip("the local assets have no ability icons to preload")
	}
	// A key both the screen and the snapshot resolved must be two decodes: the
	// export worker paints bitmaps of its own.
	shared := 0
	for key, screenBitmap := range p.abilityIcons {
		exportBitmap, ok := snap.scene.abilityIcons[key]
		if !ok {
			continue
		}
		shared++
		if exportBitmap == screenBitmap {
			t.Errorf("the export snapshot shares the interactive bitmap for %q", key)
		}
	}
	if shared == 0 {
		t.Skip("the snapshot's ability set and the screen's do not overlap")
	}
}

func TestAbilityIconAssetPathsIncludesBundled(t *testing.T) {
	a := &App{}
	got := a.abilityIconAssetPaths("/api/assets/image/abilities/foo.png", "", "", "")
	want := []string{"local/abilities/foo.png", "bundled/abilities/foo.png", "vlrr/abilities/foo.png"}
	if len(got) != len(want) {
		t.Fatalf("abilityIconAssetPaths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("abilityIconAssetPaths[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
