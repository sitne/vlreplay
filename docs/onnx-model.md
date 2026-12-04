# v2t の検出モデル調査（ONNX 化の前提）

- 調査対象: `sitne/v2t` `main` @ `38765bd`（2026-12-03 時点。ローカル `main` = `origin/main`）
- 目的: vlreplay 側で映像からの検出を ONNX 化する前提として、v2t が使う「検出モデル」の実体・入出力・ライセンスを確定する
- 関連: [ONNX Runtime 統合スパイク（`docs/onnx.md`）](onnx.md) — ONNX Runtime DLL の pin / 検証方式はこちら
- 関連: [HUD OCR の選定調査（`docs/ocr-survey.md`）](ocr-survey.md) — OCR 各方式の比較と推奨

> **結論: v2t に検出用の学習済みモデル（`.onnx` / `.pt` / `.engine`）は存在しない。**
> ミニマップのエージェント検出は OpenCV の古典 CV（テンプレート NCC + HSV リング）で、
> 唯一の ONNX は HUD 文字起こし用 RapidOCR（PP-OCRv4）の wheel 同梱モデル。
> したがって「v2t の検出モデルを ONNX で動かす」対象は無く、移植するならアルゴリズム移植か新規モデル学習になる。

## 0. 結論サマリ

| 項目 | 事実 |
| --- | --- |
| 検出モデルファイル | **なし**（リポジトリ・全 git 履歴に `.onnx` / `.pt` / `.engine` は 0 件） |
| ミニマップ検出 | 古典 CV。エージェントアイコンの NCC + 赤/青リングの HSV 検出（`src/v2t/minimap/detector.py` 481 行） |
| 唯一の ONNX | RapidOCR 1.4.4 の PP-OCRv4 det/rec/cls（HUD OCR 用。wheel 同梱、リポジトリ外） |
| 取得経路 | v2t はモデルをダウンロードしない。pip / uv が wheel を取得するだけ |
| 入力 | 1920×1080 BGR uint8 のフレーム。640×640 / RGB / /255 / letterbox ではない |
| 出力 | `DetectionCandidate` のリスト（px, py, role, NCC/ring スコア）。softmax クラス・IoU は無い |
| ライセンス | v2t は MIT。RapidOCR / PP-OCR は Apache-2.0。Riot のアイコン/マップ画像は非同梱 |
| 再配布 | 現状モデルの同梱は無い。OCR モデルは Apache-2.0 で再配布可（表記必要）。Riot アセットは非同梱（要確認） |

## 1. モデルファイルの場所・名前・サイズ・取得経路

### 1.1 検出モデル: 存在しない

| 確認方法 | 結果 |
| --- | --- |
| `git log --all --diff-filter=A -- '*.onnx' '*.pt' '*.pth' '*.engine'` | 0 件 |
| `git ls-files` の該当拡張子 | 0 件 |
| Git LFS | 未使用（`.gitattributes` なし） |
| `data/` / `outputs/` | `data/` の追跡は JSON のみ、`outputs/` は全体 gitignore。`*.png` と動画も `.gitignore` 済み |
| モデル取得スクリプト | なし（`src/v2t/assets/valorant_*.py` が取るのはアイコン・マップ画像・JSON のみ） |
| CI / GitHub Releases | モデルを配るワークフロー・リリース資産は無い |

再現コマンド:

```bash
git -C ../v2t log --all --diff-filter=A -- '*.onnx' '*.pt' '*.pth' '*.engine'
git -C ../v2t grep -n -i -E 'onnx|yolo|ultralytics|tensorrt' -- . ':!web' ':!uv.lock'
```

`git grep` のヒットは README の `onnxruntime-gpu` 説明、`pyproject.toml` の依存、
`hud/{state,sidebar,killfeed}.py` の `RapidOCR` import だけである。

### 1.2 唯一の ONNX: RapidOCR 同梱の PP-OCRv4

| ファイル | サイズ (bytes) | SHA-256 | 用途 |
| --- | ---: | --- | --- |
| `ch_PP-OCRv4_det_infer.onnx` | 4,745,517 | `d2a7720d45a54257208b1e13e36a8479894cb74155a5efe29462512d42f49da9` | テキスト検出（DB） |
| `ch_PP-OCRv4_rec_infer.onnx` | 10,857,958 | `48fc40f24f6d2a207a2b1091d3437eb3cc3eb6b676dc3ef9c37384005483683b` | テキスト認識（CTC） |
| `ch_ppocr_mobile_v2.0_cls_infer.onnx` | 585,532 | `e47acedf663230f8863ff1ab0e64dd2d82b838fceb5957146dab185a89d6215c` | 0°/180° 分類 |

- 場所: `site-packages/rapidocr_onnxruntime/models/`（wheel 同梱。v2t リポジトリ内ではない）
- wheel: `rapidocr_onnxruntime-1.4.4-py3-none-any.whl`、14,915,192 bytes、
  SHA-256 `971d7d5f223a7a808662229df1ef69893809d8457d834e6373d3854bc1782cbf`
- v2t 自身はモデルのハッシュ検証をしない。`uv.lock` が wheel の SHA-256 を固定し、
  wheel 内の `RECORD` に各モデルの base64 SHA-256 が記録されている（上表の hex と一致）
- 合計サイズは約 15.4 MiB（3 モデル + 設定）

## 2. 入力仕様

### 2.1 ミニマップ検出（実装されている検出）

テンソル入力は無い。`MinimapDetector` は 1080p フレームをそのまま受け取る。

| 項目 | 値 | 根拠 |
| --- | --- | --- |
| 入力画像 | 1920×1080 BGR uint8（フルフレーム） | `hud/profile.py:1`, `minimap/detector.py:379` |
| ROI | `x0-24 .. x0+size+24`, `y0-24 .. y0+size+24`（フレーム端でクリップ） | `detector.py:44-51` |
| ミニマップ size | 260–450 px（4 回転 × スケール探索で fit） | `hud/minimap_align.py:205-260` |
| スケール係数 | `size / 415.0` | `detector.py:45` |
| テンプレート | エージェントアイコン中央 72% を `13 * scale` px（奇数化）に縮小 | `detector.py:40, 74-79, 97-145` |
| 色順 | BGR（HSV 変換は `COLOR_BGR2HSV`） | `detector.py:390` |
| 正規化 | なし（uint8 → float32、HSV 変換のみ） | `detector.py:54, 413` |
| letterbox | なし（ROI をそのまま crop。パディング値の概念も無い） | `detector.py:388-390` |
| 背景フレーム | ライブフレームの時間中央値 `np.median` | `pipeline.py:151` |

前処理の順序:

1. ミニマップ ROI を crop し、背景フレームの同 ROI との差分を作る。
2. HSV で赤（ATK）/ 青緑（DEF）/ 白（スペクテイト）のマスクを作る。
   赤は `H<=16 or H>=158, S>=50, V>=75`、青緑は `70<=H<=108, S>=45, V>=85`、白は `S<=55, V>=195`。
3. リングカーネル（半径 5.5–9 px × scale のドーナツ）と中心カーネルで畳み込み、
   `donut = ring - 0.6 * center` を作る（`detector.py:187-192`）。
4. 前景妥当性 `fg_valid` を背景差分 18 以上かつ局所標準偏差 27 以上で作る（`detector.py:415-420`）。
5. 試合中の各エージェントについて、アイコン inner テンプレートの NCC を
   `cv2.matchTemplate(..., TM_CCOEFF_NORMED)` の 3 チャネル平均で全画面計算する（`detector.py:162-185, 426-435`）。
6. 視線コーン用に、床マスク上の V 上昇 × S 減衰のエネルギー写像を作る（`detector.py:439-443`）。

**640×640 への resize、RGB 変換、/255 正規化、pad 114 の letterbox は行わない。**

### 2.2 HUD OCR（唯一の ONNX）

| モデル | 入力名 | shape | dtype | 前処理 |
| --- | --- | --- | --- | --- |
| det | `x` | `[N, 3, H, W]` 動的（H/W は 32 の倍数） | float32 | 短辺 736 以上へアスペクト比保持リサイズ、`(x/255 - 0.5) / 0.5`、CHW |
| rec | `x` | `[N, 3, 48, W]` 動的 | float32 | 高さ 48、幅はバッチ内最大に合わせ右側ゼロパディング、`(x/255 - 0.5) / 0.5`、CHW |
| cls | `x` | `[N, 3, H, W]` 動的（実運用は 48×192） | float32 | 同上 |

- 色順は BGR のまま投入される（OpenCV の crop をそのまま渡す）。
  mean / std が全チャネル 0.5 で同一のため、RGB/BGR の差は数値上現れない。
- v2t の rec-only 経路はグレースケール化 → 反転 → 2.5 倍 → 白パディング → 3ch BGR に戻す
  （`hud/state.py:137-151`）。det+rec のフル OCR はキルフィード帯を 2.0 倍して投入する
  （`hud/killfeed.py:282-295`）。

## 3. 出力仕様

### 3.1 ミニマップ検出

| 項目 | 値 |
| --- | --- |
| 出力 | `(atk_cands, def_cands)` の 2 リスト |
| 要素 | `DetectionCandidate`（`detector.py:15-27`） |
| 座標 | フル 1080p フレームの `px`, `py` |
| スコア | `ring_score`, `white_ring_score`, `agent_scores`（NCC）, `view_conf` |
| クラス | 固定クラス無し。`role` は `"atk"` / `"def"`（リング色）。エージェントは `agent_scores` の最大 |
| confidence | 無い。上記スコアは非校正のヒューリスティック |
| IoU / NMS | IoU 無し。局所最大 + 距離ベース NMS |

出力フィールド:

| フィールド | 意味 |
| --- | --- |
| `px`, `py` | フレーム座標（1080p） |
| `role` | `"atk"` / `"def"` |
| `ring_score` | チーム色リングのドーナツ応答 |
| `white_ring_score` | 白リング（スペクテイト）応答 |
| `view_dx`, `view_dy`, `view_conf` | 視線方向の単位ベクトルと確信度 |
| `agent_scores` | エージェント slug → NCC スコア |

閾値・NMS（`detector.py:194-298`）:

- 有効条件: `playable_mask & fg_valid`、非スペクテイト時は `ring > 0.08`、
  スペクテイト時は `ring > 0.03` または `white > 0.10`。
- ピーク条件: `fmap >= 0.28` かつ `(fmap >= 0.34 または ring_eff >= 0.13)`。
- スコア: `fmap + 0.35 * min(ring_eff, 0.5)`。
- NMS: `cv2.dilate` の局所最大 + 距離 `8 * scale` px。1 エージェントあたり最大 8 個。
- エージェント間マージ: `4.5 * scale` px。
- チーム間ブリード抑制: `7.5 * scale` / `10.5 * scale` とリング強度で弱い候補を落とす（`detector.py:341-377`）。

### 3.2 HUD OCR

| モデル | 出力名 | shape | 意味 |
| --- | --- | --- | --- |
| det | `sigmoid_0.tmp_0` | `[N, 1, H, W]` | 文字領域の確率マップ。DB 後処理（thresh 0.3, box_thresh 0.5, unclip 1.6） |
| rec | `softmax_11.tmp_0` | `[N, T, 6625]` | CTC。6625 クラス（文字セットは ONNX の `character` メタデータに埋め込み） |
| cls | `save_infer_model/scale_0.tmp_1` | `[N, 2]` | 0°/180° の 2 クラス |

## 4. 前処理・後処理のコード位置とライブラリ

| 処理 | 位置 |
| --- | --- |
| ミニマップ位置合わせ | `src/v2t/hud/minimap_align.py:205`（`align_minimap`）、`:260` |
| 検出器の前計算（ROI・テンプレート・カーネル） | `src/v2t/minimap/detector.py:33-160` |
| 検出本体 | `src/v2t/minimap/detector.py:379-471` |
| 密な NCC | `src/v2t/minimap/detector.py:162-185` |
| リング応答 | `src/v2t/minimap/detector.py:187-192`、HSV マスク `:396-402` |
| 候補抽出・NMS・マージ | `src/v2t/minimap/detector.py:194-298` |
| 視線推定 | `src/v2t/minimap/detector.py:300-339` |
| チーム間ブリード抑制 | `src/v2t/minimap/detector.py:341-377` |
| パイプラインからの生成・呼び出し | `src/v2t/pipeline.py:609`、`:897` |
| 背景フレーム（時間中央値） | `src/v2t/pipeline.py:151` |
| OCR エンジン生成 | `src/v2t/hud/state.py:115-131` |
| OCR rec-only 前処理 | `src/v2t/hud/state.py:137-155` |
| OCR の利用箇所 | `hud/sidebar.py:356, 667, 994`、`hud/killfeed.py:295, 317`、`hud/state.py:368, 376` |

| ライブラリ | 用途 | バージョン（`uv.lock`） |
| --- | --- | --- |
| `opencv-python`（`cv2`） | 検出・整列・前処理のすべて | 5.1.0.95 |
| `numpy` | 配列演算 | 2.5.5 |
| `onnxruntime-gpu` / `onnxruntime` | OCR 推論 | 1.32.0 |
| `rapidocr-onnxruntime` | OCR ラッパー + モデル同梱 | 1.4.4 |
| `scipy` | `tracker.py` の Hungarian のみ（検出には未使用） | 1.18.1 |

- **ultralytics / torch / tensorrt は依存に無い。** 検出に ONNX Runtime も使っていない。
- バージョン固定は `pyproject.toml` が `>=`、`uv.lock` が完全固定。
  `pyproject.toml` に `==` ピンは無い（`uv sync` は lock に従う）。

## 5. ライセンスと再配布可否

| 対象 | ライセンス / 出所 | 根拠 |
| --- | --- | --- |
| v2t 本体 | MIT | `LICENSE` |
| RapidOCR パッケージ | Apache-2.0 | wheel `METADATA` の `License: Apache-2.0` |
| PP-OCRv4 det/rec/cls モデル | PaddleOCR 由来（Apache-2.0 と推定） | wheel 同梱。ONNX メタデータにライセンス表記は無い |
| エージェントアイコン / マップ PNG | Riot Games のゲームアセット。`valorant.gs` / `valorant-api.com` から取得 | `AGENTS.md:24` が「ダウンロード画像をコミットしない」と明記。`.gitignore` で `*.png` 除外 |
| 第三者ライセンス集 | **無い**（`THIRD-PARTY-NOTICES` 相当のファイルは未整備） | `git ls-files` に LICENSE 以外の通知ファイル無し |

再配布の判断材料:

- **v2t の検出モデル**: 存在しないため、同梱可否の対象が無い。
- **RapidOCR / PP-OCRv4**: Apache-2.0。著作権表示とライセンス文を同梱すれば再配布できる。
  ただしモデルファイル単体にはライセンス表記が無く、PaddleOCR 側の Apache-2.0 に従うと解釈するのが妥当（要確認）。
- **Riot アセット**: v2t 自身がリポジトリに同梱していない。再配布許諾はリポジトリ内に記載が無く、
  同梱するなら法務確認が必要。vlreplay の既存 `sync-assets` と同じ「ビルド時取得・非同梱」運用が安全。
- **モデルを新規に採用する場合**: Ultralytics YOLO 系は AGPL-3.0 のため、閉源配布・同梱には不向き（要確認）。

## 6. モデル以外の CV 処理（工数見積り用）

| ファイル | 行数 | 役割 | Go 移植の難易度 |
| --- | ---: | --- | --- |
| `src/v2t/hud/minimap_align.py` | 267 | 4 回転 × スケールのミニマップ位置合わせ（edge NCC） | 中 |
| `src/v2t/minimap/detector.py` | 481 | エージェント検出（本調査の対象） | 中〜高 |
| `src/v2t/minimap/tracker.py` | 1,795 | 双方向トラック融合・Hungarian・平滑化（scipy） | 高 |
| `src/v2t/minimap/utility.py` | 2,140 | スモーク / 壁 / 移動スキルの古典 CV | 高 |
| `src/v2t/minimap/game_rules.py` | 1,116 | マップナビ・移動規則 | 中 |
| `src/v2t/hud/state.py` | 718 | HUD 状態・OCR・ラウンド境界 | 中 |
| `src/v2t/hud/sidebar.py` | 1,135 | 10 枚カードの HP / アーマー / アビリティ | 中 |
| `src/v2t/hud/killfeed.py` | 1,038 | キルフィード OCR・照合 | 中 |
| `src/v2t/video/fetcher.py` | 482 | yt-dlp / NVDEC / フレーム読み出し | 低〜中 |
| `src/v2t/pipeline.py` | 1,351 | 全体オーケストレーション | — |
| 参考: `src/v2t` 全体 | 28,978 | 上記を含む全 Python | — |

## 7. 配布するならこうする

### 7.1 現時点で pin できるモデル URL は無い

v2t はモデルを配布もダウンロードもしていないため、**初回 DL 用の URL / SHA-256 を
v2t から引き継ぐことはできない**。vlreplay 側でモデルを配るなら、新規に作るか、
既存の公開モデルを選んで新しく pin する必要がある。

### 7.2 推奨: モデルを配らず、検出アルゴリズムを移植する

- 既存の検出精度は古典 CV で達成済み（README の実測で検出 Recall 98–99.8%、
  位置誤差中央値 4–11 px）。ONNX 化の必須要件が無いなら、モデル配布リスクを負わない。
- 移植対象は `detector.py` + `minimap_align.py` の約 750 行。
  `cv2.matchTemplate(TM_CCOEFF_NORMED)` の 3ch 平均、HSV 閾値、`dilate` / `boxFilter` /
  `filter2D`、`INTER_AREA` リサイズの再現が主な難所。
- 必要アセットはエージェントアイコンとマップ PNG のみ。vlreplay は既に `sync-assets` で
  取得する運用なので、同じ「ビルド時取得・非同梱」を踏襲できる。
- 追加の ONNX Runtime 依存も不要になる。

### 7.3 新規に検出モデルを配る場合の pin 雛形

```go
const (
    modelVersion = "v1"
    modelURL     = "https://github.com/sitne/vlreplay/releases/download/models-v1/valorant-minimap-v1.onnx"
    modelSHA256  = "<64 桁の hex>"
)
```

- 初回起動時のみ DL し、`<DataDir>\models\` に一時ファイル + rename で配置する。
- 取得後に SHA-256 を全数検証し、不一致は fail-closed（削除して再試行エラー）。
  [docs/onnx.md](onnx.md) の `onnxruntime.dll` の pin / 検証と同じ方式に揃える。
- 入力仕様は新規に固定する（例: `1×3×640×640` FP32、RGB、`/255`、letterbox パディング 114）。
  **これは v2t 由来の仕様ではなく、新規モデル用の例**である。
- ライセンスは自前学習または Apache-2.0 / MIT を選ぶ。Ultralytics YOLO の重みは
  AGPL-3.0 なので、閉源配布には使わない（法務確認）。

### 7.4 OCR を載せる場合（必要なときだけ）

- `rapidocr-onnxruntime==1.4.4` を固定し、3 モデルの SHA-256（本書 1.2 の値）を pin する。
- Apache-2.0 の著作権表示・ライセンス文を同梱する。合計約 15.4 MiB。
- ただし vlreplay は VRF 取り込みが主経路なので、HUD OCR は通常不要。
  映像取り込みを足す場合でも、まず OCR なしで成立するかを確認する。

### 7.5 判断表

| 案 | モデル同梱 | 追加依存 | ライセンス | 推奨 |
| --- | --- | --- | --- | --- |
| A. 古典 CV を Go 移植 | 不要 | なし（画像処理のみ） | v2t MIT のみ | **推奨** |
| B. 新規モデルを初回 DL | なし（DL） | ONNX Runtime | モデル次第 | 精度要件がある場合 |
| C. OCR を同梱 | あり（15.4 MiB） | ONNX Runtime | Apache-2.0 | 原則不要 |

## 8. 未確定点

- v2t にモデルが無いことはローカル `main` `38765bd` 時点の事実。
  非公開ブランチ・別リポジトリに学習済みモデルがあるかは未確認。
- 前提の「v2t の検出モデル」が別リポジトリの実験実装を指している可能性は排除できない。
- Riot アセット（アイコン・マップ PNG）の再配布可否はリポジトリ内に記載が無く、法務確認が必要。
- PP-OCRv4 モデル単体のライセンス表記が無い。PaddleOCR の Apache-2.0 と推定している。
- vlreplay に映像取り込みの要件があるか。VRF のみが対象なら本調査の成果物は使わない。
- OCR を Go に載せる場合の ONNX Runtime バインディング（[docs/onnx.md](onnx.md) のスパイクは CPU のみ、
  入出力名を引数で受ける設計）との接続は未検討。

## 付録: 再現コマンド

```bash
# モデルファイルの有無
git -C ../v2t log --all --diff-filter=A -- '*.onnx' '*.pt' '*.pth' '*.engine'
git -C ../v2t ls-files | grep -E '\.(onnx|pt|pth|engine)$'

# 依存とバージョン
git -C ../v2t grep -n -E 'onnxruntime|rapidocr|opencv|numpy' -- pyproject.toml

# 同梱モデルのハッシュ（v2t の venv）
Get-ChildItem ../v2t/.venv/Lib/site-packages/rapidocr_onnxruntime/models |
  Get-FileHash -Algorithm SHA256
```
