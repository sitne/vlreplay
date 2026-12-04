package nativeui

import "github.com/egoist/mygo/ui"

// The tactical toolbar is icon-first: the tool's name and shortcut live in its
// tooltip and accessible label, not in the button face. These SVGs use
// currentColor, so the button's text color (and its selected state) paints
// them without a second palette.
var drawToolIcons = map[tacticalTool]*ui.SVG{
	toolPan:    ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M5 3.5 19.5 13l-6.5.7-3.2 6.3z"/></svg>`)),
	toolRuler:  ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 17 17 4l3 3L7 20l-3-3Z"/><path d="m8 13 2 2m2-6 2 2"/></g></svg>`)),
	toolPen:    ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m4 20 4.2-1L20 7.2 16.8 4 5 15.8 4 20Z"/><path d="m13.5 7.5 3 3"/></g></svg>`)),
	toolArrow:  ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 20 4"/><path d="M12 4h8v8"/></g></svg>`)),
	toolEraser: ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m5 16 8-8 4 4-8 8H6l-1-4Z"/><path d="m13 8 3-3 4 4-3 3"/></g></svg>`)),
}

// drawClearAllIcon is 全消去: a stack of strokes swept away by one rule, so it
// reads as "every mark on the board" rather than as the bin the single-mark
// 選択削除 control uses.
var drawClearAllIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M3.4 6.2h17.2M3.4 12h17.2M3.4 17.8h17.2"/></g><path fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" d="M18.6 3.4 5.4 20.6"/></svg>`))
