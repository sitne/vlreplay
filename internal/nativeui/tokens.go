package nativeui

// The small set of shared builders the C batch's token work needs: the modal
// with the darkened scrim (F-45), the one close affordance every dialog and the
// drawer use (F-35), the decorative rule that stays faint next to the control
// token (F-26), the persistent error line (F-48) and the disabled control's
// neutral face and reason (F-27).

import "github.com/egoist/mygo/ui"

// modalScrim is the backdrop a modal paints over the window. MyGo's own Modal
// hard-codes rgba(0, 0, 0, .4), which leaves the screen's toolbar and the
// dialog's title row reading as one header (F-45); 72 % black separates the
// two surfaces while the dimmed content stays recognisable behind the panel.
var modalScrim = ui.RGBA(0, 0, 0, 0.72)

// appModal is ui.Modal with the darker scrim: a dialog built by build over a
// dimmed window while *open is true, dismissed on Escape or a click on the
// backdrop exactly as ui.Modal is (coreDialogBase, which Modal itself uses).
// The panel keeps Modal's look so every existing dialog's layout is unchanged.
func appModal(c *ui.Context, open *bool, build func()) ui.Element {
	t := c.Theme()
	w, h := c.Size()
	return ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(modalScrim)
		panel.Padding(t.Space(5)).Gap(t.Space(3)).Radius(t.Space(2.5)).
			Background(t.Background).
			MaxWidth(w-t.Space(10)).MaxHeight(h-t.Space(10)).
			Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.3))
		build()
	})
}

// decorativeBorder is the token decorative lines are drawn with, at one of the
// 10–18 % alphas that keep a hairline faint (F-26). A divider is allowed to be
// faint because it is not a control; controls use controlBorder.
func decorativeBorder(alpha float32) ui.Color {
	return ui.Hex(colorBorderDecorative).Alpha(alpha)
}

// controlBorder is the token every interactive boundary is drawn with: the
// opaque 4:1 violet-grey of theme.go's colorBorderControl.
func controlBorder() ui.Color { return ui.Hex(colorBorderControl) }

// decorativeRule is the faint one-DIP rule between dialog sections and around
// the floating panels; ui.Divider would paint the theme's control border now
// that t.Border carries the 3:1 control token.
func decorativeRule(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Background(decorativeBorder(0.16))
}

// verticalRule separates two groups inside a row (the timeline dock's tiles from
// its layer toggles) with the same faint decorative rule a section uses. The
// controls either side carry the 3:1 control token; the rule does not (F-26).
func verticalRule(c *ui.Context) {
	ui.Box(c).Width(1).Height(24).Background(decorativeBorder(0.22))
}

// closeButton is the one close affordance: the ✕ icon with Label("閉じる"),
// a tooltip that names Escape, and the same hit box in every dialog and the
// drawer (F-35). key gives it the caller's element identity; onClose runs on a
// click (Escape is the modal's own dismissal).
func closeButton(c *ui.Context, key any, tooltip string, autoFocus bool, onClose func()) ui.Element {
	if tooltip == "" {
		tooltip = "ダイアログを閉じる (Esc)"
	}
	button := ui.Button(c.Key(key), "").
		Size(hitSize, hitSize).
		Padding(0).
		Label("閉じる").
		Tooltip(tooltip).
		KeyShortcuts(0, ui.KeyEscape)
	if autoFocus {
		button.AutoFocus()
	}
	button.Children(func() {
		ui.Icon(c, uiIconClose).Size(16, 16)
	})
	if button.Clicked() {
		onClose()
		c.Invalidate()
	}
	return button
}

// disabledControl marks a control disabled, puts the flat neutral fill on its
// face and appends the reason it is unavailable to its tooltip, so "off" is not
// conveyed by MyGo's half-opacity alone (F-27). The fill is painted after the
// widget's own style, and a manual background survives the hover/press style
// pass (styleButtonFace leaves a background the view set).
func disabledControl(button ui.Element, disabled bool, tooltip, reason string) ui.Element {
	if !disabled {
		return button.Tooltip(tooltip)
	}
	if reason != "" {
		tooltip += " — " + reason
	}
	return button.Disabled(true).Tooltip(tooltip).
		Background(ui.Hex(colorDisabledFill)).
		Border(1, decorativeBorder(0.18))
}

// statusErrorLine is the persistent failure line F-48 asks for: a warning icon,
// the cause at 12 px and Role(status), so a save/state error is not a 9 px
// colour-only fragment appended to a toolbar row (and not colour alone).
func statusErrorLine(c *ui.Context, text string) ui.Element {
	line := ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).
		Role(ui.RoleStatus).Label(text)
	line.Children(func() {
		ui.Icon(c, uiIconWarning).Size(14, 14).TextColor(ui.Hex(colorDanger)).
			Role(ui.RoleImage).Label("エラー")
		ui.Text(c, text).FontSize(fontSizeSmall).
			TextColor(ui.Hex(colorDanger))
	})
	return line
}
