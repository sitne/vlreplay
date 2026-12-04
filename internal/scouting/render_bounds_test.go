package scouting

import (
	"math"
	"testing"
	"time"
)

// TestRenderDiagramRejectsNonFinitePositions pins the hang: an infinite
// coordinate used to make the grid loop spin forever (Inf <= Inf is always
// true), which blocked the MCP server with no timeout.
func TestRenderDiagramRejectsNonFinitePositions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		point DiagramPoint
	}{
		{name: "infinite x", point: DiagramPoint{Slot: 1, X: math.Inf(1)}},
		{name: "infinite y", point: DiagramPoint{Slot: 1, Y: math.Inf(-1)}},
		{name: "NaN", point: DiagramPoint{Slot: 1, X: math.NaN(), Y: 0}},
		{name: "absurd but finite", point: DiagramPoint{Slot: 1, X: 1e15, Y: 1e15}},
	} {
		done := make(chan error, 1)
		go func(p DiagramPoint) {
			_, err := RenderDiagramPNG([]DiagramPoint{p}, nil)
			done <- err
		}(tc.point)
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: rendered a diagram from an unusable position", tc.name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: RenderDiagramPNG did not return", tc.name)
		}
	}
}

// TestRenderDiagramKeepsUsablePositions checks the filter does not drop the
// real ones, and that a bad spike does not take a good point down with it.
func TestRenderDiagramKeepsUsablePositions(t *testing.T) {
	points := []DiagramPoint{
		{Slot: 0, X: 1000, Y: 2000, Team: "defender", Alive: true},
		{Slot: 1, X: 3000, Y: 4000, Team: "attacker", Alive: true},
	}
	png, err := RenderDiagramPNG(points, &DiagramSpike{X: math.Inf(1), Y: 0})
	if err != nil {
		t.Fatalf("RenderDiagramPNG: %v", err)
	}
	if len(png) == 0 {
		t.Fatal("no PNG was produced")
	}
}

// TestRenderDiagramRejectsEmptyInput keeps the existing contract for a diagram
// with nothing to draw.
func TestRenderDiagramRejectsEmptyInput(t *testing.T) {
	if _, err := RenderDiagramPNG(nil, nil); err == nil {
		t.Fatal("RenderDiagramPNG accepted an empty input")
	}
}
