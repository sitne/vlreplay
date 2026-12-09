package nativeui

// The help and player-detail dialogs: two ui.Modal panels that share
// the picker's shape — a title row with the 閉じる button, then a scrollable
// body — and size themselves from the window so they stay usable at the 960×600
// minimum and at the default 1100×780 (the picker's pattern, see picker.go).

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// Dialog layout constants.
const (
	// The widest each dialog grows on a big window; the modal itself caps at
	// the window width minus its margins.
	helpMaxWidth   = 760
	playerMaxWidth = 560

	// modalChromeHeight is the room a dialog's padding, title row and gaps take
	// from the window height; the scroll body gets the rest.
	modalChromeHeight = 168
	// modalMinBodyHeight keeps a dialog's scroll area usable in a very short
	// window; the modal clips past its maximum height rather than overflowing.
	modalMinBodyHeight = 150
)

// dialogSize returns a dialog's panel width and scroll-body height for a window
// content size of w × h, capped at maxWidth.
func dialogSize(w, h, maxWidth float32) (panelW, bodyH float32) {
	panelW = float32(math.Min(float64(w)-88, float64(maxWidth)))
	if panelW < 260 {
		panelW = w - 48
	}
	bodyH = h - modalChromeHeight
	if bodyH < modalMinBodyHeight {
		bodyH = modalMinBodyHeight
	}
	return panelW, bodyH
}

// dialogHeader builds the title, subtitle and 閉じる row shared by the three
// dialogs. key gives the close button its element identity; close runs when it
// is clicked (Escape and a click on the backdrop are handled by ui.Modal).
//
// The dialog's first control gets the keyboard when it opens, and the focus
// goes back to the ？ or ⚙ button that opened it when it closes: both are
// ui.Modal's own contract (docs/ui/overlays.md — it takes the focus "on its
// first element that takes it unless one in it asked for it (AutoFocus)", Tab
// goes round its elements, what is behind is inert, and it gives the focus
// back to the element it opened from). The header is built first, so its
// 閉じる button is that first control.
//
// The 閉じる button must NOT call AutoFocus. MyGo records the element an
// overlay's focus goes back to (engine.openOverlay) after the overlay's
// content is built — the frame the button appears — so an AutoFocus inside
// the dialog would record the dialog's own button as the opener, and closing
// the dialog would leave the focus nowhere (the opener went with it). The
// Modal's arrangeFocus is the one that moves the focus in, after the opener is
// recorded; leaving it to do so is what keeps the restore working
// (TestHelpDialogTakesAndRestoresFocus, TestPaletteSearchFieldTakesAndRestoresFocus).
func (a *App) dialogHeader(c *ui.Context, key any, title, subtitle string, close func()) {
	t := a.theme
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, title).FontSize(fontSizeHeading).Bold().TextColor(t.Text).
				Role(ui.RoleHeading).Level(1)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(fontSizeSmall).TextColor(t.TextMuted)
			}
		})
		closeButton(c, key, "", false, close)
	})
}

// dialogBody builds a dialog's scrollable body: a fixed-height area (so the
// modal's own maximum height clips rather than the page growing), with the
// scroller keeping its position in scroll.
func dialogBody(c *ui.Context, bodyH float32, scroll *ui.ScrollState, build func()) {
	body := ui.Column(c).FillWidth().Height(bodyH)
	body.Children(func() {
		area := ui.Scroll(c).Grow(1).Scrollbars(true)
		if scroll != nil {
			area.TrackScroll(scroll)
		}
		area.Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(build)
		})
	})
}

// dialogSectionTitle is a section heading inside a dialog body.
func dialogSectionTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent)).
		Padding(2, 0).Role(ui.RoleHeading).Level(2)
}

// dialogHint is a muted explanation line inside a dialog body: secondary prose
// at 12 px, not the 9 px it used to be (F-25).
func dialogHint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
}

// dividerLine is a one-DIP decorative rule between dialog sections: faint on
// purpose, because a divider is not a control (F-26).
func dividerLine(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Background(decorativeBorder(0.16))
}

func (a *App) confirmCloseRequest() {
	a.closeConfirmOpen = false
	if a.requestClose != nil {
		a.requestClose()
		return
	}
	a.forceClose = true
}

func (a *App) closeConfirmModal(c *ui.Context) {
	if !a.closeConfirmOpen {
		return
	}
	t := a.theme
	panel := appModal(c, &a.closeConfirmOpen, func() {
		ui.Column(c).Width(380).Gap(spaceS).Children(func() {
			ui.Text(c, "終了しますか？").FontSize(fontSizeHeading).Bold().
				TextColor(t.Text).Role(ui.RoleHeading).Level(1)
			ui.Text(c, "実行中の処理があります。終了すると処理は中断されます。").
				FontSize(fontSizeSmall).TextColor(t.TextMuted)
			ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				if ui.Button(c.Key("close-cancel"), "キャンセル").Clicked() {
					a.closeConfirmOpen = false
					c.Invalidate()
				}
				if ui.PrimaryButton(c.Key("close-confirm"), "終了する").AutoFocus().Clicked() {
					a.confirmCloseRequest()
					c.Invalidate()
				}
			})
		})
	})
	panel.Label("終了の確認")
}
