package scouting

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

func TestRenderDiagramPNG(t *testing.T) {
	points := []DiagramPoint{
		{Slot: 0, AgentName: "Fade", Team: "attacker", X: 1000, Y: 2000, Alive: true, Hp: 100},
		{Slot: 1, AgentName: "Viper", Team: "defender", X: -500, Y: 500, Alive: false},
	}
	spike := &DiagramSpike{Status: "planted", Site: "A", X: 0, Y: 0}
	first, err := RenderDiagramPNG(points, spike)
	if err != nil {
		t.Fatalf("RenderDiagramPNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(first))
	if err != nil {
		t.Fatalf("render output is not a PNG: %v", err)
	}
	if img.Bounds().Dx() != diagramWidth || img.Bounds().Dy() != diagramHeight {
		t.Fatalf("diagram size = %v, want %dx%d", img.Bounds(), diagramWidth, diagramHeight)
	}
	second, err := RenderDiagramPNG(points, spike)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("diagram rendering must be deterministic")
	}
	if _, err := RenderDiagramPNG(nil, nil); err == nil {
		t.Fatal("rendering nothing must fail")
	}
}

func TestRenderRoundDiagramWithoutMovementData(t *testing.T) {
	b := testBundle()
	if _, err := RenderRoundDiagram(b, 1, 0); err == nil {
		t.Fatal("expected an error: the hand-built bundle has no movement data")
	}
	if _, err := RenderRoundDiagram(b, 99, 0); err == nil {
		t.Fatal("expected an out-of-range round error")
	}
}

func TestSummarizeFrameIsCompact(t *testing.T) {
	carrier := 3
	remaining := 32.5
	site := "B"
	frame := &replay.FrameState{
		TMs:           12345,
		RoundPhase:    replay.PhasePlanted,
		ClockText:     "0:32",
		ScoreDefender: 5,
		ScoreAttacker: 4,
		Players: []replay.PlayerLiveState{
			{
				Player:   replay.Player{Slot: 0, AgentName: "Fade"},
				Team:     "attacker",
				Pose:     replay.Pose{X: 100, Y: 200, Valid: true},
				Hp:       80,
				Alive:    true,
				Weapon:   "Vandal",
				HasSpike: false,
			},
		},
		Spike: replay.LiveSpikeState{
			Status:           replay.SpikeStatusPlanted,
			Site:             &site,
			CarrierSlot:      &carrier,
			TimeRemainingSec: &remaining,
			Pos:              []float64{10, 20, 0},
		},
	}
	summary := summarizeFrame(frame, 7)
	if summary == nil {
		t.Fatal("summarizeFrame returned nil")
	}
	if summary.RoundNumber != 7 || summary.TMs != 12345 || summary.RoundPhase != string(replay.PhasePlanted) {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Spike.Site != "B" || len(summary.Spike.Pos) != 2 {
		t.Fatalf("unexpected spike summary: %+v", summary.Spike)
	}
	if len(summary.Players) != 1 || summary.Players[0].X != 100 || !summary.Players[0].PoseValid {
		t.Fatalf("unexpected player summary: %+v", summary.Players)
	}
}
