# vlrr Python scouting parity gaps

`internal/scouting` is a focused, deterministic Go subset of
`vlrr/backend/scouting`, not a port. This file records what is deliberately
missing so the skill and tool descriptions do not overclaim. Some gaps need
files owned by other changes; those are called out explicitly.

## Fixed in this change set

- Both rosters are separated by round-1 side (`startTeam`); opening routines
  are keyed by roster + side + agent + ability instead of mixing both teams.
- Non-agent pickups are excluded from opening routines (`Ult Orb` / `orb`
  category and passive abilities).
- Routine threshold is `max(2, ceil(45% of that roster's rounds on the side))`
  instead of a flat 2 rounds.
- Operator/Outlaw usage only counts buy-window purchases (deduplicated per
  round/slot/weapon); `opRounds` and the fact string distinguish rounds from
  player-round entries.
- `inspect` scopes abilities by round as well as time, returns arrays instead
  of `null`, limits kills/abilities, and returns a compact frame projection
  instead of a full `FrameState`.
- Lint uses a curated simplified-Chinese-only set (no false positives on
  会/来/点/機/号), adds heading/image/duplicate-image/unknown-agent checks and
  keeps round bounds; a bad `replayId` is an explicit error.
- Export is confined to an explicit root, with extension/size/symlink/
  traversal/overwrite rules and surfaced read errors.
- A dependency-free schematic PNG renderer exists (`scouting_render`).

## Still missing vs the Python reference

### Analyzer

- Multi-replay aggregation, target-team selection and per-map merge.
- Map display names, lane order, callouts, map metadata and glossaries.
- 0/5/10/20 s formations and top-formation frequencies.
- Per-side compositions, buy classification, sniper buyers, agent profiles,
  round clusters (`defClusters`/`atkClusters`), fake/rotate/lurk detection.
- Rich `facts` map (per-side/per-round agents and abilities, sniper buyers)
  and `trackedAbilities`.
- `scoreDef/scoreAtk` are side scores as recorded, not target-team scores; the
  JSON keeps that wording so an agent cannot silently misattribute them.

### Renderer

- No Pillow-equivalent renderer: no map background, wall geometry, callout
  labels, formations, agent/weapon icons or 2×2 comparison panels.
- `scouting_render` draws a schematic position plot (dots, slot numbers, team
  colours, spike) using only the Go standard library. This is intentional and
  must be described as schematic.

### Inspector

- No 0–40 s position/callout/weapon series, no per-5-second movement table and
  no optional rendered panel. `inspect` returns a window plus one compact
  frame.

### Linter

- No structure checks (map/DEF/ATK/`■`/`★`/image presence), no section size
  limits, no pattern-body line/character limits.
- No glossary/preferred-term/forbidden-pattern checks, no table-size rule.
- No bilingual agent/ability matcher, no per-round skill ownership, no sniper
  purchase facts, no negation/opponent-context exceptions beyond the `★` line
  exemption for unknown agents.
- Simplified-Chinese set is curated for VALORANT reports; it is not an
  opencc-style conversion check and may miss rare characters.

### Exporter

- No styled DOCX export.
- Notion ZIP preserves per-image relative paths and avoids basename
  collisions, but does not reproduce the Python layout byte-for-byte.
- No export of rendered images; an MCP client cannot write host files, so
  inline `scouting_render` PNGs must already exist under the scouting root to
  be referenced by an exported report.

### Playbook

- No persistence/file tool: validation is pure, and `imagePath` containment is
  checked when a root is configured. Schema + example are read-only resources.
- No CLI validate/render subcommand (see below).

### Other workflows

- No `render`, `recap-prep`, `recap-lint`, `recap-gdocs`, `sync-catalog`
  equivalents.

## Shared-file changes needed (not in this change set)

1. **`internal/vrf/abilities.go`** does not set `AbilityInstance.Slot` or
  `Team` when building bundles from `.vrf`. vlrr-produced bundles carry both,
  so team/side attribution works there; vrf-produced bundles fall back to
  "unattributed" and those abilities are counted in a fact instead of guessed.
  Setting slot/team in the vrf builder would complete attribution. That package
  is owned by another change.
2. **`main.go`** needs, for CLI parity:
   - `vlreplay scouting render --replay <id> --round N [--at 0]` writing a PNG;
   - `vlreplay scouting playbook validate --file playbook.json [--replay <id>]`;
   - a strict `scouting lint` load error (the CLI still ignores a bad
     `--replay` and silently skips round/fact checks; the MCP tool returns
     `isError`);
   - `--help`/`--version` handling and a data-dir flag;
   - passing the app version to MCP (`mcp.RunStdio(paths, appVersion)` — the
     function already accepts the optional version argument).
3. **`.github/workflows/release.yml`** copies only `README.md` into the stage,
   so `docs/skills/**` is not shipped. Copy the `docs/skills/scouting-report`
   tree into the release stage (and/or portable zip) when that workflow is
   updated.
4. **`README.md`** has no MCP/scouting/skill section; document the feature
   where README changes are owned.
5. **`internal/mcp` server version** defaults to the build-info version and
   then `0.1.0`; release builds inject `main.appVersion`, which this package
   cannot read until `main.go` passes it (item 2).

## Verification status

- `internal/scouting` and `internal/mcp` unit tests cover export confinement
  (including the `C:\Windows\win.ini` regression), lint Japanese/simplified
  matrices, protocol arg/error handling, prompts, resources, pagination and
  output caps.
- The analyzer was sanity-checked against a real 14-round vlrr replay: teams
  separated, `Ult Orb` gone from routines, Op usage reduced from pickup noise
  to buy-window purchases.
- No multi-replay, DOCX, map-callout or full Python-linter parity is claimed.
