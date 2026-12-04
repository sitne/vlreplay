# Third-party notices — vlreplay

vlreplay itself is distributed by the `sitne/vlreplay` project. The Windows
installer and the portable ZIP bundle the third-party material below. Keep this
file with the distribution; it is installed next to `vlreplay.exe`.

## vrfkit

- Component: `vrfkit.exe` (bundled) and the `vrfkit` release archive used at
  build time.
- Source: <https://github.com/yakisoba0728/vrfkit> (release `v0.7.0`,
  `vrfkit-v0.7.0-windows-x64.zip`).
- License: as published by the upstream project. The build verifies the
  archive against the SHA-256 pinned in `packaging/vrfkit.sha256`; the pinned
  archive is the only version shipped.
- vlreplay ships `vrfkit.exe` unmodified (extracted from the pinned archive).

## VALORANT game data and artwork

- Map/agent/weapon metadata and images are fetched at build time from
  <https://valorant-api.com> (a community API) and, for local builds, from the
  developer's own VALORANT data directories, then pre-baked into the installer
  under `resources/assets/local`.
- VALORANT and all related assets are trademarks and copyrights of Riot Games,
  Inc. vlreplay is not endorsed by or affiliated with Riot Games. Redistribution
  of these assets is governed by Riot Games' policies; this project should only
  be distributed to people entitled to use the underlying game data.

## PP-OCRv4 recognition model

- Component: `ppocr-v4-rec.onnx`, the PP-OCRv4 recognition model (ONNX conversion
  published by RapidOCR), downloaded on first use into the user's data directory.
  It is not bundled in the installer or portable ZIP.
- Source: <https://huggingface.co/SWHL/RapidOCR/resolve/main/PP-OCRv4/ch_PP-OCRv4_rec_infer.onnx>
  (ONNX conversion by <https://github.com/RapidAI/RapidOCR>; original model from
  <https://github.com/PaddlePaddle/PaddleOCR>).
- License: Apache-2.0 (PaddleOCR and RapidOCR). The SHA-256 of the downloaded
  file is pinned in `internal/hudocr/model.go` and verified before use.
- The model is fetched by the application at runtime from the URL above; this
  notice must remain alongside the application. See `docs/hudocr.md`.

## Go modules

The release binaries statically link the Go modules listed in `go.mod`
(including the MyGo desktop toolkit, `parquet-go`, `golang.org/x/*`, and their
transitive dependencies). The corresponding module source and license texts are
available from the module paths recorded in `go.sum`; the build does not modify
them.

## Fonts

The native UI uses the operating system's installed fonts; no font files are
bundled.
