---
name: scouting-report
description: Generate a verified VALORANT scouting report and canonical playbook.json with vlreplay's deterministic scouting MCP tools (single replay; text-first with an optional schematic PNG). Use for VALORANT scouting reports, playbooks, round/ability analysis, linting and export.
version: 2
---

# VALORANT Scouting Report Workflow (`vlreplay`)

Use the `vlreplay` stdio MCP server (`vlreplay.exe mcp`) or the
`vlreplay scouting ...` CLI. This skill is harness-agnostic Markdown; the
harness-specific pieces are the MCP registration snippets below.

## What this engine does — and does not do

Read this before writing anything.

- **Single replay only.** `scouting_analyze` analyses one replay. The two
  rosters are separated by their round-1 side (`startTeam`), so a DEF routine
  belongs to one roster, not "the team that defended". There is no
  multi-replay aggregation, target-team selection or per-map merge.
- **Text-first.** The engine returns JSON and Markdown. `scouting_render`
  draws a **schematic** PNG: dots for players (attacker red / defender teal /
  dead grey), slot numbers in the dots, the spike, a 1 m grid. It does **not**
  draw map artwork, walls, callouts, formations, agent icons or weapon icons.
  Never describe those as present.
- **No map display names or callouts.** `analyze` returns the raw `mapUrl` and
  a codename (`mapCode`), not a display name or lane/formation data.
- **Lint is a focused subset**, not the full vlrr Python linter: simplified-
  Chinese leaks (curated set), banned hedge phrases, round bounds, heading
  backticks, image path/duplicate rules, and (when a replay is given) agents
  that did not play in that replay. Structural map/DEF/ATK/image-presence and
  per-round skill-ownership checks are not implemented — see
  `references/parity-gaps.md`.
- **Export is confined.** Images are read and outputs written only inside the
  scouting root (`<DataDir>/scouting`). Absolute paths, `..`, non-image
  extensions, symlink escapes and oversized files are rejected. MCP clients
  cannot browse host paths, so report exported paths to the human.

## 1. Register the MCP server

Prerequisites: a built `vlreplay.exe` (release build or `go build -o
vlreplay.exe .`), and a data directory that contains your replays
(`VLREPLAY_DATA_DIR` or the default `%APPDATA%\vlreplay`). Prefer an absolute
executable path. In JSON, escape Windows backslashes (`C:\\tools\\vlreplay.exe`)
or use forward slashes.

### opencode v2 (verified shape)

opencode v2 reads the `mcp` block and normalises it to `mcp.servers`. A file
using `mcpServers` is parsed but the server is **not registered** (opencode
drops the unknown key). Use:

```json
{
  "mcp": {
    "vlreplay": {
      "type": "local",
      "command": ["C:\\tools\\vlreplay.exe", "mcp"],
      "enabled": true
    }
  }
}
```

Put this in `opencode.json` / `opencode.jsonc` (project) or
`~/.config/opencode/opencode.json` (global), then run `opencode debug config`
and confirm `vlreplay` appears under `mcp.servers`.

### Claude Desktop / Antigravity (Claude-style `mcpServers`)

```json
{
  "mcpServers": {
    "vlreplay": {
      "command": "C:\\tools\\vlreplay.exe",
      "args": ["mcp"]
    }
  }
}
```

- Claude Desktop: `%APPDATA%\Claude\claude_desktop_config.json`, then restart
  Claude.
- Antigravity: its `mcp_config.json` uses the same `mcpServers` shape; confirm
  in your Antigravity build (the local file we inspected was empty, so this
  form is expected but unverified end-to-end).

### DSH

DSH does not read `mcpServers` for local servers; it mounts an MCP client
through a configuration-only bundle. Create a bundle whose `package.json`
declares `dsh.bundle.patch`, and a patch that inserts
`@deepseek-ai/dsh-mcp-client`:

```yaml
# cordis.patch.yml
- insert:
    - id: vlreplay-mcp
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: vlreplay
        transport: stdio
        command: 'C:\tools\vlreplay.exe'
        args: ['mcp']
        failOnStartupError: true
```

```json
{
  "name": "@local/vlreplay-mcp",
  "version": "1.0.0",
  "private": true,
  "type": "module",
  "files": ["cordis.patch.yml"],
  "dsh": { "bundle": { "patch": "./cordis.patch.yml" } }
}
```

Install the bundle through DSH's plugin manager / profile, then call a
`mcp__vlreplay__*` tool to verify. (Format follows the installed DSH
`dsh-doc` MCP bundle reference; exact install UI depends on your DSH release.)

### Raw stdio / CI probe

```powershell
'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}' |
  & C:\tools\vlreplay.exe mcp
```

Framing is line-delimited JSON-RPC 2.0 on stdin/stdout; logs go to stderr.
Requests other than `ping`/`initialize` before `initialize` return `-32002`.

> CLI-only hosts: `vlreplay scouting analyze|inspect|lint|export` exists, but
> `render` and playbook validate have **no CLI subcommand** yet (that needs a
> `main.go` change). Use MCP for the full flow.

## 2. Tool sequence

1. **Discover** — `scouting_list_replays({"limit":50})`. Page with
   `nextCursor` (`{"cursor":"v1:50"}`). Default 50, max 200.
2. **Analyze** — `scouting_analyze({"replayId":"<id>"})`. Read:
   - `teams[]` (`startTeam`, `agents`, rounds on ATK/DEF)
   - `agentCatalog[]` (slot → agent → round-1 side)
   - `opUsage[]` and `opRounds[]` — buy-window Operator/Outlaw purchases only
     (mid-round pickups are excluded)
   - `coreRoutines[]` — `startTeam` + `side` + `agentName` + ability, threshold
     `max(2, ceil(45% of that roster's rounds on the side))`; non-agent pickups
     (Ult Orb, passives) are excluded
   - `roundSummary[]` (winner, plant site, kills, duration) and `facts[]`
   - `mapCode` is the internal codename, not a display name
3. **Inspect** — `scouting_inspect({"replayId":"<id>","round":4,"fromSec":0,"toSec":12,"limit":100})`.
   Kills/abilities are round-scoped; the sample frame is compact. `limit`
   default 100, max 1000. Windows over 300 s are rejected.
4. **Render (optional)** — `scouting_render({"replayId":"<id>","round":4,"atSec":0})`
   returns an inline `image/png` plus JSON metadata (slot, agent, team, hp,
   weapon, x/y). It is a schematic position plot only.
5. **Playbook** — get the contract with `scouting_get_playbook` or resources
   `vlreplay://schema/playbook` and `vlreplay://examples/playbook`. Write
   `playbook.json` (schemaVersion `"1"`), then
   `scouting_validate_playbook({"playbookJson":"...","replayId":"<id>"})`.
   Use the rendered `markdown` as the report body.
6. **Lint to zero** — `scouting_lint({"markdown":"...","replayId":"<id>"})`.
   **Always pass `replayId`**: without it round-range and agent fact checks are
   skipped (the result says so); with an unknown/broken id the tool returns
   `isError: true` instead of a false clean result. Fix until `count` is 0.
7. **Export** — `scouting_export({"markdown":"..."})` writes
   `report_standalone.md` + `report_notion.zip` under
   `<DataDir>\scouting\export-<timestamp>-<rand>\`. Optional `outDir` must be a
   plain name; `baseDir` a relative directory inside the scouting root.
   Existing files are never overwritten.

## 3. Playbook v1 contract

Required: `schemaVersion:"1"`, `title`, `patterns[]` (1–30).
Each pattern: `side` (`"DEF"`/`"ATK"`), `name` (unique), `rounds` (1-based,
exists in the replay), `wins`, `losses`, `description`.
Optional: `targetTeam`, `mapName`, `summary[]`, `counterCall`, `imagePath`.

Rules the validator enforces:

- `wins + losses == len(rounds)` and both non-negative.
- Round numbers exist in the analysed replay (when `replayId` is passed).
- Pattern names are unique (case-insensitive).
- Description is non-empty; title/name length limits.
- `imagePath`, when present, is a relative `.png/.jpg/.jpeg/.webp` path inside
  the scouting root that exists; absolute paths and `..` are rejected.
- Unknown fields and a missing `schemaVersion` are rejected in strict (MCP)
  mode.

Example (valid):

```json
{
  "schemaVersion": "1",
  "title": "OZE Scouting Report (Lotus)",
  "targetTeam": "OZE",
  "mapName": "Lotus",
  "summary": ["Fade の Haunt が DEF の定番。Op は Chamber が購入。"],
  "patterns": [
    {
      "side": "DEF",
      "name": "A サイト 2-1-2 セットアップ",
      "rounds": [1, 4, 7],
      "wins": 2,
      "losses": 1,
      "description": "Fade の Haunt を A メインに投げ、Omen のスモークで A ラフを切る。",
      "counterCall": "Haunt の着弾音を確認したら B へのローテートを早める。"
    }
  ]
}
```

## 4. Lint codes

| Code | Meaning | Fix |
|---|---|---|
| `CHINESE_LEAK` | Simplified-Chinese-only character/sequence (e.g. 胜, 边, 线, 图, 战, 烟, 雾, 闪, 然后). Ordinary Japanese 会/来/点/機/号 are **not** flagged. | Rewrite in natural Japanese. |
| `BANNED_PHRASE` | たぶん / おそらく / かもしれない / AIとして | State only tool-backed facts. |
| `ROUND_OUT_OF_RANGE` | `R<n>` outside 1..totalRounds | Correct the round or drop the claim. |
| `HEADING_BACKTICK` | Backtick in a heading line | Remove it. |
| `IMAGE_PATH` | Absolute path, `..`, or non-image extension | Use a relative image under the scouting root. |
| `IMAGE_MISSING` | Local image does not exist under the root | Add the file or drop the link. |
| `IMAGE_DUPLICATE` | Same image reused for different patterns | Render/inspect another round. |
| `AGENT_NOT_IN_REPLAY` | Agent named in the body did not play in this replay (`★` counter-call lines are exempt) | Use an agent from `agentCatalog` or move it to a `★` line. |

## 5. Export security rules

- Root: `<DataDir>/scouting` (MCP). CLI `export` is confined to the report's
  directory.
- Local image refs: relative only, extensions `.png/.jpg/.jpeg/.webp`, at most
  16 MiB each and 64 MiB total; missing files are **errors**, not silent
  broken links.
- `outDir`: plain name inside the root; fixed output names
  `report_standalone.md` / `report_notion.zip`; no overwrite (choose another
  `outDir`).
- Remote (`http(s):`) and `data:` image refs pass through untouched.
- `scouting_render` returns an inline PNG but does **not** save it. A report
  exported through MCP cannot auto-embed a rendered image unless the file
  already exists under the scouting root. Do not claim otherwise.

## 6. Writing rules

- Japanese report. No simplified-Chinese characters, no translationese, no
  hedging phrases.
- Only facts returned by `scouting_analyze` / `scouting_inspect`. Round
  numbers must exist. Agent/ability ownership must match.
- Structure: map/overall summary, `## DEF` and `## ATK` sections, `### ●`
  pattern headings with round lists and W-L, `**★ 対策:**` counter-calls.
- Keep pattern explanations to 1–4 lines; the linter does not enforce size yet
  (documented gap).

## 7. Verification checklist

- `tools/list` shows 8 `scouting_*` tools.
- `scouting_analyze` returns `teams` with both rosters.
- `scouting_render` returns an image and `note` mentioning "schematic".
- Every `scouting_lint` issue fixed; final `count == 0` **with `replayId` set**.
- Export paths are under `<DataDir>\scouting`.
- If registering in opencode v2: `opencode debug config` shows the server under
  `mcp.servers`.

See `references/parity-gaps.md` for what is deliberately not ported yet.
