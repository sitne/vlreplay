package nativeui

import "github.com/egoist/mygo/ui"

// warningsMaxWidth is the widest the replay-warnings dialog grows.
const warningsMaxWidth = 720

// warningsModal lists the load-time warnings replay.Validate collected for the
// open replay (internal/replay/validate.go): recoverable anomalies that do not
// stop playback but mean the map or timeline may be missing something (a
// movement file that did not load, a non-monotonic round reset, and so on).
// The replay still plays; the dialog is the place to see exactly what was
// noticed, rather than hiding the details in a toast.
func (a *App) warningsModal(c *ui.Context) {
	if !a.warningsOpen {
		return
	}
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Warnings) == 0 {
		a.warningsOpen = false
		return
	}
	w, h := c.Size()
	panelW, bodyH := dialogSize(w, h, warningsMaxWidth)
	appModal(c, &a.warningsOpen, func() {
		ui.Column(c).Width(panelW).Gap(8).Children(func() {
			a.dialogHeader(c, "warnings-close", "リプレイの警告", "",
				func() { a.warningsOpen = false })
			dialogBody(c, bodyH, nil, func() {
				for i, warning := range p.bundle.Warnings {
					ui.Textf(c, "%d. %s", i+1, warning).
						FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
				}
			})
			// No destination button here (F-53): the dialog is about the open
			// replay, and its 閉じる (or Escape) already returns to it. The old
			// ライブラリを開く was an unrelated exit that also closed the replay
			// the warnings describe.
		})
	})
}
