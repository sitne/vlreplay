package hudocr

import (
	"fmt"
	"image"
	"math"
)

// ROIRect is a named HUD rectangle stored as fractions of the frame. A layout
// measured at 1920x1080 therefore works unchanged at 1280x720 (and any other
// size) without keeping two pixel tables.
type ROIRect struct {
	// Name identifies the field, for example "timer" or "card.left.1.hp".
	Name string
	// X and Y are the top-left corner as fractions of the frame (0..1).
	X, Y float64
	// W and H are the size as fractions of the frame (0..1).
	W, H float64
}

// Bounds converts the fraction rectangle to pixels inside frame. The result is
// clamped to frame and is never empty while frame itself is non-empty.
func (r ROIRect) Bounds(frame image.Rectangle) image.Rectangle {
	if frame.Empty() {
		return image.Rectangle{}
	}
	width, height := frame.Dx(), frame.Dy()
	x0 := frame.Min.X + int(math.Round(r.X*float64(width)))
	y0 := frame.Min.Y + int(math.Round(r.Y*float64(height)))
	x1 := frame.Min.X + int(math.Round((r.X+r.W)*float64(width)))
	y1 := frame.Min.Y + int(math.Round((r.Y+r.H)*float64(height)))

	x0 = clamp(x0, frame.Min.X, frame.Max.X-1)
	y0 = clamp(y0, frame.Min.Y, frame.Max.Y-1)
	x1 = clamp(x1, x0+1, frame.Max.X)
	y1 = clamp(y1, y0+1, frame.Max.Y)
	return image.Rect(x0, y0, x1, y1)
}

// String formats the rectangle for error messages and test failures.
func (r ROIRect) String() string {
	return fmt.Sprintf("%s(%.5f,%.5f,%.5f,%.5f)", r.Name, r.X, r.Y, r.W, r.H)
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

// CardROIs groups the OCR-relevant rectangles of one player card. The layout
// mirrors v2t's VCT_2026_1080P profile; ability icons are omitted because they
// are images, not text.
type CardROIs struct {
	Card     ROIRect
	Portrait ROIRect
	Name     ROIRect
	Armor    ROIRect
	HP       ROIRect
	HPBar    ROIRect
	Ult      ROIRect
	Weapon   ROIRect
	Money    ROIRect
}

// Layout is a complete HUD region specification. Rectangles are fractions of
// the frame; SourceWidth x SourceHeight records the resolution the fractions
// were measured at so the numbers can be audited against the source profile.
type Layout struct {
	Name         string
	SourceWidth  int
	SourceHeight int

	LeftScore      ROIRect
	RightScore     ROIRect
	RoundLabel     ROIRect
	Timer          ROIRect
	TopBarFallback ROIRect
	LeftCards      [5]CardROIs
	RightCards     [5]CardROIs
}

// Cells returns every rectangle in the layout, including all player cards.
func (l Layout) Cells() []ROIRect {
	rects := []ROIRect{
		l.LeftScore,
		l.RightScore,
		l.RoundLabel,
		l.Timer,
		l.TopBarFallback,
	}
	for _, card := range l.LeftCards {
		rects = append(rects,
			card.Card, card.Portrait, card.Name, card.Armor, card.HP,
			card.HPBar, card.Ult, card.Weapon, card.Money,
		)
	}
	for _, card := range l.RightCards {
		rects = append(rects,
			card.Card, card.Portrait, card.Name, card.Armor, card.HP,
			card.HPBar, card.Ult, card.Weapon, card.Money,
		)
	}
	return rects
}

// VCT2026 returns the measured VCT 2026 broadcast HUD layout. The source
// coordinates come from v2t's hud/profile.py (VCT_2026_1080P).
func VCT2026() Layout {
	layout := Layout{
		Name:         "VCT_2026",
		SourceWidth:  1920,
		SourceHeight: 1080,
		LeftScore:    measured("score.left", 800, 10, 854, 54),
		RightScore:   measured("score.right", 1068, 10, 1122, 54),
		RoundLabel:   measured("round", 918, 7, 1002, 28),
		Timer:        measured("timer", 920, 26, 1000, 68),
		// Wider strip used when compact layouts move "ROUND N".
		TopBarFallback: measured("topbar", 760, 0, 1160, 50),
	}
	for index := 0; index < 5; index++ {
		layout.LeftCards[index] = cardROIs("left", index)
		layout.RightCards[index] = cardROIs("right", index)
	}
	return layout
}

// cardROIs mirrors v2t's _build_card. y0 moves by 106 px per player card.
func cardROIs(side string, index int) CardROIs {
	y0 := 552 + 106*index
	h := 96
	name := func(field string) string {
		return fmt.Sprintf("card.%s.%d.%s", side, index+1, field)
	}
	if side == "left" {
		return CardROIs{
			Card:     measured(name("card"), 16, y0, 328, y0+h),
			Portrait: measured(name("portrait"), 18, y0+2, 74, y0+34),
			Name:     measured(name("name"), 78, y0+6, 232, y0+32),
			Armor:    measured(name("armor"), 244, y0+6, 278, y0+30),
			HP:       measured(name("hp"), 280, y0+6, 326, y0+32),
			HPBar:    measured(name("hpbar"), 76, y0+34, 324, y0+41),
			Ult:      measured(name("ult"), 21, y0+44, 67, y0+90),
			Weapon:   measured(name("weapon"), 196, y0+44, 284, y0+74),
			Money:    measured(name("money"), 250, y0+66, 328, y0+90),
		}
	}
	return CardROIs{
		Card:     measured(name("card"), 1592, y0, 1904, y0+h),
		Portrait: measured(name("portrait"), 1846, y0+2, 1902, y0+34),
		Name:     measured(name("name"), 1688, y0+6, 1842, y0+32),
		Armor:    measured(name("armor"), 1642, y0+6, 1676, y0+30),
		HP:       measured(name("hp"), 1594, y0+6, 1640, y0+32),
		HPBar:    measured(name("hpbar"), 1596, y0+34, 1844, y0+41),
		Ult:      measured(name("ult"), 1853, y0+44, 1899, y0+90),
		Weapon:   measured(name("weapon"), 1636, y0+44, 1724, y0+74),
		Money:    measured(name("money"), 1592, y0+66, 1670, y0+90),
	}
}

// measured converts a rectangle measured on the 1920x1080 source frame into
// fractions. Keeping the source values visible makes the layout auditable
// against v2t's profile.py.
func measured(name string, x1, y1, x2, y2 int) ROIRect {
	const (
		sourceWidth  = 1920.0
		sourceHeight = 1080.0
	)
	return ROIRect{
		Name: name,
		X:    float64(x1) / sourceWidth,
		Y:    float64(y1) / sourceHeight,
		W:    float64(x2-x1) / sourceWidth,
		H:    float64(y2-y1) / sourceHeight,
	}
}
