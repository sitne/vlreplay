# Report template and writing rules

This mirrors the MCP resource `vlreplay://templates/scouting-report`. The
runtime resource is canonical; keep this file in sync when the resource
changes.

```markdown
# <Team> Scouting Report (<Map>)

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
```

## Rules

- **言語:** 日本語。簡体字（中国語）を混ぜない。翻訳調・AI スロップ・曖昧な
  推測表現（「たぶん」「おそらく」「かもしれない」）を避ける。
- **禁止:** 見出し行にバッククォート記号を含めない。日本語として不自然な
  中国語の接続詞を使わない。
- **事実:** エージェント／アビリティ／武器／ラウンドの所有はリプレイの実データ
  に合わせる。対象チーム構成にないエージェントを実戦の記述として書かない
  （対策の ★ 行は例外）。
- **画像:** `scouting_render` は模式図 PNG をインラインで返すだけで、ファイルは
  書き出さない。レポートに画像リンクを載せる場合は、スカウティングルート
  （`<DataDir>/scouting`）配下に実在する相対パス
  （.png/.jpg/.jpeg/.webp）だけを参照する。画像なしのテキストレポートも可。
- **書き出し:** playbook.json は `schemaVersion "1"`
  （`vlreplay://schema/playbook`）。`scouting_validate_playbook` で検証し、
  `scouting_lint(replayId 付き)` が 0 件になってから `scouting_export` する。
  export はスカウティングルート外を読み書きしない。

## Honest limits

- The engine is single-replay; do not present a report as multi-map or
  aggregated scouting.
- `scouting_render` output is a schematic position plot, not a map render.
  Do not write "2D マップ画像" as if artwork were generated.
- The linter is a focused subset; passing it does not prove full structural or
  per-round skill-ownership correctness. See `parity-gaps.md`.
