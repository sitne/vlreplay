package nativeui

// The icon refresh's design tests: the rotate control no longer shares its
// glyph with the job tray's refresh action, the ±5 s seeks now carry the same
// optical weight as play/pause, and every transport icon sits on the 24-unit
// grid. They are the assertions the visual review asked for, so a later edit
// cannot quietly undo the approved shapes.

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// iconInkPixels returns the icon's painted pixels at size×size. A pixel counts
// as ink when it is at least half opaque, so the antialiased fringe does not
// inflate the count.
func iconInkPixels(icon *ui.SVG, size int) []bool {
	img := icon.Image(size, size, color.White)
	ink := make([]bool, size*size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			ink[y*size+x] = a >= 0x8000
		}
	}
	return ink
}

// countInk counts the set pixels of an ink mask.
func countInk(ink []bool) int {
	n := 0
	for _, painted := range ink {
		if painted {
			n++
		}
	}
	return n
}

// TestRotateIconIsNotTheRefreshIcon pins the icon refresh's first rule: the
// map rotation is a compass, and the refresh action keeps the circular arrow.
// At 16 px the two must not read as the same glyph; the preview measured an ink
// IoU of 0.33 and 44 % different pixels, so IoU < 0.6 (or, equivalently, more
// than 20 % different pixels) leaves ample room for renderer differences while
// still rejecting a return to the arc arrow.
func TestRotateIconIsNotTheRefreshIcon(t *testing.T) {
	const size = 16
	rotate := iconInkPixels(uiIconRotate, size)
	refresh := iconInkPixels(uiIconRefresh, size)
	rotateInk, refreshInk := countInk(rotate), countInk(refresh)
	if rotateInk == 0 || refreshInk == 0 {
		t.Fatalf("a glyph painted nothing at %d px: rotate=%d refresh=%d", size, rotateInk, refreshInk)
	}
	intersection, union, different := 0, 0, 0
	for i := range rotate {
		if rotate[i] || refresh[i] {
			union++
		}
		switch {
		case rotate[i] && refresh[i]:
			intersection++
		case rotate[i] != refresh[i]:
			different++
		}
	}
	iou := float64(intersection) / float64(union)
	diffRate := float64(different) / float64(size*size)
	t.Logf("rotate vs refresh at %d px: ink %d/%d, IoU %.2f, different %.0f%%",
		size, rotateInk, refreshInk, iou, diffRate*100)
	if iou >= 0.6 && diffRate <= 0.20 {
		t.Errorf("the compass and the refresh arrow read as the same %d px glyph (IoU %.2f, different %.0f%%); want IoU < 0.6 or more than 20%% different",
			size, iou, diffRate*100)
	}
}

// TestSeekIconsHoldThePlayPauseInk pins the second rule: the ±5 s seeks keep
// play/pause's optical weight at 16 px. The approved A variant measured 50 ink
// px against play's 44 and pause's 60, so the mean of the pair is the baseline
// and ±20 % is the tolerance the review agreed on.
func TestSeekIconsHoldThePlayPauseInk(t *testing.T) {
	const size = 16
	play := countInk(iconInkPixels(uiIconPlay, size))
	pause := countInk(iconInkPixels(uiIconPause, size))
	if play == 0 || pause == 0 {
		t.Fatalf("play/pause painted nothing at %d px: play=%d pause=%d", size, play, pause)
	}
	baseline := float64(play+pause) / 2
	t.Logf("play/pause ink at %d px: %d/%d (mean %.1f)", size, play, pause, baseline)
	for _, tc := range []struct {
		name string
		icon *ui.SVG
	}{
		{"seek-back", uiIconSeekBack},
		{"seek-forward", uiIconSeekForward},
	} {
		got := countInk(iconInkPixels(tc.icon, size))
		ratio := float64(got) / baseline
		t.Logf("%s ink at %d px: %d (%.0f%% of the play/pause mean)", tc.name, size, got, ratio*100)
		if ratio < 0.8 || ratio > 1.2 {
			t.Errorf("%s paints %d ink px at %d px, %.0f%% of the play/pause mean (%.1f); want within ±20%%",
				tc.name, got, size, ratio*100, baseline)
		}
	}
}

// TestTransportIconsUseThe24ViewBox pins the third rule: the round steps and
// the ±5 s seeks share the transport's 24-unit square, so the icon box no
// longer changes width when the seek pair replaces the round pair.
func TestTransportIconsUseThe24ViewBox(t *testing.T) {
	for _, tc := range []struct {
		name string
		icon *ui.SVG
	}{
		{"prev-round", uiIconPrevRound},
		{"next-round", uiIconNextRound},
		{"seek-back", uiIconSeekBack},
		{"seek-forward", uiIconSeekForward},
	} {
		w, h := tc.icon.Size()
		if w != 24 || h != 24 {
			t.Errorf("%s viewBox is %g×%g, want 24×24", tc.name, w, h)
		}
	}
}
