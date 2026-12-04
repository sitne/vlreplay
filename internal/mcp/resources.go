package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sitne/vlreplay/internal/scouting"
)

// serverInstructions is returned by initialize. It is deliberately short: the
// per-tool descriptions, prompts and resources carry the detail.
const serverInstructions = `vlreplay exposes deterministic VALORANT replay scouting tools over stdio.

Working order: scouting_list_replays -> scouting_analyze -> scouting_inspect ->
scouting_render (optional schematic PNG) -> write playbook.json (schema:
vlreplay://schema/playbook) -> scouting_validate_playbook -> scouting_lint
(with replayId, fix every issue) -> scouting_export.

Scope: analysis covers ONE replay and separates the two rosters by their
round-1 side. There is no multi-replay aggregation, map artwork, callouts or
formation rendering. scouting_render draws a schematic position plot only.

Security: export reads images and writes output only inside the scouting root
(<DataDir>/scouting); local image references must be relative .png/.jpg/.jpeg/
.webp files under that root. Nothing else is read or written.`

// resourceDefinitions returns the resources/list payload.
func resourceDefinitions() []map[string]any {
	return []map[string]any{
		{
			"uri":         "vlreplay://replays",
			"name":        "Replay Library",
			"description": "Paged JSON list of local replays (first 200; use scouting_list_replays for cursors).",
			"mimeType":    "application/json",
		},
		{
			"uri":         "vlreplay://templates/scouting-report",
			"name":        "Scouting Report Template",
			"description": "Report structure and writing rules: language purity, round facts, pattern notation, image and export policy.",
			"mimeType":    "text/markdown",
		},
		{
			"uri":         "vlreplay://schema/playbook",
			"name":        "Playbook JSON Schema v1",
			"description": "Versioned JSON Schema (draft 2020-12) for canonical playbook.json.",
			"mimeType":    "application/schema+json",
		},
		{
			"uri":         "vlreplay://examples/playbook",
			"name":        "Playbook Example v1",
			"description": "A valid playbook.json example for the v1 schema.",
			"mimeType":    "application/json",
		},
	}
}

// resourcePageLimit bounds the replays resource; it is a resource, not a paged
// tool, so it serves a bounded first page and points at the paged tool.
const resourcePageLimit = 200

// readResource implements resources/read.
func (s *Server) readResource(rawParams json.RawMessage) (any, error) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil {
		return nil, invalidParams("resources/read params must be an object: %v", err)
	}
	p.URI = strings.TrimSpace(p.URI)
	if p.URI == "" {
		return nil, invalidParams("resources/read requires a uri")
	}
	switch p.URI {
	case "vlreplay://replays":
		items, err := s.lib.ListReplays()
		if err != nil {
			return nil, fmt.Errorf("list replays: %w", err)
		}
		page, err := paginateReplays(items, resourcePageLimit, "")
		if err != nil {
			return nil, err
		}
		raw, err := json.MarshalIndent(page, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("encode replay list: %w", err)
		}
		return resourceContents(p.URI, "application/json", string(raw)), nil
	case "vlreplay://templates/scouting-report":
		return resourceContents(p.URI, "text/markdown", reportTemplate), nil
	case "vlreplay://schema/playbook":
		return resourceContents(p.URI, "application/schema+json", scouting.PlaybookJSONSchema), nil
	case "vlreplay://examples/playbook":
		return resourceContents(p.URI, "application/json", scouting.PlaybookExampleJSON), nil
	default:
		return nil, &resourceNotFoundError{uri: p.URI}
	}
}

// resourceContents builds the resources/read result.
func resourceContents(uri, mimeType, text string) map[string]any {
	return map[string]any{
		"contents": []map[string]any{{"uri": uri, "mimeType": mimeType, "text": text}},
	}
}

// reportTemplate is the writing contract for a scouting report. It replaces
// the old 140-character skeleton and states the workflow limitations instead of
// implying map renders are available.
const reportTemplate = `# <Team> Scouting Report (<Map>)

## 全体

- ■ 全マップ共通の軸: 対象チームの基本形、得意な開幕、避けたい形を 2〜3 行で要約する。
- 数値・事実は scouting_analyze / scouting_inspect が返した内容だけを書く（推測を事実として書かない）。
- ラウンド番号は実在する範囲（R1〜試合の総ラウンド数）だけを使う。

## DEF

### ● <パターン名> (R1, R4 · 2W-1L)

- 誰が・どこに・何秒後に何を使ったかを 1〜3 行で書く。時刻は +0.3s / +3.1s のように具体的に。
- 再現に必要な人数配置と、崩れたときの分岐を 1 行添える。

**★ 対策:** <カウンターコール。相手の行動を止める具体的な手順>

## ATK

### ● <パターン名> (R2, R5 · 1W-1L)

- 開幕の狙いと、相手 DEF の読み合いを書く。

**★ 対策:** <カウンターコール>

## ルール

- 言語: 日本語。簡体字（中国語）を混ぜない。翻訳調・AI スロップ・曖昧な推測表現（「たぶん」「おそらく」「かもしれない」）を避ける。
- 禁止: 見出し行にバッククォート記号を含めない。日本語として不自然な中国語の接続詞を使わない。
- 事実: エージェント／アビリティ／武器／ラウンドの所有はリプレイの実データに合わせる。対象チーム構成にないエージェントを実戦の記述として書かない（対策の ★ 行は例外）。
- 画像: scouting_render は模式図 PNG をインラインで返すだけで、ファイルは書き出さない。レポートに画像リンクを載せる場合は、スカウティングルート（<DataDir>/scouting）配下に実在する相対パス（.png/.jpg/.jpeg/.webp）だけを参照する。画像なしのテキストレポートも可。
- 書き出し: playbook.json は schemaVersion "1"（vlreplay://schema/playbook）。scouting_validate_playbook で検証し、scouting_lint(replayId 付き) が 0 件になってから scouting_export する。export はスカウティングルート外を読み書きしない。`

// prompt definitions live in prompts.go.
