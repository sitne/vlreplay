package nativeui

// Tests for the replay top bar's P2 parity work — HUD-1 (coloured source badge
// and the custom > library > "map · ラウンド n/N" title ladder), HUD-14 (the
// visible ↻ 90° rotate control, whose rotation the map itself shows) — HUD-2
// (the inline title rename, which drives the real application in its own file,
// topbar_rename_test.go) — and the size-driven label ladder of RESP-3, plus the
// A11Y-2 label/role sweep over the bar's controls. The rotation read-out, the
// map/round subtitle and the screen-header palette button the design audit
// deleted (F-02/F-10/F-11) are asserted absent here.
//
// The ladder and badge tests build the bar on its own, over a hand-made app and
// session, so they run without a replay of the local library; the rotate-repaint
// and full-screen ladder tests drive a real replay through the shared dialog
// harness and skip when the library is empty.

import (
	"image"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// topBarTestSession is a session with the fields the top bar reads — a map, a
// source, a round — and no bundle, so the title, badge and rotate control can be
// rendered without a replay file.
func topBarTestSession() *replaySession {
	return &replaySession{
		id:           "replay-test",
		mapName:      "Lotus",
		source:       library.SourceVLRR,
		roundNumber:  3,
		roundCount:   12,
		focusedSlot:  focusNone,
		pendingFocus: focusKeep,
		hoverSlot:    focusNone,
		speedText:    "1x",
	}
}

// topBarTester renders only the replay top bar in a window of width×height, so a
// resize really round-trips through Context.Size.
func topBarTester(a *App, p *replaySession, width, height int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		c.SetTheme(a.theme)
		a.replayTopBar(c, p)
	}, width, height)
}

// TestReplayTitleLadderFallsBackToMapAndRound checks HUD-1's title ladder: with
// no title at all the bar names the map and the round showing, the library's
// generated title wins over that fallback, and the user's custom title wins over
// the library's. The replay id is never the title.
func TestReplayTitleLadderFallsBackToMapAndRound(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	tt := topBarTester(a, p, 1280, 200)
	tt.Frame()

	if want := "Lotus · ラウンド 3/12"; !tt.HasText(want) {
		t.Errorf("the fallback title %q is missing; texts: %q", want, tt.Texts())
	}
	if tt.HasText(p.id) {
		t.Errorf("the bar shows the replay id %q as its title", p.id)
	}

	// The library's own title wins over the fallback.
	p.title = "ライブラリのタイトル"
	tt.Frame()
	if !tt.HasText("ライブラリのタイトル") {
		t.Errorf("the library title is not shown; texts: %q", tt.Texts())
	}
	if tt.HasText("Lotus · ラウンド 3/12") {
		t.Errorf("the fallback is still shown beside the library title")
	}

	// The custom title wins over the library's, from the library entry.
	a.items = []library.ReplaySummary{{
		ID:          p.id,
		Title:       "ライブラリのタイトル",
		CustomTitle: "大会リプレイ",
	}}
	tt.Frame()
	if !tt.HasText("大会リプレイ") {
		t.Errorf("the custom title is not shown; texts: %q", tt.Texts())
	}
	if tt.HasText("ライブラリのタイトル") {
		t.Errorf("the library title is shown beside the custom title; texts: %q", tt.Texts())
	}
}

// TestReplayFallbackTitleFormat checks the fallback's wording for a replay with
// no map name and for one with no round count, as TopHud.tsx formats it.
func TestReplayFallbackTitleFormat(t *testing.T) {
	cases := []struct {
		name string
		p    *replaySession
		want string
	}{
		{"map and round count", &replaySession{mapName: "Ascent", roundNumber: 2, roundCount: 9}, "Ascent · ラウンド 2/9"},
		{"no map", &replaySession{roundNumber: 1, roundCount: 3}, "リプレイ · ラウンド 1/3"},
		{"no rounds", &replaySession{mapName: "Haven"}, "Haven · ラウンド 1"},
		{"nothing", &replaySession{}, "リプレイ · ラウンド 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replayFallbackTitle(tc.p); got != tc.want {
				t.Errorf("replayFallbackTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestReplaySourceBadgeLabelsAndColours checks HUD-1's coloured source badge:
// each source renders its library badge label, named as ソース: <label> for
// assistive technology and explained in its tooltip, and painted in the
// source's own colour (steel for vlrr, violet for v2t, amber for an import).
func TestReplaySourceBadgeLabelsAndColours(t *testing.T) {
	cases := []struct {
		source library.ReplaySource
		label  string
		hex    string
		tip    string
	}{
		{library.SourceVLRR, "VRF", "#7dd3fc", ".vrf リプレイバンドル"},
		{library.SourceV2T, "VOD", "#c4b5fd", "VLR.gg の試合情報と VOD から抽出したリプレイ"},
		{library.SourceImported, "インポート", "#fcd34d", "手動で取り込んだ JSON リプレイ"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got, _ := sourceBadge(tc.source); got != tc.label {
				t.Fatalf("sourceBadge label = %q, want %q", got, tc.label)
			}
			if got := sourceBadgeDescription(tc.source); got != tc.tip {
				t.Errorf("sourceBadgeDescription = %q, want %q", got, tc.tip)
			}

			// The badge shows its label by the title, with a clear accessible
			// name and the explanation as its description.
			a := hudTestApp(t)
			p := topBarTestSession()
			p.source = tc.source
			tt := topBarTester(a, p, 1600, 200)
			tt.Frame()
			if !tt.HasText(tc.label) {
				t.Fatalf("the badge does not show %q; texts: %q", tc.label, tt.Texts())
			}
			info, ok := tt.Access("ソース: " + tc.label)
			if !ok {
				t.Fatalf("the badge has no accessible name; access: %+v", tt.AccessAll())
			}
			if info.Description != tc.tip {
				t.Errorf("the badge's description = %q, want %q", info.Description, tc.tip)
			}

			// The badge paints in the source's colour: render it alone, where
			// no other element can share the hue, and count its pixels.
			img := ui.Render(func(c *ui.Context) {
				c.SetTheme(a.theme)
				ui.Box(c).Fill().Background(ui.Hex(colorBGDeep)).Children(func() {
					a.sourceBadgeView(c, tc.source)
				})
			}, 160, 40, 1)
			if img == nil {
				t.Fatal("ui.Render returned no frame")
			}
			want := parseColor(tc.hex, ui.Color{})
			if got := countPixelsWhere(img, img.Bounds(), func(r, g, b uint8) bool {
				return nearChannel(r, want.R) && nearChannel(g, want.G) && nearChannel(b, want.B)
			}); got == 0 {
				t.Errorf("the badge painted no pixels in its colour %s", tc.hex)
			}
		})
	}
}

// nearChannel reports whether a painted colour channel is the wanted one, with
// the room antialiasing leaves.
func nearChannel(got, want uint8) bool {
	d := int(got) - int(want)
	return d > -30 && d < 30
}

// TestRotateControlRotatesMap checks HUD-14: the ↻ 90° button turns the map a
// quarter turn on top of its canonical orientation and four presses return it.
// The map itself shows the rotation, so there is no degree read-out beside it
// (design audit F-10).
func TestRotateControlRotatesMap(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.canonicalRotation, p.rotation = 0, 0
	tt := topBarTester(a, p, 1280, 200)
	tt.Frame()

	if !tt.HasText("90°") {
		t.Fatalf("the top bar has no ↻ 90° rotate button; texts: %q", tt.Texts())
	}
	if _, ok := tt.Find(rotateButtonName); !ok {
		t.Fatalf("the rotate button is not named %q; texts: %q", rotateButtonName, tt.Texts())
	}
	if tt.HasText("回転 0°") {
		t.Errorf("the top bar still paints a rotation read-out; texts: %q", tt.Texts())
	}
	for turn := 1; turn <= 4; turn++ {
		if err := tt.Click(rotateButtonName); err != nil {
			t.Fatalf("click %s (turn %d): %v", rotateButtonName, turn, err)
		}
		tt.Frame()
		want := (turn % 4) * 90
		if p.rotation != want {
			t.Fatalf("rotation after %d presses = %d, want %d", turn, p.rotation, want)
		}
		if wantUser := (turn % 4) * 90; p.userRotation != wantUser {
			t.Fatalf("user rotation after %d presses = %d, want %d", turn, p.userRotation, wantUser)
		}
		if tt.HasText("回転 " + strconv.Itoa(want) + "°") {
			t.Errorf("the top bar paints a rotation read-out after %d presses", turn)
		}
	}

	// A map whose canonical orientation is turned already: the button adds its
	// quarter turn on top of it.
	p.canonicalRotation, p.rotation, p.userRotation = 270, 270, 0
	tt.Frame()
	if err := tt.Click(rotateButtonName); err != nil {
		t.Fatalf("click %s on a 270° map: %v", rotateButtonName, err)
	}
	tt.Frame()
	if p.rotation != 0 || p.userRotation != 90 {
		t.Errorf("canonical 270 + one turn = rotation %d userRotation %d, want 0 and 90",
			p.rotation, p.userRotation)
	}
}

// TestRotateButtonRepaintsTheMappedCanvas checks the rotate button really
// redraws the map, not just the state: the canvas' own pixels change when it is
// pressed on a real replay.
func TestRotateButtonRepaintsTheMappedCanvas(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	p := a.rep
	before := cropPixels(tt.Image(), p.mapBounds)
	if err := tt.Click(rotateButtonName); err != nil {
		t.Fatalf("click %s: %v", rotateButtonName, err)
	}
	tt.Frame()
	wantRotation := (p.canonicalRotation + 90) % 360
	if p.rotation != wantRotation {
		t.Fatalf("rotation = %d after the button, want %d", p.rotation, wantRotation)
	}
	after := cropPixels(tt.Image(), p.mapBounds)
	if before == nil || after == nil || string(before) == string(after) {
		t.Error("the map canvas did not repaint after the rotate button")
	}
}

// cropPixels copies the pixels of img inside r, so a test can compare just the
// map canvas between two frames.
func cropPixels(img *image.RGBA, r ui.Rect) []byte {
	if img == nil || r.W <= 1 || r.H <= 1 {
		return nil
	}
	x0, y0 := int(r.X), int(r.Y)
	x1, y1 := int(r.X+r.W), int(r.Y+r.H)
	b := img.Bounds()
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	x1, y1 = min(x1, b.Max.X), min(y1, b.Max.Y)
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	out := make([]byte, 0, (x1-x0)*(y1-y0)*4)
	for y := y0; y < y1; y++ {
		i := img.PixOffset(x0, y)
		out = append(out, img.Pix[i:i+(x1-x0)*4]...)
	}
	return out
}

// TestReplayTopBarLabelLadder checks RESP-3 on the bar itself, on the app's one
// 960/1100/1280 scale (F-28): at 1600, 1280 and 1100 the DEF/ATK words show;
// below 1100 they and the HUD rows' secondary data go, while every control keeps
// a tooltip and an accessible name. The palette is the title bar's single icon
// button (design audit F-11), so the content bar has none.
func TestReplayTopBarLabelLadder(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.title = "ライブラリのタイトル"
	p.bundle = &replay.Bundle{}
	tt := topBarTester(a, p, 1600, 200)
	cases := []struct {
		width      int
		scoreWords bool
	}{
		{1600, true},
		{1280, true},
		{1100, true},
		{1024, false},
		{960, false},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.width), func(t *testing.T) {
			tt.SetSize(tc.width, 200)
			tt.Frame()

			if _, ok := tt.Find(rotateButtonName); !ok {
				t.Errorf("%d: the ↻ 90° rotate button is missing; texts: %q", tc.width, tt.Texts())
			}
			if _, ok := tt.Find("DEF"); ok != tc.scoreWords {
				t.Errorf("%d: DEF word shown=%v, want %v", tc.width, ok, tc.scoreWords)
			}
			if _, ok := tt.Find("ATK"); ok != tc.scoreWords {
				t.Errorf("%d: ATK word shown=%v, want %v", tc.width, ok, tc.scoreWords)
			}
			// The back control is the chevron at every width; its words stay in
			// the accessible name (F-12).
			if got := countAccessName(tt, ui.RoleButton, "ライブラリに戻る"); got != 1 {
				t.Errorf("%d: the back control named ライブラリに戻る appears %d times, want once",
					tc.width, got)
			}
			// Whatever the ladder hides stays reachable: the controls are still
			// there under their accessible names. The view reset is not in this
			// bar any more — it lives beside the zoom read-out it resets, in the
			// drawing rail's view block (toolrail.go, TestToolRailZoomReadoutAndReset).
			for _, name := range []string{"ライブラリに戻る", "マップを 90° 回転"} {
				if _, ok := tt.Access(name); !ok {
					t.Errorf("%d: the control named %q is missing from the access tree", tc.width, name)
				}
			}
		})
	}
}

// TestReplayLabelLadderAcrossWidths renders the whole replay screen at the
// widths of the one responsive scale (F-28) and checks the controls stay usable
// and on screen, the HUD no longer carries a column legend, and the deleted
// read-outs do not come back.
func TestReplayLabelLadderAcrossWidths(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1600, 900)
	round := a.rep.bundle.Rounds[0]
	a.rep.clock.seek(float64(round.ResetMs+round.EndMs)/2, tt.Now())
	cases := []struct{ width, height int }{
		{1600, 900}, {1280, 900}, {1100, 800}, {960, 700},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.width), func(t *testing.T) {
			tt.SetSize(tc.width, tc.height)
			tt.Frame()
			for _, want := range []string{rotateButtonName, "書き出し", "プレイヤー", "再生"} {
				r, ok := tt.Find(want)
				if !ok {
					t.Errorf("%d: %q is not laid out; texts: %q", tc.width, want, tt.Texts())
					continue
				}
				if r.X < -1 || r.Y < -1 || r.X+r.W > float32(tc.width)+1 || r.Y+r.H > float32(tc.height)+1 {
					t.Errorf("%d: %q is off screen at %+v", tc.width, want, r)
				}
			}
			if tt.HasText("回転 " + strconv.Itoa(a.rep.rotation) + "°") {
				t.Errorf("%d: the top bar still paints the rotation read-out", tc.width)
			}
			if _, ok := tt.Find("K/D/A   ULT   所持金"); ok {
				t.Errorf("%d: the HUD still shows its column legend", tc.width)
			}
			if b := a.rep.mapBounds; b.W <= 1 || b.H <= 1 {
				t.Errorf("%d: the map has no room: %+v", tc.width, b)
			}
		})
	}
}
