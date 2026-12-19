package nativeui

import (
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

// Tactical drawing tools, ported from the WebView's TacticalToolRail: pan (the
// default), a distance ruler, a freehand pen, a straight line and an eraser.
// Every stroke and measurement is kept in world centimetres, the session's
// unit, so a drawing stays pinned to the map through zoom, pan and playback;
// only the in-progress gesture touches canvas coordinates.
//
// A line's ends are a style parameter, not a tool: the straight tool drafts a
// two-point mark whose cap style says what its tip looks like (an arrow today),
// so a line with a plain end and a line with an arrowhead are the same tool with
// different parameters. toolArrow keeps its identifier for the existing sessions
// and shortcuts; the rail names it 直線.
type tacticalTool int

const (
	toolPan tacticalTool = iota
	toolRuler
	toolPen
	toolArrow
	toolEraser
)

// toolSpec is one toolbar entry: the tool, its accessible name, the state key
// that keeps its element identity across frames, and the tooltip. The button
// face itself is an icon and the name is never painted as text. The name is the
// clean tool name: the shortcut lives in KeyShortcuts (aria-keyshortcuts) and in
// the tooltip, not inside the accessible name, so a screen reader reads "フリー"
// rather than "フリー ディー" (I-13).
type toolSpec struct {
	tool  tacticalTool
	label string
	key   string
	title string
}

// tacticalTools is the rail's tool buttons, top to bottom, with the same keys
// (V/M/D/A/E) and Japanese titles the WebView gives them: the pan/select tool
// first, then the two mark-making tools, then the ruler and the eraser. The
// straight tool is 直線, not 矢印: an arrowhead is the line's end cap, a style
// the mark carries, so a plain line and an arrow-tipped line are the same tool.
// Every tooltip names the shortcut and the double-press escape hatch: the same
// key twice (or a second click on the button) within toolDoubleClickWindow
// returns to 移動 (I-05).
var tacticalTools = []toolSpec{
	{toolPan, "移動", "tool-pan", "移動 / パン (V) · ドラッグで地図を移動、描画をクリックで選択・ドラッグで移動、Delete で削除"},
	{toolArrow, "直線", "tool-arrow", "直線（ドラッグで始点と終点を結ぶ） (A) · もう一度 A で移動に戻る"},
	{toolPen, "フリー", "tool-pen", "フリーハンド描画 (D) · もう一度 D で移動に戻る"},
	{toolRuler, "定規", "tool-ruler", "距離計測定規 (M) · ドラッグで距離を測定 (m) · もう一度 M で移動に戻る"},
	{toolEraser, "消しゴム", "tool-eraser", "消しゴム (E) · クリック/ドラッグで線や定規を個別消去 · もう一度 E で移動に戻る"},
}

// toolKey is a tool's keyboard shortcut: V/M/D/A/E in the rail's order. It is
// the one table both the screen's key handling and the buttons' KeyShortcuts
// (aria-keyshortcuts) read, so the two cannot disagree.
func toolKey(tool tacticalTool) ui.Key {
	switch tool {
	case toolRuler:
		return ui.KeyM
	case toolPen:
		return ui.KeyD
	case toolArrow:
		return ui.KeyA
	case toolEraser:
		return ui.KeyE
	default:
		return ui.KeyV
	}
}

// drawColorSpec is one swatch of the WebView's DRAW_COLORS.
type drawColorSpec struct {
	color string
	label string
}

// drawColors are the rail's four strokes — the built-in タクティカル palette's
// colours (drawpresets.go). Their labels are accessible names and tooltips only;
// the chip paints the color itself and a selected check.
var drawColors = []drawColorSpec{
	{"#facc15", "黄"},
	{"#38bdf8", "シアン"},
	{"#ef4444", "赤"},
	{"#ffffff", "白"},
}

// defaultDrawColor is the WebView's initial stroke colour.
const defaultDrawColor = "#facc15"

// The annotation kinds of session.TacticalAnnotation.Kind. A ruler is a mark
// too: its two points are the measurement's endpoints and its label is the saved
// read-out (session/ruler.go), so it shares the selection, eraser, undo and
// clear paths with every other drawing.
const (
	annotationKindPen   = "pen"
	annotationKindArrow = "arrow"
	annotationKindRuler = session.RulerMarkKind
)

const (
	// drawTolerance is how far, in canvas DIPs, the pointer may be from a
	// stroke or the ruler and still hit it (the renderer's hitTestDrawing
	// defaults to 10; the milestone asks for 10–12).
	drawTolerance = 11.0
	// selectionMoveMinCm is how far, in world centimetres, a pan-tool drag on a
	// selected drawing must travel before it counts as a move and records an
	// undo step (the WebView's `Math.hypot(dx, dy) > 10`).
	selectionMoveMinCm = 10.0
	// The WebView pointer handlers' thresholds, in world centimetres: a pen
	// stroke skips points nearer than 45 cm to the last one, and a stroke or
	// ruler shorter than its minimum is a click that is discarded rather than
	// committed.
	penMinSegmentCm   = 45.0
	strokeMinLengthCm = 40.0
	rulerMinLengthCm  = 25.0
	// freeSimplifyToleranceDIP is how far, in canvas DIPs, a freehand point may
	// sit from the line its neighbours span and still be dropped when the stroke
	// is committed (Douglas-Peucker). Two DIPs is below what the eye can see at
	// the stroke's weight, so a thinned stroke looks like the one drawn while a
	// long scribble stops growing the session file with every pointer sample.
	freeSimplifyToleranceDIP = 2.0
	// freeMaxPoints bounds a committed freehand stroke even when thinning keeps
	// the points, so one drag over a whole replay cannot write an unbounded
	// point list to the session file. The first and last points are always kept.
	freeMaxPoints = 512
	// maxDrawHistory is the WebView drawingHistory's MAX_HISTORY: undo steps
	// kept per open replay.
	maxDrawHistory = 50
)

// drawHitKind is what a hit test found under the pointer.
type drawHitKind uint8

const (
	drawHitNone drawHitKind = iota
	drawHitAnnotation
)

// drawHit identifies a drawing: the ID of the mark under the pointer, whether it
// is a stroke, an arrow or a ruler. The zero value is "nothing".
type drawHit struct {
	kind drawHitKind
	id   string
}

// valid reports whether the hit names a drawing.
func (h drawHit) valid() bool { return h.kind != drawHitNone }

// drawSnapshot is one undo/redo step: a round's drawings before an edit, as
// DrawSnapshot in src/app/drawingState.ts.
type drawSnapshot struct {
	annotations []session.TacticalAnnotation
	tokens      []tactical.BoardToken
	// boardTokens holds every step's tokens for strat-board edits that change
	// several steps at once (recolouring an agent syncs its abilities on all
	// steps). nil for replay snapshots.
	boardTokens [][]tactical.BoardToken
}

// drawingState is an open replay's tactical drawing layer: the selected tool
// and colour, the current round's marks in world coordinates, the in-progress
// gesture and the in-memory undo/redo history.
//
// It is embedded in replaySession (so the view reads p.tool and p.annotations
// directly) and its drawings are persisted under SessionData.Drawings keyed by
// the round index, exactly like the WebView app's drawingsByRound.
type drawingState struct {
	tool      tacticalTool
	drawColor string

	// drawStyle, drawWidth and drawPreset are the look the next mark takes: an
	// applied preset's style, width and ID (drawpresets.go), or nil / 0 / "" for
	// the tool's own default. Applying a preset writes them and choosing another
	// drawing tool clears them, so the draft generator can read the next look
	// through this state instead of knowing about presets at all.
	drawStyle  *session.AnnotationStyle
	drawWidth  float64
	drawPreset string

	// lastToolClick and lastToolClickAt implement the Valoplant-style
	// double-click escape hatch: clicking the same drawing tool twice
	// quickly returns to the default pan/select tool. lastToolKey and
	// lastToolKeyAt are the keyboard form of the same gesture (the same
	// tool's key pressed twice), kept separate so a pointer double-click
	// and a key double-press do not consume each other.
	lastToolClick   tacticalTool
	lastToolClickAt time.Time
	lastToolKey     tacticalTool
	lastToolKeyAt   time.Time

	// annotations are the current round's drawings, in world centimetres, the
	// same values the session stores for it: pen strokes, straight marks and
	// ruler measurements alike.
	annotations []session.TacticalAnnotation
	// draft is the pen/arrow/ruler being dragged, drawn but not yet committed.
	draft *session.TacticalAnnotation

	// drawRound is the round index whose drawings are loaded, or -1 before the
	// first frame prepares a round.
	drawRound int

	// Gesture state: drawActive during a pen/arrow/ruler drag, drawKind what it
	// draws, drawStartWorld where it began; erasing marks an eraser drag and
	// erasePushed that it already recorded its undo step.
	drawActive     bool
	drawKind       tacticalTool
	drawStartWorld [2]float64
	erasing        bool
	erasePushed    bool

	// eraseHover is the drawing the eraser highlights under the pointer.
	eraseHover drawHit

	// selected is the drawing the pan tool selected: it is highlighted, a drag
	// on it moves it and Delete/Backspace removes it, as the WebView's
	// selectedDrawing does. The zero value means nothing is selected.
	selected drawHit
	// moveActive marks a pan-tool drag on the selected drawing: moveStart is
	// the world point it began at, and moveFrom the round's drawings as they
	// were before the drag — the state each move translates from, and the undo
	// step one committed drag records.
	moveActive  bool
	moveStart   [2]float64
	moveFrom    drawSnapshot
	moveChanged bool

	// undo and redo are the per-open-replay history (not persisted, as in the
	// WebView).
	undo []drawSnapshot
	redo []drawSnapshot

	// sess is the replay's persisted session: its custom names, hypotheses,
	// note annotations and every round's drawings. Kept whole so a save never
	// drops a field this milestone does not edit.
	sess session.SessionData
	// saveErr is the last load/save error, shown in the toolbar.
	saveErr string
	// pendingSave asks the frame pass to write the session to disk. The
	// gesture handlers only record that the drawings changed, so the UI thread
	// pays one small disk write per frame rather than one per pointer event.
	pendingSave bool

	// onDrawingsChanged is the App's sharing hook (share.go): it runs after a
	// committed drawing change and after a round switch, so a shared room
	// republishes the board. It is nil for a session no room follows (an
	// export snapshot or a hand-built test session).
	onDrawingsChanged func()
	// onShareOps is the App's co-editing hook (share.go): it runs after a
	// committed drawing change with the round key and the round's marks before
	// the change, so the App can turn the difference into ops for the room's
	// op log. It is nil when the session is not attached to a shared room.
	onShareOps func(round string, before, after []session.TacticalAnnotation)
}

// annotationSeq numbers annotations made in this process, so two made in the
// same nanosecond still get distinct IDs.
var annotationSeq atomic.Uint64

// newAnnotationID returns a stable ID for a new annotation. The WebView uses
// `ann-${Date.now()}`; the process-wide counter keeps IDs unique even for two
// strokes committed within one clock tick.
func newAnnotationID() string {
	return "ann-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" +
		strconv.FormatUint(annotationSeq.Add(1), 36)
}

// cloneAnnotation deep-copies an annotation, so an undo snapshot or a saved
// round never shares its points with the live drawing. The v2 style is copied
// too: a later preset change must not rewrite a mark that was already saved.
func cloneAnnotation(a session.TacticalAnnotation) session.TacticalAnnotation {
	out := a
	out.Points = append([][2]float64(nil), a.Points...)
	if a.Style != nil {
		style := *a.Style
		out.Style = &style
	}
	return out
}

// cloneAnnotations deep-copies a round's annotations; empty stays nil.
func cloneAnnotations(in []session.TacticalAnnotation) []session.TacticalAnnotation {
	if len(in) == 0 {
		return nil
	}
	out := make([]session.TacticalAnnotation, len(in))
	for i := range in {
		out[i] = cloneAnnotation(in[i])
	}
	return out
}

// worldDist is the distance between two world points, in centimetres.
func worldDist(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

// currentMarkStyle is the v2 style and width a new mark is drafted with, and the
// one place a mark's look is decided: the tools say what geometry they draw,
// never how it is painted. An applied line preset (drawpresets.go) wins — its
// dash, caps and width are the look the user chose for the next stroke — and
// with none, the straight tool drafts the v1 arrow's look unchanged (a solid
// line whose tip carries the arrowhead) and the freehand tool a solid line with
// no caps, because an arrowhead on a scribble would change every freehand mark.
func (p *replaySession) currentMarkStyle(tool tacticalTool) (session.AnnotationStyle, float64) {
	if p.drawStyle != nil {
		return *p.drawStyle, p.drawWidth
	}
	style := session.AnnotationStyle{
		Dash:     session.DashSolid,
		StartCap: session.CapNone,
		EndCap:   session.CapArrow,
	}
	if tool == toolPen {
		style.EndCap = session.CapNone
	}
	return style, 0
}

// simplifyFreehand thins a freehand stroke's world points with Douglas-Peucker,
// so a committed stroke keeps its shape without keeping every pointer sample.
// The perpendicular distance is measured in canvas DIPs: the tolerance is a
// screen distance, and projecting each point through the current viewport gives
// exactly what the eye judges. The stroke's first and last points are always
// kept, and the result is capped at freeMaxPoints.
func (p *replaySession) simplifyFreehand(points [][2]float64) [][2]float64 {
	if len(points) <= 2 || p.mapAsset == nil {
		return points
	}
	vp := p.viewport()
	return tactical.SimplifyFreehand(points, func(wx, wy float64) (float64, float64) {
		return vp.worldToCanvas(p.mapAsset, p.rotation, wx, wy)
	}, freeSimplifyToleranceDIP, freeMaxPoints)
}

func simplifyDouglasPeucker(points [][2]float64, first, last int, tolerance float64, keep []bool) {
	tactical.SimplifyDouglasPeucker(points, first, last, tolerance, keep)
}

func capFreehandPoints(points [][2]float64, max int) [][2]float64 {
	return tactical.CapPoints(points, max)
}

// roundKey is the session Drawings key of the round showing: the round index as
// a decimal string, matching the WebView's String(currentRoundIdx).
func (p *replaySession) roundKey() string {
	return strconv.Itoa(p.roundIndex)
}

// shareRoundKey is the key the shared board uses for the round showing. A strat
// board shows steps rather than rounds, and its steps are keyed by index in the
// same decimal form (shareSnapshot publishes them that way), so the op log and
// the snapshot agree on the key.
func (p *replaySession) shareRoundKey() string {
	if p.stratBoard != nil {
		return strconv.Itoa(p.stratStepIdx)
	}
	return p.roundKey()
}

// viewport is the map square laid out in the canvas with the user's zoom and
// pan applied.
func (p *replaySession) viewport() mapViewport {
	return newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
}

// canvasToWorldAt maps a pointer position local to the map box to world
// centimetres, or reports false when there is no map to unproject.
func (p *replaySession) canvasToWorldAt(localX, localY float32) ([2]float64, bool) {
	if p.mapAsset == nil {
		return [2]float64{}, false
	}
	vp := p.viewport()
	return vp.canvasToWorld(p.mapAsset, p.rotation,
		float64(p.mapBounds.X)+float64(localX), float64(p.mapBounds.Y)+float64(localY))
}

// hitTestAt returns the drawing under a pointer position local to the map box.
// A hidden 定規 layer is not clickable: its marks are left out of the test, so a
// click there selects the stroke underneath (or nothing) rather than a
// measurement the user cannot see.
func (p *replaySession) hitTestAt(localX, localY float32) drawHit {
	if p.mapAsset == nil || p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return drawHit{}
	}
	marks := p.annotations
	if !p.showRuler() {
		marks = make([]session.TacticalAnnotation, 0, len(p.annotations))
		for _, ann := range p.annotations {
			if ann.Kind != annotationKindRuler {
				marks = append(marks, ann)
			}
		}
	}
	return hitTestDrawings(p.viewport(), p.mapAsset, p.rotation, marks,
		float64(p.mapBounds.X)+float64(localX), float64(p.mapBounds.Y)+float64(localY), drawTolerance)
}

// hitTestDrawings finds the mark within tolerance canvas DIPs of a canvas point,
// as hitTestDrawing in src/lib/renderer.ts does: the most-recent mark wins, and
// an arrow also hits near its tip. A ruler is an ordinary mark here — the legacy
// single-measurement slot is empty on the native side.
func hitTestDrawings(
	vp mapViewport,
	m *assets.MapAsset,
	rotation int,
	annotations []session.TacticalAnnotation,
	x, y, tolerance float64,
) drawHit {
	res := tactical.HitTestDrawings(annotations, nil, func(wx, wy float64) (float64, float64) {
		return vp.worldToCanvas(m, rotation, wx, wy)
	}, x, y, tolerance)
	switch res.Kind {
	case tactical.HitAnnotation:
		return drawHit{kind: drawHitAnnotation, id: res.ID}
	default:
		return drawHit{}
	}
}

func distToSegment(px, py, ax, ay, bx, by float64) float64 {
	return tactical.DistToSegment(px, py, ax, ay, bx, by)
}

// hasDrawings reports whether the round has any mark to undo or clear.
func (p *replaySession) hasDrawings() bool {
	if len(p.annotations) > 0 {
		return true
	}
	if step := p.currentStratStep(); step != nil && len(step.Tokens) > 0 {
		return true
	}
	return false
}

// canUndo reports whether the in-memory history has a step to undo.
func (p *replaySession) canUndo() bool { return len(p.undo) > 0 }

// canRedo reports whether the in-memory history has a step to redo.
func (p *replaySession) canRedo() bool { return len(p.redo) > 0 }

// snapshot is the current drawing state as an undo step.
func (p *replaySession) snapshot() drawSnapshot {
	snap := drawSnapshot{annotations: p.cloneAnnotations()}
	if step := p.currentStratStep(); step != nil {
		snap.tokens = tactical.CloneTokens(step.Tokens)
	}
	if p.stratBoard != nil {
		snap.boardTokens = make([][]tactical.BoardToken, len(p.stratBoard.Steps))
		for i := range p.stratBoard.Steps {
			snap.boardTokens[i] = tactical.CloneTokens(p.stratBoard.Steps[i].Tokens)
		}
	}
	return snap
}

// cloneAnnotations is the drawing state's deep copy of its annotations.
func (p *replaySession) cloneAnnotations() []session.TacticalAnnotation {
	return cloneAnnotations(p.annotations)
}

// pushUndo records the current state as the step an undo returns to, dropping
// the redo history, as pushUndoSnapshot in src/app/drawingHistory.ts does.
func (p *replaySession) pushUndo() { p.pushUndoWith(p.snapshot()) }

// pushUndoWith records snap, which the caller built before mutating the state.
func (p *replaySession) pushUndoWith(snap drawSnapshot) {
	p.undo = append(p.undo, snap)
	if len(p.undo) > maxDrawHistory {
		p.undo = p.undo[len(p.undo)-maxDrawHistory:]
	}
	p.redo = nil
}

// applySnapshot restores an undo/redo step and drops anything in progress,
// including the pan tool's selection, as the WebView's undo does.
func (p *replaySession) applySnapshot(snap drawSnapshot) {
	p.cancelGesture()
	p.clearSelection()
	p.annotations = cloneAnnotations(snap.annotations)
	if step := p.currentStratStep(); step != nil {
		step.Tokens = tactical.CloneTokens(snap.tokens)
		p.clearStratTokenSelection()
	}
	if p.stratBoard != nil && len(snap.boardTokens) == len(p.stratBoard.Steps) {
		for i := range p.stratBoard.Steps {
			p.stratBoard.Steps[i].Tokens = tactical.CloneTokens(snap.boardTokens[i])
		}
	}
	p.eraseHover = drawHit{}
}

// undoDrawing reverts the last committed change and persists the result.
func (p *replaySession) undoDrawing() bool {
	if len(p.undo) == 0 {
		return false
	}
	prev := p.undo[len(p.undo)-1]
	p.undo = p.undo[:len(p.undo)-1]
	p.redo = append(p.redo, p.snapshot())
	p.applySnapshot(prev)
	p.commitDrawing()
	return true
}

// redoDrawing re-applies the last undone change and persists the result.
func (p *replaySession) redoDrawing() bool {
	if len(p.redo) == 0 {
		return false
	}
	next := p.redo[len(p.redo)-1]
	p.redo = p.redo[:len(p.redo)-1]
	p.undo = append(p.undo, p.snapshot())
	p.applySnapshot(next)
	p.commitDrawing()
	return true
}

// clearDrawings removes every mark of the round — strokes, arrows and the
// ruler alike — undoably.
func (p *replaySession) clearDrawings() bool {
	if !p.hasDrawings() {
		return false
	}
	p.cancelGesture()
	p.clearSelection()
	p.pushUndo()
	p.annotations = nil
	if step := p.currentStratStep(); step != nil {
		step.Tokens = []tactical.BoardToken{}
		p.clearStratTokenSelection()
	}
	p.draft = nil
	p.eraseHover = drawHit{}
	p.commitDrawing()
	return true
}

// eraseHit deletes the hit mark, recording an undo step when push is set (the
// first deletion of an eraser drag pushes one, as the WebView's snapshotPushed
// does for the rest of the drag). Deleting the selected drawing also drops the
// selection, as eraseDrawingHitAt does.
func (p *replaySession) eraseHit(hit drawHit, push bool) bool {
	if !hit.valid() {
		return false
	}
	if push {
		p.pushUndo()
	}
	kept := make([]session.TacticalAnnotation, 0, len(p.annotations))
	for _, ann := range p.annotations {
		if ann.ID != hit.id {
			kept = append(kept, ann)
		}
	}
	p.annotations = kept
	if p.eraseHover == hit {
		p.eraseHover = drawHit{}
	}
	if p.selected == hit {
		p.clearSelection()
	}
	p.commitDrawing()
	return true
}

// eraseAt erases whatever drawing lies under a pointer position local to the
// map box.
func (p *replaySession) eraseAt(localX, localY float32, push bool) bool {
	return p.eraseHit(p.hitTestAt(localX, localY), push)
}

// clearSelection drops the pan tool's selection.
func (p *replaySession) clearSelection() { p.selected = drawHit{} }

// beginSelectionMove selects a drawing and starts moving it from a world point,
// as pointerDown's pan branch does in src/app/pointerHandlers.ts: the round's
// drawings are copied for the drag's undo step, and every move translates the
// selection from that copy.
func (p *replaySession) beginSelectionMove(hit drawHit, world [2]float64) bool {
	if !hit.valid() {
		return false
	}
	p.cancelGesture()
	p.selected = hit
	p.moveActive = true
	p.moveStart = world
	p.moveFrom = p.snapshot()
	p.moveChanged = false
	p.dragging = false
	return true
}

// moveSelectionTo translates the selected drawing so it follows the pointer,
// as pointerMove's moveDrawing branch does: the delta is taken from the world
// point the drag started at and applied to the pre-drag drawings, so every
// point moves by exactly the drag's world delta. It reports whether the drag
// has travelled far enough to count as a move (the WebView's 10 cm threshold).
//
// A ruler moves by its two endpoints like any other mark; its stored label stays
// right because a translation does not change the measured distance.
func (p *replaySession) moveSelectionTo(world [2]float64) bool {
	if !p.moveActive {
		return false
	}
	dx := world[0] - p.moveStart[0]
	dy := world[1] - p.moveStart[1]
	if worldDist(p.moveStart, world) > selectionMoveMinCm {
		p.moveChanged = true
	}
	if p.selected.kind != drawHitAnnotation {
		return false
	}
	moved := false
	annotations := cloneAnnotations(p.moveFrom.annotations)
	for i := range annotations {
		if annotations[i].ID != p.selected.id {
			continue
		}
		moved = true
		for j := range annotations[i].Points {
			annotations[i].Points[j][0] += dx
			annotations[i].Points[j][1] += dy
		}
	}
	if !moved {
		return false
	}
	p.annotations = annotations
	return true
}

// endSelectionMove finishes a pan-tool move when the pointer is released: a
// drag that travelled records one undo step and saves the round, as
// finalizePointer's moveDrawing branch does, while a press that only selected
// (or a cancelled press) puts the drawings back exactly as they were.
func (p *replaySession) endSelectionMove(canceled bool) bool {
	if !p.moveActive {
		return false
	}
	p.moveActive = false
	from := p.moveFrom
	p.moveFrom = drawSnapshot{}
	changed := p.moveChanged
	p.moveChanged = false
	if canceled || !changed {
		p.annotations = cloneAnnotations(from.annotations)
		return true
	}
	p.pushUndoWith(from)
	p.commitDrawing()
	return true
}

// cancelSelectionMove abandons a pan-tool move in progress and puts the round's
// drawings back as they were before the drag, without recording an undo step.
func (p *replaySession) cancelSelectionMove() {
	if !p.moveActive {
		return
	}
	p.moveActive = false
	p.annotations = cloneAnnotations(p.moveFrom.annotations)
	p.moveFrom = drawSnapshot{}
	p.moveChanged = false
}

// deleteSelected removes the selected drawing, undoably, and saves the round: the
// Delete/Backspace shortcut, as deleteSelectedDrawing in src/app/drawingHistory.ts.
func (p *replaySession) deleteSelected() bool {
	if p.selectedTokenID != "" {
		return p.deleteSelectedStratToken()
	}
	if !p.selected.valid() {
		return false
	}
	p.cancelSelectionMove()
	hit := p.selected
	return p.eraseHit(hit, true)
}

// commitDrawing records the round's marks in the loaded session and asks the
// frame pass to save it. A round with nothing left drops its key, as the
// WebView's drawingsByRound does. The v1 ruler slot is not written: a
// measurement is saved as a mark like every other drawing.
//
// The round's state before this commit is handed to the sharing hook, so a
// single undo step, move, erase, clear, round switch or undo becomes exactly the
// ops the shared room needs.
func (p *replaySession) commitDrawing() {
	if p.sess.Drawings == nil {
		p.sess.Drawings = map[string]session.RoundDrawing{}
	}
	key := p.shareRoundKey()
	before := p.sess.Drawings[key].Annotations
	if !p.hasDrawings() {
		delete(p.sess.Drawings, key)
	} else {
		p.sess.Drawings[key] = session.RoundDrawing{Annotations: p.cloneAnnotations()}
	}
	p.pendingSave = true
	p.shareCommitted(key, before)
	p.drawingsChanged()
}

// shareCommitted reports one committed drawing change to the sharing hook. The
// after slice is the live p.annotations, so the hook may rewrite a restored
// mark's ID before it is compared with before.
func (p *replaySession) shareCommitted(round string, before []session.TacticalAnnotation) {
	if p.onShareOps == nil {
		return
	}
	p.onShareOps(round, before, p.annotations)
}

// drawingsChanged reports a committed drawing change (or a round switch) to the
// app's sharing hook, so a spectator's page follows the host.
func (p *replaySession) drawingsChanged() {
	if p.onDrawingsChanged != nil {
		p.onDrawingsChanged()
	}
}

// adoptRound loads the drawings saved for round index ri, clearing the undo
// history as the WebView's per-round sync does: history is in memory for the
// open replay, never persisted. The round's drawings replace the previous
// round's, so the pan tool's selection goes with them.
//
// The stored round is normalized on the way in, so a session written by an older
// build (or a hand-built one) shows its v1 ruler as a ruler mark.
func (p *replaySession) adoptRound(ri int) {
	p.drawRound = ri
	p.cancelGesture()
	p.clearSelection()
	p.eraseHover = drawHit{}
	p.undo = nil
	p.redo = nil
	if rd, ok := p.sess.Drawings[strconv.Itoa(ri)]; ok {
		session.NormalizeDrawing(&rd)
		p.annotations = cloneAnnotations(rd.Annotations)
	} else {
		p.annotations = nil
	}
	p.drawingsChanged()
}

// setTool selects a drawing tool. Switching tools abandons the gesture in
// progress, forgets the eraser highlight and drops the pan tool's selection, so
// a drawing tool never acts on a stroke the pan tool had selected. Leaving the
// pan tool also drops the player hover, so a drawing tool never shows the pan
// tool's tooltip.
func (p *replaySession) setTool(tool tacticalTool) {
	if tool != toolPan {
		p.stratArmed = nil
		p.stratPlacing = false
		p.clearStratTokenSelection()
	}
	if p.tool == tool {
		return
	}
	p.cancelGesture()
	p.clearSelection()
	p.tool = tool
	if tool == toolArrow || tool == toolPen || tool == toolRuler {
		p.lastDrawTool = tool
	}
	p.eraseHover = drawHit{}
	p.dragging = false
	if tool != toolPan {
		p.clearHover()
	}
}

// setAndPersistTool applies a tool to the open replay and remembers it as the
// app state, so a tool chosen through the line context bar or the S/G shortcuts
// comes back after a restart exactly like one chosen on the rail. It keeps the
// current line style (those paths switch within the line family), unlike
// selectTool, which drops a preset that no longer matches the chosen tool.
func (a *App) setAndPersistTool(p *replaySession, tool tacticalTool) {
	if p == nil {
		return
	}
	p.setTool(tool)
	a.settings.tool = p.tool
	a.saveNativeState()
}

// cancelGesture abandons the gesture in progress: the draft stroke or the
// half-dragged ruler is dropped, and a pan-tool drag on a selected drawing
// returns the drawings to their pre-drag state.
func (p *replaySession) cancelGesture() {
	p.cancelSelectionMove()
	p.drawActive = false
	p.drawKind = toolPan
	p.drawStartWorld = [2]float64{}
	p.draft = nil
	p.erasing = false
	p.erasePushed = false
}

// beginDraw starts the gesture of the active drawing tool at a pointer position
// local to the map box.
func (p *replaySession) beginDraw(localX, localY float32) bool {
	if p.mapAsset == nil || p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return false
	}
	world, ok := p.canvasToWorldAt(localX, localY)
	if !ok {
		return false
	}
	p.cancelGesture()
	switch p.tool {
	case toolEraser:
		// The press belongs to the eraser even when it hits nothing: taking it
		// keeps the drag's moves and release coming to the map, so dragging
		// across a stroke erases it as the WebView does.
		p.erasing = true
		if p.eraseAt(localX, localY, true) {
			p.erasePushed = true
		}
		return true
	case toolRuler:
		// The ruler drafts a measurement mark exactly as the straight tool
		// drafts a line: the press is the start, the pointer's moves the end,
		// and the label is the read-out of the distance between them. Nothing
		// is committed until the release, so a click or a cancel leaves the
		// round's measurements untouched.
		p.drawActive = true
		p.drawKind = toolRuler
		p.drawStartWorld = world
		draft := session.NewRulerMark(world, world)
		draft.Label = session.RulerLabelForWeapon(world, world, p.rulerWeapon)
		draft.ID = newAnnotationID()
		p.draft = &draft
		return true
	case toolPen, toolArrow:
		// The straight tool drafts a two-point mark — the press and the pointer
		// as it is now — while the freehand tool grows the same draft by
		// appending moved-to points; both end as the same mark shape with a
		// different style (currentMarkStyle). The draft carries the look it was
		// started with, including the preset it came from: applying another
		// preset afterwards must not rewrite a mark already begun.
		kind := annotationKindPen
		if p.tool == toolArrow {
			kind = annotationKindArrow
		}
		style, width := p.currentMarkStyle(p.tool)
		p.drawActive = true
		p.drawKind = p.tool
		p.drawStartWorld = world
		lbl := ""
		if p.lineShowDist {
			lbl = session.RulerLabelForWeapon(world, world, p.rulerWeapon)
		}
		p.draft = &session.TacticalAnnotation{
			ID:       newAnnotationID(),
			Kind:     kind,
			Color:    p.drawColor,
			Label:    lbl,
			Points:   [][2]float64{world, world},
			V:        session.AnnotationVersion,
			Width:    width,
			Style:    &style,
			PresetID: p.drawPreset,
		}
		return true
	}
	return false
}

// moveDraw extends the gesture in progress (or the eraser) with a pointer move.
func (p *replaySession) moveDraw(ev ui.InputEvent) bool {
	if p.tool == toolEraser {
		if ev.Button != 0 {
			return p.updateEraseHover(ev.X, ev.Y)
		}
		if !p.erasing {
			return false
		}
		hit := p.hitTestAt(ev.X, ev.Y)
		if !hit.valid() {
			return false
		}
		p.eraseHit(hit, !p.erasePushed)
		p.erasePushed = true
		return true
	}
	if !p.drawActive || ev.Button != 0 {
		return false
	}
	world, ok := p.canvasToWorldAt(ev.X, ev.Y)
	if !ok {
		return false
	}
	switch p.drawKind {
	case toolRuler:
		// The measurement keeps exactly two points and the label follows the
		// pointer, so the read-out on screen is the one that gets saved.
		if p.draft != nil {
			if p.rulerFreehand {
				if len(p.draft.Points) == 0 {
					p.draft.Points = [][2]float64{p.drawStartWorld, world}
				} else {
					last := p.draft.Points[len(p.draft.Points)-1]
					if worldDist(last, world) >= penMinSegmentCm {
						p.draft.Points = append(p.draft.Points, world)
					}
				}
				p.draft.Label = session.RulerLabelForPoints(p.draft.Points, p.rulerWeapon)
			} else {
				p.draft.Points = [][2]float64{p.drawStartWorld, world}
				p.draft.Label = session.RulerLabelForWeapon(p.drawStartWorld, world, p.rulerWeapon)
			}
		}
		return true
	case toolArrow:
		// The straight tool keeps exactly two points: the press and wherever
		// the pointer is now. Intermediate moves are dropped, not appended, so
		// the committed mark's geometry is the line between its ends.
		if p.draft != nil {
			p.draft.Points = [][2]float64{p.drawStartWorld, world}
			if p.lineShowDist {
				p.draft.Label = session.RulerLabelForWeapon(p.drawStartWorld, world, p.rulerWeapon)
			}
		}
		return true
	case toolPen:
		if p.draft == nil || len(p.draft.Points) == 0 {
			return false
		}
		last := p.draft.Points[len(p.draft.Points)-1]
		if worldDist(last, world) < penMinSegmentCm {
			return false
		}
		p.draft.Points = append(p.draft.Points, world)
		if p.lineShowDist {
			p.draft.Label = session.RulerLabelForPoints(p.draft.Points, p.rulerWeapon)
		}
		return true
	}
	return false
}

// endDraw commits or discards the gesture when the pointer is released, as
// finalizePointer in src/app/pointerHandlers.ts does: a click is not a drawing,
// and a committed change is saved.
func (p *replaySession) endDraw(ev ui.InputEvent) bool {
	if ev.Canceled {
		if p.erasing || p.drawActive {
			p.cancelGesture()
			return true
		}
		return false
	}
	if p.erasing {
		p.erasing = false
		p.erasePushed = false
		return true
	}
	if !p.drawActive {
		return false
	}
	p.drawActive = false
	kind := p.drawKind
	p.drawKind = toolPan
	switch kind {
	case toolRuler:
		draft := p.draft
		p.draft = nil
		if draft == nil || len(draft.Points) < 2 ||
			session.RulerLengthCm(draft.Points[0], draft.Points[1]) <= rulerMinLengthCm {
			// A click, not a measurement: the round's earlier measurement (if
			// any) stays exactly as it was.
			return true
		}
		p.pushUndo()
		p.annotations = replaceRulerMark(p.annotations, *draft)
		p.commitDrawing()
	case toolPen, toolArrow:
		draft := p.draft
		p.draft = nil
		if draft == nil || len(draft.Points) < 2 {
			return true
		}
		if draft.Kind == annotationKindPen {
			// A freehand stroke keeps only the points its shape needs when it
			// is committed; a straight mark already has exactly its two ends.
			draft.Points = p.simplifyFreehand(draft.Points)
		}
		if p.lineShowDist {
			draft.Label = session.RulerLabelForPoints(draft.Points, p.rulerWeapon)
		}
		first := draft.Points[0]
		last := draft.Points[len(draft.Points)-1]
		if worldDist(first, last) <= strokeMinLengthCm && len(draft.Points) <= 3 {
			return true
		}
		p.pushUndo()
		p.annotations = append(p.annotations, *draft)
		p.commitDrawing()
	}
	return true
}

// replaceRulerMark puts mark into the round in place of the round's earlier
// measurement. The ruler tool measures one distance at a time — a new drag
// replaces the previous measurement, as the single-measurement ruler it replaces
// always did — while the ruler is still an ordinary mark for selection, erasing,
// undo and clearing. The measurement sorts first, which is the lowest hit
// priority: a stroke drawn over it keeps winning the click, as before.
func replaceRulerMark(annotations []session.TacticalAnnotation, mark session.TacticalAnnotation) []session.TacticalAnnotation {
	kept := make([]session.TacticalAnnotation, 0, len(annotations)+1)
	for _, ann := range annotations {
		if ann.Kind != annotationKindRuler {
			kept = append(kept, ann)
		}
	}
	return append([]session.TacticalAnnotation{mark}, kept...)
}

// updateEraseHover points the eraser highlight at whatever drawing is under the
// pointer and reports whether it changed, so the view repaints only then.
func (p *replaySession) updateEraseHover(localX, localY float32) bool {
	hit := p.hitTestAt(localX, localY)
	if hit == p.eraseHover {
		return false
	}
	p.eraseHover = hit
	return true
}

// sessionData reads a replay's persisted session, with a clean empty one when the
// replay has none yet and a reason when the file cannot be read or parsed. It is
// the read half of loadSession, split out so an open can run it on its background
// goroutine (openasync.go) and only the adoption stays on the UI thread.
func (a *App) sessionData(id string) (session.SessionData, string) {
	if a.sessions == nil {
		return session.SessionData{Drawings: map[string]session.RoundDrawing{}}, ""
	}
	data, err := a.sessions.Get(id)
	if err != nil {
		// A corrupt session file must not keep the replay from opening: the
		// drawing layer starts empty and the toolbar shows what went wrong.
		return session.SessionData{Drawings: map[string]session.RoundDrawing{}},
			"セッションの読み込みに失敗しました: " + err.Error()
	}
	return data, ""
}

// loadSession reads the replay's persisted session — every round's drawings and
// the custom names, hypotheses and note annotations saved beside them — so the
// drawing layer starts from what the app has stored for this replay. The open
// paths read it in the background and assign the result in adoptOpenedReplay;
// this synchronous form is for a session built by hand.
func (a *App) loadSession(p *replaySession) {
	p.drawRound = -1
	p.drawColor = defaultDrawColor
	p.sess, p.saveErr = a.sessionData(p.id)
}

// saveSession writes the replay's session data, drawings included, to disk. The
// view calls it from its frame pass after a committed drawing change, so the
// small write happens once per change rather than once per pointer event. A
// failure is shown in the toolbar (saveErr) and surfaced once as a toast: the
// drawing change is not undone, and repeating the notice for every later change
// would only nag.
func (a *App) saveSession(p *replaySession) {
	if a.sessions == nil || p.id == "" {
		return
	}
	if p.sess.Drawings == nil {
		p.sess.Drawings = map[string]session.RoundDrawing{}
	}
	saved, err := a.sessions.Save(p.id, p.sess)
	if err != nil {
		p.saveErr = "セッションの保存に失敗しました: " + err.Error()
		a.notifyOnce(toastError, "session-save:"+p.id,
			"セッションの保存に失敗しました", err.Error())
		return
	}
	p.saveErr = ""
	p.sess = saved
	a.clearNotifyOnce("session-save:" + p.id)
}
