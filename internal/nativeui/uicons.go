package nativeui

import "github.com/egoist/mygo/ui"

// The app's shared action icons, after the paint rail's pattern (toolicons.go):
// a 24-unit view box, currentColor, and the name in the tooltip and accessible
// label rather than on the face. The design audit's B batch ("state becomes the
// control") turns the transport, the undo/redo pair, the view reset, the title
// bar's palette entry, the picker's row actions and the display-layer toggles
// into icons; they all live here so the app draws one icon language instead of
// mixing SVG tools with text buttons and Unicode glyphs.
var (
	// uiIconUndo / uiIconRedo are the curved arrows of the paint rail's history
	// actions (F-07). They replace 戻す / やり直し text with the two most
	// universal icons in software while keeping the words in Label/Tooltip.
	uiIconUndo = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M8.5 6.5 4 11l4.5 4.5"/><path d="M4 11h8.2a5.3 5.3 0 0 1 5.3 5.3v1.4"/></g></svg>`))
	uiIconRedo = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M15.5 6.5 20 11l-4.5 4.5"/><path d="M20 11h-8.2a5.3 5.3 0 0 0-5.3 5.3v1.4"/></g></svg>`))

	// uiIconPlay / uiIconPause are the transport's stable play/pause pair: the
	// face no longer becomes the word 再生 / 一時停止, so its geometry does not
	// change with the clock state (F-06).
	uiIconPlay  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M7.6 4.6v14.8L20 12z"/></svg>`))
	uiIconPause = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M6.4 4.5h4.1v15H6.4zM13.5 4.5h4.1v15h-4.1z"/></svg>`))

	// uiIconPrevRound / uiIconNextRound step round by round (⏮ / ⏭). The round
	// is named in the Label and tooltip; the marker bar makes it the transport's
	// round skip rather than a seek to the very first/last item.
	uiIconPrevRound = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M5 5h2.3v14H5zM19.5 5 9.8 12l9.7 7z"/></svg>`))
	uiIconNextRound = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M16.7 5H19v14h-2.3zM4.5 5 14.2 12 4.5 19z"/></svg>`))

	// uiIconSeekBack / uiIconSeekForward are the ±5 s seeks: rewind/forward
	// chevrons plus the step's numeral, as the ideal transport pattern names it
	// (F-06). The numeral is a path, not a font glyph, so it renders at every
	// size. Both keep the transport's 24-unit grid: the numeral sits inside the
	// same square as the chevrons instead of widening the icon to 28 units.
	uiIconSeekBack    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M2.9 12L7.1 7L7.1 17ZM8.6 12L12.8 7L12.8 17ZM14.2 6.1L21.2 6.1L21.2 7.95L14.2 7.95ZM14.2 7.95L16.05 7.95L16.05 11.4L14.2 11.4ZM14.2 10.8L21.2 10.8L21.2 12.65L14.2 12.65ZM16.05 14.15L16.05 15.9A1.65 0.15 0 0 0 19.35 15.9L19.35 12.05L21.2 12.05L21.2 15.9A3.5 2 0 0 1 14.2 15.9L14.2 14.15Z"/></svg>`))
	uiIconSeekForward = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M21.1 12L16.9 7L16.9 17ZM15.4 12L11.2 7L11.2 17Z"/><path fill="currentColor" d="M2.8 6.1L9.8 6.1L9.8 7.95L2.8 7.95ZM2.8 7.95L4.65 7.95L4.65 11.4L2.8 11.4ZM2.8 10.8L9.8 10.8L9.8 12.65L2.8 12.65ZM4.65 14.15L4.65 15.9A1.65 0.15 0 0 0 7.95 15.9L7.95 12.05L9.8 12.05L9.8 15.9A3.5 2 0 0 1 2.8 15.9L2.8 14.15Z"/></svg>`))

	// uiIconResetView is the fit/centre glyph of the view group: four corner
	// brackets around the viewport's centre (F-09: zoom, pan and rotation all
	// reset, so the 1.0x read-out and the drawing-rail placement are gone).
	uiIconResetView = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5"/><circle cx="12" cy="12" r="2.5"/></g></svg>`))

	// uiIconPalette is the title bar's single command-palette entry (F-11):
	// the button is icon-only and the shortcut lives in its tooltip.
	uiIconPalette = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="10.8" cy="10.8" r="6.2"/><path d="m15.5 15.5 4.7 4.7"/></g></svg>`))

	// uiIconBack and uiIconList disambiguate the two ライブラリ actions (F-12):
	// the chevron leaves the replay, the list opens the replay picker
	// (リプレイを開く…).
	uiIconBack = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M15 4.5 7.5 12 15 19.5"/></svg>`))
	uiIconList = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 6.5h16M4 12h16M4 17.5h16"/></g></svg>`))

	// The picker row's hover/focus action cluster (F-04): rename, copy the ID
	// and delete. The delete icon is painted in the danger colour by the row;
	// the SVG itself stays currentColor.
	uiIconEdit  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m4 20 4.2-1L20 7.2 16.8 4 5 15.8 4 20Z"/><path d="m13.5 7.5 3 3"/></g></svg>`))
	uiIconCopy  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 8.5h10.5V20H8z"/><path d="M16 8.5V6A1.5 1.5 0 0 0 14.5 4.5h-9A1.5 1.5 0 0 0 4 6v9a1.5 1.5 0 0 0 1.5 1.5H8"/></g></svg>`))
	uiIconTrash = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 7h15M9.5 7V5h5v2M6.6 7l.8 12.2h9.2L17.4 7M10.2 10.8v5.4M13.8 10.8v5.4"/></g></svg>`))

	// uiIconInfo is the HUD row's hover/focus detail affordance (F-14): the
	// row itself opens the dialog on double click or Enter, so the ⓘ is a hint,
	// not a second button.
	uiIconInfo = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="12" cy="12" r="8.2"/></g><path fill="currentColor" d="M11 10.6h2v6h-2z"/><circle cx="12" cy="8.1" r="1.25" fill="currentColor"/></svg>`))

	// uiIconRefresh is the job tray's single refresh action (F-51): an icon
	// instead of the word 更新, with the close button and the 完了 count dropped.
	uiIconRefresh = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M19.6 11.4a7.7 7.7 0 1 1-2.2-5.2"/><path d="M19.8 4.2v5.3h-5.3"/></g></svg>`))

	// uiIconChevron is the library row's trailing affordance (F-52): the word
	// 開く is gone, the chevron says the row opens.
	uiIconChevron = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M9.5 4.5 17 12l-7.5 7.5"/></svg>`))

	// uiIconSortAsc / uiIconSortDesc are the sort direction toggle of the
	// picker's 4-key select and the .vrf list's (F-24).
	uiIconSortAsc  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M12 19.5V4.5M6.5 10 12 4.5 17.5 10"/></svg>`))
	uiIconSortDesc = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M12 4.5v15M6.5 14 12 19.5 17.5 14"/></svg>`))

	// The six display-layer toggles the timeline dock hosts (F-01), one per
	// layer the WebView's quick row used to edit twice: vision cone, wall
	// occlusion, abilities/ground/doors, tracers, movement trails and callouts.
	uiIconLayerVision   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M2.2 12S5.8 5.9 12 5.9 21.8 12 21.8 12 18.2 18.1 12 18.1 2.2 12 2.2 12Z"/><circle cx="12" cy="12" r="2.5"/></g></svg>`))
	uiIconLayerWall     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M3 5.6h18v3.4H3zM3 10.3h7.4v3.4H3zM11.6 10.3H21v3.4h-9.4zM3 15h10.9v3.4H3zM15.2 15H21v3.4h-5.8z"/></svg>`))
	uiIconLayerAbility  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><path d="M12 3.2v17.6M4.4 7.6l15.2 8.8M19.6 7.6 4.4 16.4"/></g></svg>`))
	uiIconLayerTracers  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M3.2 18.8 7.4 16.6M8.9 14.5l4.2-2.2M14.6 10.2 18.8 8"/></g><circle cx="20.6" cy="6.2" r="2" fill="currentColor"/></svg>`))
	uiIconLayerTrails   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-dasharray="2.5 2.5" d="M4.6 18.4c3.6 0 4.4-6 7.2-6s4.4-6 7.6-6"/><g fill="currentColor"><circle cx="4.6" cy="18.4" r="2"/><circle cx="11.8" cy="12.4" r="1.6"/><circle cx="19.4" cy="6.4" r="1.6"/></g></svg>`))
	uiIconLayerCallouts = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M12 21.2s6.5-5.7 6.5-10.7a6.5 6.5 0 1 0-13 0c0 5 6.5 10.7 6.5 10.7Z"/><circle cx="12" cy="10.2" r="2.2"/></g></svg>`))

	// uiIconClose is the one close glyph (F-35): every dialog and the drawer
	// paint it instead of the ✕ character and its font-dependent weight. The
	// accessible name stays Label("閉じる") on the button.
	uiIconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" d="m6 6 12 12M18 6 6 18"/></svg>`))

	// uiIconChevronLeft / uiIconChevronRight replace the ◂ / ▸ characters the
	// inspector's collapse and rail controls used (F-39), so their weight is the
	// SVG set's and not the platform font's.
	uiIconChevronLeft  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M14.5 5 7.5 12l7 7"/></svg>`))
	uiIconChevronRight = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="m9.5 5 7 7-7 7"/></svg>`))

	// uiIconFeedArrow is the kill feed's killer→victim separator (F-39): the
	// arrow was a text glyph read as "rightwards arrow" by AT.
	uiIconFeedArrow = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12h15"/><path d="m14 6.5 5.5 5.5L14 17.5"/></g></svg>`))

	// uiIconHeadshot and uiIconWallbang are the kill feed's two marks (F-39):
	// a crosshair for the headshot and a round through a wall for the wallbang,
	// each named in its Label/tooltip instead of the ⌖ / WB characters.
	uiIconHeadshot = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="12" cy="12" r="6.4"/><path d="M12 2.5v4M12 17.5v4M2.5 12h4M17.5 12h4"/></g><circle cx="12" cy="12" r="1.8" fill="currentColor"/></svg>`))
	uiIconWallbang = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M3 4h4.4v16H3zM16.6 4H21v16h-4.4z"/><g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M9.4 12h5.2"/><path d="m12.2 9.6 2.6 2.4-2.6 2.4"/></g></svg>`))

	// uiIconDead is the fallen-player mark that replaces the English word DEAD
	// in the HUD row and the player dialog (F-39): a struck-through player disc.
	uiIconDead = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="12" cy="12" r="7.4"/><path d="m7.2 16.8 9.6-9.6"/></g></svg>`))

	// uiIconWarning is the error/status line's icon (F-48): a triangle with an
	// exclamation, so a failure is not carried by the danger colour alone.
	uiIconWarning = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.9" stroke-linejoin="round" d="M12 3.4 21.2 20H2.8z"/><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" d="M12 9.2v4.6"/><circle cx="12" cy="17.2" r="1.1" fill="currentColor"/></svg>`))

	// uiIconPlus is the add affordance (F-39): the new palettes and colours the
	// colour popover creates, drawn with the SVG set's stroke so it weighs the
	// same as the tool icons instead of taking the platform font's.
	uiIconPlus = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" d="M12 5v14M5 12h14"/></svg>`))

	// The replay top bar's action icons (the UI-chrome pass): the bar's
	// controls are icons of this one set instead of a mixture of the ↻ / ？
	// / ⚙ characters and SVG art (F-39), so their weight does not follow the
	// platform font. Every one of them keeps its words in the Label and the
	// tooltip; the rotation icon is the only one that takes the accent, and
	// only while the map is turned away from its canonical orientation.
	// uiIconRotate is a compass, not a circular arrow: the job tray already
	// owns the circular arrow (uiIconRefresh), and at 16 px two ring-and-arrow
	// glyphs read as the same icon. The needle shows the map's heading and the
	// north marker keeps it from reading as a clock face.
	uiIconRotate   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15.46 4.43A8.5 8.5 0 1 1 8.54 4.43"/><path d="M15.09 8.52L13 13.04L8.91 15.88L11 11.36Z"/></g><path fill="currentColor" stroke="none" d="M12 2.5L13.1 4.75L10.9 4.75Z"/><path fill="currentColor" stroke="none" d="M15.09 8.52L13 13.04L11 11.36Z"/></svg>`))
	uiIconPlayer   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 20.6v-1.9a4.1 4.1 0 0 0-4.1-4.1H8.1A4.1 4.1 0 0 0 4 18.7v1.9"/><circle cx="12" cy="7.5" r="4.1"/></g></svg>`))
	uiIconHelp     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.6"/><path d="M9.3 9.2a2.8 2.8 0 0 1 5.4 1c0 1.9-2.8 2.8-2.8 2.8"/><path d="M12 16.7h.01"/></g></svg>`))
	uiIconSettings = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 20v-6M5 10V4M12 20v-9M12 7V4M19 20v-4M19 12V4"/><path d="M2.8 14h4.4M9.8 7h4.4M16.8 16h4.4"/></g></svg>`))
	uiIconExternal = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M18 13v5.6a2.4 2.4 0 0 1-2.4 2.4H5.4A2.4 2.4 0 0 1 3 18.6V8.4A2.4 2.4 0 0 1 5.4 6H11"/><polyline points="15 3 21 3 21 9"/><path d="M10 14 21 3"/></g></svg>`))
)
