package nativeui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/decision2"
)

func newWorkspaceTestApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	a := newVODPreviewApp(t)
	p := a.rep
	// A real local proxy path makes workspaceHasVOD true without hitting the
	// network; the decoder will simply fail on this tiny dummy file in tests.
	dummy := filepath.Join(t.TempDir(), "proxy.mp4")
	if err := os.WriteFile(dummy, []byte("not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.bundle.SourceVODProxyFile = dummy
	a.beginWorkspaceForMatch(p)
	return a, ui.NewTester(a.View, 1200, 800)
}

func TestWorkspaceShowsMatchAndBoardTabsWithoutLeaving(t *testing.T) {
	a, tt := newWorkspaceTestApp(t)
	tt.Frame()
	if !a.workspace.active || a.workspace.layout != workspaceSplit {
		t.Fatalf("workspace active=%v layout=%v, want active split", a.workspace.active, a.workspace.layout)
	}
	for _, want := range []string{"WORKSPACE", "試合", "＋ ボード", "並べて表示", "地図を広く", "動画を広く"} {
		if !tt.HasText(want) {
			t.Errorf("workspace tab bar has no %q; texts: %q", want, tt.Texts())
		}
	}
	// Create a board from the current round: it becomes a linked Board document,
	// while the match session is kept beside it.
	if err := tt.Click("＋ ボード"); err != nil {
		t.Fatalf("click add board: %v", err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.stratBoard == nil {
		t.Fatal("add board did not open a board")
	}
	if a.workspace.match == nil || a.workspace.match.bundle == nil {
		t.Fatal("creating a board dropped the match document")
	}
	if a.workspace.match == a.rep {
		t.Fatal("the board should be the active document after creation")
	}
	if len(a.workspace.boards) != 1 {
		t.Fatalf("boards in workspace = %d, want 1", len(a.workspace.boards))
	}
	// Focus the document pane, then back to split; the match and board docs
	// remain loaded.
	if err := tt.Click("地図を広く"); err != nil {
		t.Fatalf("click document focus: %v", err)
	}
	tt.Frame()
	if a.workspace.layout != workspaceDocumentFocus {
		t.Fatalf("layout after 地図を広く = %v, want document focus", a.workspace.layout)
	}
	if err := tt.Click("並べて表示"); err != nil {
		t.Fatalf("click split: %v", err)
	}
	tt.Frame()
	if a.workspace.layout != workspaceSplit {
		t.Fatalf("layout after 並べて表示 = %v, want split", a.workspace.layout)
	}
	// Switching back to the match tab returns the original replay/VOD session,
	// not a newly constructed screen.
	if err := tt.Click("試合"); err != nil {
		t.Fatalf("click match tab: %v", err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.bundle == nil || a.rep.stratBoard != nil {
		t.Fatal("match tab did not activate the original match document")
	}
	if len(a.workspace.boards) != 1 {
		t.Fatalf("switching tabs lost the board document: boards=%d", len(a.workspace.boards))
	}
}

func TestWorkspaceVideoFocusHidesDocumentButKeepsItLoaded(t *testing.T) {
	a, tt := newWorkspaceTestApp(t)
	tt.Frame()
	if err := tt.Click("動画を広く"); err != nil {
		t.Fatalf("click VOD focus: %v", err)
	}
	tt.Frame()
	if a.workspace.layout != workspaceVideoFocus {
		t.Fatalf("layout = %v, want video focus", a.workspace.layout)
	}
	if a.rep == nil || a.rep.bundle == nil {
		t.Fatal("video focus dropped the match document")
	}
}

func TestCropWorkspaceHUD(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			frame.SetRGBA(x, y, color.RGBA{R: uint8(x % 251), G: uint8(y % 241), B: 7, A: 255})
		}
	}
	crop, ok := cropWorkspaceHUD(frame)
	if !ok || crop == nil {
		t.Fatal("cropWorkspaceHUD refused a 1280x720 frame")
	}
	if got, want := crop.Bounds().Dx(), 563; got != want {
		t.Errorf("crop width = %d, want %d (44%% of 1280)", got, want)
	}
	if got, want := crop.Bounds().Dy(), 115; got != want {
		t.Errorf("crop height = %d, want %d (16%% of 720)", got, want)
	}
	// The crop starts at x = 28% of the frame and copies the original pixels.
	if got, want := crop.RGBAAt(0, 0), frame.RGBAAt(358, 0); got != want {
		t.Errorf("top-left crop pixel = %v, want frame(358,0) = %v", got, want)
	}
	if _, ok := cropWorkspaceHUD(image.NewRGBA(image.Rect(0, 0, 20, 20))); ok {
		t.Error("cropWorkspaceHUD accepted a tiny frame")
	}
}

func TestAIHUDResultText(t *testing.T) {
	left, right, timer := 6, 8, 43
	d := &decision2.FrameDecision{
		IsLiveMatch: true, LiveProb: 0.99,
		LeftScore: &left, RightScore: &right, TimerSec: &timer,
		SpikePlanted: false, InputTokens: 2372, CostUSD: 0.000237,
	}
	got := aiHUDResultText(d)
	if !strings.Contains(got, "6-8") || !strings.Contains(got, "0:43") || !strings.Contains(got, "スパイクなし") {
		t.Errorf("AI HUD text = %q, want score 6-8, clock 0:43 and no spike", got)
	}
	if strings.Contains(got, "tok") || strings.Contains(got, "$") {
		t.Errorf("AI HUD text leaks developer telemetry: %q", got)
	}
	if text := aiHUDResultText(&decision2.FrameDecision{IsLiveMatch: false}); !strings.Contains(text, "試合画面ではありません") {
		t.Errorf("non-live AI text = %q", text)
	}
}

func TestWorkspaceDefaultVODShare(t *testing.T) {
	if got := workspaceDefaultVODShare(false); got != 46 {
		t.Errorf("match default VOD share = %v, want 46%%", got)
	}
	if got := workspaceDefaultVODShare(true); got != 38 {
		t.Errorf("board default VOD share = %v, want 38%%", got)
	}
}
