package nativeui

// Tests for the replay top bar's chrome (the UI-chrome pass): three groups on
// one 32-DIP line — the replay's identity, the match state and the actions —
// every control the same pill, the icon-only actions carrying their words in
// Labels and tooltips, the two painted-word actions the same pill as the icons,
// and the amber accent reserved for a current state (the open drawer, the turned
// map). The bar must keep that one line at the 1100×780 default window and at
// the 960×600 floor.

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// The top bar's icon-only controls keep the accessible names their glyph faces
// had (？ / ⚙), so the tests address the names rather than the characters the
// bar no longer paints.
const (
	helpButtonName     = "ショートカット一覧を開く"
	settingsButtonName = "表示設定を開く"
	rotateButtonName   = "マップを 90° 回転"
)

// topBarIconOnlyNames are the bar's icon-only controls: each is a 32×32 pill.
var topBarIconOnlyNames = []string{
	"ライブラリに戻る",
	"タイトルを変更",
	"プレイヤー",
	"リプレイを開く…",
	helpButtonName,
	settingsButtonName,
}

// topBarControlNames are the bar's controls in reading order: the identity
// group, then the state group, then the actions. The rotate control and the two
// labelled actions are not 32 wide, but every one of them is 32 high.
var topBarControlNames = []string{
	"ライブラリに戻る",
	"タイトルを変更",
	rotateButtonName,
	"プレイヤー",
	"リプレイを開く…",
	"共有",
	"書き出し",
	"分析",
	helpButtonName,
	settingsButtonName,
}

// TestReplayTopBarPillsShareOneLine checks the bar's one geometry: every control
// is 32 DIPs high with its vertical centre on the bar's centerline, the
// icon-only controls are 32 wide, and the two painted-word actions are wider but
// the same height. It checks the default window and the 960×600 floor.
func TestReplayTopBarPillsShareOneLine(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.bundle = &replay.Bundle{}
	for _, size := range []struct{ w, h int }{{1100, 780}, {960, 600}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			tt := topBarTester(a, p, size.w, size.h)
			tt.Frame()
			back, ok := tt.Access("ライブラリに戻る")
			if !ok {
				t.Fatalf("the back control is missing; texts: %q", tt.Texts())
			}
			centerY := back.Bounds.Y + back.Bounds.H/2
			if math.Abs(float64(back.Bounds.Y)) > 0.5 || math.Abs(float64(back.Bounds.H-topBarControlHeight)) > 0.5 {
				t.Errorf("the bar does not start its 32-high line at the top: back at %+v", back.Bounds)
			}
			for _, name := range topBarControlNames {
				info, ok := tt.Access(name)
				if !ok {
					t.Errorf("%q is missing from the bar; texts: %q", name, tt.Texts())
					continue
				}
				b := info.Bounds
				if math.Abs(float64(b.H-topBarControlHeight)) > 0.5 {
					t.Errorf("%q is %v high, want %d", name, b.H, topBarControlHeight)
				}
				if got := b.Y + b.H/2; math.Abs(float64(got-centerY)) > 0.5 {
					t.Errorf("%q sits on another row: its centre is %v, the bar's is %v", name, got, centerY)
				}
				if b.X < -1 || b.Y < -1 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
					t.Errorf("%q at %+v leaves the window", name, b)
				}
				if info.Description == "" {
					t.Errorf("%q has no tooltip", name)
				}
			}
			for _, name := range topBarIconOnlyNames {
				info, ok := tt.Access(name)
				if !ok {
					continue
				}
				if math.Abs(float64(info.Bounds.W-topBarControlHeight)) > 0.5 {
					t.Errorf("%q is %v wide, want the icon-only %d", name, info.Bounds.W, topBarControlHeight)
				}
			}
			for _, name := range []string{"共有", "書き出し", "分析", rotateButtonName} {
				info, ok := tt.Access(name)
				if !ok {
					continue
				}
				if info.Bounds.W <= topBarControlHeight {
					t.Errorf("%q is %v wide, want a painted word longer than the icon-only %d", name, info.Bounds.W, topBarControlHeight)
				}
			}
		})
	}
}

// TestReplayTopBarStateSegmentIsEvenlySpaced checks the state segment: the
// rotate control, the view reset and the score are the same distance apart, all
// 32 DIPs high inside the one capsule, and the score follows the view controls
// rather than trailing off after them.
func TestReplayTopBarStateSegmentIsEvenlySpaced(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.bundle = &replay.Bundle{}
	tt := topBarTester(a, p, 1100, 780)
	tt.Frame()

	rotate, ok := tt.Access(rotateButtonName)
	if !ok {
		t.Fatalf("the rotate control is missing; texts: %q", tt.Texts())
	}
	score, ok := tt.Access("スコア DEF 0 - ATK 0")
	if !ok {
		t.Fatalf("the score is missing; texts: %q", tt.Texts())
	}
	// The score row has no padding of its own, so its first child — the DEF
	// word at this width — starts where the row does.
	def, ok := tt.Find("DEF")
	if !ok {
		t.Fatalf("the wide window dropped the DEF word; texts: %q", tt.Texts())
	}

	gap := def.X - (rotate.Bounds.X + rotate.Bounds.W)
	if math.Abs(float64(gap-topBarControlGap)) > 0.5 {
		t.Errorf("the segment's gap is %v, want %d", gap, topBarControlGap)
	}
	if want := def.X + def.W + spaceXS; math.Abs(float64(score.Bounds.X-want)) > 0.5 {
		t.Errorf("the score number starts at %v, want %v after the DEF word", score.Bounds.X, want)
	}
	for name, b := range map[string]ui.Rect{"rotate": rotate.Bounds} {
		if math.Abs(float64(b.H-topBarControlHeight)) > 0.5 {
			t.Errorf("%s is %v high, want %d", name, b.H, topBarControlHeight)
		}
	}
	// The score's accessible box is the number's text, not the 32-high row it
	// sits in, so only its centerline is comparable.
	if center, bar := score.Bounds.Y+score.Bounds.H/2, rotate.Bounds.Y+rotate.Bounds.H/2; math.Abs(float64(center-bar)) > 0.5 {
		t.Errorf("the score's centre is %v, the state segment's is %v", center, bar)
	}
}

// TestReplayTopBarKeepsOneLineAtWindowSizes drives the real screen at the
// default window and the 960×600 floor and checks the bar stays one 32-high
// line: every control is inside the window, on that line, and above the map the
// bar leaves it.
func TestReplayTopBarKeepsOneLineAtWindowSizes(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1100, 780}, {960, 600}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			a, _ := portableCorpusApp(t)
			item := portableVLRR(t, a)
			if err := a.Open(item.ID); err != nil {
				t.Fatalf("Open(%q): %v", item.ID, err)
			}
			tt := ui.NewTester(a.View, size.w, size.h)
			tt.Frame()

			var top, bottom float32 = -1, 0
			for _, name := range topBarControlNames {
				info, ok := tt.Access(name)
				if !ok {
					t.Errorf("%q is missing at %dx%d; texts: %q", name, size.w, size.h, tt.Texts())
					continue
				}
				b := info.Bounds
				if b.X < -1 || b.Y < -1 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
					t.Errorf("%dx%d: %q at %+v leaves the window", size.w, size.h, name, b)
				}
				if top < 0 || b.Y < top {
					top = b.Y
				}
				if b.Y+b.H > bottom {
					bottom = b.Y + b.H
				}
			}
			if top >= 0 && bottom-top > topBarControlHeight+1 {
				t.Errorf("%dx%d: the bar spans %v DIPs of rows (top %v, bottom %v), want one %d-high line",
					size.w, size.h, bottom-top, top, bottom, topBarControlHeight)
			}
			if b := a.rep.mapBounds; b.W <= 0 || b.Y < bottom {
				t.Errorf("%dx%d: the map %+v does not start below the bar's bottom %v", size.w, size.h, b, bottom)
			}
		})
	}
}

// TestRotateControlAccentsTheTurnedMap pins the accent rule for the rotation:
// the rotate control is neutral on the canonical map, and while the map is
// turned the icon alone takes the amber, with the current angle in the tooltip
// rather than as a painted read-out (F-10).
func TestRotateControlAccentsTheTurnedMap(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.bundle = &replay.Bundle{}
	tt := topBarTester(a, p, 1100, 780)
	tt.Frame()

	info, ok := tt.Access(rotateButtonName)
	if !ok {
		t.Fatalf("the rotate control is missing; texts: %q", tt.Texts())
	}
	if strings.Contains(info.Description, "現在") {
		t.Errorf("the canonical map's rotate tooltip names an angle: %q", info.Description)
	}
	if got := countNearColor(tt.Image(), imgRect(info.Bounds), ui.Hex(colorAccent), 24); got != 0 {
		t.Errorf("the canonical map's rotate control paints %d accent pixels, want none", got)
	}

	if err := tt.Click(rotateButtonName); err != nil {
		t.Fatalf("click %s: %v", rotateButtonName, err)
	}
	tt.Frame()
	if p.userRotation != 90 {
		t.Fatalf("userRotation = %d after one click, want 90", p.userRotation)
	}
	info, ok = tt.Access(rotateButtonName)
	if !ok {
		t.Fatal("the rotate control vanished after the click")
	}
	if !strings.Contains(info.Description, "現在 90°") {
		t.Errorf("the turned map's rotate tooltip = %q, want the current angle", info.Description)
	}
	if got := countNearColor(tt.Image(), imgRect(info.Bounds), ui.Hex(colorAccent), 24); got == 0 {
		t.Error("the turned map's rotate control does not take the accent")
	}
}

// TestAnalysisPillAccentsTheOpenDrawer pins the accent rule for the selected
// control: the 分析 pill is the neutral card face while the drawer is closed and
// the amber face while it is open, and the toggle's pressed state agrees.
func TestAnalysisPillAccentsTheOpenDrawer(t *testing.T) {
	a := hudTestApp(t)
	p := topBarTestSession()
	p.bundle = &replay.Bundle{}
	tt := topBarTester(a, p, 1100, 780)
	tt.Frame()

	info, ok := tt.Access("分析")
	if !ok {
		t.Fatalf("the analysis toggle is missing; texts: %q", tt.Texts())
	}
	if info.Checked {
		t.Error("the closed drawer's toggle reads pressed")
	}
	if got := countNearColor(tt.Image(), imgRect(info.Bounds), ui.Hex(colorAccent), 24); got != 0 {
		t.Errorf("the closed drawer's 分析 pill paints %d accent pixels, want none", got)
	}
	if err := tt.Click("分析"); err != nil {
		t.Fatalf("click 分析: %v", err)
	}
	tt.Frame()
	if !a.drawer.open {
		t.Fatal("分析 did not open the drawer")
	}
	info, ok = tt.Access("分析")
	if !ok {
		t.Fatal("the analysis toggle vanished when the drawer opened")
	}
	if !info.Checked {
		t.Error("the open drawer's toggle does not read pressed")
	}
	if got := countNearColor(tt.Image(), imgRect(info.Bounds), ui.Hex(colorAccent), 24); got == 0 {
		t.Error("the open drawer's 分析 pill does not take the accent")
	}
	if err := tt.Click("分析"); err != nil {
		t.Fatalf("click 分析 again: %v", err)
	}
	tt.Frame()
	if a.drawer.open {
		t.Fatal("分析 did not close the drawer")
	}
	if info, _ = tt.Access("分析"); info.Checked {
		t.Error("the closed drawer's toggle still reads pressed")
	}
}
