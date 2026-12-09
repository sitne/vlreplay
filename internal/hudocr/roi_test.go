package hudocr

import (
	"image"
	"sort"
	"strings"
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
		{"right card 1 money", layout.RightCards[0].Money, image.Rect(1592, 618, 1680, 642)},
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

func TestVCT2026LayoutAllCellsAtBroadcastResolutions(t *testing.T) {
	frames := []struct {
		name   string
		width  int
		height int
	}{
		{"720p", 1280, 720},
		{"1080p", 1920, 1080},
		{"1440p", 2560, 1440},
	}
	for _, resolution := range frames {
		t.Run(resolution.name, func(t *testing.T) {
			layout := VCT2026()
			frame := image.Rect(0, 0, resolution.width, resolution.height)
			cells := layout.Cells()
			if len(cells) != 5+2*5*9 {
				t.Fatalf("Cells returned %d rectangles, want %d", len(cells), 5+2*5*9)
			}

			containers := make(map[string]bool, 10)
			for _, cards := range [][5]CardROIs{layout.LeftCards, layout.RightCards} {
				for _, card := range cards {
					containers[card.Card.Name] = true
				}
			}
			names := make(map[string]bool, len(cells))
			leaf := make([]ROIRect, 0, len(cells)-len(containers))
			for _, cell := range cells {
				if cell.Name == "" {
					t.Fatal("a layout rectangle has no name")
				}
				if names[cell.Name] {
					t.Fatalf("duplicate rectangle name %q", cell.Name)
				}
				names[cell.Name] = true
				if cell.X < 0 || cell.Y < 0 || cell.X+cell.W > 1 || cell.Y+cell.H > 1 {
					t.Fatalf("%s escapes the source frame: %v", cell.Name, cell)
				}
				if cell.W <= 0 || cell.H <= 0 {
					t.Fatalf("%s has a non-positive size: %v", cell.Name, cell)
				}
				if !containers[cell.Name] {
					leaf = append(leaf, cell)
				}
				bounds := cell.Bounds(frame)
				if bounds.Empty() || !bounds.In(frame) {
					t.Fatalf("%s bounds %v are not inside %v", cell.Name, bounds, frame)
				}
			}
			if len(leaf) != 85 {
				t.Fatalf("leaf cells = %d, want 85 after the 10 card containers", len(leaf))
			}

			for _, side := range []struct {
				name  string
				cards [5]CardROIs
			}{{"left", layout.LeftCards}, {"right", layout.RightCards}} {
				for index, card := range side.cards {
					cardBounds := card.Card.Bounds(frame)
					for _, child := range []ROIRect{
						card.Portrait, card.Name, card.Armor, card.HP,
						card.HPBar, card.Ult, card.Weapon, card.Money,
					} {
						if bounds := child.Bounds(frame); !bounds.In(cardBounds) {
							t.Errorf("%s card %d %s bounds %v escape card %v",
								side.name, index+1, child.Name, bounds, cardBounds)
						}
					}
				}
			}

			for i := 0; i < len(leaf); i++ {
				for j := i + 1; j < len(leaf); j++ {
					a := leaf[i].Bounds(frame)
					b := leaf[j].Bounds(frame)
					if rectsOverlap(a, b) && !intentionalROIOverlap(leaf[i].Name, leaf[j].Name) {
						t.Errorf("%s %v overlaps %s %v without a documented reason",
							leaf[i].Name, a, leaf[j].Name, b)
					}
				}
			}
		})
	}
}

func rectsOverlap(a, b image.Rectangle) bool {
	return a.Min.X < b.Max.X && b.Min.X < a.Max.X &&
		a.Min.Y < b.Max.Y && b.Min.Y < a.Max.Y
}

// intentionalROIOverlap lists the measured boxes that share pixels by design:
// the fallback top bar covers the top-bar fields, the round label touches the
// timer, and the money box reaches into the weapon box on the same card.
func intentionalROIOverlap(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	if b == "topbar" {
		return a == "score.left" || a == "score.right" || a == "round" || a == "timer"
	}
	if a == "round" && b == "timer" {
		return true
	}
	return strings.HasSuffix(a, ".money") && strings.HasSuffix(b, ".weapon") &&
		strings.TrimSuffix(a, ".money") == strings.TrimSuffix(b, ".weapon")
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
