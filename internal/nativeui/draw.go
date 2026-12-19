package nativeui

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// double is the WebView renderer's palette for the map furniture: the team
// hues it uses for rings, cones and death crosses.
var (
	defenderRingColor  = ui.Hex(colorDefenderBorder)
	attackerRingColor  = ui.Hex(colorAttackerBorder)
	defenderDeathColor = ui.Hex(colorDeathDefender)
	attackerDeathColor = ui.Hex(colorDeathAttacker)
)

// hexColorPattern matches the color strings a bundle may carry: "#rrggbb" with
// the hash optional, and the three, four and eight digit forms ui.Hex takes.
var hexColorPattern = regexp.MustCompile(`^#?(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// parseColor parses a replay color, falling back to fallback for an empty or
// malformed value. Bundle colors are external data, so this never calls
// ui.Hex's panicking form on them.
func parseColor(value string, fallback ui.Color) ui.Color {
	s := strings.TrimSpace(value)
	if !hexColorPattern.MatchString(s) {
		return fallback
	}
	if !strings.HasPrefix(s, "#") {
		s = "#" + s
	}
	return ui.Hex(s)
}

// teamColor is a team's main hue: the icon ring and the HUD name tint.
func teamColor(team string) ui.Color {
	if team == teamAttacker {
		return attackerColor
	}
	return defenderColor
}

// teamRingColor is the brighter hue a team's ring and kill-feed border use.
func teamRingColor(team string) ui.Color {
	if team == teamAttacker {
		return attackerRingColor
	}
	return defenderRingColor
}

// teamDeathColor is a team's death-marker hue.
func teamDeathColor(team string) ui.Color {
	if team == teamAttacker {
		return attackerDeathColor
	}
	return defenderDeathColor
}

// drawMapFrame paints the minimap square and everything the frame state puts
// on it: ground volumes, doors, abilities (each with its icon badge), the vision
// cones and movement trails and shot tracers (layers.go), the spike, the round's
// death crosses and the player icons with their hp/shield/overheal arcs, then
// the tactical drawings, the hovered entity's tooltip and the metric scale bar.
//
// It is drawn from a Draw callback rather than the view: the state it reads is
// prepared once per view pass, and MyGo may call the callback more than once a
// frame, which costs only paint.
func (a *App) drawMapFrame(p *replaySession, pt *ui.Painter, r ui.Rect) {
	if r.W <= 1 || r.H <= 1 {
		return
	}
	p.mapBounds = r
	pt.Clip(r, 0, func() {
		// MAP-1: the WebView's static backdrop is the radial slate wash, not a flat
		// fill; the faint ring around the map square sits on it.
		drawMapBackdrop(pt, r)
		vp := newMapViewportZoom(r, p.zoom, p.panX, p.panY)

		strokeCircle(pt, float32(vp.centerX), float32(vp.centerY), float32(vp.size*0.51), 1.25, ui.Hex(colorSlate).Alpha(0.14))

		switch {
		case p.mapAsset == nil:
			pt.Text(r.X+16, r.Y+16, "マップ情報が見つかりません", 12, ui.Hex(colorTextMuted))
		case p.bitmap != nil:
			pt.Transform(ui.Rotation(float32(p.rotation)), float32(vp.centerX), float32(vp.centerY), func() {
				pt.Image(p.bitmap, vp.rect(), ui.FillBox)
			})
			if p.stratBoard != nil {
				switch p.stratBoard.MapTheme {
				case "dim":
					pt.Fill(vp.rect(), ui.Hex(colorBGDeep).Alpha(0.32), 0)
				case "dark":
					pt.Fill(vp.rect(), ui.Hex(colorBGDeep).Alpha(0.55), 0)
				}
			}
		default:
			pt.Fill(vp.rect(), ui.Hex(colorBGCard), 8)
			pt.Text(float32(vp.centerX)-84, float32(vp.centerY)-6, "マップ画像が見つかりません", 12, ui.Hex(colorTextMuted))
		}

		drawCalloutSites(p, pt, vp)
		if p.mapAsset != nil && p.visual != nil {
			// The ability badges' art is decoded once per ability and cached
			// (abilityart.go), on the UI thread: the painters below only look the
			// bitmaps up.
			if p.showAbilities() {
				a.ensureAbilityArt(p)
			}
			drawGroundVolumes(p, pt, vp)
			drawDoors(p, pt, vp)
			drawAbilities(p, pt, vp)
			// The WebView renderer's §5–§7 layers sit above the abilities and under
			// the spike, the death marks and the player icons: cones, then trails,
			// then tracers, as renderer.ts draws them.
			drawVisionCones(p, pt, vp)
			drawMovementTrails(p, pt, vp)
			drawShotTracers(p, pt, vp)
			drawSpikeMarker(p, pt, vp)
			drawDeathMarks(p, pt, vp)
			// The portraits the map paints are decoded here, on the UI thread,
			// before drawPlayerIcons looks them up: the HUD rows used to be the
			// only thing that filled this cache, so with the HUD collapsed the
			// map drew initials until a row was built.
			a.ensureAgentIcons(p)
			drawPlayerIcons(p, pt, vp)
			a.drawHoverTooltip(p, pt, vp)
			if !p.hasPoses() {
				pt.Text(r.X+14, r.Y+r.H-18, "移動データなし（このリプレイには movement がありません）", 10, ui.Hex(colorTextMuted).Alpha(0.8))
			}
		}
		// The tactical drawings sit above the icons so a stroke is never hidden
		// under a player. They are drawn even when the frame has no players, since
		// a coach may draw on a map whose movement is missing.
		a.drawStratTokens(p, pt, vp)
		drawTacticalLayer(p, pt, vp)
		// The dynamic metric scale bar is the last map-furniture layer, at the
		// canvas's bottom-right corner, as renderer.ts's 13th layer.
		if p.mapAsset != nil {
			drawScaleBar(p, pt, vp, r)
			drawMapLegend(p, pt, r)
		}
	})
}

// motionPhase returns an animation's phase as the desktop allows it to move;
// when the desktop asks for less motion (ui.Preferences.ReduceMotion) the phase
// holds at a mid-point instead, so the canvas's pulses keep their shape and a
// repaint does not animate them (A11Y-4, index.css's reduced-motion rule).
func motionPhase(pt *ui.Painter, phase float64) float64 {
	if pt.Preferences().ReduceMotion {
		return 0.5
	}
	return phase
}

// drawMapBackdrop paints the map canvas's static backdrop (MAP-1), as
// renderer.ts's drawStaticBackdrop paints it: a radial wash from the slate
// colorMapWash at the canvas's centre to the app background at
// max(width, height) × 0.7 from it, with the blend starting at 8 % of the
// canvas's width rather than at the centre. It is one radial gradient op, so
// the layer costs a GPU fill rather than a per-pixel loop, and the ring that
// follows it in drawMapFrame is the WebView's faint 0.51 × map-square ring.
func drawMapBackdrop(pt *ui.Painter, r ui.Rect) {
	if r.W <= 1 || r.H <= 1 {
		return
	}
	width, height := float64(r.W), float64(r.H)
	radius := math.Max(width, height) * 0.7
	if radius <= 0 || !finite(radius) {
		return
	}
	// The inner stop holds the solid centre out to the WebView's 8 % start,
	// so the wash does not begin brightening until the same place it does
	// there.
	inner := float32(math.Min(0.95, width*0.08/radius))
	pt.FillRadialGradient(r, ui.RadialGradient{
		Stops: []ui.GradientStop{
			{Color: ui.Hex(colorMapWash), At: 0},
			{Color: ui.Hex(colorMapWash), At: inner},
			{Color: ui.Hex(colorBGDeep), At: 1},
		},
		Radius: float32(radius),
	}, 0)
}

// Layer visibility helpers: the map painters read these so the 設定 dialog's
// toggles, and the same layers in an export snapshot, hide exactly what they
// name. The zero-value renderDisplay shows every layer, so a session built by a
// test (which never applies the app's settings) still draws its whole scene.

// showCallouts reports whether the map's callouts (region names and the A/B/C
// site letters) are drawn.
func (p *replaySession) showCallouts() bool { return !p.display.hideCallouts }

// showAbilities reports whether the abilities, ground volumes and doors are
// drawn.
func (p *replaySession) showAbilities() bool { return !p.display.hideAbilities }

// showHPBars reports whether the icons' hp/shield/overheal bars are drawn.
func (p *replaySession) showHPBars() bool { return !p.display.hideHPBars }

// showVision reports whether the players' vision cones are drawn.
func (p *replaySession) showVision() bool { return !p.display.hideVision }

// showRuler reports whether the round's ruler marks are drawn. The 定規 layer is
// display only: a hidden measurement keeps its data and its undo step, and the
// hit test skips it (drawing.go), so it cannot be selected while it is out of
// sight.
func (p *replaySession) showRuler() bool { return !p.display.hideRuler }

// showTracers reports whether the shot tracers are drawn.
func (p *replaySession) showTracers() bool { return !p.display.hideTracers }

// showTrails reports whether the movement trails are drawn.
func (p *replaySession) showTrails() bool { return !p.display.hideTrails }

// abilityScale is the drawn ability geometry's multiplier: the 設定 dialog's
// アビリティアイコン size, or 1 when no setting was applied.
func (p *replaySession) abilityScale() float64 {
	if p.display.abilityScale <= 0 || !finite(p.display.abilityScale) {
		return 1
	}
	return p.display.abilityScale
}

// drawCalloutSites paints the map's callouts when コールアウト表示 is on, as the
// WebView renderer's drawStaticBackdrop does: every callout's region name in
// small muted text (a dark copy offset by a pixel underneath, so it reads on
// any map), then the A/B/C site letters larger and gold at their sites. The
// letters come from the callout named "Site" when the map has one, else from
// the centroid of the site's callouts (MAP-4). Labels that would overlap
// another one are skipped, and a very small map square draws no region names,
// so the map stays readable.
func drawCalloutSites(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showCallouts() || p.mapAsset == nil {
		return
	}
	if vp.size >= 320 {
		drawCalloutRegionNames(p, pt, vp)
	}
	size := float32(math.Max(16, math.Min(26, vp.size*0.03)))
	for _, site := range calloutSites(p, vp) {
		if !inMap(vp, site.x, site.y) {
			continue
		}
		x, y := float32(site.x), float32(site.y)
		// The WebView strokes the glyphs in rgba(9, 14, 20, 0.65) before it
		// fills them gold; the painter's Text has no stroke, so four dark
		// copies offset by a pixel give the letter the same outline.
		outline := ui.Hex(colorAbilityBadge).Alpha(0.65)
		for _, offset := range [4][2]float32{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			pt.Text(x-size*0.32+offset[0], y-size*0.6+offset[1], site.letter, size, outline)
		}
		pt.Text(x-size*0.32, y-size*0.6, site.letter, size, ui.Hex(colorGold).Alpha(0.58))
	}
}

// calloutSite is one A/B/C site letter and the canvas point it is painted at.
type calloutSite struct {
	letter string
	x, y   float64
}

// calloutSites derives the A/B/C site letters from the map's callouts, as
// renderer.ts's drawStaticBackdrop does (MAP-4): every callout whose
// SuperRegionName is A, B or C joins that site's bucket, and the letter is
// drawn at the bucket's callout named "Site" when it has one, else at the
// centroid of the bucket's callout positions. A map whose manifest carries no
// callout named "Site" therefore still gets its site letters, and a manifest
// with no A/B/C callouts gets none. The projection is the view's, so the
// letters follow the zoom, pan and rotation.
func calloutSites(p *replaySession, vp mapViewport) []calloutSite {
	if p.mapAsset == nil {
		return nil
	}
	type siteBucket struct {
		sumX, sumY   float64
		count        int
		siteX, siteY float64
		site         bool
	}
	var buckets [3]siteBucket
	for i := range p.mapAsset.Callouts {
		callout := &p.mapAsset.Callouts[i]
		var index int
		switch strings.ToUpper(strings.TrimSpace(callout.SuperRegionName)) {
		case "A":
			index = 0
		case "B":
			index = 1
		case "C":
			index = 2
		default:
			continue
		}
		if !finite(callout.X) || !finite(callout.Y) {
			continue
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, callout.X, callout.Y)
		if !finite(x) || !finite(y) {
			continue
		}
		bucket := &buckets[index]
		bucket.sumX += x
		bucket.sumY += y
		bucket.count++
		if strings.EqualFold(strings.TrimSpace(callout.RegionName), "Site") {
			bucket.siteX, bucket.siteY, bucket.site = x, y, true
		}
	}
	letters := [3]string{"A", "B", "C"}
	sites := make([]calloutSite, 0, 3)
	for i := range buckets {
		bucket := &buckets[i]
		if bucket.count == 0 {
			continue
		}
		x, y := bucket.sumX/float64(bucket.count), bucket.sumY/float64(bucket.count)
		if bucket.site {
			// The WebView prefers a callout named "Site" over the centroid.
			x, y = bucket.siteX, bucket.siteY
		}
		sites = append(sites, calloutSite{letter: letters[i], x: x, y: y})
	}
	return sites
}

// drawCalloutRegionNames paints each callout's region name (Main, Lobby, Tree,
// ...) at its callout position, as the WebView renderer does: at most 12 px, in
// a muted grey over a dark shadow, skipping labels that would overlap one
// already drawn and callouts that place outside the drawn map square.
func drawCalloutRegionNames(p *replaySession, pt *ui.Painter, vp mapViewport) {
	// 280 keeps region names on the map at the smallest split view where the
	// canvas is still readable (about 320 px), instead of dropping to zero
	// labels exactly when the smaller window needs them most.
	if vp.size < 280 {
		return
	}
	size := float32(math.Max(10, math.Min(13, vp.size*0.016)))
	drawn := make([]ui.Rect, 0, len(p.mapAsset.Callouts))
	for i := range p.mapAsset.Callouts {
		callout := &p.mapAsset.Callouts[i]
		name := strings.TrimSpace(callout.RegionName)
		if name == "" || !finite(callout.X) || !finite(callout.Y) {
			continue
		}
		if strings.EqualFold(name, "Site") {
			switch strings.ToUpper(strings.TrimSpace(callout.SuperRegionName)) {
			case "A", "B", "C":
				continue
			}
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, callout.X, callout.Y)
		if !inMap(vp, x, y) {
			continue
		}
		width := labelWidth(name, size)
		box := ui.Rect{
			X: float32(x) - width/2,
			Y: float32(y) - size/2,
			W: width,
			H: size * 1.2,
		}
		if overlapsAny(box, drawn) {
			continue
		}
		drawn = append(drawn, box)
		// A small dark plate keeps the name readable over walls, fog and the
		// light site fills instead of relying on a dim grey on grey.
		pt.Fill(ui.Rect{X: box.X - 4, Y: box.Y - 1, W: box.W + 8, H: box.H + 2},
			ui.Hex(colorBGDeep).Alpha(0.66), 3)
		pt.Text(box.X+1, box.Y+1, name, size, ui.Hex(colorBGDeep).Alpha(0.92))
		pt.Text(box.X, box.Y, name, size, ui.Hex("#edf2f7").Alpha(0.88))
	}
}

// overlapsAny reports whether box overlaps any of the boxes already drawn.
func overlapsAny(box ui.Rect, drawn []ui.Rect) bool {
	for _, other := range drawn {
		if box.X < other.X+other.W && other.X < box.X+box.W &&
			box.Y < other.Y+other.H && other.Y < box.Y+box.H {
			return true
		}
	}
	return false
}

// drawGroundVolumes paints the round's ground volumes (molly, slow field, ...)
// as translucent world polygons, as the WebView renderer does: a 27% fill and
// an 80% outline in the ability's own color, and the ability's icon badge at
// the centroid of the volume's polygons (MAP-5). It takes a *replaySession
// rather than the App so the offscreen export renderer can reuse it.
func drawGroundVolumes(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showAbilities() {
		return
	}
	badgeR := float32(p.abilityBadgeRadius(vp))
	for i := range p.visual.volumes {
		gv := &p.visual.volumes[i]
		col := parseColor(gv.color, ui.Hex(colorAccent))
		for _, poly := range gv.polygons {
			path := worldPolygonPath(p, vp, poly)
			if path == nil {
				continue
			}
			pt.FillPath(path, col.Alpha(0.27))
			pt.StrokePath(path, 1.5, col.Alpha(0.8))
		}
		cx, cy, ok := p.volumeBadgeAnchor(vp, gv)
		if !ok || gv.iconKey == "" {
			continue
		}
		drawAbilityBadge(pt, float32(cx), float32(cy),
			badgeR*0.95, abilityIconFrom(p.abilityIcons, gv.iconKey),
			col, abilityBadgeRing(gv.team, col), false)
	}
}

// volumeBadgeAnchor is the centroid of a ground volume's polygons in canvas
// pixels, where renderer.ts draws its icon badge: the average of every drawn
// polygon point.
func (p *replaySession) volumeBadgeAnchor(vp mapViewport, gv *volumeVisual) (cx, cy float64, ok bool) {
	var sx, sy float64
	points := 0
	for _, poly := range gv.polygons {
		for _, world := range poly {
			x, y := vp.worldToCanvas(p.mapAsset, p.rotation, world[0], world[1])
			if !finite(x) || !finite(y) {
				continue
			}
			sx += x
			sy += y
			points++
		}
	}
	if points == 0 {
		return 0, 0, false
	}
	return sx / float64(points), sy / float64(points), true
}

// drawDoors paints the map's doors and their switches, as renderer.ts's
// drawMapDoors does: the three door kinds (sliding shutter, rotating panel,
// breakable panel) in their open, destroyed, moving and closed states, the HP
// bar of a damaged closed door (MAP-6), the gold hover highlight, and every
// switch's button, press pulses, cooldown arc, LED and the brief press
// attribution pill (MAP-7). The palette is the WebView's: the slate jambs, the
// yellow hover, the moving blue and the amber/red damage fills.
func drawDoors(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showAbilities() || len(p.visual.doors) == 0 {
		return
	}
	barW := float32(math.Max(4.4, math.Min(7.5, vp.size*0.0068)))
	swR := float32(math.Max(4.5, math.Min(7.2, vp.size*0.0055*(0.75+0.25*p.abilityScale()))))
	for i := range p.visual.doors {
		door := &p.visual.doors[i]
		ax, ay := vp.worldToCanvas(p.mapAsset, p.rotation, door.x1, door.y1)
		bx, by := vp.worldToCanvas(p.mapAsset, p.rotation, door.x2, door.y2)
		if !finite(ax) || !finite(ay) || !finite(bx) || !finite(by) {
			continue
		}
		g := newDoorGeometry(float32(ax), float32(ay), float32(bx), float32(by), barW)
		if g.length < 2 {
			continue
		}
		hovered := p.hoverDoorID != "" && p.hoverDoorID == door.id
		switch door.kind {
		case replay.DoorKindShutter:
			g.paintShutter(pt, door, hovered)
		case replay.DoorKindRotating:
			g.paintRotating(pt, door, hovered)
		default:
			g.paintBreakable(pt, door, hovered)
		}
		drawDoorSwitches(p, pt, vp, door, g, swR, hovered)
	}
}

// doorGeometry is one door's canvas segment and the unit offsets its painters
// need: the direction (ux, uy), the normal (nx, ny), the midpoint and the bar
// width.
type doorGeometry struct {
	x1, y1, x2, y2 float32
	dx, dy, length float32
	ux, uy, nx, ny float32
	mx, my         float32
	barW           float32
}

// newDoorGeometry builds a door's canvas geometry from its two jambs.
func newDoorGeometry(x1, y1, x2, y2, barW float32) doorGeometry {
	dx, dy := x2-x1, y2-y1
	length := float32(math.Hypot(float64(dx), float64(dy)))
	g := doorGeometry{
		x1: x1, y1: y1, x2: x2, y2: y2,
		dx: dx, dy: dy, length: length, barW: barW,
		mx: (x1 + x2) / 2, my: (y1 + y2) / 2,
	}
	if length > 0 {
		g.ux, g.uy = dx/length, dy/length
		g.nx, g.ny = -g.uy, g.ux
	}
	return g
}

// dashed strokes the door's full line as the WebView's dashed state line.
func (g doorGeometry) dashed(pt *ui.Painter, width float32, c ui.Color) {
	pt.StrokePath((&ui.Path{}).MoveTo(g.x1, g.y1).LineTo(g.x2, g.y2).Dash(0, 4, 4), width, c)
}

// segment strokes the line between two fractions of the door.
func (g doorGeometry) segment(pt *ui.Painter, t0, t1, width float32, c ui.Color) {
	if t1 <= t0 {
		return
	}
	pt.StrokePath((&ui.Path{}).
		MoveTo(g.x1+g.dx*t0, g.y1+g.dy*t0).
		LineTo(g.x1+g.dx*t1, g.y1+g.dy*t1), width, c)
}

// cross strokes a perpendicular line through a point on the door: the jamb
// caps and the breakable door's seam tick.
func (g doorGeometry) cross(pt *ui.Painter, x, y, half, width float32, c ui.Color) {
	pt.StrokePath((&ui.Path{}).
		MoveTo(x-g.nx*half, y-g.ny*half).
		LineTo(x+g.nx*half, y+g.ny*half), width, c)
}

// jambPath is the two jamb caps as one path.
func (g doorGeometry) jambPath(half float32) *ui.Path {
	return (&ui.Path{}).
		MoveTo(g.x1-g.nx*half, g.y1-g.ny*half).
		LineTo(g.x1+g.nx*half, g.y1+g.ny*half).
		MoveTo(g.x2-g.nx*half, g.y2-g.ny*half).
		LineTo(g.x2+g.nx*half, g.y2+g.ny*half)
}

// destroyedStubs paints the two short stub bars a destroyed door keeps at its
// jambs, as the WebView draws them.
func (g doorGeometry) destroyedStubs(pt *ui.Painter, width float32) {
	stub := g.length * 0.16
	pt.StrokePath((&ui.Path{}).
		MoveTo(g.x1, g.y1).LineTo(g.x1+g.ux*stub, g.y1+g.uy*stub).
		MoveTo(g.x2, g.y2).LineTo(g.x2-g.ux*stub, g.y2-g.uy*stub),
		width, ui.Hex("#64748b"))
}

// paintShutter paints a sliding shutter: jambs, the open/destroyed dashed
// line, the sliding panel with its glowing edge, or the closed bar tinted by
// hp with its HP bar (MAP-6).
func (g doorGeometry) paintShutter(pt *ui.Painter, door *doorVisual, hovered bool) {
	capHalf := g.barW * 0.72
	jambColor := ui.Hex(colorDoorJamb)
	if hovered {
		jambColor = ui.Hex(colorDoorHover)
	}
	pt.StrokePath(g.jambPath(capHalf), 2, jambColor)

	switch door.state {
	case replay.DoorStateOpen:
		c := ui.Hex(colorSlate).Alpha(0.42)
		if hovered {
			c = ui.Hex(colorGold).Alpha(0.8)
		}
		g.dashed(pt, 1.8, c)
	case replay.DoorStateDestroyed:
		c := ui.Hex(colorSpikePlanted).Alpha(0.45)
		if hovered {
			c = ui.Hex(colorGold)
		}
		g.dashed(pt, 1.6, c)
		g.destroyedStubs(pt, float32(math.Max(2.6, float64(g.barW)*0.65)))
	case replay.DoorStateClosing, replay.DoorStateOpening:
		g.dashed(pt, 1.6, ui.Hex(colorSlate).Alpha(0.4))
		frac := float32(door.progress)
		if door.state == replay.DoorStateOpening {
			frac = 1 - frac
		}
		// The dark casing, the sliding panel on top, then the glowing edge.
		g.segment(pt, 0, frac, g.barW+2.6, ui.Hex(colorBGDeep))
		moving := ui.Hex(colorDoorMoving)
		if hovered {
			moving = ui.Hex(colorDoorHover)
		}
		g.segment(pt, 0, frac, g.barW, moving)
		ex, ey := g.x1+g.dx*frac, g.y1+g.dy*frac
		g.cross(pt, ex, ey, g.barW*0.7, 2.4, ui.Hex(colorWarn))
	default:
		// A closed shutter, tinted by how much of its hp is left.
		hpFrac := 1.0
		if door.hasHP && door.maxHp > 0 {
			hpFrac = door.hp / door.maxHp
		}
		fill := ui.Hex(colorBarShield)
		switch {
		case hpFrac <= 0.3:
			fill = ui.Hex(colorDoorBreakFill)
		case hpFrac <= 0.65:
			fill = ui.Hex(colorDoorRotating)
		}
		if hovered {
			fill = ui.Hex(colorDoorHover)
		}
		g.segment(pt, 0, 1, g.barW+2.8, ui.Hex(colorBGDeep))
		g.segment(pt, 0, 1, g.barW, fill)
		g.segment(pt, 0, 1, 1.2, ui.Hex("#ffffff").Alpha(0.45))
		if door.hasHP && door.hp < door.maxHp {
			drawDoorHPBar(pt, float64(g.mx-g.nx*11), float64(g.my-g.ny*11), door.hp, door.maxHp)
		}
	}
}

// paintRotating paints a rotating door: the dashed sweep track, the rotating
// panel with its pivot pin, and the amber sweep arc while it turns.
func (g doorGeometry) paintRotating(pt *ui.Painter, door *doorVisual, hovered bool) {
	halfLen := g.length * 0.5
	baseAng := math.Atan2(float64(g.dy), float64(g.dx))
	isRot := door.state == replay.DoorStateRotating
	rotAng := 0.0
	if isRot {
		rotAng = math.Min(1, door.progress/0.8) * math.Pi
	}
	ang := baseAng + rotAng

	// The subtle circular sweep track.
	track := ui.Hex(colorDoorRotating).Alpha(0.16)
	trackWidth := float32(1.1)
	if isRot || hovered {
		track = ui.Hex(colorGold).Alpha(0.45)
	}
	if isRot {
		trackWidth = 1.5
	}
	strokeCircleDashed(pt, g.mx, g.my, halfLen, trackWidth, track)

	if isRot {
		// The sweep arc of the panel's leading edge.
		arcStart := float32(ang*180/math.Pi - 0.85*180/math.Pi)
		if arc := arcPath(g.mx, g.my, halfLen*0.72, arcStart, float32(0.85*180/math.Pi)); arc != nil {
			pt.StrokePath(arc, 1.6, ui.Hex("#fde047").Alpha(0.75))
		}
	}

	rx := float32(math.Cos(ang)) * halfLen
	ry := float32(math.Sin(ang)) * halfLen
	panel := (&ui.Path{}).MoveTo(g.mx-rx, g.my-ry).LineTo(g.mx+rx, g.my+ry)
	pt.StrokePath(panel, g.barW+2.8, ui.Hex(colorBGDeep))
	panelColor := ui.Hex(colorDoorRotating)
	if isRot || hovered {
		panelColor = ui.Hex(colorDoorHover)
	}
	pt.StrokePath(panel, g.barW, panelColor)
	pt.StrokePath(panel, 1.1, ui.Hex("#ffffff").Alpha(0.35))

	// The centre pivot pin.
	pinR := float32(math.Max(2.6, float64(g.barW)*0.52))
	pin := (&ui.Path{}).Circle(g.mx, g.my, pinR)
	pt.FillPath(pin, ui.Hex("#0f172a"))
	pinRing := ui.Hex(colorDoorHover)
	if isRot {
		pinRing = ui.Hex("#fef08a")
	}
	pt.StrokePath(pin, 1.3, pinRing)
}

// paintBreakable paints a breakable door: jambs, the destroyed dashed line
// with stubs, or the damage-tinted bar with its seam tick and HP bar.
func (g doorGeometry) paintBreakable(pt *ui.Painter, door *doorVisual, hovered bool) {
	capHalf := g.barW * 0.68
	jambColor := ui.Hex(colorDoorJamb)
	if hovered {
		jambColor = ui.Hex(colorDoorHover)
	}
	pt.StrokePath(g.jambPath(capHalf), 1.8, jambColor)

	if door.state == replay.DoorStateDestroyed {
		c := ui.Hex(colorSpikePlanted).Alpha(0.42)
		if hovered {
			c = ui.Hex(colorGold)
		}
		g.dashed(pt, 1.5, c)
		g.destroyedStubs(pt, float32(math.Max(2.4, float64(g.barW)*0.6)))
		return
	}
	hpFrac := 1.0
	if door.hasHP && door.maxHp > 0 {
		hpFrac = door.hp / door.maxHp
	}
	fill := ui.Hex(colorBreakableHigh)
	switch {
	case hpFrac <= 0.3:
		fill = ui.Hex(colorDoorBreakFill)
	case hpFrac <= 0.6:
		fill = ui.Hex(colorBreakableMid)
	}
	if hovered {
		fill = ui.Hex(colorDoorHover)
	}
	g.segment(pt, 0, 1, g.barW+2.6, ui.Hex(colorBGDeep))
	g.segment(pt, 0, 1, g.barW, fill)
	// The centre panel seam tick.
	g.cross(pt, g.mx, g.my, g.barW*0.5, 1.3, ui.Hex(colorAbilityBadge).Alpha(0.65))
	if door.hasHP && door.hp < door.maxHp {
		drawDoorHPBar(pt, float64(g.mx-g.nx*10), float64(g.my-g.ny*10), door.hp, door.maxHp)
	}
}

// drawDoorHPBar paints a damaged door's HP bar beside it (MAP-6), as
// drawDoorHpBar in renderer.ts: a 24×4 dark pill with a slate outline and a
// blue/amber/red fill by remaining health.
func drawDoorHPBar(pt *ui.Painter, x, y, hp, maxHp float64) {
	frac := clamp01(hp / math.Max(1, maxHp))
	const barW, barH = 24, 4
	box := ui.Rect{X: float32(x) - barW/2, Y: float32(y) - barH/2, W: barW, H: barH}
	pt.Fill(box, ui.Hex(colorAbilityBadge).Alpha(0.92), 2)
	pt.Stroke(box, ui.Hex(colorSlate).Alpha(0.45), 2, 0.8)
	if frac <= 0 {
		return
	}
	barColor := ui.Hex(colorBarShield)
	switch {
	case frac <= 0.3:
		barColor = ui.Hex(colorDoorBreakFill)
	case frac <= 0.6:
		barColor = ui.Hex(colorDoorRotating)
	}
	fillW := float32(math.Max(2, (barW-1.6)*frac))
	pt.Fill(ui.Rect{X: box.X + 0.8, Y: box.Y + 0.8, W: fillW, H: barH - 1.6}, barColor, 1.2)
}

// drawDoorSwitches paints a door's interactive switches (MAP-7): the button
// disc with its LED, the press pulse rings, the rotating door's cooldown arc
// and, for 2.8 s after a press, the "name 開放/閉鎖/回転" attribution pill.
func drawDoorSwitches(p *replaySession, pt *ui.Painter, vp mapViewport, door *doorVisual,
	g doorGeometry, swR float32, hovered bool) {
	if len(door.switches) == 0 {
		return
	}
	pressColor := switchPressColor(door)
	for j := range door.switches {
		sw := &door.switches[j]
		sx, sy := vp.worldToCanvas(p.mapAsset, p.rotation, sw.x, sw.y)
		if !finite(sx) || !finite(sy) {
			continue
		}
		cx, cy := float32(sx), float32(sy)
		// A press is named by its switch id; a door whose bundle does not say
		// which switch was hit shows no press state.
		pressed := door.hasPress && door.press.switchID != "" && door.press.switchID == sw.id &&
			door.press.ageMs <= 3500
		if pressed {
			wave1 := motionPhase(pt, math.Mod(door.press.ageMs, 1100)/1100)
			pulseMax := math.Max(14, vp.size*0.022)
			pulseAlpha := math.Max(0.15, 0.9*(1-wave1))
			pt.StrokePath((&ui.Path{}).Circle(cx, cy, float32(float64(swR)+wave1*pulseMax)),
				2.2, pressColor.Alpha(float32(pulseAlpha)))
			if door.press.ageMs < 900 {
				w0 := motionPhase(pt, door.press.ageMs/900)
				pt.StrokePath((&ui.Path{}).Circle(cx, cy, float32(float64(swR)+w0*pulseMax*1.25)),
					1.6, ui.Hex("#ffffff").Alpha(float32(0.75*(1-w0))))
			}
		}
		disc := (&ui.Path{}).Circle(cx, cy, swR)
		pt.FillPath(disc, ui.Hex(colorAbilityBadge).Alpha(0.94))
		ringColor := ui.Hex(colorDoorJamb).Alpha(0.78)
		ringWidth := float32(1.3)
		if pressed {
			ringColor, ringWidth = pressColor, 2.0
		} else if hovered {
			ringColor, ringWidth = ui.Hex(colorDoorHover), 2.0
		}
		pt.StrokePath(disc, ringWidth, ringColor)

		// A rotating door's switch shows its remaining cooldown as an arc.
		if door.kind == replay.DoorKindRotating && door.switchOnCooldown &&
			door.hasCooldown && door.hasPress {
			duration := math.Max(1, door.press.durationMs)
			remFrac := clampFloat(door.cooldownRemainingSec*1000/duration, 0, 1)
			if remFrac > 0 {
				if arc := arcPath(cx, cy, swR+2.2, -90, float32(remFrac*360)); arc != nil {
					pt.StrokePath(arc, 1.6, ui.Hex(colorDoorRotating))
				}
			}
		}

		// The LED in the button's middle.
		led := ui.Hex(colorSwitchLED)
		switch {
		case pressed:
			led = pressColor
		case door.kind == replay.DoorKindShutter &&
			(door.state == replay.DoorStateClosed || door.state == replay.DoorStateDestroyed):
			led = ui.Hex("#64748b")
		case door.switchOnCooldown:
			led = ui.Hex(colorDoorRotating)
		}
		pt.FillPath((&ui.Path{}).Circle(cx, cy, float32(math.Max(2, float64(swR)*0.44))), led)

		// The brief press attribution pill, 2.8 s after the press.
		if !pressed || door.press.ageMs > 2800 {
			continue
		}
		label := doorPressPillText(&door.press)
		// The pill sits just outside the switch, away from the door's middle.
		px, py := float64(cx), float64(cy)-14
		offX, offY := float64(cx-g.mx), float64(cy-g.my)
		if offLen := math.Hypot(offX, offY); offLen > 4 {
			px = float64(cx) + offX/offLen*18
			py = float64(cy) + offY/offLen*14
		}
		const pillSize, pillH = float32(9.5), float32(15)
		pillW := labelWidth(label, pillSize) + 10
		box := ui.Rect{X: float32(px) - pillW/2, Y: float32(py) - pillH/2, W: pillW, H: pillH}
		pt.Fill(box, ui.Hex(colorAbilityBadge).Alpha(0.92), 4)
		pt.Stroke(box, pressColor, 4, 1.1)
		pt.Text(box.X+5, box.Y+(pillH-pillSize)/2+1, label, pillSize, ui.Hex(colorTooltipTitle))
	}
}

// doorPressPillText is a switch press's pill text: the actor's name and the
// action verb, or just the verb when the bundle names no actor.
func doorPressPillText(press *doorPressVisual) string {
	verb := "回転"
	switch press.action {
	case "close":
		verb = "閉鎖"
	case "open":
		verb = "開放"
	}
	if press.actorLabel != "" {
		return press.actorLabel + " " + verb
	}
	return verb
}

// switchPressColor is a press's colour: the acting team's hue, or the warning
// gold for a press the bundle does not attribute.
func switchPressColor(door *doorVisual) ui.Color {
	if door != nil && door.hasPress {
		switch door.press.team {
		case teamDefender:
			return ui.Hex(colorDefender)
		case teamAttacker:
			return ui.Hex(colorAttacker)
		}
	}
	return ui.Hex(colorGold)
}

// drawAbilities paints the round's live abilities as simple shapes: walls and
// polylines through their points, waves and oriented rectangles from their
// yaw, and circles from their radius for everything else, each with its
// remaining lifetime when the ability is a placed circle. Every shape carries
// its icon badge above it (MAP-18), and the ability the pointer hovers is
// highlighted gold (MAP-19), as renderer.ts draws them.
func drawAbilities(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showAbilities() {
		return
	}
	scale := p.abilityScale()
	badgeR := float32(p.abilityBadgeRadius(vp))
	for i := range p.visual.abilities {
		ab := &p.visual.abilities[i]
		col := parseColor(ab.color, teamColor(ab.team))
		ring := abilityBadgeRing(ab.team, col)
		hovered := p.hoverAbilityID != "" && p.hoverAbilityID == ab.id
		// The WebView emphasizes an ability its owner focused as well as the
		// hovered one (renderer.ts's isOwnerFocused), which the point utility's
		// cone and the remaining-life read-outs follow.
		emphasized := hovered || (ab.ownerSlot >= 0 && ab.ownerSlot == p.focusedSlot)
		highlight := ring
		if hovered {
			highlight = ui.Hex(colorGold)
		}
		switch ab.kind {
		case abilityKindWall:
			points := worldPointsToCanvas(p, vp, ab.points)
			if len(points) < 2 {
				continue
			}
			if ab.isViperWall {
				// MAP-8: a Toxic Screen wall runs 75 cm past both endpoints,
				// as renderer.ts extends its first and last segment.
				points = extendPolylineEnds(points, float32(cmToUvRadius(75, p.mapAsset)*vp.size))
			}
			if ab.corridorWidthCm > 0 {
				// A corrider wall (Fast Lane): the wide translucent fill the
				// wall occupies and its two offset edge lines, drawn in the
				// ability's own colour (gold when hovered), as renderer.ts's 4a
				// pass does.
				corr := float32(math.Max(2, cmToUvRadius(ab.corridorWidthCm, p.mapAsset)*vp.size))
				pt.StrokePolyline(points, corr, col.Alpha(0.14))
				edge := col
				if hovered {
					edge = ui.Hex(colorGold)
				}
				edgeW := float32(math.Max(2.5, vp.size*0.0042))
				if left := offsetPolyline(points, corr*0.5); len(left) >= 2 {
					pt.StrokePolyline(left, edgeW, edge.Alpha(0.88))
				}
				if right := offsetPolyline(points, -corr*0.5); len(right) >= 2 {
					pt.StrokePolyline(right, edgeW, edge.Alpha(0.88))
				}
			} else {
				pt.StrokePolyline(points, float32(math.Max(6, vp.size*0.011)), ui.Hex(colorBGDeep).Alpha(0.55))
				pt.StrokePolyline(points, float32(math.Max(3.5, vp.size*0.0065)), highlight.Alpha(0.88))
			}
		case abilityKindPolyline:
			points := worldPointsToCanvas(p, vp, ab.points)
			if len(points) < 2 {
				continue
			}
			pt.StrokePolyline(points, 4, ui.Hex(colorBGDeep).Alpha(0.55))
			path := (&ui.Path{}).MoveTo(points[0][0], points[0][1])
			for _, point := range points[1:] {
				path.LineTo(point[0], point[1])
			}
			pt.StrokePath(path.Dash(0, 5, 4), 2.2, highlight)
			// Endpoint dots, as renderer.ts's 4b pass draws a tripwire's ends.
			for _, end := range [][2]float32{points[0], points[len(points)-1]} {
				dot := (&ui.Path{}).Circle(end[0], end[1], 3.2)
				pt.FillPath(dot, highlight)
				pt.StrokePath(dot, 1, ui.Hex(colorBGDeep))
			}
		case abilityKindWave:
			// MAP-9: the WebView's advancing wave — the trailing wake gradient
			// behind the front, its ripple lines, the crisp casing/team glow/
			// bright front strokes, and the 78 % linger once the wave stopped.
			cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
			if !finite(cx) || !finite(cy) {
				continue
			}
			ang := yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw)
			half := float32(math.Max(8, cmToUvRadius(ab.widthCm*0.5, p.mapAsset)*vp.size))
			wakePx := float32(math.Max(6, cmToUvRadius(ab.wakeCm, p.mapAsset)*vp.size))
			lingering := ab.hasStop && p.visual.tMs >= ab.stopMs
			alphaMul := float32(1)
			if lingering {
				alphaMul = 0.78
			}
			cosA, sinA := float32(math.Cos(ang)), float32(math.Sin(ang))
			local := func(lx, ly float32) (float32, float32) {
				return float32(cx) + lx*cosA - ly*sinA, float32(cy) + lx*sinA + ly*cosA
			}
			// The wake is a rect from -wakePx to the front, filled with the
			// WebView's transparent → 0x26 → 0x58/0x70 gradient along the
			// travel axis (col.Alpha(0) is fully transparent).
			wake := &ui.Path{}
			c0x, c0y := local(-wakePx, -half)
			c1x, c1y := local(0, -half)
			c2x, c2y := local(0, half)
			c3x, c3y := local(-wakePx, half)
			wake.MoveTo(c0x, c0y).LineTo(c1x, c1y).LineTo(c2x, c2y).LineTo(c3x, c3y)
			wake.Close()
			frontAlpha := float32(0x58) / 255
			if hovered {
				frontAlpha = float32(0x70) / 255
			}
			// The gradient runs back to front along the wave's direction; the
			// CSS angle is clockwise from upwards.
			gradAngle := math.Atan2(float64(cosA), -float64(sinA)) * 180 / math.Pi
			pt.FillPathGradient(wake, ui.LinearGradient{
				Angle: float32(gradAngle),
				Stops: []ui.GradientStop{
					{Color: col.Alpha(0), At: 0},
					{Color: col.Alpha(float32(0x26) / 255 * alphaMul), At: 0.55},
					{Color: col.Alpha(frontAlpha * alphaMul), At: 1},
				},
			})
			// Subtle intermediate ripple lines inside a wide ultimate's wake.
			switch ab.waveStyle {
			case "tidal", "nightfall", "seismic":
				for _, frac := range []float32{0.35, 0.7} {
					ax, ay := local(-wakePx*frac, -half*0.94)
					bx, by := local(-wakePx*frac, half*0.94)
					pt.StrokePath((&ui.Path{}).MoveTo(ax, ay).LineTo(bx, by), 1.2,
						col.Alpha(float32(0x44)/255*alphaMul))
				}
			}
			// The front: dark casing, team glow, bright perpendicular line.
			ax, ay := local(0, -half)
			bx, by := local(0, half)
			front := (&ui.Path{}).MoveTo(ax, ay).LineTo(bx, by)
			pt.StrokePath(front, float32(math.Max(5.5, vp.size*0.0085)),
				ui.Hex(colorAbilityBadge).Alpha(0.78*alphaMul))
			glow := ring
			if hovered {
				glow = ui.Hex(colorGold)
			}
			pt.StrokePath(front, float32(math.Max(3.6, vp.size*0.0055)), glow.Alpha(alphaMul))
			frontColor := col
			if hovered {
				frontColor = ui.Hex("#fef9c3")
			} else if ab.team == "" {
				// The TS compares the computed team ring with the ability's
				// colour: they are the same only when no team is set.
				frontColor = ui.Hex("#e0f2fe")
			}
			pt.StrokePath(front, float32(math.Max(1.8, vp.size*0.0028)), frontColor.Alpha(alphaMul))
		case abilityKindRect:
			// MAP-10: oriented rectangles in either the hazard style or the
			// crystal barrier's depth gradient with its centre seam.
			cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
			if !finite(cx) || !finite(cy) {
				continue
			}
			ang := yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw)
			w := float32(math.Max(4, cmToUvRadius(ab.widthCm, p.mapAsset)*vp.size))
			d := float32(math.Max(3, cmToUvRadius(ab.depthCm, p.mapAsset)*vp.size))
			cornerR := float32(math.Min(3.5, math.Min(float64(d)*0.35, float64(w)*0.25)))
			path := orientedRoundRectPath(float32(cx), float32(cy), w, d, cornerR, ang)
			if path == nil {
				continue
			}
			if ab.rectStyle == "hazard" {
				fill := ui.Hex(colorSpikePlanted).Alpha(0.28)
				if hovered {
					fill = ui.Hex(colorGold).Alpha(0.34)
				}
				pt.FillPath(path, fill)
				pt.StrokePath(path, 2.4, ui.Hex(colorAbilityBadge).Alpha(0.72))
				ringColor, ringWidth := ring, float32(1.4)
				if hovered {
					ringColor, ringWidth = ui.Hex(colorGold), 2.0
				}
				pt.StrokePath(path, ringWidth, ringColor)
			} else {
				// The crystal barrier's gradient runs across its depth (the
				// rotated local x axis), at the WebView's sky-blue.
				c0, c1 := ui.Hex("#0ea5e9").Alpha(0.78), ui.Hex("#7dd3fc").Alpha(0.9)
				if hovered {
					c0, c1 = ui.Hex(colorGold).Alpha(0.78), ui.Hex("#fef08a").Alpha(0.9)
				}
				gradAngle := math.Atan2(math.Cos(ang), -math.Sin(ang)) * 180 / math.Pi
				pt.FillPathGradient(path, ui.LinearGradient{
					Angle: float32(gradAngle),
					Stops: []ui.GradientStop{{Color: c0, At: 0}, {Color: c1, At: 0.5}, {Color: c0, At: 1}},
				})
				pt.StrokePath(path, 2.4, ui.Hex(colorAbilityBadge).Alpha(0.85))
				ringColor, ringWidth := ring, float32(1.3)
				if hovered {
					ringColor, ringWidth = ui.Hex(colorGold), 2.0
				}
				pt.StrokePath(path, ringWidth, ringColor)
				// The seam down the block's centre.
				seamX, seamY := float32(math.Cos(ang)), float32(math.Sin(ang))
				pt.StrokePath((&ui.Path{}).
					MoveTo(float32(cx)-seamY*w*0.34, float32(cy)+seamX*w*0.34).
					LineTo(float32(cx)+seamY*w*0.34, float32(cy)-seamX*w*0.34),
					1, ui.Hex("#ffffff").Alpha(0.45))
			}
		default:
			// A shape with a position: the WebView's §4c–§4e passes. The
			// categories keep their own branches ahead of the shape ones, so a
			// projectile or orb whose bundle calls it a circle still gets its
			// own pass (the data's shape field is the producer's choice).
			cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
			if !finite(cx) || !finite(cy) {
				continue
			}
			radius := float32(math.Max(4, cmToUvRadius(ab.radiusCm*scale, p.mapAsset)*vp.size))
			switch {
			case ab.category == replay.CategorySmoke:
				// §4c: the smoke's radius fill, team border and remaining arc.
				circle := (&ui.Path{}).Circle(float32(cx), float32(cy), radius)
				alpha := float32(0.3)
				if hovered {
					alpha = 0.4
				}
				pt.FillPath(circle, col.Alpha(alpha))
				width := float32(1.7)
				if hovered {
					width = 2.4
				}
				pt.StrokePath(circle, width, highlight.Alpha(0.9))
				if ab.remaining > 0.02 {
					// The remaining lifetime as an arc inside the circle's edge.
					if arc := arcPath(float32(cx), float32(cy), radius-3, -90, float32(ab.remaining*360)); arc != nil {
						pt.StrokePath(arc, 1.4, ui.Hex(colorText).Alpha(0.55))
					}
				}
			case ab.category == replay.CategoryOrb:
				// MAP-14: an ult orb is its own emblem, not a circle with a
				// badge — the WebView's orb branch stops there.
				drawUltOrbEmblem(pt, float32(cx), float32(cy),
					orbEmblemRadius(vp.size, scale), hovered)
				continue
			case ab.category == replay.CategoryProjectile:
				// MAP-15: the mid-flight dashed trajectory, the yaw arrowhead
				// while it is still moving, and the badge (or the hideBadge dot).
				p.drawAbilityFlightTrail(pt, vp, ab, hovered)
				if !ab.hideBadge && abilityProjectileFlying(ab, p.visual.tMs) {
					drawAbilityArrowHead(pt, float32(cx), float32(cy),
						yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw), badgeR*0.82, ring)
				}
				p.drawAbilityBadgeAt(pt, vp, ab, badgeR, hovered)
				continue
			case ab.shape == replay.ShapeCircle || ab.shape == replay.ShapePulse:
				if ab.category == replay.CategoryTrap {
					// §4c's trap: a dashed range ring, filled only while
					// emphasized (renderer.ts's trap branch).
					if emphasized {
						fillCircle(pt, float32(cx), float32(cy), radius, col.Alpha(float32(0x14)/255))
					}
					trapColor := col.Alpha(float32(0xcc) / 255)
					if ab.subtleRing && !emphasized {
						trapColor = col.Alpha(float32(0x55) / 255)
					}
					width := float32(1.5)
					if emphasized {
						width = 2.0
					}
					if hovered {
						trapColor = ui.Hex(colorGold)
					}
					strokeCircleDashed(pt, float32(cx), float32(cy), radius, width, trapColor)
				} else if p.drawLOSField(pt, vp, i, ab, col, hovered, radius) {
					// MAP-13: the LOS field drew its wall-clipped polygon, its
					// dashed theoretical circle and, for a pulse, the expanding
					// ring. MAP-17's residual path and its icon badge follow.
					if ab.hasFlight {
						p.drawResidualFlightPath(pt, vp, ab, hovered)
					}
				} else {
					circle := (&ui.Path{}).Circle(float32(cx), float32(cy), radius)
					alpha := float32(0.26)
					if hovered {
						// Hover paints the WebView's brighter 0x38 fill.
						alpha = 0.22
					}
					pt.FillPath(circle, col.Alpha(alpha))
					width := float32(1.7)
					if emphasized {
						width = 2.4
					}
					pt.StrokePath(circle, width, highlight.Alpha(0.9))
					if ab.remaining > 0.02 && ab.remaining < 0.995 {
						// The remaining lifetime as an arc inside the circle's edge.
						if arc := arcPath(float32(cx), float32(cy), radius-3, -90, float32(ab.remaining*360)); arc != nil {
							pt.StrokePath(arc, 1.4, ui.Hex(colorText).Alpha(0.5))
						}
					}
					if ab.hasFlight {
						// MAP-17: the finished projectile's residual path,
						// drawn under the circle and its badge.
						p.drawResidualFlightPath(pt, vp, ab, hovered)
					}
				}
				// MAP-12: the metre read-out under a trap, or under any circle
				// that is hovered or owner-focused.
				if (ab.category == replay.CategoryTrap && !ab.subtleRing) || emphasized {
					if label := formatMapMeters(ab.radiusCm); label != "" {
						labelY := float32(cy + math.Min(float64(radius), vp.size*0.35) + 8)
						labelColor := ui.Hex("#e2e8f0")
						if hovered {
							labelColor = ui.Hex(colorGold)
						}
						textTag(pt, float32(cx), labelY, label, 9, labelColor)
					}
				}
			default:
				// §4e point utilities (drone, spycam, flash entity, turret,
				// trap anchor, ult point): the flight trail, the ability's own
				// vision cone, its yaw arrowhead and the badge (MAP-16).
				if len(ab.tracks) >= 2 || ab.showTrail {
					p.drawAbilityFlightTrail(pt, vp, ab, hovered)
				}
				if p.showVision() && ab.visionRangeCm > 0 {
					p.drawAbilityVisionCone(pt, vp, i, ab, emphasized)
				}
				if abilityShowsYawArrow(ab) {
					drawAbilityArrowHead(pt, float32(cx), float32(cy),
						yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw), badgeR*0.95, ring)
				}
				p.drawAbilityBadgeAt(pt, vp, ab, badgeR, hovered)
				continue
			}
		}
		// The badge sits above its ability's shape and below the player icons,
		// as renderer.ts draws every badge at the end of its ability pass.
		p.drawAbilityBadgeAt(pt, vp, ab, badgeR, hovered)
	}
}

// abilityBadgeRing is an ability badge's ring, as teamStrokeColor in
// renderer.ts picks it: the team's main hue for a team ability, else its own
// colour.
func abilityBadgeRing(team string, col ui.Color) ui.Color {
	switch team {
	case teamDefender, teamAttacker:
		return teamColor(team)
	}
	return col
}

// drawLOSField paints a LOS-occluded ability's wall-clipped field (MAP-13), as
// renderer.ts's `inst.losOccluded && inst.radiusCm >= 400` branch does: the
// closed radial polygon in the ability's colour, the dashed theoretical range
// circle around it, and — for a pulse shape — the expanding ring. The polygon
// is kept in raw UV space (los.go) and rotated here, so the map rotation needs
// no rebuild. It reports whether it drew: an ability without a usable polygon
// falls back to the plain circle pass.
func (p *replaySession) drawLOSField(pt *ui.Painter, vp mapViewport, index int,
	ab *abilityVisual, col ui.Color, hovered bool, radius float32) bool {
	points := p.losFieldPoints(index, ab)
	if len(points) < 3 {
		return false
	}
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
	if !finite(cx) || !finite(cy) {
		return false
	}
	path := &ui.Path{}
	usable := true
	for i := range points {
		uv := rotateUV(points[i], p.rotation)
		x := float32(vp.originX + uv.u*vp.size)
		y := float32(vp.originY + uv.v*vp.size)
		if !finite(float64(x)) || !finite(float64(y)) {
			usable = false
			break
		}
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	if !usable {
		return false
	}
	path.Close()

	// The WebView's colour mixes (renderer.ts :1715-1719): the fill is the
	// ability's colour at 0x14 (subtle) / 0x38 (emphasized) / 0x24, and the
	// stroke at 0x55 / 0xbb — always the ability's own colour, never the team
	// ring.
	subtle := ab.subtleRing && !hovered
	fillAlpha := float32(0x24) / 255
	strokeAlpha := float32(0xbb) / 255
	if subtle {
		fillAlpha, strokeAlpha = float32(0x14)/255, float32(0x55)/255
	}
	if hovered {
		fillAlpha = float32(0x38) / 255
	}
	pt.FillPath(path, col.Alpha(fillAlpha))
	width := float32(1.25)
	if hovered {
		width = 1.8
	}
	pt.StrokePath(path, width, col.Alpha(strokeAlpha))

	// The theoretical range is still drawn, dashed, at the full radius.
	dashAlpha := float32(0x77) / 255
	if subtle {
		dashAlpha = float32(0x38) / 255
	}
	strokeCircleDashed(pt, float32(cx), float32(cy), radius, 1.1, col.Alpha(dashAlpha))

	if ab.shape == replay.ShapePulse {
		// The pulse field's expanding ring: one sweep per 1400 ms from the
		// ability's spawn, as renderer.ts's :1730-1737 does. With reduced
		// motion the ring holds mid-sweep instead of animating (A11Y-4).
		elapsed := math.Max(0, float64(p.visual.tMs-ab.spawnMs))
		waveFrac := motionPhase(pt, math.Mod(elapsed, losPulsePeriodMs)/losPulsePeriodMs)
		waveR := float32(math.Max(4, float64(radius)*waveFrac))
		strokeCircle(pt, float32(cx), float32(cy), waveR, 2, col.Alpha(float32(0xaa)/255))
	}
	// Hovering a ranged field shows its metre read-out under the ring, as
	// renderer.ts's emphasized-circle label does.
	if hovered {
		if label := formatMapMeters(ab.radiusCm); label != "" {
			labelY := float32(cy + math.Min(float64(radius), vp.size*0.35) + 8)
			textTag(pt, float32(cx), labelY, label, 9, ui.Hex(colorGold))
		}
	}
	return true
}

// orbEmblemRadius is the ult orb emblem's radius, as renderer.ts's orb branch
// computes it: an 8–14 px base scaled by the 設定 ability size and clamped to
// 6.5–22 px.
func orbEmblemRadius(mapSize, scale float64) float32 {
	base := math.Max(8, math.Min(14, mapSize*0.0125))
	if !finite(scale) || scale <= 0 {
		scale = 1
	}
	return float32(math.Max(6.5, math.Min(22, base*scale)))
}

// drawUltOrbEmblem paints an ult orb as drawUltOrbIcon in renderer.ts does
// (MAP-14): a dark disc with a light ring (gold when hovered), a tinted inner
// core and a crisp four-point star.
func drawUltOrbEmblem(pt *ui.Painter, cx, cy, radius float32, hovered bool) {
	if radius < 2 || !finite(float64(cx)) || !finite(float64(cy)) {
		return
	}
	ring := ui.Hex("#e2e8f0")
	ringWidth := float32(1.5)
	core := ui.Hex(colorSlate).Alpha(0.25)
	star := ui.Hex(colorBarHP)
	if hovered {
		ring = ui.Hex(colorGold)
		ringWidth = 2.2
		core = ui.Hex(colorGold).Alpha(0.25)
		star = ui.Hex("#fef08a")
	}
	disc := (&ui.Path{}).Circle(cx, cy, radius)
	pt.FillPath(disc, ui.Hex("#0b1118").Alpha(0.9))
	pt.StrokePath(disc, ringWidth, ring)
	fillCircle(pt, cx, cy, radius*0.68, core)

	// The 4-point star: 8 alternating vertices, 0.56r and 0.2r, from -90°.
	emblem := &ui.Path{}
	for i := 0; i < 8; i++ {
		angle := float64(i)*math.Pi/4 - math.Pi/2
		r := radius * 0.56
		if i%2 == 1 {
			r = radius * 0.2
		}
		x := cx + float32(math.Cos(angle))*r
		y := cy + float32(math.Sin(angle))*r
		if i == 0 {
			emblem.MoveTo(x, y)
		} else {
			emblem.LineTo(x, y)
		}
	}
	emblem.Close()
	pt.FillPath(emblem, star)
}

// extendPolylineEnds runs a polyline's first and last segment outward by ext
// pixels, as renderer.ts's Toxic Screen wall extension does: each end moves
// away from its neighbour along the segment's direction.
func extendPolylineEnds(points [][2]float32, ext float32) [][2]float32 {
	if len(points) < 2 || ext <= 0 {
		return points
	}
	out := make([][2]float32, len(points))
	copy(out, points)
	first, second := out[0], out[1]
	if d := float32(math.Hypot(float64(second[0]-first[0]), float64(second[1]-first[1]))); d > 0.5 {
		out[0] = [2]float32{first[0] - (second[0]-first[0])/d*ext,
			first[1] - (second[1]-first[1])/d*ext}
	}
	last, prev := out[len(out)-1], out[len(out)-2]
	if d := float32(math.Hypot(float64(last[0]-prev[0]), float64(last[1]-prev[1]))); d > 0.5 {
		out[len(out)-1] = [2]float32{last[0] + (last[0]-prev[0])/d*ext,
			last[1] + (last[1]-prev[1])/d*ext}
	}
	return out
}

// offsetPolyline shifts every vertex of a polyline by offset pixels along the
// normal of its neighbours, as drawOffsetPolyline in renderer.ts does; the
// first and last vertices use their single adjacent segment. It returns nil
// when the line has fewer than two points.
func offsetPolyline(points [][2]float32, offset float32) [][2]float32 {
	if len(points) < 2 {
		return nil
	}
	out := make([][2]float32, len(points))
	for i := range points {
		prev := points[max(0, i-1)]
		next := points[min(len(points)-1, i+1)]
		dx := next[0] - prev[0]
		dy := next[1] - prev[1]
		length := float32(math.Hypot(float64(dx), float64(dy)))
		if length < 1e-6 {
			out[i] = points[i]
			continue
		}
		out[i] = [2]float32{points[i][0] - dy/length*offset,
			points[i][1] + dx/length*offset}
	}
	return out
}

// formatMapMeters formats an ability radius as the map's metre label
// ("12m", "4.5m"), as formatMeters in renderer.ts does. Unlike the tooltip's
// formatRadiusMeters it never suppresses a small radius.
func formatMapMeters(cm float64) string {
	if !finite(cm) || cm <= 0 {
		return ""
	}
	m := cm / 100
	if m == math.Trunc(m) {
		return strconv.Itoa(int(math.Round(m))) + "m"
	}
	return strconv.FormatFloat(m, 'f', 1, 64) + "m"
}

// drawAbilityBadgeAt paints an ability's icon badge at its shape's anchor: the
// mid wall point, a polyline's endpoint midpoint, a wave's front offset or the
// ability's own position. Radius is the map's badge radius times the shape's
// factor, and a hovered badge gets the gold highlight ring.
func (p *replaySession) drawAbilityBadgeAt(pt *ui.Painter, vp mapViewport, ab *abilityVisual, badgeR float32, hovered bool) {
	if abilityBadgeHidden(ab) {
		if ab.category == replay.CategoryProjectile {
			p.drawRunBadgeDot(pt, vp, ab, hovered)
		}
		return
	}
	cx, cy, factor, ok := p.abilityBadgeAnchor(vp, ab)
	if !ok {
		return
	}
	col := parseColor(ab.color, teamColor(ab.team))
	drawAbilityBadge(pt, cx, cy, badgeR*factor,
		abilityIconFrom(p.abilityIcons, ab.iconKey), col,
		abilityBadgeRing(ab.team, col), hovered)
}

// drawRunBadgeDot paints the small dot a hideBadge projectile draws instead of
// an icon badge: its own colour with a dark ring (gold when hovered).
func (p *replaySession) drawRunBadgeDot(pt *ui.Painter, vp mapViewport, ab *abilityVisual, hovered bool) {
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
	if !finite(cx) || !finite(cy) {
		return
	}
	col := parseColor(ab.color, teamColor(ab.team))
	radius := float32(4)
	fillCircle(pt, float32(cx), float32(cy), radius, col)
	ring := ui.Hex("#0f172a")
	width := float32(1.3)
	if hovered {
		ring, width = ui.Hex(colorGold), 2
	}
	strokeCircle(pt, float32(cx), float32(cy), radius, width, ring)
}

// abilityBadgeHidden reports whether the bundle's meta.hideBadge hint suppresses
// the icon badge for this ability: renderer.ts honours it for walls, waves,
// rectangles and projectiles only (smokes, traps, circles, polylines and point
// utilities keep their badge).
func abilityBadgeHidden(ab *abilityVisual) bool {
	if !ab.hideBadge {
		return false
	}
	switch ab.kind {
	case abilityKindWall, abilityKindWave, abilityKindRect:
		return true
	}
	return ab.category == replay.CategoryProjectile
}

// abilityBadgeAnchor is where an ability's badge sits and its radius factor, as
// renderer.ts places it: a wall's middle point, a polyline's endpoint midpoint,
// a wave's front offset backwards along its direction, and every other shape's
// position.
func (p *replaySession) abilityBadgeAnchor(vp mapViewport, ab *abilityVisual) (cx, cy float32, factor float32, ok bool) {
	switch ab.kind {
	case abilityKindWall:
		points := worldPointsToCanvas(p, vp, ab.points)
		if len(points) == 0 {
			return 0, 0, 0, false
		}
		mid := points[len(points)/2]
		return mid[0], mid[1], 0.95, true
	case abilityKindPolyline:
		points := worldPointsToCanvas(p, vp, ab.points)
		if len(points) < 2 {
			return 0, 0, 0, false
		}
		first, last := points[0], points[len(points)-1]
		return (first[0] + last[0]) / 2, (first[1] + last[1]) / 2, 0.92, true
	case abilityKindWave:
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
		if !finite(x) || !finite(y) {
			return 0, 0, 0, false
		}
		ang := yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw)
		wakePx := math.Max(6, cmToUvRadius(ab.wakeCm, p.mapAsset)*vp.size)
		offset := math.Min(11, wakePx*0.25)
		return float32(x - math.Cos(ang)*offset), float32(y - math.Sin(ang)*offset), 0.85, true
	case abilityKindRect:
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
		if !finite(x) || !finite(y) {
			return 0, 0, 0, false
		}
		return float32(x), float32(y), 0.88, true
	}
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
	if !finite(x) || !finite(y) {
		return 0, 0, 0, false
	}
	if ab.category == replay.CategorySmoke {
		return float32(x), float32(y), 1, true
	}
	if ab.category == replay.CategoryProjectile {
		return float32(x), float32(y), 0.82, true
	}
	if ab.shape == replay.ShapeCircle || ab.shape == replay.ShapePulse {
		return float32(x), float32(y), 0.96, true
	}
	return float32(x), float32(y), 0.95, true
}

// drawAbilityBadge paints one ability icon badge, as drawAbilityBadge in
// renderer.ts: the dark disc, the clipped icon (or a dot in the ability's
// colour when its art is missing), and the ring — gold and thicker when the
// ability is hovered.
func drawAbilityBadge(pt *ui.Painter, cx, cy, radius float32, bm *ui.Bitmap,
	fill, ring ui.Color, hovered bool) {
	if radius < 2 {
		return
	}
	fillCircle(pt, cx, cy, radius, ui.Hex(colorAbilityBadge).Alpha(0.9))
	if bm != nil {
		iconRadius := float32(math.Max(2, float64(radius-1.2)))
		pad := radius * 0.14
		box := ui.Rect{
			X: cx - radius + pad,
			Y: cy - radius + pad,
			W: (radius - pad) * 2,
			H: (radius - pad) * 2,
		}
		pt.Clip(ui.Rect{X: cx - iconRadius, Y: cy - iconRadius, W: iconRadius * 2, H: iconRadius * 2},
			iconRadius, func() {
				pt.Image(bm, box, ui.FillBox)
			})
	} else {
		dot := float32(math.Max(2.5, float64(radius)*0.45))
		fillCircle(pt, cx, cy, dot, fill)
	}
	width := float32(math.Max(1.6, math.Min(2.4, float64(radius)*0.13)))
	if hovered {
		ring = ui.Hex(colorGold)
		width = float32(math.Max(2.4, float64(radius)*0.18))
	}
	strokeCircle(pt, cx, cy, radius, width, ring)
}

// drawSpikeMarker paints the spike where it lies: a planted spike with its
// blast ring and plant timer, a dropped one as a plain marker, and a defused
// or exploded one in its result color. A carried spike is drawn on its
// carrier's icon instead.
func drawSpikeMarker(p *replaySession, pt *ui.Painter, vp mapViewport) {
	sp := &p.visual.spike
	if !sp.visible {
		return
	}
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, sp.x, sp.y)
	if !finite(x) || !finite(y) {
		return
	}
	cx, cy := float32(x), float32(y)
	radius := float32(math.Max(8, math.Min(20,
		math.Max(8.5, vp.size*0.0135)*(0.65+0.35*p.abilityScale()))))

	switch sp.status {
	case replay.SpikeStatusPlanted:
		blast := float32(cmToUvRadius(sp.blastRadiusCm, p.mapAsset) * vp.size)
		if blast > 0 {
			// The 45 second blast radius: the WebView's radial gradient
			// (rgba(239,68,68) at 0.20 in the centre, 0.12 at 75 %, 0.03 at
			// the edge) approximated with three concentric discs. The alphas
			// are adjusted for the layered compositing, so the blended result
			// matches the gradient's stops. The ring pulses gently, as the
			// WebView's does.
			blastColor := ui.Hex(colorSpikePlanted)
			fillCircle(pt, cx, cy, blast, blastColor.Alpha(0.03))
			fillCircle(pt, cx, cy, blast*0.75, blastColor.Alpha(0.093))
			fillCircle(pt, cx, cy, blast*0.25, blastColor.Alpha(0.091))
			pulse := 0.72 + 0.28*math.Sin(motionPhase(pt, float64(p.visual.tMs)*0.008))
			strokeCircle(pt, cx, cy, blast, 1.6, blastColor.Alpha(float32(0.55*pulse)))
		}
	case replay.SpikeStatusExploded:
		blast := float32(cmToUvRadius(sp.blastRadiusCm, p.mapAsset) * vp.size)
		if blast > 0 {
			fillCircle(pt, cx, cy, blast, ui.Hex(colorSpikeExploded).Alpha(0.08))
			strokeCircleDashed(pt, cx, cy, blast, 1.4, ui.Hex(colorSpikeExploded).Alpha(0.48))
		}
	}

	halo := ui.Hex(colorSlate)
	switch sp.status {
	case replay.SpikeStatusPlanted:
		halo = ui.Hex(colorSpikePlanted)
	case replay.SpikeStatusDefused:
		halo = ui.Hex(colorSpikeDefused)
	case replay.SpikeStatusExploded:
		halo = ui.Hex(colorSpikeExploded)
	case replay.SpikeStatusDropped:
		halo = ui.Hex(colorSpikeDropped)
	}
	// An exploded spike's marker is drawn at 65 % alpha, as renderer.ts wraps
	// its halo and icon in a 0.65 globalAlpha.
	markerAlpha := float32(1)
	if sp.status == replay.SpikeStatusExploded {
		markerAlpha = 0.65
	}
	fillCircle(pt, cx, cy, radius+3, halo.Alpha(0.16*markerAlpha))
	strokeCircle(pt, cx, cy, radius+3, 1.6, halo.Alpha(0.9*markerAlpha))

	drawSpikeGlyph(pt, cx, cy, radius,
		ui.Hex(colorText).Alpha(markerAlpha), ui.Hex(colorBGDeep).Alpha(markerAlpha))

	if sp.progress > 0.01 && sp.status != replay.SpikeStatusExploded {
		arc := arcPath(cx, cy, radius+5, -90, float32(clamp01(sp.progress)*360))
		if arc != nil {
			progressColor := ui.Hex(colorGold)
			if sp.progressKind == "defuse" {
				progressColor = ui.Hex(colorSpikeDefused)
			}
			pt.StrokePath(arc, 3, progressColor)
		}
	}

	if label := spikeMarkerLabel(sp); label != "" {
		tagX, tagY := cx, cy+radius+6
		textTag(pt, tagX, tagY, label, 11, ui.Hex(colorText))
	}
}

// spikeMarkerLabel is the small label under the spike marker: the plant site
// and countdown while planted, the result once the round resolved.
func spikeMarkerLabel(sp *spikeVisual) string {
	switch sp.status {
	case replay.SpikeStatusPlanted:
		var parts []string
		if sp.site != "" {
			parts = append(parts, sp.site)
		}
		if sp.clock != "" {
			parts = append(parts, sp.clock)
		}
		return strings.Join(parts, " · ")
	case replay.SpikeStatusDefused:
		return "解除"
	case replay.SpikeStatusExploded:
		return "爆発"
	}
	return ""
}

// drawDeathMarks paints an X, and a dim team dot, where each player of this
// round fell. The crosses fade after three seconds, as the WebView renderer
// fades them.
func drawDeathMarks(p *replaySession, pt *ui.Painter, vp mapViewport) {
	for i := range p.visual.marks {
		mark := &p.visual.marks[i]
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, mark.x, mark.y)
		if !finite(x) || !finite(y) || !inMap(vp, x, y) {
			continue
		}
		alpha := float32(killMarkAlpha(mark.ageMs))
		size := float32(math.Max(6.5, vp.size*0.0100))
		cx, cy := float32(x), float32(y)
		col := teamDeathColor(mark.team)
		// A dim disc under the cross, so a death still reads as a player.
		fillCircle(pt, cx, cy, size*1.25, col.Alpha(0.18*alpha))
		cross := &ui.Path{}
		cross.MoveTo(cx-size, cy-size).LineTo(cx+size, cy+size)
		cross.MoveTo(cx+size, cy-size).LineTo(cx-size, cy+size)
		pt.StrokePath(cross, 5.5, ui.Hex(colorBGDeep).Alpha(0.9*alpha))
		pt.StrokePath(cross, 3.0, col.Alpha(alpha))
	}
}

// drawPlayerIcons paints living players as agent icons with team rings, facing
// arrows, hp/overheal arcs and spike badges. Unconfirmed alive players render
// dimmed with a dashed ring; dead players without death marks draw as dim discs.
// Icon bitmaps come from p.icons so export workers own their bitmaps.
func drawPlayerIcons(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if len(p.visual.order) == 0 {
		return
	}
	radius := p.iconRadius(vp)
	for _, slot := range p.visual.order {
		pv := &p.visual.players[slot]
		if !pv.present {
			continue
		}
		if !pv.poseValid {
			if pv.x == 0 && pv.y == 0 {
				continue
			}
			x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
			if !finite(x) || !finite(y) || !inMap(vp, x, y) {
				continue
			}
			cx, cy := float32(x), float32(y)
			if pv.alive {
				drawEstimatedPlayerIcon(p, pt, pv, cx, cy, radius)
				continue
			}
			col := teamColor(pv.team)
			fillCircle(pt, cx, cy, radius*0.6, col.Alpha(0.25))
			strokeCircle(pt, cx, cy, radius*0.6, 1, col.Alpha(0.45))
			continue
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
		if !finite(x) || !finite(y) || !inMap(vp, x, y) {
			continue
		}
		cx, cy := float32(x), float32(y)
		col := teamColor(pv.team)
		ring := teamRingColor(pv.team)

		if !pv.alive {
			if pv.hasDeath {
				continue
			}
			fillCircle(pt, cx, cy, radius*0.7, col.Alpha(0.22))
			strokeCircle(pt, cx, cy, radius*0.7, 1, col.Alpha(0.4))
			continue
		}

		r := radius
		if pv.crouching {
			r *= 0.9
		}
		focused := p.focusedSlot == slot

		if focused {
			strokeCircle(pt, cx, cy, r+4.5, 2.2, ui.Hex(colorGold))
		}
		drawHoverRing(p, pt, cx, cy, r, slot)

		// Facing arrow: a triangle whose tip is just outside the ring.
		if pv.poseValid {
			ang := yawToCanvasAngle(p.mapAsset, p.rotation, pv.yaw)
			if !math.IsNaN(ang) && !math.IsInf(ang, 0) {
				arrow := arrowPath(cx, cy, ang, r)
				pt.StrokePath(arrow, 3.2, ui.Hex(colorBGDeep).Alpha(0.9))
				pt.FillPath(arrow, ring)
			}
		}

		// The agent icon, clipped to a circle, with a dark base ring.
		fillCircle(pt, cx, cy, r+1.5, ui.Hex(colorBGDeep).Alpha(0.85))
		fillCircle(pt, cx, cy, r, ui.Hex("#0f172a"))
		if bm := agentIconFrom(p.icons, pv.agentUUID); bm != nil {
			box := ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}
			pt.Clip(box, r, func() {
				pt.Image(bm, box, ui.FillBox)
			})
		} else if initials := agentInitials(pv.agentName); initials != "" {
			size := r * 0.85
			pt.Text(cx-r*0.55, cy-size*0.5, initials, size, ui.Hex(colorText))
		}
		strokeCircle(pt, cx, cy, r, 2.6, col)

		if p.showHPBars() {
			drawHpArc(pt, cx, cy, r, pv)
		}
		if pv.hasSpike {
			// The carried spike, tucked against the icon's top-left.
			sx := cx - r*0.78
			sy := cy - r*0.78
			srad := float32(math.Max(5.5, float64(r)*0.48))
			fillCircle(pt, sx, sy, srad+1.5, ui.Hex(colorBGDeep).Alpha(0.92))
			strokeCircle(pt, sx, sy, srad+1.5, 1, ui.Hex(colorBarHP).Alpha(0.45))
			drawSpikeGlyph(pt, sx, sy, srad, ui.Hex(colorBarHP), ui.Hex(colorBGDeep))
		}
		if pv.effects > 0 {
			fillCircle(pt, cx+r*0.78, cy-r*0.78, 4.5, ui.Hex(colorWarn))
			strokeCircle(pt, cx+r*0.78, cy-r*0.78, 4.5, 1.2, ui.Hex(colorBGDeep))
		}
	}
}

// drawEstimatedPlayerIcon paints an alive player whose pose is a held
// estimate. It uses the full-strength agent icon and team ring: a dimmed icon
// reads as the agent fading out mid-round, which makes an otherwise visible
// player easy to miss. The held spot is still the tracker's last confirmed
// position, not a new observation.
func drawEstimatedPlayerIcon(p *replaySession, pt *ui.Painter, pv *playerVisual, cx, cy, r float32) {
	box := ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}
	fillCircle(pt, cx, cy, r+1.5, ui.Hex(colorBGDeep).Alpha(0.85))
	fillCircle(pt, cx, cy, r, ui.Hex("#0f172a"))
	if bm := agentIconFrom(p.icons, pv.agentUUID); bm != nil {
		w, h := bm.Size()
		pt.Clip(box, r, func() {
			pt.ImageRegion(bm, ui.Rect{W: float32(w), H: float32(h)}, box,
				ui.ImageOptions{Tint: ui.Hex(colorText)})
		})
	} else if initials := agentInitials(pv.agentName); initials != "" {
		size := r * 0.85
		pt.Text(cx-r*0.55, cy-size*0.5, initials, size, ui.Hex(colorText))
	}
	strokeCircle(pt, cx, cy, r, 2.6, teamRingColor(pv.team))
}

// The hp arc around a player icon's team ring (MAP-25), drawn as drawPlayer in
// src/lib/renderer.ts draws it: the health arc starts at twelve o'clock, sweeps
// clockwise for the player's health and sits 2.5 DIP outside the icon ring, in
// white above 30 hp and colorHPLow at 30 or below.
const (
	hpArcOffset = 2.5
	// hpArcOuterOffset puts the shield/overheal arc outside the focus ring
	// (r+4.5, 2.2 wide) and the hover ring, so neither highlight crosses it.
	hpArcOuterOffset = 7
	hpArcWidth       = 2
	hpArcFullHP      = 100.0
	hpArcLowHP       = 30
	// hpArcFullShield and hpArcFullOverheal are the points that fill the outer
	// arc: the HUD bar's 50 shield and 50 overheal share it, so the map keeps
	// the shield/overheal reading the old bar under the icon carried. The
	// WebView's own map arc shows health only; this outer arc is a native extra
	// that uses the HUD bar tokens' blue and magenta.
	hpArcFullShield   = 50.0
	hpArcFullOverheal = 50.0
)

// hpArcSegment is one coloured arc of a player icon's hp ring: the radius and
// start/sweep angles in canvas pixels and degrees (0° at +x, so a ring starts
// at -90° at the top and sweeps clockwise), and the stroke colour.
type hpArcSegment struct {
	radius   float32
	startDeg float32
	sweepDeg float32
	color    ui.Color
}

// hpArcSegments returns the arcs painted around a player icon's ring, in draw
// order, or nil when there is nothing to show: a dead player, or one at full
// health with no shield (a full-health hp arc would read as the team ring, so
// the WebView skips it). Health fills the inner arc white, red at 30 or below,
// and shield then overheal continue on the outer arc in the HUD's colours.
func hpArcSegments(r float32, pv *playerVisual) []hpArcSegment {
	if pv == nil || !pv.alive || r <= 0 {
		return nil
	}
	hp := pv.hp
	if hp < 0 {
		hp = 0
	}
	if hp > int(hpArcFullHP) {
		hp = int(hpArcFullHP)
	}
	var arcs []hpArcSegment
	if hp > 0 && hp < int(hpArcFullHP) {
		color := ui.Hex(colorBarHP)
		if hp <= hpArcLowHP {
			color = ui.Hex(colorHPLow)
		}
		arcs = append(arcs, hpArcSegment{
			radius:   r + hpArcOffset,
			startDeg: -90,
			sweepDeg: 360 * float32(hp) / float32(hpArcFullHP),
			color:    color,
		})
	}

	shield, overheal := pv.shield, pv.overheal
	if shield < 0 {
		shield = 0
	}
	if shield > int(hpArcFullShield) {
		shield = int(hpArcFullShield)
	}
	if overheal < 0 {
		overheal = 0
	}
	if overheal > int(hpArcFullOverheal) {
		overheal = int(hpArcFullOverheal)
	}
	if total := shield + overheal; total > 0 {
		outer := r + hpArcOuterOffset
		points := float32(hpArcFullShield + hpArcFullOverheal)
		start := float32(-90)
		if shield > 0 {
			share := 360 * float32(shield) / points
			arcs = append(arcs, hpArcSegment{
				radius: outer, startDeg: start, sweepDeg: share,
				color: ui.Hex(colorBarShield),
			})
			start += share
		}
		if overheal > 0 {
			arcs = append(arcs, hpArcSegment{
				radius: outer, startDeg: start,
				sweepDeg: 360 * float32(overheal) / points,
				color:    ui.Hex(colorBarOverheal),
			})
		}
	}
	return arcs
}

// drawHpArc paints a living player's hp and shield/overheal arcs around the
// icon ring. A dead player keeps the dim disc drawPlayerIcons draws instead,
// and the アイコン拡大 setting shrinks or grows the arcs with the ring.
func drawHpArc(pt *ui.Painter, cx, cy, r float32, pv *playerVisual) {
	for _, arc := range hpArcSegments(r, pv) {
		if path := arcPath(cx, cy, arc.radius, arc.startDeg, arc.sweepDeg); path != nil {
			pt.StrokePath(path, hpArcWidth, arc.color)
		}
	}
}

// The metric scale bar (MAP-28), ported from drawScaleBar in
// src/lib/renderer.ts: the largest of the metre steps that fits the map canvas
// is drawn as a rule with a label on a dark box at the bottom-right corner.
const (
	// scaleBarMaxPx is the widest rule the bar may take before the next
	// smaller step is chosen, and scaleBarMinReadablePx the shortest worth
	// drawing: below it the label would misstate the map, so the bar hides.
	scaleBarMaxPx         = 135
	scaleBarMinReadablePx = 24
	// scaleBarMinWidth and scaleBarMinHeight hide the bar on a canvas too small
	// for it to read, as the WebView's drawScaleBar does.
	scaleBarMinWidth  = 240
	scaleBarMinHeight = 120
)

// scaleBarCandidates are drawScaleBar's metric steps, largest first.
var scaleBarCandidates = []int{50, 30, 20, 10, 5, 2}

// scaleBar is the measured layout of the metric scale bar: the distance it
// shows, how many pixels that distance spans at the current view, and where
// its rule and box sit inside the map canvas.
type scaleBar struct {
	meters int
	barPx  float32
	x1, x2 float32
	y      float32
	box    ui.Rect
}

// scaleBarLayoutFor measures the metric scale bar for a map canvas of
// width×height DIPs, drawn with map m fitted to a mapSize-pixel square. It
// returns the largest candidate whose rule fits in scaleBarMaxPx (and in the
// canvas), or ok false when the canvas is too small or the zoom leaves no
// step long enough to read.
func scaleBarLayoutFor(width, height float32, m *assets.MapAsset, mapSize float64) (scaleBar, bool) {
	if !finite(float64(width)) || !finite(float64(height)) || !finite(mapSize) ||
		width < scaleBarMinWidth || height < scaleBarMinHeight || mapSize <= 1 {
		return scaleBar{}, false
	}
	maxPx := float32(scaleBarMaxPx)
	if limit := width - 56; limit < maxPx {
		maxPx = limit
	}
	if maxPx < scaleBarMinReadablePx {
		return scaleBar{}, false
	}
	chosen, barPx := 0, float32(0)
	for _, meters := range scaleBarCandidates {
		// metersToPx: the WebView's cmToUvRadius(meters × 100) × mapSize.
		px := float32(cmToUvRadius(float64(meters)*100, m) * mapSize)
		if px <= maxPx {
			chosen, barPx = meters, px
			break
		}
	}
	if chosen == 0 || barPx < scaleBarMinReadablePx {
		return scaleBar{}, false
	}
	x2 := width - 16
	y := height - 16
	return scaleBar{
		meters: chosen,
		barPx:  barPx,
		x1:     x2 - barPx,
		x2:     x2,
		y:      y,
		box:    ui.Rect{X: x2 - barPx - 10, Y: y - 22, W: barPx + 20, H: 30},
	}, true
}

// scaleBarAt anchors a measured bar to the bottom-right corner of bounds.
// scaleBarLayoutFor measures from the canvas origin while the painter draws in
// absolute coordinates, so a canvas that does not start at (0,0) — the map
// beside the player-detail sidebar — used to draw the bar inside the map.
func scaleBarAt(bar scaleBar, bounds ui.Rect) scaleBar {
	dx, dy := bounds.X, bounds.Y
	bar.x1 += dx
	bar.x2 += dx
	bar.y += dy
	bar.box.X += dx
	bar.box.Y += dy
	return bar
}

// drawScaleBar paints the dynamic metric scale bar in the map's bottom-right
// corner, as drawScaleBar in src/lib/renderer.ts does: a dark box with the
// chosen distance above a light rule whose length is that distance on the map.
// It hides on a canvas too small for it or at a zoom where no step reads.
func drawScaleBar(p *replaySession, pt *ui.Painter, vp mapViewport, bounds ui.Rect) {
	if p == nil || p.mapAsset == nil {
		return
	}
	bar, ok := scaleBarLayoutFor(bounds.W, bounds.H, p.mapAsset, vp.size)
	if !ok {
		return
	}
	bar = scaleBarAt(bar, bounds)
	pt.Fill(bar.box, ui.Hex(colorScaleBarBox).Alpha(0.78), 6)
	pt.Stroke(bar.box, ui.Hex(colorSlate).Alpha(0.22), 6, 1)
	pt.StrokePath((&ui.Path{}).
		MoveTo(bar.x1, bar.y-5).LineTo(bar.x1, bar.y).
		LineTo(bar.x2, bar.y).LineTo(bar.x2, bar.y-5),
		2, ui.Hex(colorScaleBarLine))
	label := strconv.Itoa(bar.meters) + " m"
	pt.Text((bar.x1+bar.x2)/2-labelWidth(label, 10)/2, bar.y-15, label, 10, ui.Hex(colorBarHP))
}

// agentIconRequests lists the agent portraits the map still needs to paint: the
// present players in the frame's visual order, once each, minus the ones the
// session's icon map already holds.
func agentIconRequests(p *replaySession) []string {
	if p == nil || p.icons == nil || p.visual == nil || len(p.visual.order) == 0 {
		return nil
	}
	var requests []string
	seen := make(map[string]bool, len(p.visual.order))
	for _, slot := range p.visual.order {
		if slot < 0 || slot >= len(p.visual.players) {
			continue
		}
		pv := &p.visual.players[slot]
		if !pv.present || pv.agentUUID == "" || seen[pv.agentUUID] {
			continue
		}
		seen[pv.agentUUID] = true
		if _, ok := p.icons[pv.agentUUID]; ok {
			continue
		}
		requests = append(requests, pv.agentUUID)
	}
	return requests
}

// ensureAgentIcons decodes the portraits drawPlayerIcons is about to paint and
// stores them in the session's icon map (shared with the App's cache).
func (a *App) ensureAgentIcons(p *replaySession) {
	for _, uuid := range agentIconRequests(p) {
		if bm := a.agentIcon(uuid); bm != nil {
			p.icons[uuid] = bm
		}
	}
}

// agentInitials returns the two letters drawn in an icon's circle when the
// agent art could not be loaded.
func agentInitials(agentName string) string {
	runes := []rune(strings.TrimSpace(agentName))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) == 1 {
		return string(runes)
	}
	return string(runes[:2])
}

// drawSpikeGlyph paints the spike's own artwork (MAP-23, THM-2): the WebView's
// SVG plates and hexagon (spikeGeometry.ts), ported as static polygons in
// spikeart.go and painted exactly as drawSpikeIcon does — both outlines stroked
// dark, then the plates filled even-odd and the hexagon at 82 % alpha. It is
// used at every size the app draws the spike: the map marker, the carried-spike
// badge on a player icon and the kill feed's spike tile.
func drawSpikeGlyph(pt *ui.Painter, cx, cy, radius float32, fill, stroke ui.Color) {
	if radius < 2 {
		return
	}
	plates := spikeArtPath(spikeArtPlates, cx, cy, radius)
	hex := spikeArtPath(spikeArtHex, cx, cy, radius)
	if plates == nil || hex == nil {
		return
	}
	scale := radius / spikeArtScaleBase
	pt.StrokePath(plates, spikeArtPlatesStroke*scale, stroke)
	pt.StrokePath(hex, spikeArtHexStroke*scale, stroke)
	pt.FillPath(plates, fill)
	pt.FillPath(hex, fill.Alpha(spikeArtHexAlpha))
}

// arrowPath is the facing arrow: a triangle whose tip sits arrowTip beyond
// radius, as drawArrowHead in src/lib/renderer.ts draws it.
func arrowPath(cx, cy float32, angle float64, radius float32) *ui.Path {
	tipDist := radius + 6.5
	baseDist := radius - 1
	const spread = 0.42
	path := (&ui.Path{})
	path.MoveTo(cx+float32(math.Cos(angle))*tipDist, cy+float32(math.Sin(angle))*tipDist)
	path.LineTo(cx+float32(math.Cos(angle-spread))*baseDist, cy+float32(math.Sin(angle-spread))*baseDist)
	path.LineTo(cx+float32(math.Cos(angle+spread))*baseDist, cy+float32(math.Sin(angle+spread))*baseDist)
	path.Close()
	return path
}

// arcPath builds a polyline arc around (cx, cy), from startDeg sweeping
// sweepDeg clockwise, or nil when the sweep is too small to draw.
func arcPath(cx, cy, radius, startDeg, sweepDeg float32) *ui.Path {
	if radius <= 0 || math.Abs(float64(sweepDeg)) < 1 {
		return nil
	}
	if sweepDeg >= 360 {
		return (&ui.Path{}).Circle(cx, cy, radius)
	}
	steps := int(math.Max(6, math.Min(48, math.Abs(float64(sweepDeg))/6)))
	path := &ui.Path{}
	for i := 0; i <= steps; i++ {
		frac := float32(i) / float32(steps)
		angle := (startDeg + sweepDeg*frac) * math.Pi / 180
		px := cx + float32(math.Cos(float64(angle)))*radius
		py := cy + float32(math.Sin(float64(angle)))*radius
		if i == 0 {
			path.MoveTo(px, py)
		} else {
			path.LineTo(px, py)
		}
	}
	return path
}

// orientedRoundRectPath is a rectangle of width×depth centred at (cx, cy),
// turned by angle, with corners rounded by radius: the oriented-rectangle
// abilities' shape (MAP-10). The corners are quadratic curves in local
// coordinates, as renderer.ts's roundRect draws them; a radius below half a
// pixel yields the plain rectangle.
func orientedRoundRectPath(cx, cy, width, depth, radius float32, angle float64) *ui.Path {
	cos, sin := float32(math.Cos(angle)), float32(math.Sin(angle))
	toCanvas := func(lx, ly float32) (float32, float32) {
		return cx + lx*cos - ly*sin, cy + lx*sin + ly*cos
	}
	hd, hw := depth/2, width/2
	radius = float32(math.Min(float64(radius), math.Min(float64(hd), float64(hw))))
	if radius < 0.5 {
		radius = 0
	}
	corners := [4][2]float32{{-hd, -hw}, {hd, -hw}, {hd, hw}, {-hd, hw}}
	path := &ui.Path{}
	for i := range corners {
		cur := corners[i]
		next := corners[(i+1)%4]
		prev := corners[(i+3)%4]
		segIn, segOut := cur, cur
		if radius > 0 {
			// The incoming and outgoing edge directions, both pointing out of
			// the corner, place the curve's endpoints.
			inX, inY := cur[0]-prev[0], cur[1]-prev[1]
			outX, outY := next[0]-cur[0], next[1]-cur[1]
			if inLen := float32(math.Hypot(float64(inX), float64(inY))); inLen > 1e-6 {
				segIn = [2]float32{cur[0] - inX/inLen*radius, cur[1] - inY/inLen*radius}
			}
			if outLen := float32(math.Hypot(float64(outX), float64(outY))); outLen > 1e-6 {
				segOut = [2]float32{cur[0] + outX/outLen*radius, cur[1] + outY/outLen*radius}
			}
		}
		x, y := toCanvas(segIn[0], segIn[1])
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
		if radius > 0 {
			ctrlX, ctrlY := toCanvas(cur[0], cur[1])
			x, y = toCanvas(segOut[0], segOut[1])
			path.QuadTo(ctrlX, ctrlY, x, y)
		}
	}
	return path.Close()
}

// worldPolygonPath maps a world polygon to canvas points and closes it, or
// returns nil when it cannot be filled.
func worldPolygonPath(p *replaySession, vp mapViewport, poly [][2]float64) *ui.Path {
	if len(poly) < 3 {
		return nil
	}
	path := &ui.Path{}
	for i, point := range poly {
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, point[0], point[1])
		if !finite(x) || !finite(y) {
			return nil
		}
		if i == 0 {
			path.MoveTo(float32(x), float32(y))
		} else {
			path.LineTo(float32(x), float32(y))
		}
	}
	return path.Close()
}

// worldPointsToCanvas maps world points for StrokePolyline.
func worldPointsToCanvas(p *replaySession, vp mapViewport, points [][2]float64) [][2]float32 {
	out := make([][2]float32, 0, len(points))
	for _, point := range points {
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, point[0], point[1])
		if !finite(x) || !finite(y) {
			continue
		}
		out = append(out, [2]float32{float32(x), float32(y)})
	}
	return out
}

// inMap reports whether a canvas point lands inside the drawn map square.
func inMap(vp mapViewport, x, y float64) bool {
	return x >= vp.originX && x <= vp.originX+vp.size &&
		y >= vp.originY && y <= vp.originY+vp.size
}

// textTag paints a short label on a dark pill centered on (cx, y).
func textTag(pt *ui.Painter, cx, y float32, label string, size float32, c ui.Color) {
	runes := []rune(label)
	if len(runes) == 0 {
		return
	}
	width := labelWidth(label, size) + 10
	height := size + 6
	box := ui.Rect{X: cx - width/2, Y: y, W: width, H: height}
	pt.Fill(box, ui.Hex(colorBGDeep).Alpha(0.82), 3)
	pt.Text(box.X+5, box.Y+3, label, size, c)
}

// labelWidth estimates a painted label's width, for centering it and for keeping
// labels off each other: the painter has no public text measurement, so this
// uses the per-rune factors the map labels already use (0.62 em for ASCII, 1 em
// for wide runes).
func labelWidth(s string, size float32) float32 {
	var w float32
	for _, rn := range s {
		if rn > 0x2e80 {
			w += size
			continue
		}
		w += size * 0.62
	}
	return w
}
