# vlreplay Feature Map

Canonical user-facing map of every screen, interaction, shortcut, and invariant in `vlreplay`.
Used as shared vocabulary for reviews, property-based UI fuzzing (`internal/nativeui/property_fuzz_test.go`), and mutation testing (`tools/mutate`).

## 1. Library Screen (`screenLibrary`)
- **Header Toolbar**:
  - Version badge (`VERSION` single source of truth) & replay count
  - `ライブラリ` button → opens unified Picker (`pickerTabLibrary`: search, sort, rename, delete)
  - `取り込み` button → opens unified Picker (`pickerTabImport`: `.vrf`, VOD JSON, VLR.gg)
  - `Ctrl+K コマンド` button → opens Command Palette
  - `？` button (`?` key) → toggles Keyboard Shortcuts Help overlay
  - `⚙` button → opens Display Settings modal
  - Job Tray (`取り込み中` / `取り込み失敗` / `最近の取り込みジョブ`)
  - `更新確認` / `更新あり (vX.Y.Z)` / `更新中 NN%` → GitHub Releases check & in-app updater
  - `データ更新` → `valorant-api.com` map/agent/weapon asset sync
  - `Web UI` → launches embedded Astral Drift WASM viewer in browser
  - `再読込` → reloads library index
- **Update Status Banner (`updateStatusBanner`)**:
  - Downloading: stage text (`checksum` → `downloading` MB/% → `verifying` → `launching`), live progress bar, `キャンセル` button
  - Error: explicit error reason + `再試行` / `リリースページを開く` / `閉じる` (never hijacks browser silently)
  - Launched: confirmation banner + `閉じる`
- **Replay List**:
  - Open replay by click or keyboard

## 2. Replay Screen (`screenReplay`)
- **Top Header**:
  - `← ライブラリ` (`Esc`) → return to Library
  - Inline title edit
  - Scoreboard (`DEF X - Y ATK`), map/round summary
  - Utility buttons: `Ctrl+K`, `ライブラリ`, `Web UI`, `書き出し` (Export modal), `分析` (Analysis drawer)
- **Tactical Drawing Toolbar**:
  - Tools: `移動 (V)`, `定規 (M)`, `フリー (D)`, `直線 (A)`, `消しゴム (E)`
  - Colors: Yellow, Cyan, Red, White
  - Actions: `戻す (Undo)`, `やり直し (Redo)`, `選択削除`, `全消去`, `表示リセット (R)`
- **Left Team Panel**:
  - DEF (5 players) & ATK (5 players): agent portrait, name, HP/shield bar, weapon, K/D/A, ult pips, credits
  - Click / `1`-`0` / `F` / `Shift+F` → focus & inspect player
- **Map Canvas (`drawMapFrame`)**:
  - Radial slate backdrop + faint map ring
  - Rotated minimap (`0°` / `90°` / `180°` / `270°`) locked to panned square center (`originX + size/2`, `originY + size/2`)
  - Strictly clipped to `mapBounds` (`pt.Clip(r, 0, ...)`)
  - Callout region names (excluding duplicate `"Site"` on A/B/C) + gold A/B/C site letters
  - Ground volumes, doors, abilities, vision cones (wall-occluded), movement trails, shot tracers, spike, death marks, player icons, hover tooltips, tactical drawings, scale bar, map/round badge
  - Mouse interactions: wheel zoom (`0.5x`–`4.0x`, cursor-anchored), drag pan (in Move tool), draw/measure/erase (in drawing tools), hover inspection
  - Kill feed overlay & responsive analysis drawer
- **Bottom Timeline & Transport**:
  - Round pills (`[` / `]` or click)
  - Scrubber bar with event markers (kills, plant, defuse)
  - Transport: `前R`, `次R`, `-5s`, `再生/一時停止 (Space)`, `+5s`, playback speed (`0.25x`–`4x`)
  - Keyboard stepping: `←`/`→` (±2s), `Shift+←`/`→` (±5s)

## 3. Global Invariants Verified Automatically
1. **Architecture (`arch_lint_test.go`)**:
   - Core packages never import `nativeui` or `mygo`.
   - Zero bare `time.Sleep` in production `nativeui`.
   - `drawMapFrame` clips to `r`; `newMapViewportZoom` centers pivot at `originX+size/2, originY+size/2`.
   - CI release signing state matches updater `ErrUnsignedInstaller` policy.
2. **Property-Based UI Fuzzing (`internal/nativeui/property_fuzz_test.go`)**:
   - Randomized sequences across all library + replay operations never panic, never produce NaN/Inf, never violate bounds, and never bleed map pixels outside `mapBounds`.
3. **Mutation Testing (`tools/mutate`)**:
   - Run `go run ./tools/mutate --since origin/main` (or `--pkg ./internal/updater`) to verify tests actually kill logic mutations.
