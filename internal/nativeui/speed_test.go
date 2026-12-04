package nativeui

import "testing"

func TestPlaybackSpeedScalesAdvance(t *testing.T) {
	var c playbackClock
	c.setDuration(100_000)
	c.play(testTime(0))
	c.setSpeed(2, testTime(0))
	if got := c.advance(testTime(1000)); got != 2000 {
		t.Fatalf("2x after 1s = %v, want 2000", got)
	}
	c.setSpeed(0.5, testTime(1000)) // t = 2000, re-anchored
	if got := c.advance(testTime(2000)); got != 2500 {
		t.Fatalf("0.5x for 1s from 2000 = %v, want 2500", got)
	}
	c.pause(testTime(2000))
	before := c.T()
	c.setSpeed(4, testTime(3000))
	if c.T() != before {
		t.Fatalf("setSpeed on a paused clock moved %v -> %v", before, c.T())
	}
	if c.playbackSpeed() != 4 {
		t.Fatalf("playbackSpeed = %v, want 4", c.playbackSpeed())
	}
}

func TestParseSpeedLabel(t *testing.T) {
	for _, label := range playbackSpeedLabels {
		speed, ok := parseSpeedLabel(label)
		if !ok || speed <= 0 {
			t.Fatalf("parseSpeedLabel(%q) = %v, %v", label, speed, ok)
		}
	}
	if _, ok := parseSpeedLabel("fast"); ok {
		t.Fatal("parseSpeedLabel accepted a non-numeric label")
	}
	if _, ok := parseSpeedLabel("0x"); ok {
		t.Fatal("parseSpeedLabel accepted zero")
	}
	if speed, ok := parseSpeedLabel("1.5x"); !ok || speed != 1.5 {
		t.Fatalf("1.5x = %v, %v", speed, ok)
	}
}
