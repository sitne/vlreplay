# デスクトップ版（ネイティブUI）

MyGo の `ui` パッケージで描くデスクトップ版です。**`vlreplay.exe` の既定起動は
このネイティブUI**で、WebView/Chromium を使いません（プロセス1つ）。
ブラウザ版は `--web` の **Go WASM 共有ビューア**として同梱し、リプレイ
コア (`internal/replay`) をデスクトップと共有します。

## デザイン言語

ネイティブUIの見た目は、隣の `../v2t/web`（**War Room**）の
`src/styles/warroom.css` を参照します。旧 WebView 版の紫・ラベンダーの
パレットから移行し、次のトークンで揃えています（`internal/nativeui/theme.go`）。

| 役割 | 値 | War Room |
| --- | --- | --- |
| 背景 / パネル / カード | `#07090c` / `#0e131a` / `#131b24` | `--bg` / `--panel` / （edge 系） |
| 本文 / 補助文字 | `#eef3f7` / `#8b98a8` | `--ink` / `--muted` |
| アクセント | `#f5b642`（amber 1色） | `--amber` |
| 罫線（制御 / 装飾） | `#5f7186` / `#1e2833` | `--edge` 系 |
| 角丸 | 3px | `3–4px` |
| 陣営色 | `#1de9b6` / `#ff4655`（VALORANT の色を維持） | `--def` / `--atk` に近い |

**フォーカスリングだけは amber ではなく near-white**（`colorAccentStrong`）。
暗い面の上で amber は「明るい縁」として読めず、アクセシビリティの
コントラスト検査（`tokens_test.go`）と焦点の視認テストが near-white を前提に
しているためです。陣営色をゲームの値のまま残すのは、これが装飾ではなく
データだからです。

## ビルドと起動

```powershell
# 開発（ネイティブUIを直接起動）
go run .

# Web 版 WASM の再生成（cmd/wasm・internal/replay・internal/assets を変えたとき）
go generate ./internal/web

# デスクトップ版（単一実行ファイル）
go build -trimpath -ldflags="-H windowsgui" -o build\windows-amd64\vlreplay.exe .

# インストーラ付き配布ビルド（アイコン・版情報・埋め込みWASM）
go tool mygo build
```

配布物のアセット（`resources/assets`）はリポジトリに含めず、ビルド前に
開発機の `../v2t` / `../vlrr` から配置します（`docs/packaging.md` 参照）。
`--web` の UI は exe に埋め込まれるため、古い `dist/` は参照しません。
`go generate ./internal/web` は `internal/web/static/vlreplay.wasm` と
`wasm_exec.js` を Go ツールチェーンに合わせて作り直すので、生成物も
コミットします（CI が生成後の `git diff --exit-code` で鮮度を検査します）。
Windows の PowerShell でもそのまま動きます（`wasmbuild` は Go 製で、
`GOOS=js GOARCH=wasm` を自分で設定します）。生成物は Windows と Linux で
同一バイトになるよう `-buildid=` と、埋め込み JSON の LF 固定
（`.gitattributes`）で作っています。

起動オプション（主に検証・スクリーンショット用）:

| フラグ | 説明 |
| --- | --- |
| `-replay <id>` | 起動時に指定リプレイを開く |
| `-t <ms>` | 起動時に指定グローバル時刻へシーク |
| `-drawer` | コーチングドロワーを開く |
| `-picker library\|import` | 統合ライブラリ／取り込みを開く |
| `-export` | 動画出力ダイアログを開く |
| `-help` / `-settings` / `-detail` | ヘルプ／表示設定／プレイヤー詳細を開く |

`-replay` を指定しない場合、前回開いていたリプレイを `native_state.json`
から自動復元します。

## 主な機能

- **ライブラリ**: 検索・並び替え・種別フィルタ・リネーム・2段階削除・IDコピー・再読込
- **取り込み**: VLR.gg URL 検査→抽出、YouTube/VOD URL、`.vrf`（複数選択・ローカル一覧）、
  JSON インポート、ジョブ進捗一覧
- **リプレイ**: 地図（ミニマップ回転・パン/ズーム/ホバー/選択）、プレイヤーアイコン＋
  HPバー、アビリティ/地面効果/ドア、スパイク、デスX、キルフィード（画像付き）、
  視界コーン（壁遮蔽・ドア遮蔽）、トレーサー、移動トレイル、コールアウト、
  アビリティのアイコンバッジ（ホバーで金枠）とアビリティ/ドアの詳細ツールチップ
- **再生**: Space/←→（2秒・Shiftで5秒）、`[`/`]` ラウンド移動、
  ラウンド勝敗タイル・フェーズ帯スクラブバー・キル/設置/解除/爆破マーカー・ホバー時刻表示、
  0.25x〜4x の再生速度、スコア・フェーズ・時計・設置情報
- **プレイヤー**: HUD から詳細（ライブ状態・表示名編集・チーム切替）、`1`–`0` フォーカス
- **描画**: 移動/定規/フリー/直線/消しゴム、色4種、undo/redo/全消去、ラウンド別に
  セッションへ保存（WebView と同形式）。移動ツールで既存ストロークをクリック選択→
  ドラッグ移動、Delete/Backspace で削除（どちらも undo 可・自動保存）
- **分析ドロワー**: 戦術分析（スイング・編成・プレイブック）、仮説・メモ、
  スライド表示とシーク
- **動画出力**: 現在ラウンド/全ラウンド/範囲指定、買いフェーズ処理（2秒前から/3倍速/通常）、
  速度1/1.5/2倍、チーム名、720p/1080p/1080×1080、品質3種、注釈・10人選手カード・
  スコアボード・スパイク進捗・キルフィードの焼き込み。ネイティブのオフスクリーン描画→ffmpeg（H.264）
- **通知/読込**: 取り込み・書き出し・保存などのトースト通知、リプレイ読み込み中の
  オーバーレイ（非ブロッキング／Escキャンセル）、読み込み警告の ⚠ ダイアログ
- **デスクトップシェル**: カスタムタイトルバー（ドラッグ/OSボタン/リプレイタイトル連動）、Ctrl+K / Ctrl+Shift+P のコマンドパレット、モーダルのフォーカス復帰とスクリーンリーダー通知
- **設定/ヘルプ**: 表示レイヤー・アイコン拡大の永続化、クイックトグル/プリセット、ショートカット一覧

## 永続化

| 保存先 | 内容 |
| --- | --- |
| `DataDir/sessions/<replayId>.json` | 描画・定規・仮説・メモ・表示名・アイコン拡大（WebView と互換） |
| `DataDir/native_state.json` | 画面・最後のリプレイ・ドロワー・ツール/色・レイヤー・アイコン拡大 |
| MyGo `StateKey` (`vlreplay-main`) | ウィンドウ位置・サイズ・最大化 |

`DataDir` は優先順に `VLREPLAY_DATA_DIR`、後方互換の `V2T_GO_DATA_DIR`、
未指定なら MyGo のユーザーデータディレクトリ（`%APPDATA%\vlreplay`）です。
旧WebView版と同じセッションファイルを使うため、描画や仮説はそのまま引き継がれます。

## 構成

```
main.go            既定のデスクトップ起動（nativeui.Run）/ --web サーバ
cmd/wasm           Go/WASM 共有ビューアのエントリ（internal/web/static に埋め込み）
internal/nativeui   View / 各画面・ダイアログ・Canvas描画・状態永続化
internal/web       --web サーバ・埋め込み静的アセット（vlreplay.wasm）
internal/replay     リプレイ読込（v2t/vlrr）・FrameState・分析データ
internal/{library,assets,session,titles,ingest,service,videoexport,updater}
```

## 型・コントラスト・余白トークン（C バッチ）

`internal/nativeui/theme.go` が型・余白・境界色の唯一の定義元です。

- **型スケール**: 11（メタ情報: HUD 数値・チップ・バッジ）/ 12（補助文・凡例・
  ダイアログのヒント）/ 13（本文）/ 15（タイトル）/ 17（ダイアログ表題）/
  22（再生時計）。**11 px 未満の可視テキストは禁止**（アイコンは文字ではなく SVG）。
  旧 8/9/10 px 層は廃止し、`TestTypeScaleHasNoSub11FontSize` がリテラルと
  パッケージ定数の両方を検査します。
- **コントラスト**: `colorBorderDecorative`（α 10–18%、区切り線・パネル縁）と
  `colorBorderControl`（#7a7099、パネル上 4.2:1・カード上 4.0:1・背景上 4.4:1）を
  分離。ボタン・入力・セグメント・フォーカス可能行は control、区切り線は
  decorative。`TestThemeContrastTokensPassWCAG` が本文 4.5:1・操作境界 3:1 を
  実トークンから測定します。
- **無効状態**: MyGo の半透明ディミングに加えて `colorDisabledFill` のフラットな
  面色と、無効理由をツールチップ（Description）へ。undo/redo・ラウンド送り・
  書き出し・スライド移動が対象（`TestDisabledControlsCarryReasonAndFace`）。
- **余白**: 4/8/12/16 のみを構造的な gap/padding に使用（`spaceXS/S/M/L`）。
  1–2 px はグリフとその文字の間隔に限る。
- **モーダル**: `appModal` がスクリムを 72% に暗くし（MyGo 標準は 40%）、
  ダイアログのヘッダーと背後のツールバーが同じ行に見える問題を解消（F-45）。
- **閉じる操作**: すべてのダイアログとドロワーは `closeButton`（✕ SVG +
  `Label("閉じる")` + Esc + 32 px ヒット領域）に統一（F-35）。
- **失敗表示**: セッション保存・アプリ状態保存・分析読み込みの失敗は
  `statusErrorLine`（警告アイコン + 12 px + `Role(status)`）で常設表示（F-48）。
- **ヒット領域**: 一次操作（描画ツール・色チップ・元に戻す/やり直し・
  選択削除/全消去・トランスポート）は **44×44 px**（DADS のタッチ目標、
  インタラクション監査 I-06）。見た目は 26〜28 px のまま、当たり判定だけを
  広げています。トップバーのアイコン・ダイアログの閉じる・ポップオーバーの
  操作は **32 px** のままです（desktop 専用ウィンドウの例外。44 px にすると
  960×600 でトップバーが折り返し、地図の高さを奪うため。`hitSize` の注記と
  `transportHitSize`）。960×600 では 44 px 化後も地図は 250 px 以上を維持し、
  `TestPrimaryHitTargetsMeet44` が主要操作の寸法と地図の収まりを検査します。

## アクセシビリティと操作の残差（D バッチ）

インタラクション監査の残り（I-01 / I-02 / I-05 / I-06 / I-07 / I-12）と
サーフェス監査の残りの P2/P3（F-36/37/38/43/44/53/54）への対応です。

- **フォーカスの可視化（I-01）**: 書き出しダイアログは開いた時点で
  プレビュー（実行中は進捗領域）にフォーカスし、**テーマのフォーカスリングを
  描きます**。MyGo はキーボード由来のフォーカスにしかリングを描かないため、
  ダイアログのプログラム的 AutoFocus には両領域が明示的にリングを描画します。
  `FocusRing(false)` はパッケージ内に残っていません。1×1 の不可視フォーカス
  シンクは削除しました（`TestExportPreviewFocusIsVisible`,
  `TestExportProgressFocusIsVisible`）。
- **Label in Name（I-02, WCAG 2.5.3）**: `選択削除` / `全消去` の表示語が
  そのままアクセシブル名になり、説明は Description/ツールチップに移りました。
  `⚠ 2 件の読み込み警告` のバッジと、プレイヤー詳細の切替ボタン
  （`<名前> の詳細 (P3)`）も同様です。`TestVisibleLabelsInAccessibleNames` と
  `TestPlayerSwitchLabelsNameThePlayer`。
- **Esc とキーリピート（I-05）**: Esc は「ジェスチャ → 描画ツール → 選択 →
  ドロワー → リプレイ → ライブラリ」の順に一段ずつ解除します。描画ツール選択中
  の Esc はライブラリに飛ばず、まず `移動` に戻ります。同じツールキーを
  `toolDoubleClickWindow`（600 ms）以内に2回押すと、ツールボタンのダブル
  クリックと同じく `移動` に戻ります。戻るボタンのツールチップとヘルプに
  明記しています（`TestEscLeavesDrawingToolBeforeLibrary`,
  `TestToolKeyDoublePressReturnsToPan`）。
- **選択状態のセマンティクス（I-13）**: ツール・色チップ・レイヤー切替・
  プリセットは `RoleToggleButton` + `Checked`（aria-pressed）、書き出しの
  選択肢は `RoleRadio` + `Checked` で、`RoleButton` に `Selected()` を使う
  箇所はありません。ツール名からショートカット文字を外し、`KeyShortcuts`
  （aria-keyshortcuts）で公開しています。選択の変更はスクリーンリーダーへ
  アナウンスします（`TestToolAndColorStateIsChecked`）。
- **文字サイズ（I-07）**: 表示設定に **文字サイズ 100 / 125 / 150 %** を追加。
  型トークン（`theme.go` の `baseFontSize*` を基準とする変数）を毎フレーム
  まとめて拡大し、OS のテキストサイズが大きい場合はその値も反映します
  （上限 150%）。125% は 960×600、150% は 1100×780 でレイアウトを検証
  （`TestTextScalePreferenceScalesText`, `TestTextScaleKeepsLayout`）。
  `native_state.json` の `textScale` に保存します。
- **非視覚のキャンバス情報（I-12）**: リプレイマップ領域の Description は
  ホバー/検査中のアビリティ・ドア・選手カードのテキストになり、何も無いときは
  キー操作の短い説明になります。キルフィードは `RoleLog`、各行は
  `RoleArticle` + 「A が B を Vandal でキル」の名前。ラウンドスクラブバーは
  キル/設置/解除/爆破の要約を Description に、全体タイムラインはラウンド・
  キル・設置の合計を持ちます（`TestKillFeedIsSemanticLog`,
  `TestTimelineEventSummaryIsNonvisual`,
  `TestMapCanvasDescriptionCarriesTheHoverCard`）。
- **サーフェス P2/P3**: ラウンド表記から `R` 接頭辞を外し（`1 / 4`、F-36）、
  更新系の名前を対象ごとに分け（`アプリ更新`, `ゲームデータ更新`,
  `ジョブを更新`, `v0.4.0 が利用可能`, F-37）、`Web UI` を
  `ブラウザ版を開く` に統一（F-38）。ドロワーの追加動詞を `追加` に統一し、
  空状態は入力にフォーカスがある間は出さない（F-43）。ピッカーの
  `分析付/スライド付/タイミング付` は `+N` チップ1つに（F-44）。警告
  ダイアログの無関係な `ライブラリを開く` を削除（F-53）。ライブラリの
  バージョン表記はタイトルバーのツールチップへ移動（F-54）。

## 検証

```powershell
gofmt -l main.go cmd internal
go build ./... ; go vet ./...
go test -count=1 ./internal/nativeui ./internal/web
$env:GOOS = "js"; $env:GOARCH = "wasm"; go build -o $env:TEMP\vlreplay.wasm ./cmd/wasm
go generate ./internal/web   # 生成物に差分が出たらコミットする（CI が鮮度を検査）
```

レイアウト・シェル・ライブラリのテストは、手元の実リプレイが無い環境（CI）では
一時ディレクトリに書いた合成 vlrr バンドルで動きます（`synthetic_test.go`）。
`TestReplayLayoutAtSmallWindows` は 960×600 の地図の高さを検査するので、
トップバーが折り返して地図を潰す回帰は CI で落ちます（Windows は製品基準の
250 px、Linux/macOS はフォント差のため緩い下限。250 px は Windows CI ジョブが
検査します）。
Web UI（ブラウザ共有）は幅の広いウィンドウではトップバーのボタン、狭い
ウィンドウではコマンドパレット（Ctrl+K）から開けます。

実画面は `cua-driver` でウィンドウキャプチャし、`output/ui-review/*.png` に
履歴を残しています（画像は git 管理外）。

## 実測（i7-12700KF / Windows 11）

| | ウィンドウ表示 | プロセス | ワーキングセット |
| --- | --- | --- | --- |
| ネイティブ版（ライブラリ） | 422 ms | 1 | 79 MB |
| ネイティブ版（リプレイ再生） | 446 ms | 1 | 137 MB |

ネイティブ版は1プロセス（WebView/Chromiumなし）で、UIスレッド上で直接描画します。旧WebView版は7プロセス・約497MBでした（履歴）。

## 既知の差分（P3 / 意図的な差）

P0/P1/P2 のパリティ項目は解消済み（詳細は `docs/native-parity-audit.md`）。
残るのは見た目・nice-to-have の P3 と、次の意図的な差です。

- 動画出力はフルスクリーンではなくダイアログ内プレビュー（`H` で設定を隠す）。React のフルスクリーン編集画面とは構成が異なります。
- アビリティの煙/円形の塗りalpha、壁の装飾、スパイクの一部図形などは近似表現（描画APIの制約）。
- 60fps 出力は `internal/videoexport` の対応 FPS（24/30）に依存（UIは30/24）。
- 配布物は Windows 向けのみ・未署名（SmartScreen警告あり）。アセットはビルド時に sibling リポジトリから同期します。
