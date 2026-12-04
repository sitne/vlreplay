//go:build js && wasm

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"syscall/js"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
	"github.com/sitne/vlreplay/internal/theme"
	"github.com/sitne/vlreplay/internal/viewer"
	"github.com/sitne/vlreplay/internal/webcanvas"
)

var (
	currentMeta   *assets.Metadata
	currentBundle *replay.Bundle
	currentMap    *assets.MapAsset
)

type loadSummary struct {
	ReplayID           string                  `json:"replayId"`
	MapURL             string                  `json:"mapUrl"`
	MapName            string                  `json:"mapName"`
	MapImageURL        string                  `json:"mapImageUrl"`
	DurationMs         float64                 `json:"durationMs"`
	Rounds             []replay.Round          `json:"rounds"`
	Players            []replay.Player         `json:"players"`
	Kills              []replay.KillEvent      `json:"kills"`
	Warnings           []string                `json:"warnings"`
	DefaultCustomNames map[string]string       `json:"defaultCustomNames"`
	Provenance         replay.SourceProvenance `json:"provenance"`
	ProvenanceTooltip  string                  `json:"provenanceTooltip"`
}

type renderOpts struct {
	RotationDeg float64           `json:"rotationDeg"`
	Zoom        float64           `json:"zoom"`
	PanX        float64           `json:"panX"`
	PanY        float64           `json:"panY"`
	FocusedSlot int               `json:"focusedSlot"`
	ShowNames   bool              `json:"showNames"`
	ShowVision  bool              `json:"showVision"`
	ShowTrails  bool              `json:"showTrails"`
	ShowCalls   bool              `json:"showCalls"`
	CustomNames map[string]string `json:"customNames"`
	Drawings    []drawingStroke   `json:"drawings"`
	DraftStroke *drawingStroke    `json:"draftStroke"`
}

type drawingStroke struct {
	ID       string                   `json:"id,omitempty"`
	Kind     string                   `json:"kind"` // "pen", "arrow", "ruler"
	Color    string                   `json:"color"`
	Points   [][2]float64             `json:"points"` // world cm [x, y]
	V        int                      `json:"v,omitempty"`
	Width    float64                  `json:"width,omitempty"`
	Style    *session.AnnotationStyle `json:"style,omitempty"`
	Label    string                   `json:"label,omitempty"`
	PresetID string                   `json:"presetId,omitempty"`
}

func main() {
	api := js.Global().Get("Object").New()
	api.Set("setMetadata", js.FuncOf(jsSetMetadata))
	api.Set("loadReplay", js.FuncOf(jsLoadReplay))
	api.Set("setMovementBytes", js.FuncOf(jsSetMovementBytes))
	api.Set("frameStateAt", js.FuncOf(jsFrameStateAt))
	api.Set("renderCanvas", js.FuncOf(jsRenderCanvas))
	api.Set("screenToWorld", js.FuncOf(jsScreenToWorld))
	// canvasMetrics is a read-only introspection hook for the browser UI
	// contract check (tools/webui-check.mjs): it reports the label sizes and
	// marker shapes the renderer would paint at a stage size, so the 12 px
	// canvas floor and the non-colour death cue are asserted in a real browser
	// as well as in the pure-Go internal/webcanvas tests.
	api.Set("canvasMetrics", js.FuncOf(jsCanvasMetrics))
	api.Set("hitTestDrawings", js.FuncOf(jsHitTestDrawings))
	api.Set("simplifyFreehand", js.FuncOf(jsSimplifyFreehand))
	api.Set("tacticalPresets", js.FuncOf(jsTacticalPresets))
	js.Global().Set("VLReplayWASM", api)

	// Signal readiness if a callback was registered.
	if cb := js.Global().Get("onVLReplayWASMReady"); cb.Type() == js.TypeFunction {
		cb.Invoke()
	}
	select {}
}

func jsSetMetadata(_ js.Value, args []js.Value) any {
	if len(args) < 1 {
		return map[string]any{"error": "missing metadata JSON"}
	}
	var m assets.Metadata
	if err := json.Unmarshal([]byte(args[0].String()), &m); err != nil {
		return map[string]any{"error": err.Error()}
	}
	currentMeta = &m
	if currentBundle != nil {
		currentMap = findMapAsset(currentBundle.MapURL, currentMeta)
	}
	return map[string]any{"ok": true}
}

func jsLoadReplay(_ js.Value, args []js.Value) any {
	if len(args) < 3 {
		return map[string]any{"error": "usage: loadReplay(id, source, rawJSON)"}
	}
	id := args[0].String()
	src := library.ReplaySource(args[1].String())
	raw := []byte(args[2].String())

	loaded := &library.LoadedReplay{
		ID:      id,
		Source:  src,
		RawJSON: raw,
	}
	bundle, err := replay.Load(loaded, currentMeta)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	currentBundle = bundle
	currentMap = findMapAsset(bundle.MapURL, currentMeta)

	mapName := bundle.MapURL
	mapImg := ""
	if currentMap != nil {
		if currentMap.DisplayName != "" {
			mapName = currentMap.DisplayName
		}
		if currentMap.DisplayIconPath != nil {
			mapImg = *currentMap.DisplayIconPath
		}
	}

	sum := loadSummary{
		ReplayID:           bundle.ReplayID,
		MapURL:             bundle.MapURL,
		MapName:            mapName,
		MapImageURL:        mapImg,
		DurationMs:         bundle.TotalDuration(),
		Rounds:             bundle.Rounds,
		Players:            bundle.Players,
		Kills:              bundle.Kills,
		Warnings:           bundle.GetWarnings(),
		DefaultCustomNames: bundle.DefaultCustomNames,
		Provenance:         bundle.Provenance,
		ProvenanceTooltip:  bundle.Provenance.TooltipJP(),
	}
	out, _ := json.Marshal(sum)
	return string(out)
}

func jsSetMovementBytes(_ js.Value, args []js.Value) any {
	if currentBundle == nil || len(args) < 2 {
		return map[string]any{"error": "no replay loaded"}
	}
	roundIdx := args[0].Int()
	u8 := args[1]
	buf := make([]byte, u8.Get("byteLength").Int())
	js.CopyBytesToGo(buf, u8)
	if err := currentBundle.SetMovementBytes(roundIdx, buf); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return map[string]any{"ok": true}
}

func jsFrameStateAt(_ js.Value, args []js.Value) any {
	if currentBundle == nil || len(args) < 1 {
		return "{}"
	}
	tMs := args[0].Float()
	fs := currentBundle.FrameStateAt(int64(tMs))
	out, _ := json.Marshal(fs)
	return string(out)
}

type viewport struct {
	w, h, mapSize, cx, cy, zoom, panX, panY, rotRad float64
}

func computeViewport(w, h float64, opts renderOpts) viewport {
	zoom := opts.Zoom
	if zoom < 0.6 {
		zoom = 1.0
	}
	if zoom > 6.0 {
		zoom = 6.0
	}
	short := math.Min(w, h)
	mapSize := short * 0.88 * zoom
	return viewport{
		w:       w,
		h:       h,
		mapSize: mapSize,
		cx:      w/2 + opts.PanX,
		cy:      h/2 + opts.PanY,
		zoom:    zoom,
		panX:    opts.PanX,
		panY:    opts.PanY,
		rotRad:  opts.RotationDeg * math.Pi / 180.0,
	}
}

func worldToUV(wx, wy float64, m *assets.MapAsset) (float64, float64) {
	uv := viewer.WorldToRawUV(wx, wy, m)
	return uv.U, uv.V
}

func uvToScreen(u, v float64, vp viewport) (float64, float64) {
	du := (u - 0.5) * vp.mapSize
	dv := (v - 0.5) * vp.mapSize
	cos, sin := math.Cos(vp.rotRad), math.Sin(vp.rotRad)
	return vp.cx + du*cos - dv*sin, vp.cy + du*sin + dv*cos
}

func screenToWorld(sx, sy float64, vp viewport, m *assets.MapAsset) (float64, float64) {
	if m == nil || m.XMultiplier == 0 || m.YMultiplier == 0 || vp.mapSize == 0 {
		return 0, 0
	}
	dx := sx - vp.cx
	dy := sy - vp.cy
	cos, sin := math.Cos(-vp.rotRad), math.Sin(-vp.rotRad)
	du := (dx*cos - dy*sin) / vp.mapSize
	dv := (dx*sin + dy*cos) / vp.mapSize
	u := du + 0.5
	v := dv + 0.5
	wy := (u - m.XScalarToAdd) / m.XMultiplier
	wx := (v - m.YScalarToAdd) / m.YMultiplier
	return wx, wy
}

func jsScreenToWorld(_ js.Value, args []js.Value) any {
	if currentMap == nil || len(args) < 5 {
		return map[string]any{"x": 0, "y": 0}
	}
	sx := args[0].Float()
	sy := args[1].Float()
	w := args[2].Float()
	h := args[3].Float()
	var opts renderOpts
	_ = json.Unmarshal([]byte(args[4].String()), &opts)
	vp := computeViewport(w, h, opts)
	wx, wy := screenToWorld(sx, sy, vp, currentMap)
	return map[string]any{"x": wx, "y": wy}
}

func cmToPx(cm float64, m *assets.MapAsset, vp viewport) float64 {
	if m == nil {
		return 0
	}
	return math.Abs(viewer.CmToUVRadius(cm, m)) * vp.mapSize
}

func jsRenderCanvas(_ js.Value, args []js.Value) any {
	if currentBundle == nil || len(args) < 4 {
		return nil
	}
	canvas := args[0]
	tMs := args[1].Float()
	var opts renderOpts
	_ = json.Unmarshal([]byte(args[2].String()), &opts)
	mapImg := args[3]
	var agentImgs js.Value
	if len(args) >= 5 {
		agentImgs = args[4]
	}

	ctx := canvas.Call("getContext", "2d")
	if ctx.IsNull() || ctx.IsUndefined() {
		return nil
	}
	dpr := js.Global().Get("devicePixelRatio").Float()
	if dpr <= 0 {
		dpr = 1
	}
	w := canvas.Get("width").Float() / dpr
	h := canvas.Get("height").Float() / dpr
	if w <= 0 || h <= 0 {
		return nil
	}

	ctx.Call("save")
	ctx.Call("setTransform", dpr, 0, 0, dpr, 0, 0)

	// 1. War Room radial backdrop
	grad := ctx.Call("createRadialGradient", w*0.5, h*0.48, 20, w*0.5, h*0.5, math.Max(w, h)*0.72)
	grad.Call("addColorStop", 0, theme.MapWash)
	grad.Call("addColorStop", 1, theme.BGDeep)
	ctx.Set("fillStyle", grad)
	ctx.Call("fillRect", 0, 0, w, h)

	vp := computeViewport(w, h, opts)
	fs := currentBundle.FrameStateAt(int64(tMs))
	// labels are the canvas type scale: never below the 12 px Web floor and
	// scaled with the stage (internal/webcanvas.Labels), so a 768/600 stage and
	// a full-screen stage both stay readable (W-08/W-24).
	labels := webcanvas.Labels(vp.mapSize)

	// Subtle map framing ring
	ctx.Call("beginPath")
	ctx.Call("arc", vp.cx, vp.cy, vp.mapSize*0.51, 0, math.Pi*2)
	ctx.Set("strokeStyle", "rgba(245, 182, 66, 0.08)")
	ctx.Set("lineWidth", 1)
	ctx.Call("stroke")

	// 2. Minimap image
	if !mapImg.IsNull() && !mapImg.IsUndefined() && mapImg.Get("complete").Bool() && mapImg.Get("naturalWidth").Int() > 0 {
		ctx.Call("save")
		ctx.Call("translate", vp.cx, vp.cy)
		ctx.Call("rotate", vp.rotRad)
		ctx.Call("drawImage", mapImg, -vp.mapSize/2, -vp.mapSize/2, vp.mapSize, vp.mapSize)
		ctx.Call("restore")
	}

	// 3. Callouts & Site letters
	if opts.ShowCalls && currentMap != nil {
		drawCallouts(ctx, currentMap, vp, labels)
	}

	// 4. Doors
	for _, d := range fs.ActiveDoors {
		if len(d.P1) < 2 || len(d.P2) < 2 {
			continue
		}
		u0, v0 := worldToUV(d.P1[0], d.P1[1], currentMap)
		u1, v1 := worldToUV(d.P2[0], d.P2[1], currentMap)
		x0, y0 := uvToScreen(u0, v0, vp)
		x1, y1 := uvToScreen(u1, v1, vp)
		ctx.Call("save")
		ctx.Call("beginPath")
		if d.State == "open" || d.State == "destroyed" {
			ctx.Call("setLineDash", []any{4, 4})
			ctx.Set("strokeStyle", "rgba(148, 163, 184, 0.45)")
		} else {
			ctx.Set("strokeStyle", theme.Accent)
		}
		ctx.Set("lineWidth", 3.5)
		ctx.Call("moveTo", x0, y0)
		ctx.Call("lineTo", x1, y1)
		ctx.Call("stroke")
		ctx.Call("restore")
	}

	// 5. Abilities
	for _, ab := range fs.ActiveAbilities {
		drawAbility(ctx, ab, currentMap, vp)
	}

	// 6. Vision cones (lightweight cone fan)
	if opts.ShowVision && currentMap != nil {
		for _, pl := range fs.Players {
			if !pl.Alive || !pl.Pose.Valid {
				continue
			}
			u, v := worldToUV(pl.Pose.X, pl.Pose.Y, currentMap)
			sx, sy := uvToScreen(u, v, vp)
			rPx := vp.mapSize * 0.14
			// World yaw in screen space: world +Y is +U (right), +X is +V (down)
			ang := math.Atan2(math.Cos(pl.Pose.Yaw*math.Pi/180.0), math.Sin(pl.Pose.Yaw*math.Pi/180.0)) + vp.rotRad
			halfFov := 48.0 * math.Pi / 180.0
			fill := "rgba(29, 233, 182, 0.14)"
			if pl.Team == "attacker" {
				fill = "rgba(255, 70, 85, 0.14)"
			}
			ctx.Call("beginPath")
			ctx.Call("moveTo", sx, sy)
			ctx.Call("arc", sx, sy, rPx, ang-halfFov, ang+halfFov)
			ctx.Call("closePath")
			ctx.Set("fillStyle", fill)
			ctx.Call("fill")
		}
	}

	// 7. Shot tracers (260 ms window)
	for _, sh := range fs.RecentShots {
		if len(sh.Origin) < 2 || len(sh.Target) < 2 {
			continue
		}
		age := tMs - float64(sh.T)
		alpha := math.Max(0, 1.0-age/260.0)
		u0, v0 := worldToUV(sh.Origin[0], sh.Origin[1], currentMap)
		u1, v1 := worldToUV(sh.Target[0], sh.Target[1], currentMap)
		x0, y0 := uvToScreen(u0, v0, vp)
		x1, y1 := uvToScreen(u1, v1, vp)
		ctx.Call("beginPath")
		ctx.Call("moveTo", x0, y0)
		ctx.Call("lineTo", x1, y1)
		ctx.Set("strokeStyle", fmt.Sprintf("rgba(253, 224, 71, %.2f)", alpha))
		ctx.Set("lineWidth", 1.8)
		ctx.Call("stroke")
	}

	// 8. Spike: blast radius, dot, then a status label. The label is the
	// non-colour cue for the spike state and stays at or above 12 px.
	if len(fs.Spike.Pos) >= 2 && fs.Spike.Status != "" {
		u, v := worldToUV(fs.Spike.Pos[0], fs.Spike.Pos[1], currentMap)
		sx, sy := uvToScreen(u, v, vp)
		if fs.Spike.Status == "planted" {
			blastR := cmToPx(3150, currentMap, vp)
			if blastR > 0 {
				ctx.Call("beginPath")
				ctx.Call("arc", sx, sy, blastR, 0, math.Pi*2)
				ctx.Set("fillStyle", "rgba(255, 70, 85, 0.08)")
				ctx.Call("fill")
				ctx.Set("strokeStyle", "rgba(255, 70, 85, 0.35)")
				ctx.Set("lineWidth", 1.2)
				ctx.Call("stroke")
			}
		}
		ctx.Call("beginPath")
		ctx.Call("arc", sx, sy, 7, 0, math.Pi*2)
		ctx.Set("fillStyle", "#fbbf24")
		ctx.Call("fill")
		ctx.Set("strokeStyle", theme.BGDeep)
		ctx.Set("lineWidth", 2)
		ctx.Call("stroke")
		progressKind := ""
		if fs.Spike.ActiveProgress != nil {
			progressKind = fs.Spike.ActiveProgress.Kind
		}
		drawSpikeLabel(ctx, vp, sx, sy, webcanvas.SpikeLabel(fs.Spike.Status, progressKind), labels)
	}

	// 9. Death markers: a cross for the death plus a team outline (circle for
	// defenders, triangle for attackers, diamond when the team is unknown), so
	// the team is a shape as well as a hue (W-09).
	deathSize := math.Max(5, math.Min(9, vp.mapSize*0.0095))
	for _, k := range fs.RoundDeaths {
		u, v := worldToUV(k.X, k.Y, currentMap)
		sx, sy := uvToScreen(u, v, vp)
		col := "#1de9b6"
		if k.Team == "attacker" {
			col = "#ff4655"
		}
		ctx.Call("save")
		ctx.Set("strokeStyle", col)
		ctx.Set("globalAlpha", 0.9)
		ctx.Set("lineWidth", 2.4)
		ctx.Set("lineCap", "round")
		ctx.Call("beginPath")
		ctx.Call("moveTo", sx-deathSize, sy-deathSize)
		ctx.Call("lineTo", sx+deathSize, sy+deathSize)
		ctx.Call("moveTo", sx+deathSize, sy-deathSize)
		ctx.Call("lineTo", sx-deathSize, sy+deathSize)
		ctx.Call("stroke")
		ctx.Set("lineWidth", 1.6)
		drawDeathShape(ctx, sx, sy, deathSize+3.2, webcanvas.MarkerShape(k.Team))
		ctx.Call("restore")
	}

	// 10. Players (with HP arc around the ring, matching the WebView aesthetic)
	iconR := labels.IconRadius
	var nameLabels []playerNameLabel
	for _, pl := range fs.Players {
		if !pl.Alive || !pl.Pose.Valid {
			continue
		}
		u, v := worldToUV(pl.Pose.X, pl.Pose.Y, currentMap)
		sx, sy := uvToScreen(u, v, vp)
		teamCol := "#1de9b6"
		if pl.Team == "attacker" {
			teamCol = "#ff4655"
		}

		// Focus ring
		if opts.FocusedSlot == pl.Player.Slot {
			ctx.Call("beginPath")
			ctx.Call("arc", sx, sy, iconR+5, 0, math.Pi*2)
			ctx.Set("strokeStyle", theme.AccentStrong)
			ctx.Set("lineWidth", 2)
			ctx.Call("stroke")
		}

		// Facing triangle
		ang := math.Atan2(math.Cos(pl.Pose.Yaw*math.Pi/180.0), math.Sin(pl.Pose.Yaw*math.Pi/180.0)) + vp.rotRad
		tipX := sx + math.Cos(ang)*(iconR+7)
		tipY := sy + math.Sin(ang)*(iconR+7)
		leftX := sx + math.Cos(ang-0.38)*(iconR+1)
		leftY := sy + math.Sin(ang-0.38)*(iconR+1)
		rightX := sx + math.Cos(ang+0.38)*(iconR+1)
		rightY := sy + math.Sin(ang+0.38)*(iconR+1)
		ctx.Call("beginPath")
		ctx.Call("moveTo", tipX, tipY)
		ctx.Call("lineTo", leftX, leftY)
		ctx.Call("lineTo", rightX, rightY)
		ctx.Call("closePath")
		ctx.Set("fillStyle", teamCol)
		ctx.Call("fill")

		// Disc + Agent portrait
		ctx.Call("save")
		ctx.Call("beginPath")
		ctx.Call("arc", sx, sy, iconR, 0, math.Pi*2)
		ctx.Set("fillStyle", theme.BGPanel)
		ctx.Call("fill")
		ctx.Call("clip")
		drewPortrait := false
		if !agentImgs.IsUndefined() && !agentImgs.IsNull() {
			img := agentImgs.Get(strings.ToLower(pl.Player.AgentUUID))
			if !img.IsUndefined() && !img.IsNull() && img.Get("complete").Bool() && img.Get("naturalWidth").Int() > 0 {
				ctx.Call("drawImage", img, sx-iconR, sy-iconR, iconR*2, iconR*2)
				drewPortrait = true
			}
		}
		if !drewPortrait {
			ctx.Set("fillStyle", teamCol)
			ctx.Set("font", webcanvas.Font(700, math.Max(12, iconR*0.9)))
			ctx.Set("textAlign", "center")
			ctx.Set("textBaseline", "middle")
			label := pl.Player.AgentName
			if len(label) > 2 {
				label = label[:2]
			}
			ctx.Call("fillText", strings.ToUpper(label), sx, sy)
		}
		ctx.Call("restore")

		// Team ring
		ctx.Call("beginPath")
		ctx.Call("arc", sx, sy, iconR, 0, math.Pi*2)
		ctx.Set("strokeStyle", teamCol)
		ctx.Set("lineWidth", 2.2)
		ctx.Call("stroke")

		// HP arc around ring (WebView signature)
		hpFrac := math.Max(0, math.Min(1, float64(pl.Hp)/100.0))
		hpCol := "#f8fafc"
		if pl.Hp <= 30 {
			hpCol = "#f87171"
		}
		ctx.Call("beginPath")
		ctx.Call("arc", sx, sy, iconR+2.5, -math.Pi/2, -math.Pi/2+math.Pi*2*hpFrac)
		ctx.Set("strokeStyle", hpCol)
		ctx.Set("lineWidth", 1.8)
		ctx.Call("stroke")

		// The name + HP label is collected and painted after every player disc
		// so a crowded spawn cluster can skip colliding labels instead of
		// stacking unreadable text (the focused player keeps its label).
		if opts.ShowNames {
			name := pl.Player.AgentName
			if cn, ok := opts.CustomNames[pl.Player.Subject]; ok && cn != "" {
				name = cn
			} else if cn, ok := currentBundle.DefaultCustomNames[pl.Player.Subject]; ok && cn != "" {
				name = cn
			}
			nameLabels = append(nameLabels, playerNameLabel{
				x:       sx,
				y:       sy + iconR + 5,
				name:    name,
				hp:      webcanvas.HPText(pl.Hp, pl.Shield),
				focused: opts.FocusedSlot == pl.Player.Slot,
			})
		}
	}

	drawPlayerLabels(ctx, vp, nameLabels, labels)

	// 11. Tactical drawing layer
	for _, st := range opts.Drawings {
		drawStroke(ctx, st, currentMap, vp, labels)
	}
	if opts.DraftStroke != nil {
		drawStroke(ctx, *opts.DraftStroke, currentMap, vp, labels)
	}

	// 12. Dynamic metric scale bar bottom-right
	if currentMap != nil && currentMap.XMultiplier != 0 {
		drawScaleBar(ctx, currentMap, vp, labels)
	}

	ctx.Call("restore")
	return nil
}

// drawCallouts paints the A/B/C site letters and the map's region names. Both
// are at or above the 12 px canvas floor, clamped inside the canvas, and a
// region name that would overlap one already drawn is skipped so the 12 px
// tier stays readable on a 600 px stage.
func drawCallouts(ctx js.Value, m *assets.MapAsset, vp viewport, labels webcanvas.LabelSizes) {
	ctx.Call("save")
	ctx.Set("textAlign", "center")
	ctx.Set("textBaseline", "middle")
	drawn := make([]textBox, 0, len(m.Callouts))
	for _, c := range m.Callouts {
		u, v := worldToUV(c.X, c.Y, m)
		sx, sy := uvToScreen(u, v, vp)
		if strings.EqualFold(strings.TrimSpace(c.RegionName), "Site") &&
			(c.SuperRegionName == "A" || c.SuperRegionName == "B" || c.SuperRegionName == "C") {
			ctx.Set("font", webcanvas.Font(800, labels.SiteLetter))
			letterW := ctx.Call("measureText", c.SuperRegionName).Get("width").Float()
			sx = webcanvas.ClampTextCenter(sx, letterW+6, vp.w, 4)
			sy = webcanvas.ClampTextTop(sy-labels.SiteLetter/2, labels.SiteLetter*1.2, vp.h, 4) + labels.SiteLetter/2
			ctx.Set("strokeStyle", "rgba(8, 6, 15, 0.9)")
			ctx.Set("lineWidth", 3)
			ctx.Call("strokeText", c.SuperRegionName, sx, sy)
			ctx.Set("fillStyle", "#fbbf24")
			ctx.Call("fillText", c.SuperRegionName, sx, sy)
			continue
		}
		if vp.mapSize < 320 || strings.EqualFold(strings.TrimSpace(c.RegionName), "Site") {
			continue
		}
		font := webcanvas.Font(600, labels.Callout)
		ctx.Set("font", font)
		width := ctx.Call("measureText", c.RegionName).Get("width").Float()
		height := labels.Callout * 1.35
		cx := webcanvas.ClampTextCenter(sx, width, vp.w, 4)
		cy := webcanvas.ClampTextTop(sy-height/2, height, vp.h, 4) + height/2
		box := textBox{x: cx - width/2, y: cy - height/2, w: width, h: height}
		if overlapsTextBox(box, drawn) {
			continue
		}
		drawn = append(drawn, box)
		ctx.Set("fillStyle", "rgba(8, 6, 15, 0.8)")
		ctx.Call("fillText", c.RegionName, cx+1, cy+1)
		ctx.Set("fillStyle", "rgba(244, 241, 255, 0.62)")
		ctx.Call("fillText", c.RegionName, cx, cy)
	}
	ctx.Call("restore")
}

// textBox is a painted label's bounds, used to skip overlapping callout names.
type textBox struct {
	x, y, w, h float64
}

func overlapsTextBox(box textBox, drawn []textBox) bool {
	for _, other := range drawn {
		if box.x < other.x+other.w && other.x < box.x+box.w &&
			box.y < other.y+other.h && other.y < box.y+box.h {
			return true
		}
	}
	return false
}

// drawSpikeLabel paints the spike's state beside its dot: "SPIKE" once planted,
// "設置中"/"解除中" while a plant or defuse is in flight. A dark plate keeps the
// >=12 px text readable over any map colour.
func drawSpikeLabel(ctx js.Value, vp viewport, sx, sy float64, label string, labels webcanvas.LabelSizes) {
	if label == "" {
		return
	}
	ctx.Call("save")
	ctx.Set("font", webcanvas.Font(700, labels.Spike))
	ctx.Set("textAlign", "left")
	ctx.Set("textBaseline", "middle")
	width := ctx.Call("measureText", label).Get("width").Float()
	padX, padY := 5.0, 3.0
	left := sx + 11
	boxW := width + padX*2
	boxH := labels.Spike + padY*2
	center := webcanvas.ClampTextCenter(left+boxW/2, boxW, vp.w, 4)
	left = center - boxW/2
	top := webcanvas.ClampTextTop(sy-boxH/2, boxH, vp.h, 4)
	ctx.Set("fillStyle", "rgba(9, 14, 20, 0.9)")
	ctx.Call("fillRect", left, top, boxW, boxH)
	ctx.Set("strokeStyle", "rgba(251, 191, 36, 0.75)")
	ctx.Set("lineWidth", 1.2)
	ctx.Call("strokeRect", left, top, boxW, boxH)
	ctx.Set("fillStyle", "#fcd34d")
	ctx.Call("fillText", label, left+padX, top+boxH/2)
	ctx.Call("restore")
}

// drawDeathShape paints the team outline around a death cross. The shape is the
// non-colour team cue (webcanvas.MarkerShape): circle for the defender,
// triangle for the attacker, diamond when the team is unknown.
func drawDeathShape(ctx js.Value, sx, sy, radius float64, shape string) {
	ctx.Call("beginPath")
	switch shape {
	case "triangle":
		ctx.Call("moveTo", sx, sy-radius)
		ctx.Call("lineTo", sx+radius*0.95, sy+radius*0.72)
		ctx.Call("lineTo", sx-radius*0.95, sy+radius*0.72)
		ctx.Call("closePath")
	case "diamond":
		ctx.Call("moveTo", sx, sy-radius)
		ctx.Call("lineTo", sx+radius, sy)
		ctx.Call("lineTo", sx, sy+radius)
		ctx.Call("lineTo", sx-radius, sy)
		ctx.Call("closePath")
	default: // circle
		ctx.Call("arc", sx, sy, radius, 0, math.Pi*2)
	}
	ctx.Call("stroke")
}

// playerNameLabel is one player's pending name/HP label.
type playerNameLabel struct {
	x, y    float64
	name    string
	hp      string
	focused bool
}

// drawPlayerLabels paints "name HP" under each player disc. Both parts are >=
// 12 px, the pair is clamped inside the canvas, and a label that would overlap
// one already painted is skipped so a clustered spawn stays readable (the
// focused player is painted first and never skipped). The HP number is the
// readout that makes the arc's length explicit rather than a colour-only cue.
func drawPlayerLabels(ctx js.Value, vp viewport, labelsToDraw []playerNameLabel, labels webcanvas.LabelSizes) {
	if len(labelsToDraw) == 0 {
		return
	}
	sort.SliceStable(labelsToDraw, func(i, j int) bool {
		return labelsToDraw[i].focused && !labelsToDraw[j].focused
	})
	nameFont := webcanvas.Font(600, labels.Name)
	hpFont := webcanvas.Font(500, labels.HP)
	ctx.Call("save")
	ctx.Set("textAlign", "left")
	ctx.Set("textBaseline", "top")
	gap := math.Max(6, labels.HP*0.5)
	drawn := make([]textBox, 0, len(labelsToDraw))
	for _, label := range labelsToDraw {
		ctx.Set("font", nameFont)
		nameW := ctx.Call("measureText", label.name).Get("width").Float()
		ctx.Set("font", hpFont)
		hpW := ctx.Call("measureText", label.hp).Get("width").Float()
		total := nameW + gap + hpW
		center := webcanvas.ClampTextCenter(label.x, total, vp.w, 6)
		left := center - total/2
		top := webcanvas.ClampTextTop(label.y, labels.Name+2, vp.h, 3)
		box := textBox{x: left - 2, y: top - 1, w: total + 4, h: labels.Name + 4}
		if !label.focused && overlapsTextBox(box, drawn) {
			continue
		}
		drawn = append(drawn, box)
		// A one-pixel dark copy underneath keeps the light label readable on
		// both the light map and the dark backdrop.
		ctx.Set("fillStyle", "rgba(7, 9, 12, 0.92)")
		ctx.Set("font", nameFont)
		ctx.Call("fillText", label.name, left+1, top+1)
		ctx.Set("font", hpFont)
		ctx.Call("fillText", label.hp, left+nameW+gap+1, top+1)
		ctx.Set("font", nameFont)
		ctx.Set("fillStyle", theme.Text)
		ctx.Call("fillText", label.name, left, top)
		ctx.Set("font", hpFont)
		ctx.Set("fillStyle", "#e2e8f3")
		ctx.Call("fillText", label.hp, left+nameW+gap, top)
	}
	ctx.Call("restore")
}

func drawAbility(ctx js.Value, ab replay.ActiveAbilityState, m *assets.MapAsset, vp viewport) {
	col := ab.Instance.Color
	if col == "" {
		col = theme.Accent
	}
	if len(ab.WallPoints) >= 2 {
		ctx.Call("save")
		ctx.Call("beginPath")
		for i, pt := range ab.WallPoints {
			if len(pt) < 2 {
				continue
			}
			u, v := worldToUV(pt[0], pt[1], m)
			sx, sy := uvToScreen(u, v, vp)
			if i == 0 {
				ctx.Call("moveTo", sx, sy)
			} else {
				ctx.Call("lineTo", sx, sy)
			}
		}
		ctx.Set("strokeStyle", col)
		ctx.Set("lineWidth", 4)
		ctx.Set("lineCap", "round")
		ctx.Call("stroke")
		ctx.Call("restore")
		return
	}
	if len(ab.Pos) < 2 {
		return
	}
	u, v := worldToUV(ab.Pos[0], ab.Pos[1], m)
	sx, sy := uvToScreen(u, v, vp)
	rPx := cmToPx(ab.Instance.RadiusCm, m, vp)
	if rPx < 6 {
		rPx = 6
	}
	ctx.Call("save")
	ctx.Call("beginPath")
	ctx.Call("arc", sx, sy, rPx, 0, math.Pi*2)
	ctx.Set("fillStyle", col)
	ctx.Set("globalAlpha", 0.24)
	ctx.Call("fill")
	ctx.Set("globalAlpha", 0.85)
	ctx.Set("strokeStyle", col)
	ctx.Set("lineWidth", 1.8)
	if ab.Instance.Category == replay.CategoryTrap {
		ctx.Call("setLineDash", []any{4, 4})
	}
	ctx.Call("stroke")
	ctx.Call("restore")
}

func drawStroke(ctx js.Value, st drawingStroke, m *assets.MapAsset, vp viewport, labels webcanvas.LabelSizes) {
	if len(st.Points) < 2 {
		return
	}
	pts := make([][2]float32, len(st.Points))
	for i, pt := range st.Points {
		u, v := worldToUV(pt[0], pt[1], m)
		sx, sy := uvToScreen(u, v, vp)
		pts[i] = [2]float32{float32(sx), float32(sy)}
	}
	if st.Kind == "ruler" {
		ctx.Call("save")
		ctx.Call("beginPath")
		ctx.Call("moveTo", float64(pts[0][0]), float64(pts[0][1]))
		ctx.Call("lineTo", float64(pts[len(pts)-1][0]), float64(pts[len(pts)-1][1]))
		ctx.Set("strokeStyle", "#7dd3fc")
		ctx.Call("setLineDash", []any{6, 4})
		ctx.Set("lineWidth", 2)
		ctx.Call("stroke")
		label := st.Label
		if label == "" {
			r := &session.RulerMeasurement{Start: st.Points[0], End: st.Points[len(st.Points)-1]}
			label = tactical.RulerLabel(r)
		}
		midX := float64(pts[0][0]+pts[len(pts)-1][0]) / 2
		midY := float64(pts[0][1]+pts[len(pts)-1][1]) / 2
		drawRulerLabel(ctx, vp, midX+8, midY-8, label, labels)
		ctx.Call("restore")
		return
	}

	col := st.Color
	if col == "" {
		col = "#facc15"
	}
	ann := &session.TacticalAnnotation{
		Kind:  st.Kind,
		Width: st.Width,
		Style: st.Style,
	}
	paint := tactical.MarkPaintFor(ann)
	head := tactical.HeadLength(tactical.Span(pts))
	body := tactical.BodyPoints(pts, paint.Style, head)

	ctx.Call("save")
	ctx.Set("lineCap", "round")
	ctx.Set("lineJoin", "round")
	if paint.Style.Dash == session.DashDashed || paint.Style.Dash == session.DashDotted {
		on, off := tactical.DashArray(paint.Style, paint.Width)
		ctx.Call("setLineDash", []any{float64(on), float64(off)})
	}
	strokePolyline := func(strokeCol string, w float32) {
		ctx.Call("beginPath")
		ctx.Call("moveTo", float64(body[0][0]), float64(body[0][1]))
		for _, p := range body[1:] {
			ctx.Call("lineTo", float64(p[0]), float64(p[1]))
		}
		ctx.Set("strokeStyle", strokeCol)
		ctx.Set("lineWidth", float64(w))
		ctx.Call("stroke")
	}
	strokePolyline("rgba(7, 9, 12, 0.6)", tactical.OutlineWidth(paint.Width))
	strokePolyline(col, paint.Width)

	// Caps are solid (never dashed), matching Native UI's paintMarkCap.
	ctx.Call("setLineDash", []any{})
	ends := [2]struct {
		tip  [2]float32
		prev [2]float32
		cap  string
	}{
		{tip: pts[0], prev: pts[1], cap: paint.Style.StartCap},
		{tip: pts[len(pts)-1], prev: pts[len(pts)-2], cap: paint.Style.EndCap},
	}
	for _, end := range ends {
		if end.cap == session.CapNone || head <= 0 {
			continue
		}
		dir := tactical.Direction(end.tip, end.prev)
		if dir == ([2]float32{}) {
			continue
		}
		switch end.cap {
		case session.CapArrow:
			v := tactical.ArrowHeadVertices(end.tip, dir, head)
			ctx.Call("beginPath")
			ctx.Call("moveTo", float64(v[0][0]), float64(v[0][1]))
			ctx.Call("lineTo", float64(v[1][0]), float64(v[1][1]))
			ctx.Call("lineTo", float64(v[2][0]), float64(v[2][1]))
			ctx.Call("lineTo", float64(v[3][0]), float64(v[3][1]))
			ctx.Call("closePath")
			ctx.Set("strokeStyle", "rgba(7, 9, 12, 0.72)")
			ctx.Set("lineWidth", 2.4)
			ctx.Call("stroke")
			ctx.Set("fillStyle", col)
			ctx.Call("fill")
		case session.CapDot:
			ctx.Call("beginPath")
			ctx.Call("arc", float64(end.tip[0]), float64(end.tip[1]), float64(tactical.DotRadius), 0, math.Pi*2)
			ctx.Set("fillStyle", col)
			ctx.Call("fill")
			ctx.Set("strokeStyle", "rgba(7, 9, 12, 0.72)")
			ctx.Set("lineWidth", 1.2)
			ctx.Call("stroke")
		case session.CapBar:
			a, b := tactical.BarCapSegment(end.tip, dir)
			ctx.Call("beginPath")
			ctx.Call("moveTo", float64(a[0]), float64(a[1]))
			ctx.Call("lineTo", float64(b[0]), float64(b[1]))
			ctx.Set("strokeStyle", "rgba(7, 9, 12, 0.6)")
			ctx.Set("lineWidth", float64(tactical.OutlineWidth(paint.Width)))
			ctx.Call("stroke")
			ctx.Set("strokeStyle", col)
			ctx.Set("lineWidth", float64(paint.Width))
			ctx.Call("stroke")
		}
	}
	ctx.Call("restore")
}

// drawRulerLabel paints the ruler measurement in a dark plate at >= 12 px,
// clamped inside the canvas so a measurement near an edge is never clipped.
func drawRulerLabel(ctx js.Value, vp viewport, x, y float64, label string, labels webcanvas.LabelSizes) {
	ctx.Call("save")
	ctx.Set("font", webcanvas.Font(600, labels.Ruler))
	ctx.Set("textAlign", "left")
	ctx.Set("textBaseline", "middle")
	width := ctx.Call("measureText", label).Get("width").Float()
	padX, padY := 6.0, 4.0
	boxW, boxH := width+padX*2, labels.Ruler+padY*2
	left := webcanvas.ClampTextCenter(x+boxW/2, boxW, vp.w, 4) - boxW/2
	top := webcanvas.ClampTextTop(y-boxH/2, boxH, vp.h, 4)
	ctx.Set("fillStyle", "rgba(9, 14, 20, 0.92)")
	ctx.Call("fillRect", left, top, boxW, boxH)
	ctx.Set("strokeStyle", "#7dd3fc")
	ctx.Set("lineWidth", 1.4)
	ctx.Call("strokeRect", left, top, boxW, boxH)
	ctx.Set("fillStyle", theme.AccentStrong)
	ctx.Call("fillText", label, left+padX, top+boxH/2)
	ctx.Call("restore")
}

func drawScaleBar(ctx js.Value, m *assets.MapAsset, vp viewport, labels webcanvas.LabelSizes) {
	candidates := []float64{50, 30, 20, 10, 5, 2}
	chosen := 10.0
	barPx := 0.0
	for _, meters := range candidates {
		px := cmToPx(meters*100, m, vp)
		if px >= 50 && px <= 140 {
			chosen = meters
			barPx = px
			break
		}
	}
	if barPx == 0 {
		barPx = cmToPx(chosen*100, m, vp)
	}
	text := fmt.Sprintf("%.0f m", chosen)
	ctx.Call("save")
	ctx.Set("font", webcanvas.Font(600, labels.ScaleBar))
	ctx.Set("textAlign", "center")
	ctx.Set("textBaseline", "middle")
	textW := ctx.Call("measureText", text).Get("width").Float()
	padX, padY := 8.0, 4.0
	boxW := math.Max(barPx+16, textW+padX*2)
	boxH := labels.ScaleBar + padY*2 + 6
	// Anchor bottom-right, then clamp so the plate never leaves the canvas.
	left := webcanvas.ClampTextCenter(vp.w-14-boxW/2, boxW, vp.w, 6) - boxW/2
	top := webcanvas.ClampTextTop(vp.h-12-boxH, boxH, vp.h, 6)
	ctx.Set("fillStyle", "rgba(14, 19, 26, 0.86)")
	ctx.Call("fillRect", left, top, boxW, boxH)
	barY := top + boxH - padY - 2
	barX := left + (boxW-barPx)/2
	ctx.Set("strokeStyle", theme.Accent)
	ctx.Set("lineWidth", 2)
	ctx.Call("beginPath")
	ctx.Call("moveTo", barX, barY)
	ctx.Call("lineTo", barX+barPx, barY)
	ctx.Call("stroke")
	ctx.Set("fillStyle", theme.Text)
	ctx.Call("fillText", text, left+boxW/2, top+padY+labels.ScaleBar/2)
	ctx.Call("restore")
}

// jsCanvasMetrics reports the canvas type sizes and non-colour marker shapes
// for a stage size, as JSON. The Web UI contract check
// (tools/webui-check.mjs) uses it to assert the 12 px canvas floor and the
// shape-encoded death marker in a real browser; it paints nothing.
func jsCanvasMetrics(_ js.Value, args []js.Value) any {
	w, h := 600.0, 400.0
	if len(args) >= 2 {
		w = args[0].Float()
		h = args[1].Float()
	}
	var opts renderOpts
	if len(args) >= 3 {
		_ = json.Unmarshal([]byte(args[2].String()), &opts)
	}
	vp := computeViewport(w, h, opts)
	labels := webcanvas.Labels(vp.mapSize)
	out := map[string]any{
		"mapSize":        vp.mapSize,
		"minTextPx":      webcanvas.MinTextPx,
		"namePx":         labels.Name,
		"hpPx":           labels.HP,
		"rulerPx":        labels.Ruler,
		"spikePx":        labels.Spike,
		"scaleBarPx":     labels.ScaleBar,
		"calloutPx":      labels.Callout,
		"siteLetterPx":   labels.SiteLetter,
		"iconRadius":     labels.IconRadius,
		"fontFamily":     webcanvas.CanvasFontFamily,
		"markerShapes":   map[string]string{"defender": webcanvas.MarkerShape("defender"), "attacker": webcanvas.MarkerShape("attacker"), "unknown": webcanvas.MarkerShape("")},
		"spikeLabels":    map[string]string{"planted": webcanvas.SpikeLabel("planted", ""), "planting": webcanvas.SpikeLabel("planted", "plant"), "defusing": webcanvas.SpikeLabel("planted", "defuse")},
		"hpReadoutShape": webcanvas.HPText(100, 50),
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// jsHitTestDrawings delegates canvas drawing hit-testing to internal/tactical
// so Web UI and Native UI use identical segment/arrow-tip/ruler rules.
// Args: (sx, sy, w, h, optsJSON, drawingsJSON, rulerJSON) -> JSON {kind, index, id} or "null"
func jsHitTestDrawings(_ js.Value, args []js.Value) any {
	if currentMap == nil || len(args) < 7 {
		return "null"
	}
	sx, sy := args[0].Float(), args[1].Float()
	w, h := args[2].Float(), args[3].Float()
	var opts renderOpts
	_ = json.Unmarshal([]byte(args[4].String()), &opts)
	var anns []session.TacticalAnnotation
	_ = json.Unmarshal([]byte(args[5].String()), &anns)
	var ruler *session.RulerMeasurement
	if rs := args[6].String(); rs != "" && rs != "null" {
		var r session.RulerMeasurement
		if err := json.Unmarshal([]byte(rs), &r); err == nil {
			ruler = &r
		}
	}
	vp := computeViewport(w, h, opts)
	project := func(wx, wy float64) (float64, float64) {
		u, v := worldToUV(wx, wy, currentMap)
		return uvToScreen(u, v, vp)
	}
	hit := tactical.HitTestDrawings(anns, ruler, project, sx, sy, tactical.DrawToleranceDIP)
	if !hit.Valid() {
		return "null"
	}
	kind := "stroke"
	if hit.Kind == tactical.HitRuler {
		kind = "ruler"
	}
	b, _ := json.Marshal(map[string]any{"kind": kind, "index": hit.Index, "id": hit.ID})
	return string(b)
}

// jsSimplifyFreehand delegates Douglas-Peucker freehand thinning to
// internal/tactical so Web UI commits the same thinned strokes as Native UI.
// Args: (w, h, optsJSON, pointsJSON) -> JSON [][2]float64
func jsSimplifyFreehand(_ js.Value, args []js.Value) any {
	if currentMap == nil || len(args) < 4 {
		if len(args) >= 4 {
			return args[3].String()
		}
		return "[]"
	}
	w, h := args[0].Float(), args[1].Float()
	var opts renderOpts
	_ = json.Unmarshal([]byte(args[2].String()), &opts)
	var pts [][2]float64
	if err := json.Unmarshal([]byte(args[3].String()), &pts); err != nil {
		return args[3].String()
	}
	vp := computeViewport(w, h, opts)
	project := func(wx, wy float64) (float64, float64) {
		u, v := worldToUV(wx, wy, currentMap)
		return uvToScreen(u, v, vp)
	}
	thinned := tactical.SimplifyFreehand(pts, project, tactical.FreeSimplifyToleranceDIP, tactical.FreeMaxPoints)
	b, _ := json.Marshal(thinned)
	return string(b)
}

// jsTacticalPresets exposes the shared built-in colour palettes and v2 line
// presets from internal/tactical so Web UI stays in lockstep with Native UI.
func jsTacticalPresets(_ js.Value, _ []js.Value) any {
	b, _ := json.Marshal(map[string]any{
		"palettes": tactical.BuiltinPalettes(),
		"presets":  tactical.BuiltinPresets(),
	})
	return string(b)
}

func findMapAsset(mapKey string, meta *assets.Metadata) *assets.MapAsset {
	if meta == nil || mapKey == "" {
		return nil
	}
	if m, ok := meta.MapsByUrl[mapKey]; ok {
		return &m
	}
	norm := strings.ToLower(strings.TrimSpace(mapKey))
	for _, m := range meta.MapsByUrl {
		lowerURL := strings.ToLower(m.MapURL)
		if strings.ToLower(m.DisplayName) == norm || strings.HasSuffix(lowerURL, "/"+norm) || lowerURL == norm {
			cp := m
			return &cp
		}
	}
	return nil
}
