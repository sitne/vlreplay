package hudocr

import (
	"image"
	"sort"
	"testing"
)

func TestVCT2026LayoutAt1080p(t *testing.T) {
	layout := VCT2026()
	frame := image.Rect(0, 0, 1920, 1080)
	tests := []struct {
		name string
		rect ROIRect
		want image.Rectangle
	}{
		{"score.left", layout.LeftScore, image.Rect(800, 10, 854, 54)},
		{"score.right", layout.RightScore, image.Rect(1068, 10, 1122, 54)},
		{"round", layout.RoundLabel, image.Rect(918, 7, 1002, 28)},
		{"timer", layout.Timer, image.Rect(920, 26, 1000, 68)},
		{"topbar", layout.TopBarFallback, image.Rect(760, 0, 1160, 50)},
		{"left card 1 hp", layout.LeftCards[0].HP, image.Rect(280, 558, 326, 584)},
		{"left card 1 money", layout.LeftCards[0].Money, image.Rect(250, 618, 328, 642)},
		{"right card 5 hp", layout.RightCards[4].HP, image.Rect(1594, 982, 1640, 1008)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.rect.Bounds(frame); got != test.want {
				t.Fatalf("%s = %v, want %v", test.rect.Name, got, test.want)
			}
		})
	}
}

func TestVCT2026LayoutAt720p(t *testing.T) {
	layout := VCT2026()
	frame := image.Rect(0, 0, 1280, 720)
	// 1920x1080 coordinates scaled by 2/3 and rounded.
	tests := []struct {
		name string
		rect ROIRect
		want image.Rectangle
	}{
		{"score.left", layout.LeftScore, image.Rect(533, 7, 569, 36)},
		{"timer", layout.Timer, image.Rect(613, 17, 667, 45)},
		{"round", layout.RoundLabel, image.Rect(612, 5, 668, 19)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.rect.Bounds(frame); got != test.want {
				t.Fatalf("%s = %v, want %v", test.rect.Name, got, test.want)
			}
		})
	}
}

func TestVCT2026LayoutCellsStayInsideFrame(t *testing.T) {
	layout := VCT2026()
	cells := layout.Cells()
	if len(cells) != 5+2*5*9 {
		t.Fatalf("Cells returned %d rectangles, want %d", len(cells), 5+2*5*9)
	}
	names := make(map[string]bool, len(cells))
	for _, cell := range cells {
		if cell.Name == "" {
			t.Fatal("a layout rectangle has no name")
		}
		if names[cell.Name] {
			t.Fatalf("duplicate rectangle name %q", cell.Name)
		}
		names[cell.Name] = true
		if cell.W <= 0 || cell.H <= 0 {
			t.Fatalf("%s has a non-positive size: %v", cell.Name, cell)
		}
		for _, frame := range []image.Rectangle{
			image.Rect(0, 0, 1920, 1080),
			image.Rect(0, 0, 1280, 720),
			image.Rect(100, 200, 1380, 920), // non-zero origin
		} {
			bounds := cell.Bounds(frame)
			if bounds.Empty() {
				t.Fatalf("%s is empty in %v", cell.Name, frame)
			}
			if !bounds.In(frame) {
				t.Fatalf("%s bounds %v escape frame %v", cell.Name, bounds, frame)
			}
		}
	}

	// A stable order helps callers that log or cache the layout.
	order := make([]string, 0, len(cells))
	for _, cell := range cells {
		order = append(order, cell.Name)
	}
	if !sort.StringsAreSorted(order) {
		t.Logf("layout order is not alphabetical (not a failure): %v", order)
	}
}

func TestROIRectBoundsClampsToFrame(t *testing.T) {
	frame := image.Rect(0, 0, 100, 100)
	tests := []struct {
		name string
		rect ROIRect
	}{
		{"past right", ROIRect{Name: "right", X: 0.99, Y: 0.1, W: 0.5, H: 0.1}},
		{"past bottom", ROIRect{Name: "bottom", X: 0.1, Y: 0.99, W: 0.1, H: 0.5}},
		{"negative origin", ROIRect{Name: "negative", X: -0.5, Y: -0.5, W: 0.2, H: 0.2}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bounds := test.rect.Bounds(frame)
			if bounds.Empty() {
				t.Fatal("bounds are empty")
			}
			if !bounds.In(frame) {
				t.Fatalf("bounds %v escape %v", bounds, frame)
			}
		})
	}
}

func TestROIRectBoundsEmptyFrame(t *testing.T) {
	if got := (ROIRect{Name: "x", W: 0.1, H: 0.1}).Bounds(image.Rectangle{}); !got.Empty() {
		t.Fatalf("bounds = %v, want empty", got)
	}
}
