package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/tactical"
)

func BenchmarkStratBoardDragPanFrame(b *testing.B) {
	h := newPickerHarness(&testing.T{})
	a := h.app
	seedStratTestAgents(a)
	board, err := a.CreateAndOpenStratBoard("Bench", "ascent", tactical.SideAttack)
	if err != nil {
		b.Fatal(err)
	}
	step := &board.Steps[0]
	for i := 0; i < 5; i++ {
		step.AddToken(tactical.BoardToken{Kind: tactical.TokenAgent, Team: "attacker", Label: "Jett", X: float64(i * 400), Y: float64(i * 200)})
		step.AddToken(tactical.BoardToken{Kind: tactical.TokenSmoke, Shape: tactical.ShapeCircle, X: float64(i*300 - 500), Y: 400, RadiusCm: 450})
	}
	step.AddToken(tactical.BoardToken{Kind: tactical.TokenWall, Shape: tactical.ShapeWall, X: -1000, Y: -500, EndX: 1200, EndY: 800})
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.panX = float64((i % 20) - 10)
		p.panY = float64(((i * 3) % 20) - 10)
		tt.Frame()
	}
}
