**English** | [日本語](README.ja.md)

# vlreplay

**vlreplay** is a Pure Go VALORANT 2D tactical replay viewer, coaching workbench, standalone strat board, and local VOD analyzer. Both the native desktop app and the team-sharing Web/WASM viewer ship inside a **single Go binary** with zero Node.js, TypeScript, Electron, or Python runtime required.

## Highlights

- **Native Desktop App (Default)**: Lightweight MyGo native UI (`vlreplay.exe`) with GPU-accelerated 2D map rendering, vision cones, ability/ground-volume timelines, killfeed, player inspector, coaching drawer, and MP4 video export.
- **Standalone Tactical Strat Board**: Plan plays without a replay file — real cached agent portraits and 4-ability palettes, direct click & 2-point drag placement (walls, directional flash/recon cones, real-scale smokes/mollies, spike), 1-click 180° ATK/DEF flip, multi-step phases with notes, 1024×1024 PNG export, and live loopback co-editing/sharing.
- **Pure Go Local VOD & VLR.gg Analysis**: Inspect VLR.gg match pages directly in Pure Go, auto-estimate broadcast-archive clip ranges, and analyze YouTube/Twitch VODs locally using pinned `yt-dlp` / `ffmpeg`, classical minimap tracking, and CGO-free ONNX Runtime (`purego`) HUD OCR.
- **Multiple Replay Sources**: Open `.vrf` replay files (via bundled `vrfkit`), import RIB.GG match URLs, import replay JSON, or analyze VODs into one unified library.
- **Team-Sharing Web Viewer (`--web`)**: Compiles the shared Go replay & tactical core to WebAssembly (`GOOS=js GOARCH=wasm`) with embedded static assets (`go:embed`) for shareable `?replay=...&round=...&t=...` URLs.

## Installation (Windows x64)

1. Download `vlreplay-setup-<version>-amd64.exe` (installer) or `vlreplay-v<version>-windows-amd64.zip` (portable) from [GitHub Releases](https://github.com/sitne/vlreplay/releases).
2. Verify the SHA-256 checksum against `SHA256SUMS.txt`:

   ```powershell
   (Get-FileHash .\vlreplay-setup-<version>-amd64.exe -Algorithm SHA256).Hash.ToLower()
   ```

3. Run the installer (per-user under `%LOCALAPPDATA%\Programs\vlreplay` by default, no UAC required).

> **Note**: Binaries are currently unsigned, so Windows SmartScreen may show a prompt on first launch ("More info" → "Run anyway"). Always verify against `SHA256SUMS.txt`.

## CLI & Launch Modes

```powershell
vlreplay.exe                                   # Native desktop app
vlreplay.exe --version                         # Print version
vlreplay.exe --web --addr 127.0.0.1:8765       # Team-sharing Web/WASM server
vlreplay.exe vod inspect <vlr-url>             # Inspect VLR.gg match maps, rosters & VODs
vlreplay.exe vod analyze --vlr <vlr-url> --map <slug> --start <sec> --end <sec>
vlreplay.exe mcp                               # MCP server over stdio
vlreplay.exe scouting <analyze|inspect|lint|export> ...
vlreplay.exe sync-assets --out <dir>           # Prefetch VALORANT map/agent/weapon metadata
```

## Data Directory

- Default: `%APPDATA%\vlreplay` (replay library, sessions, strat boards, downloaded tools/runtime, settings)
- Override: set `VLREPLAY_DATA_DIR`

## Building from Source

Requires **Go 1.27+** (and `ffmpeg` on `PATH` for MP4 video export). No Node.js, TypeScript, or C compiler (CGO) is required.

```powershell
# Run desktop app in development
go run .

# Rebuild embedded Web/WASM engine (after changing cmd/wasm or shared core packages)
go generate ./internal/web

# Build standalone Windows binary
go build -trimpath -ldflags="-H windowsgui" -o build/windows-amd64/vlreplay.exe .

# Run test suite
go test ./...
```

## License

Licensed under the [Apache License, Version 2.0](LICENSE). See [packaging/THIRD-PARTY-NOTICES.md](packaging/THIRD-PARTY-NOTICES.md) for third-party component notices.

*vlreplay isn't endorsed by Riot Games and doesn't reflect the views or opinions of Riot Games or anyone officially involved in producing or managing Riot Games properties. Riot Games, VALORANT, and all associated properties are trademarks or registered trademarks of Riot Games, Inc.*
