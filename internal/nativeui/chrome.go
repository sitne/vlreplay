package nativeui

// The replay top bar's chrome (the UI-chrome pass). The bar is three groups on
// one 32-DIP line — the replay's identity, the match state, and the actions —
// and every control in it is the same pill instead of the text buttons, icon
// buttons and Unicode glyphs it used to mix.
//
// Two faces share the geometry. An icon-only control is a 32×32 round pill with
// a neutral icon and a hover fill: its word lives in the Label and the tooltip,
// never on the face (F-39). A labelled pill (書き出し / 分析) is the card fill
// with a hairline, so a word that has to be painted still reads as the same
// 32-high, fully rounded control. The amber accent is reserved for a control
// that shows a current state — the open analysis drawer, and the rotate icon
// while the map is turned away from its canonical orientation.

import "github.com/egoist/mygo/ui"

const (
	// topBarControlHeight is the one height of every control in the bar, so the
	// three groups and the score all sit on the same line.
	topBarControlHeight = 32
	// topBarControlRadius is a full pill: half the control's height.
	topBarControlRadius = topBarControlHeight / 2
	// topBarControlIcon is the icon size inside an icon-only control.
	topBarControlIcon = 16
	// topBarControlGap is the space between the controls of one group.
	topBarControlGap = 6
	// topBarTextPadX is the horizontal padding of a pill with a painted word.
	topBarTextPadX = 12
	// topBarIconPadX is the horizontal padding of an icon-and-word pill.
	topBarIconPadX = 10
)

// topBarIconButton builds one icon-only control of the bar: a 32×32 pill, the
// icon in the muted text colour until the pointer is on it, and the name in the
// accessible label and the tooltip. It is deliberately borderless at rest, so
// the actions read as one row of neutral icons rather than a row of chips.
func topBarIconButton(c *ui.Context, key any, icon *ui.SVG, label, tooltip string) ui.Element {
	button := ui.Button(c.Key(key), "").
		Size(topBarControlHeight, topBarControlHeight).
		Padding(0).
		Radius(topBarControlRadius).
		Background(ui.Transparent).
		Border(0, ui.Transparent).
		TextColor(ui.Hex(colorTextMuted)).
		Label(label).
		Tooltip(tooltip)
	if button.Hovered() {
		button.Background(ui.Hex(colorBGHover)).TextColor(ui.Hex(colorText))
	}
	button.Children(func() {
		ui.Icon(c, icon).Size(topBarControlIcon, topBarControlIcon)
	})
	return button
}

// topBarIconPill builds the one icon-and-word pill of the state group (the
// rotate control): the same 32-high round pill, its icon and its word in the
// neutral text colour until the pointer is on it. accentIcon paints the icon in
// the accent while the map is turned away from its canonical orientation; it is
// a state colour, not a primary action, so only the icon wears it.
func topBarIconPill(c *ui.Context, key any, icon *ui.SVG, word, label, tooltip string, accentIcon bool) ui.Element {
	pill := ui.Button(c.Key(key), "").
		Height(topBarControlHeight).
		Padding(0, topBarIconPadX).
		Gap(topBarControlGap).
		Radius(topBarControlRadius).
		Background(ui.Transparent).
		Border(0, ui.Transparent).
		Label(label).
		Tooltip(tooltip)
	iconColor, wordColor := ui.Hex(colorTextMuted), ui.Hex(colorTextMuted)
	if accentIcon {
		iconColor = ui.Hex(colorAccent)
	}
	if pill.Hovered() {
		pill.Background(ui.Hex(colorBGHover))
		if !accentIcon {
			iconColor = ui.Hex(colorText)
		}
		wordColor = ui.Hex(colorText)
	}
	pill.Children(func() {
		ui.Icon(c, icon).Size(topBarControlIcon, topBarControlIcon).TextColor(iconColor)
		ui.Text(c, word).FontSize(fontSizeSmall).Bold().TextColor(wordColor)
	})
	return pill
}

// topBarTextPill builds one labelled pill of the action group: the card fill and
// a hairline at rest, the hover fill under the pointer, and the accent face when
// accent is set — the look of the chosen 分析 drawer, which is the bar's one
// selected control.
func topBarTextPill(c *ui.Context, key any, word, tooltip string, accent bool) ui.Element {
	pill := ui.Button(c.Key(key), word).
		Height(topBarControlHeight).
		Padding(0, topBarTextPadX).
		Radius(topBarControlRadius).
		FontSize(fontSizeSmall).
		Tooltip(tooltip)
	switch {
	case accent:
		pill.Background(ui.Hex(colorAccent).Alpha(0.22)).
			Border(1, ui.Hex(colorAccent)).
			TextColor(ui.Hex(colorAccentStrong))
	case pill.Hovered():
		pill.Background(ui.Hex(colorBGHover)).
			Border(1, controlBorder().Alpha(0.5)).
			TextColor(ui.Hex(colorText))
	default:
		pill.Background(ui.Hex(colorBGCard)).
			Border(1, decorativeBorder(0.35)).
			TextColor(ui.Hex(colorText))
	}
	return pill
}

// topBarGroup lays out one of the bar's three groups: its controls in a row,
// 32 DIPs high, with the group's own gap. The groups are not drawn as a box;
// the bar's spacing and the state group's fill tell them apart.
func topBarGroup(c *ui.Context, build func()) ui.Element {
	group := ui.Row(c).Gap(topBarControlGap).Height(topBarControlHeight).
		AlignItems(ui.Center)
	group.Children(build)
	return group
}
