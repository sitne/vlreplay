package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMapLegendExplainsVisionColours(t *testing.T) {
	got := mapLegendText(true)
	for _, want := range []string{"向き＝三角", "デス＝×", "視界＝扇", "DEF", "ATK"} {
		if !strings.Contains(got, want) {
			t.Fatalf("legend %q missing %q", got, want)
		}
	}
	if !strings.Contains(got, "DEF＝緑") || !strings.Contains(got, "ATK＝赤") {
		t.Fatalf("legend %q should label the fan colours as DEF＝緑 / ATK＝赤", got)
	}
}

func TestMapLegendOmitsVisionWhenLayerIsOff(t *testing.T) {
	got := mapLegendText(false)
	if !strings.Contains(got, "向き＝三角") || !strings.Contains(got, "デス＝×") {
		t.Fatalf("legend %q must keep orientation and death hints", got)
	}
	for _, unwanted := range []string{"視界", "DEF", "ATK"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("legend %q must not mention %q when the vision layer is off", got, unwanted)
		}
	}
}

func TestMapLegendPiecesUseTeamColours(t *testing.T) {
	pieces := mapLegendPieces(true)
	sawDef, sawAtk := false, false
	for _, piece := range pieces {
		switch piece.kind {
		case "defender":
			sawDef = true
			if piece.color != ui.Hex(colorDefender) {
				t.Fatalf("defender piece colour = %v, want %s", piece.color, colorDefender)
			}
		case "attacker":
			sawAtk = true
			if piece.color != ui.Hex(colorAttacker) {
				t.Fatalf("attacker piece colour = %v, want %s", piece.color, colorAttacker)
			}
		}
	}
	if !sawDef || !sawAtk {
		t.Fatalf("legend pieces must contain both team colours: %+v", pieces)
	}
}
