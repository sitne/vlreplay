# VOD HUD 読み取り用 OCR 選定調査

- 調査日: 2026-12-03
- 対象: `sitne/vlreplay` `main` @ `64d7a40`
- 目的: VOD から切り出したフレームの HUD（HP / シールド / 所持金 / スコア / タイマー / ラウンド）を読む OCR の選択肢を洗い出し、vlreplay の制約に照らして採るべき構成を決める
- 関連: [ONNX Runtime 統合スパイク（`docs/onnx.md`）](onnx.md) / [v2t の検出モデル調査（`docs/onnx-model.md`）](onnx-model.md)

> **結論: 画面全体の OCR ではなく「固定 ROI のクロップ + 小さな rec モデル」のハイブリッドを第一候補にする。**
> 検出（det）は固定位置の数値には不要で、実測でも det+rec は rec-only より遅く精度が低かった。
> 第一候補は既に v2t で実績のある PP-OCRv4 rec を流用し、PP-OCRv5 en / v6 tiny を比較評価する。
> 数字だけのフィールドにはテンプレートマッチを代替に残す。Tesseract の子プロセス、EasyOCR / docTR、
> VLM 系、Windows OCR の単独利用は、サイズ・速度・精度・依存のいずれかで落とす。

## 0. 結論サマリ

| 区分 | 案 | 理由 |
| --- | --- | --- |
| 第一候補 | 固定 ROI + PP-OCR rec-only（ONNX Runtime / purego） | 小型・高速・Apache-2.0。実測で合成 HUD 28/28（数値）、18 ms/crop。既存 `internal/infer` を再利用できる |
| 代替 | 数字テンプレートマッチ（古典 CV） | モデル不要・決定論的。スコア/タイマー/ラウンドなど値域が狭い欄に向く。HUD 変更に弱い |
| 条件付き | Windows.Media.Ocr（WinRT） | モデル配布不要で最速だが、小型数字の実測精度が低い。言語パック依存。大きな文字の保険向け |
| 捨てる | Tesseract 子プロセス / gosseract / EasyOCR / docTR / VLM 系 / 全画面 det+rec | 配布サイズ、CGO、PyTorch 依存、1 桁精度、レイテンシのいずれかが制約に合わない |
| 保留 | PP-OCRv6 tiny / small、PP-OCRv5 en | サイズは魅力的（v6 tiny は det+rec で 6.2 MB）。実 VOD での精度・ONNX Runtime 1.23.2 での動作は未検証 |

## 1. 前提と制約

vlreplay 側の固定条件:

- **Pure Go / `CGO_ENABLED=0`**。`internal/infer` は `github.com/ebitengine/purego` で `onnxruntime.dll` を
  ロードし、CPU Execution Provider のみで推論する（[docs/onnx.md](onnx.md)）
- **ORT は 1.23.2 を pin**。初回のみ NuGet から取得し、SHA-256 を検証して `<DataDir>\runtime\` に置く。
  以降はオフラインで動く（[docs/onnx.md](onnx.md)）
- **配布物は単一 exe 志向**。モデルを同梱するか初回ダウンロードにするかは別途決める必要がある
- **Windows 専用**（ネイティブ UI / WinRT / DirectML 前提の機能がある）
- VOD 取り込みは [`internal/vod`](../internal/vod/vod.go) が yt-dlp + ffmpeg で 1080p 以下の mp4 を作り、
  JPEG フレームを書き出す。OCR の入力はこの JPEG（再圧縮済み）になる
- HUD は**固定位置・小さな数字・ゲーム固有フォント**。自然文ではなく、値域の狭い数値と短い英字が主

v2t 側の現状（[docs/onnx-model.md](onnx-model.md)）:

- RapidOCR 1.4.4（PP-OCRv4 det/rec/cls、Apache-2.0）を wheel 同梱で使用。3 モデル合計 約 15.4 MiB
- HUD の状態値は **rec-only**（グレースケール → 反転 → 2.5 倍 → 白パディング）で読む経路がある
- キルフィードだけ det+rec のフル OCR を使う
- つまり「固定欄は rec-only、自由文だけ det」という運用は v2t で既に成立している

## 2. 評価軸

1. **実行形態**: Go ネイティブ / 子プロセス / ONNX / WinRT / Python
2. **モデルサイズ**（配布・初回 DL の現実性）
3. **依存**（CGO、Python、PyTorch、OS コンポーネント）
4. **ライセンス**（再配布可否、表記義務）
5. **精度の見込み**（HUD の小型数字・ゲームフォント）
6. **速度**（1 フレームあたり、CPU）
7. **導入コスト**（Go 側の実装量、モデル pin、前処理）
8. **リスク**（HUD 変更、言語パック、モデルの入手性、法務）

本調査での表記:

- **実測**: この環境で実際に実行した（合成画像。実 VOD ではない）
- **確認**: 公式ページ / Hugging Face API / PyPI のメタデータでサイズ・ライセンスを確認した
- **閲覧**: ドキュメントを読んだだけ
- **未検証**: 動かしていない

## 3. 比較表

モデルサイズは断りがない限り ONNX / 配布物の実ファイルサイズ。括弧内は MiB 相当。
「精度の見込み」は HUD の小型数字に対する期待値で、**実測は §5 の合成画像のみ**。

| 方式 | 実行形態 | モデルサイズ | 依存 | ライセンス | 精度の見込み | 速度 | 導入コスト | リスク |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **RapidOCR 1.4.4（PP-OCRv4 det/rec/cls）** | ONNX Runtime（purego） | wheel 14.9 MB / モデル 15.4 MiB | ORT DLL 14 MB | Apache-2.0 | 実測: rec-only 28/28（数値）、95%（全体） | rec-only 18 ms/crop、det+rec 432 ms/crop | 低〜中（v2t の前処理・CTC を Go へ） | モデル 3 本の pin、det は小型欄で誤分割 |
| **PP-OCRv5 mobile det + en mobile rec** | ONNX Runtime | 4.83 MB + 7.85 MB = 12.7 MB | ORT | Apache-2.0 | v4 以上と期待（未検証） | v4 と同等と推定（未検証） | 中（48×320、英字 dict、正規化は要確認） | 新しいぶん実績が少ない。ONNX opset と ORT 1.23.2 の相性未確認 |
| **PP-OCRv6 tiny det + tiny rec** | ONNX Runtime | 1.78 MB + 4.46 MB = 6.2 MB | ORT | Apache-2.0 | 不明（未検証）。小型モデルのためゲームフォントでは劣化の可能性 | 不明（未検証） | 中（det の正規化が ImageNet mean/std で v4/v5 と異なる） | 2026-06 公開の新モデル。実績・Go 側実装とも未検証 |
| **PP-OCRv6 small det + small rec** | ONNX Runtime | 9.88 MB + 21.16 MB = 31.0 MB | ORT | Apache-2.0 | 不明（未検証） | 不明（未検証） | 中 | v6 tiny と同じ。サイズは v4 の 2 倍 |
| **PaddleOCR（Python）** | Python | モデル次第 | paddlepaddle / Python | Apache-2.0 | 高い（公式ベンチ） | CPU では遅い | 高（Python 同梱不可） | vlreplay の配布形態に合わない。参照実装専用 |
| **Tesseract 5.x（CLI 子プロセス）** | 子プロセス | インストール 563 MB（124 言語）/ eng 3.9 MiB | tesseract.exe + DLL + tessdata | Apache-2.0 | 実測: 26/28（数値）、95%（全体）。ゲームフォントは要調整 | 95 ms/crop（プロセス起動込み） | 中（同梱・起動・TSV 解析） | 配布サイズ、AV/SmartScreen、子プロセス管理、学習なしではフォント依存 |
| **Tesseract（gosseract）** | CGO | 同上 | **CGO + MinGW/vcpkg** | MIT（ラッパー）/ Apache-2.0 | Tesseract と同じ | プロセス起動なしで速い | 高 | **CGO 必須で制約違反** |
| **EasyOCR** | Python / PyTorch | CRAFT 79.3 MB + english_g2 14.4 MB（ONNX 版） | PyTorch（数百 MB〜GB） | Apache-2.0 | 高い（一般 OCR） | CPU では遅い | 高（Python 実行環境） | 公式 ONNX 書き出しなし。PyTorch 依存 |
| **TrOCR（ONNX 版）** | ONNX | encoder int8 87.9 MB + decoder int8 300.1 MB ≒ 389 MB | ORT + トークナイザ | モデルカードに明記なし（要確認） | 印刷文字の行 OCR 向け。HUD 数字は未検証 | 自己回帰デコードで遅い | 高 | 300 MB 超、det なし、ゲームフォント未検証 |
| **docTR** | Python / PyTorch | 未確認（数百 MB 級と推定） | PyTorch | Apache-2.0 | 文書 OCR 向け。HUD は想定外 | 遅い | 高 | 公式 ONNX なし。PyTorch 依存 |
| **Donut** | Python / PyTorch | 809 MB（base） | PyTorch + tokenizer | MIT | 文書理解向け。数値の厳密読みには不向き | 遅い | 高 | 自己回帰 VLM。HUD には過剰 |
| **Pix2Struct** | Python / PyTorch | 282M パラメータ（約 1.1 GB fp32） | PyTorch | Apache-2.0 | 文書 VQA 向け | 遅い | 高 | 同上。ONNX はコミュニティ製のみ |
| **GOT-OCR2.0** | Python / PyTorch | 716M パラメータ（BF16 で約 1.4 GB） | PyTorch | Apache-2.0 | 高い（一般 OCR） | 遅い（CPU では秒級） | 高 | 大きすぎる。幻覚のリスク |
| **Florence-2 base** | Python / ONNX（コミュニティ） | 0.23B（約 0.9 GB fp32） | PyTorch または ORT | MIT | 高い（汎用 VLM） | 遅い | 高 | 大きい。プロンプト依存 |
| **Qwen2-VL 2B** | Python / ONNX（コミュニティ） | 2B（bf16 で約 4 GB） | PyTorch または ORT | Apache-2.0 | OCRBench 794（2B）。HUD は未検証 | 非常に遅い | 非常に高 | 大きすぎる。数値の厳密性に不安 |
| **Windows.Media.Ocr（WinRT）** | WinRT（Go バインディング） | 0（OS 内蔵） | Windows の OCR 言語パック | OS コンポーネント | 実測: 6/28（数値）、37.5%（全体、ja エンジン） | < 5 ms/crop | 中（WinRT バインディング、言語パック確認） | 言語パックが無いと使えない。小型数字に弱い。バインディングは若い |
| **古典 CV（固定 ROI + テンプレート）** | Go ネイティブ | 0（テンプレート画像のみ） | 画像処理のみ | 自前（Riot 由来の画像は要注意） | 条件付きで高い。実プロジェクトで採用例あり | 数 ms/ROI 以下（未検証） | 低〜中（ROI 調整・テンプレート生成） | HUD 変更・解像度・色・輪郭に弱い。テンプレートの権利 |
| **ハイブリッド（推奨）** | Go ネイティブ + ONNX | 6〜16 MB | ORT + 画像処理 | Apache-2.0 | 最も高い想定（数値はテンプレート/rec、文字は rec） | 20 ms/crop 級 | 中 | ROI 設定の保守。2 経路のテスト |

## 4. 各方式の詳細

### 4.1 PP-OCR 系（RapidOCR / PaddleOCR / ONNX）

**現行 v2t の構成**（[docs/onnx-model.md](onnx-model.md)）:

| モデル | サイズ | 入力 | 出力 |
| --- | ---: | --- | --- |
| `ch_PP-OCRv4_det_infer.onnx` | 4.7 MB | `[N,3,H,W]`、短辺 736、`(x/255-0.5)/0.5` | 文字確率マップ |
| `ch_PP-OCRv4_rec_infer.onnx` | 10.9 MB | `[N,3,48,W]`、CTC 6625 クラス | `[N,T,6625]` |
| `ch_ppocr_mobile_v2.0_cls_infer.onnx` | 0.6 MB | `[N,3,48,192]` | 0°/180° |

RapidOCR 1.4.4 は models を wheel に同梱する（PyPI の wheel は 14.9 MB、Apache-2.0）。
現行の `rapidocr` 3.10.0 の wheel は 27.3 MB で、1.4.4 のように 3 モデルを同梱したサイズではない。
モデルは別途取得する前提とみられる（要確認）。
どちらも推論は ONNX Runtime で、モデル自体は PaddleOCR 由来（Apache-2.0）である。
Hugging Face の `onnx-community` / `Xenova` 名義の PP-OCR 変換は、今回の検索範囲では見つからなかった。
PP-OCR の ONNX は PaddlePaddle 公式（`PaddlePaddle/*_onnx`）と RapidOCR の配布が主である。

**PP-OCRv5**（Hugging Face `PaddlePaddle/*_onnx`、Apache-2.0）:

- mobile det: 4.83 MB
- mobile rec（多言語・CJK 含む）: 16.53 MB
- **en mobile rec: 7.85 MB**。文字セットが英数字と記号に限定されており、HUD 向き
- rec の入力は `[N,3,48,W]`。正規化は v4 と同じ 0.5 系とみられる（実装時に前処理コードで要確認）

**PP-OCRv6**（2026-06 公開、Hugging Face `PaddlePaddle/PP-OCRv6_*_onnx`、Apache-2.0）:

- tiny det 1.78 MB / tiny rec 4.46 MB（合計 6.2 MB）
- small det 9.88 MB / small rec 21.16 MB（合計 31.0 MB）
- rec は `[N,3,48,W]`、CTC。v5 と同じ 48 高
- **det の前処理が v4/v5 と異なる**。`inference.yml` では mean `[0.485,0.456,0.406]`、
  std `[0.229,0.224,0.225]`（ImageNet）で、v4 の 0.5 正規化ではない
- rec の文字セットは CJK を含む巨大な辞書。HUD の英数字だけなら en モデルの方が軽い

**Go への載せ方**: `internal/infer` の `Run` は 1 入力 → 1 出力の float32 を前提にしている。
PP-OCR rec は 1 入力 1 出力（CTC）なのでそのまま載る。det は出力が 1 枚の確率マップ、
cls は 2 クラスで、いずれも 1 入力 1 出力である。追加で必要なのは次の 3 点:

1. BGR → RGB / リサイズ / 正規化 / CHW の前処理（v2t の Python 実装が参照になる）
2. CTC の greedy decode（文字セットはモデルのメタデータか `inference.yml` から）
3. det を使う場合の DB 後処理（thresh 0.2–0.3、box_thresh 0.4–0.5、unclip 1.4–1.6）

**注意**: v6 の ONNX は opset が新しく、vlreplay が pin する ORT **1.23.2** でロードできるかは未検証。
v2t は ORT 1.32.0 で動かしている。導入前に `internal/infer` の実 DLL でロード確認が必要。

### 4.2 Tesseract

- 本体は Apache-2.0。Windows は UB Mannheim のインストーラが定番（2026-07 時点で 5.5.3、本家の最新リリースは 5.5.5）
- モデルは `tessdata_fast` の eng が 3.9 MiB、jpn が 2.4 MiB（確認）
- ただし**インストール全体は 563 MB**（この環境、124 言語入り）。言語を絞れば小さくできるが、
  exe + DLL だけで数十 MB 級にはなる（推定）
- **子プロセス方式**: `tesseract.exe` を `os/exec` で呼び、`--psm 7`（1 行）や `--psm 10`（1 文字）で読む。
  Go 側の実装は容易だが、プロセス起動が毎回入る（実測 95 ms/crop）。配布・AV・パス管理も増える
- **gosseract**: Tesseract の C++ を CGO で呼ぶ。Windows では vcpkg + MinGW が必要で、
  `CGO_ENABLED=1` が前提。**vlreplay の制約に反するため不採用**
- 純 Go の Tesseract バインディングは事実上ない。CGO なしで使うなら `tesseract.exe` を
  子プロセスで呼ぶ経路だけになる
- 精度: 合成画像では 95%（数値 26/28）。ただし合成画像は清潔な描画で、実 VOD のゲームフォント・
  輪郭・圧縮劣化は未検証。Tesseract 公式も「画像処理（反転・拡大・2 値化）で大きく変わる」としている
- `tessedit_char_whitelist` は数字向けの定番だが、今回の合成画像では**白リスト有無で 26/28 のまま**だった。
  過信しない
- ゲームフォントに合わせるなら tesstrain での fine-tune が必要になる。学習データと工数が別途かかる

### 4.3 EasyOCR

- Apache-2.0。推論は PyTorch（README に「All deep learning execution is based on Pytorch」）
- 公式の ONNX 書き出しは提供していない。コミュニティによる ONNX 化はある
  （CRAFT 79.3 MB + english_g2 14.4 MB）
- Go から使うには Python プロセスを同梱するか、ONNX へ自前変換して前処理・後処理を再実装する必要がある
- 一般 OCR の精度は高いが、HUD の 1 桁数字に対して PyTorch と 80 MB の det を抱える合理性は薄い

### 4.4 VLM 系（TrOCR / docTR / Donut / Pix2Struct / GOT-OCR2.0 / Florence-2 / Qwen2-VL）

| モデル | パラメータ / サイズ | ライセンス | ONNX | HUD への現実性 |
| --- | --- | --- | --- | --- |
| TrOCR base | 333M / ONNX int8 で約 389 MB | モデルカードに明記なし（要確認） | `onnx-community/trocr-base-printed-ONNX` あり | 行画像の rec 専用。det なし。300 MB 超で優先度低 |
| docTR | 未確認 | Apache-2.0 | 公式なし | 文書向け。PyTorch 依存 |
| Donut base | 809 MB | MIT | 公式なし（コミュニティのみ） | 文書理解。数値の厳密読みに不向き |
| Pix2Struct | 282M / 約 1.1 GB fp32 | Apache-2.0 | コミュニティのみ | 文書 VQA。過剰 |
| GOT-OCR2.0 | 716M / BF16 で約 1.4 GB | Apache-2.0 | コミュニティ（公式 README が onnx/mnn 対応に言及） | 高精度だが大きい。CPU では秒級 |
| Florence-2 base | 0.23B / 約 0.9 GB fp32 | MIT | `onnx-community/Florence-2-base` あり | 汎用 VLM。プロンプト依存で数値の厳密性に不安 |
| Qwen2-VL 2B | 2B / bf16 で約 4 GB | Apache-2.0 | `onnx-community/Qwen2-VL-2B-Instruct` あり | OCRBench 794 だが 2B。HUD には過剰 |

VLM 共通の不利:

- **配布サイズ**が 0.9〜4 GB で、単一 exe + 初回 DL の方針に合わない
- 自己回帰デコードのため 1 フィールドあたり秒級。4 fps × 10 欄には到底足りない
- 「それらしい値」を生成するため、**誤読が黙って通る**リスクがある。HUD の数値は厳密一致が必要
- ONNX があっても decoder の KV cache や processor を Go で再実装する必要があり、導入コストが高い

TrOCR だけは「rec 専用・行画像」で筋は良いが（ライセンス表記は要確認）、int8 でも 389 MB。
vlreplay の配布サイズを許容できるなら、PP-OCR rec の代替として比較する価値はある（未検証）。

### 4.5 Windows ネイティブ（Windows.Media.Ocr / WinRT）

- `Windows.Media.Ocr.OcrEngine` は OS 内蔵。`TryCreateFromLanguage` / `TryCreateFromUserProfileLanguages`
  でエンジンを作り、`RecognizeAsync(SoftwareBitmap)` で行・語・矩形を得る
- **言語パック依存**。`AvailableRecognizerLanguages` は「端末にインストールされた OCR 言語」だけを返す。
  この環境では **ja のみ**で、en-US の OCR パックは入っていなかった。`MaxImageDimension` は 10,000（実測）
- **Go から呼べる**。`github.com/deploymenttheory/go-bindings-winrt`（MIT、v0.6.1）に
  `bindings/winrt/media/ocr` があり、`CGO_ENABLED=0` でビルドできた。この環境で
  エンジン生成・言語列挙・`RecognizeAsync` までを通しで実行できている（実測）
- ただしバインディングは生成コード 282 パッケージの大きなモジュールで、Star 1 / v0.6.1。
  API の安定性・保守性は未知数。WinRT の COM 解放（`Release`）を自分で管理する必要がある
- 精度（ja エンジン、合成画像）: 全体 15/40（37.5%）、数値 6/28（21%）。1x のクロップは全滅、
  2x/3x で一部読める。`9,900` → `9.900`、`1:23` → `1 : 23`、`13 - 7` → `13 <文字化け>[ 7` のように
  句読点が崩れ、単独の `8` は常に空、`24` は `2 ??` になった
- この結果は **ja エンジン**での値で、en パックを入れれば変わる可能性がある。ただし「小型の孤立数字が
  苦手」という傾向は言語パック以前の問題として残る可能性が高い（未検証）
- 長所: モデル配布ゼロ、初期化後の推論が < 5 ms、OS アップデートで改善される
- 短所: 言語パックが無い端末では使えない、小型数字の精度、WinRT バインディングの成熟度

### 4.6 古典 CV・テンプレート方式（OCR を使わない）

固定位置が分かっている HUD では、OCR を捨てて**テンプレートマッチ**や**セグメンテーション + 分類器**が
成立する。実際に Valorant のブロードキャスト VOD を解析する `valoscribe`（MIT）は、
スコア・タイマー・HP などにテンプレートマッチを使い、Tesseract はキルフィードの文字に使っている。
HUD 座標はトーナメントごとの JSON 設定で持っている。

方式:

1. **欄ごとの全値テンプレート**: 例として HP 0–150 の 151 枚、ラウンド 1–24 の 24 枚を用意し、
   NCC（`cv2.matchTemplate` の `TM_CCOEFF_NORMED`）で最近傍を取る。値域が狭い欄に向く
2. **数字セグメンテーション + 1 桁分類**: 数字列を等幅で切るか連結成分で切り、0–9 のテンプレート
   （または小型 CNN / kNN）で分類する。タイマー・スコア・所持金に向く
3. **差分・色フィルタ**: HUD の文字色（白・黄・赤）でマスクし、背景を落としてから照合する

利点:

- モデル・ORT 不要。Go の画像処理だけで完結し、決定論的でデバッグしやすい
- 1 ROI あたり数 ms 以下（未検証）。4 fps × 10 欄でも余裕
- 誤読したときに「どのテンプレートに何点で負けたか」が見える

欠点:

- **HUD の変更（パッチ・トーナメントのオーバーレイ）に弱い**。座標とテンプレートの再生成が要る
- 解像度・UI スケール・色・輪郭・アンチエイリアスが変わると一致度が落ちる。
  OpenCV フォーラムでは、縮小・劣化した画像に対する素朴な NCC が約 50% だった例が報告されている
- ゲーム画面から切り出したテンプレートは Riot の著作物。リポジトリにコミットせず、
  実行時に生成するか、ユーザー環境で作る運用が安全（法務確認は別途）

**向き不向き**: タイマー・スコア・ラウンド・HP のような「値域が狭く、桁位置が固定」の欄はテンプレート向き。
プレイヤー名・キルフィード・武器名のような可変長テキストは OCR 向き。

## 5. 合成 HUD クロップでの実測

**これは実 VOD ではない**。10 種類の HUD 風フィールド（HP 100、シールド 50、所持金 9,900、
タイマー 1:23、スコア 13 - 7、ROUND 5、アルティメット 8、HP 24、Sova、VANDAL）を
Bahnschrift / Arial Bold で描画し、1x・2x・3x・2x+JPEG(q62)+ぼかしの 4 変種、計 40 枚で比較した。
正解判定は大文字小文字・空白・記号を正規化した完全一致。

環境: Windows 10 22H2 (19045) / Core i7-12700KF / Go 1.27.4 / Python 3.12.12 /
ONNX Runtime **1.32.0**（v2t の venv）/ Tesseract 5.3.3 / Windows OCR は ja エンジン。
**vlreplay が pin する ORT 1.23.2 ではない**点に注意。

| エンジン | 全体一致 | 数値 28 枚 | 平均時間 / crop |
| --- | ---: | ---: | ---: |
| RapidOCR 1.4.4 **rec-only** | 38/40（95.0%） | **28/28（100%）** | **18.1 ms** |
| RapidOCR 1.4.4 det+cls+rec | 27/40（67.5%） | 19/28（67.9%） | 432.1 ms |
| Tesseract 5.3.3（eng, psm 7） | 38/40（95.0%） | 26/28（92.9%） | 95.4 ms |
| Tesseract + 数字ホワイトリスト | — | 26/28（92.9%） | 93.5 ms |
| Windows.Media.Ocr（ja） | 15/40（37.5%） | 6/28（21.4%） | < 5 ms |

観察:

- **rec-only が最も良い**。det を挟むと `9,900` が `9 | 9,900`、`13 - 7` が `13 | 7` のように
  小さな欄で分割され、精度も速度も落ちる。固定 ROI では det を呼ばないのが正解
- RapidOCR rec-only の誤りは `ROUND 5` → `ROUND5` の空白落ち 2 件だけ。数値は 28/28
- Tesseract は数値 26/28。`50` を `90` と読む 1 件と、`13 - 7` の表記ゆれ 1 件。
  ホワイトリストを付けても改善しなかった
- Windows OCR は 1x が全滅、2x/3x でも単独数字が落ちる。句読点の誤りも多く、そのままでは
  数値パイプラインに載せられない
- RapidOCR の det+rec は 432 ms/crop。10 欄 × 4 fps だと CPU を飽和させる。rec-only なら 18 ms/crop で済む

**限界**: 合成画像・1 フォント系・40 枚のみ。実 VOD のゲームフォント、輪郭、HUD の半透明背景、
JPEG 圧縮、配信ごとの UI 差は含んでいない。この数字を実精度として引用しないこと。

## 6. 推奨

### 6.1 第一候補: 固定 ROI + rec-only の小型 OCR（ハイブリッド）

**構成**:

```text
VOD frame (JPEG 1920x1080)
  └─ ROI crop（HUD レイアウト設定の正規化矩形）
       └─ 前処理: 2〜3x Lanczos / グレースケール / コントラスト / 必要なら反転 / 白パディング
            └─ PP-OCR rec（det なし、cls なし）→ テキスト + 信頼度
                 └─ フィールド別パーサ（文字種・正規表現・値域）
                      └─ 時系列投票（3〜5 フレームの最頻値、タイマーは単調減少）
                           └─ 確定値 / 失敗時は null
```

**モデルの選び方**:

1. **まず PP-OCRv4 rec（現行 v2t と同一、10.9 MB）**。既に v2t で rec-only の前処理が動いており、
   モデルの SHA-256 も分かっている。実装の基準にする
2. 次に **PP-OCRv5 en mobile rec（7.85 MB）**。英数字だけの辞書で、HUD に不要な CJK を持たない。
   v4 と同じ 48 高・0.5 正規化で、置き換えの差分が小さい
3. **PP-OCRv6 tiny rec（4.46 MB）** はサイズが最小。ただし 2026-06 公開で実績がなく、
   辞書が巨大（CJK 含む）。実 VOD で v4/v5 と比較してから採る

det は**固定欄には使わない**。キルフィードやスコアボードの可変テキスト帯だけ、必要になったら det を追加する。

**前処理**:

- v2t の rec-only 経路（グレースケール → 反転 → 2.5 倍 → 白パディング → 3ch）をそのまま移植するのが最短
- 反転は Tesseract 向けの知見（4.x は暗い背景に明るい文字が苦手）だが、PP-OCR は暗背景でも動く。
  v2t の実績に合わせ、最初は同じ変換で比較する
- 拡大は 2〜3 倍。実測でも 1x より 2x/3x が安定した（特に Windows OCR）
- コントラスト正規化（CLAHE など）は HUD の半透明背景に効く可能性があるが未検証

**後処理（精度の大半はここで決まる）**:

- フィールドごとの文字種制限: HP/シールド/アルティメットは `^[0-9]{1,3}$`、タイマーは `^\d:\d{2}$`、
  スコアは `^\d{1,2}\s*[-–]\s*\d{1,2}$`、所持金は `^[\d,]+$`
- 値域: HP 0–150、シールド 0–50、アルティメット 0–8、スコア 0–13、ラウンド 1–24
- 時系列: 同じ欄を 3〜5 フレーム連続で読み、最頻値を採る。タイマーは減少、HP は 0 以下にしない、
  ラウンドは単調増加。1 フレームの誤読を捨てるだけで体感精度が大きく変わる
- 信頼度が低い / パース不能なら **null**。推測で埋めない（下流が補間する）

**速度の見積り**: rec-only 18 ms/crop。10 欄 × 4 fps = 40 crop/s で 0.72 コア相当。
det+rec の 432 ms/crop とは比較にならない。

### 6.2 代替: 数字テンプレートを併用する

- タイマー・スコア・ラウンド・HP は、テンプレートマッチの方が速く・説明可能・モデル不要
- 第一候補の rec が低信頼だったときのフォールバックに置く。または最初からテンプレートで読み、
  OCR は名前・キルフィードだけに使う
- テンプレートは**実フレームから生成**する。ゲームフォントの TTF を持ち込まない（再配布・権利の問題を避ける）
- マルチスケール（±10%）、輝度正規化、複数サンプルの平均を使う。単一テンプレートの NCC は劣化画像に弱い

### 6.3 捨てるもの

| 案 | 捨てる理由 |
| --- | --- |
| Tesseract 子プロセス | 95 ms/crop、配布 563 MB（言語を絞っても数十 MB）、AV/起動管理。精度も rec-only と同等以下 |
| gosseract | CGO 必須。`CGO_ENABLED=0` の制約に反する |
| EasyOCR / docTR | PyTorch 依存。ONNX 化は自前実装になり、サイズも大きい |
| TrOCR / Donut / Pix2Struct / GOT / Florence-2 / Qwen2-VL | 0.2B〜2B で配布・速度・厳密性のいずれかが破綻。HUD の数値には過剰 |
| 全画面 det+rec | 実測で rec-only より遅く、小さな欄を分割して誤る |
| Windows OCR 単独 | 小型数字の実測精度が低い。言語パック依存。補助には使える |

### 6.4 導入ステップ

**Phase 0: 実フレームでの評価（コード変更なし）**

- 実際の VOD から 50〜100 フレームを切り、HUD の各欄を人手でラベル付けする
- v4 rec / v5 en rec / v6 tiny rec の 3 つを、同じ前処理で比較する（Python で可）
- 同時に、テンプレート方式のベースラインを 1 欄（タイマーかスコア）で作る
- 合格基準: 数値欄の完全一致 98% 以上、1 フレームあたり 50 ms 以下（10 欄合計）

**Phase 1: Go への実装（v4 rec のみ）**

- `internal/infer` に rec 用の前処理・CTC decode を追加する（既存の `Run` は 1 入力 1 出力で使える）
- モデルは初回 DL + SHA-256 pin（[docs/onnx.md](onnx.md) の DLL と同じ方式）。
  `<DataDir>\models\ppocr-v4-rec.onnx` に置く
- ROI 設定は JSON で持ち、1080p 正規化座標 + レイアウト ID にする
- フィールドパーサと時系列投票を入れる
- 失敗時は null。UI には「読めなかった」と出す

**Phase 2: 改善**

- v6 tiny / v5 en の比較結果でモデルを差し替える
- テンプレートフォールバックを追加する
- キルフィードに det を足すかは、Phase 1 の実測を見て決める

## 7. ライセンスと配布

| 対象 | ライセンス | 再配布の扱い |
| --- | --- | --- |
| PP-OCRv4/v5/v6 のモデル | Apache-2.0（PaddleOCR 由来） | 可。著作権表示と Apache-2.0 の文を同梱する |
| RapidOCR | Apache-2.0 | 可。モデルの出所と変換の表記が必要（`MODEL_LICENSES.md`） |
| Tesseract / tessdata | Apache-2.0 | 可。tessdata の出所を明記 |
| EasyOCR / docTR | Apache-2.0 | 可だが PyTorch を同梱しない前提 |
| TrOCR | モデルカードに明記なし | **要確認**。`microsoft/unilm` 側のライセンスを確認する |
| Donut / Florence-2 | MIT | 可 |
| Pix2Struct / GOT / Qwen2-VL | Apache-2.0 | 可（サイズの問題とは別） |
| Windows.Media.Ocr | OS コンポーネント | 再配布対象ではない。利用は OS の範囲 |
| go-bindings-winrt | MIT | 可。生成コードの出所を明記 |
| ゲーム画面から作るテンプレート | Riot の著作物 | **コミットしない**。実行時生成またはユーザー環境で作成 |

配布方針:

- モデルは**同梱せず初回 DL**。URL と SHA-256 を pin し、失敗時は fail-closed（[docs/onnx.md](onnx.md) と同じ）
- Apache-2.0 の`NOTICE` / ライセンス文を `THIRD-PARTY-NOTICES` に追加する
- オフライン動作: 一度取得したモデルは `<DataDir>` にキャッシュし、以降はネットワーク不要
- サイズ: v4 rec 10.9 MB、v5 en rec 7.85 MB、v6 tiny rec 4.46 MB。ORT DLL 14 MB は既に別途取得済み

## 8. 未検証・要確認

- **実 VOD のゲームフォントでの精度**。本調査の実測は合成画像（Bahnschrift / Arial Bold）のみ。
  実際の HUD は独自フォント・輪郭・半透明背景・配信ごとの差があり、数値は参考値
- **PP-OCRv5 / v6 の推論**。モデルサイズ・ライセンス・前処理仕様は確認したが、動かしていない
- **ORT 1.23.2 での v5/v6 ONNX のロード**。v2t は 1.32.0。opset 互換性は未確認
- **Windows OCR の en パック**。この環境は ja のみ。en を入れた場合の精度は未検証
- **Tesseract のゲームフォント fine-tune**。tesstrain での学習は未実施
- **gosseract のビルド**。CGO 必須のため試していない（README で確認）
- **EasyOCR / docTR / VLM の実行**。サイズ・依存はドキュメントとメタデータで確認したのみ
- **テンプレート方式の実精度**。実フレームでのマルチスケール NCC は未計測
- **ROI レイアウトの保守**。配信ごとの HUD 差（トーナメント、パッチ、観戦 UI）をどう吸収するか未決定
- **Riot アセット由来テンプレートの権利**。コミットしない方針は決めたが、法務確認は別途
- **v6 の det 正規化**（ImageNet mean/std）を Go に実装するコスト。v4 の 0.5 正規化と別経路になる

## 9. 参考リンク

**実行・実測（この環境）**

- RapidOCR 1.4.4（PyPI）: https://pypi.org/project/rapidocr-onnxruntime/ — wheel 14.9 MB、Apache-2.0
- RapidOCR 3.10.0（PyPI）: https://pypi.org/project/rapidocr/ — wheel 27.3 MB
- Tesseract 5.3.3（ローカル実行）/ tessdata_fast: https://github.com/tesseract-ocr/tessdata_fast
- Windows OCR の Go バインディング: https://pkg.go.dev/github.com/deploymenttheory/go-bindings-winrt/bindings/winrt/media/ocr
- go-bindings-winrt: https://github.com/deploymenttheory/go-bindings-winrt — MIT、v0.6.1

**確認（サイズ・ライセンス・仕様）**

- PaddleOCR: https://github.com/PaddlePaddle/PaddleOCR — Apache-2.0、PP-OCRv6 の説明
- PP-OCRv4 det（RapidOCR の配布 YAML）: https://github.com/RapidAI/RapidOCR/blob/4d35ed272a1192afbcb95e823d99eb14c86b7893/python/rapidocr/default_models.yaml
- PP-OCRv5 mobile det ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv5_mobile_det_onnx
- PP-OCRv5 mobile rec ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv5_mobile_rec_onnx
- PP-OCRv5 en mobile rec ONNX: https://huggingface.co/PaddlePaddle/en_PP-OCRv5_mobile_rec_onnx
- PP-OCRv6 tiny det ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv6_tiny_det_onnx
- PP-OCRv6 tiny rec ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv6_tiny_rec_onnx — `inference.yml` で正規化を確認
- PP-OCRv6 small det ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv6_small_det_onnx
- PP-OCRv6 small rec ONNX: https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx
- Tesseract: https://github.com/tesseract-ocr/tesseract — Apache-2.0
- Tesseract の画像改善ガイド: https://tesseract-ocr.github.io/tessdoc/ImproveQuality.html — 反転・拡大・psm・ホワイトリスト
- Tesseract Windows インストーラ: https://github.com/UB-Mannheim/tesseract/wiki
- gosseract: https://github.com/otiai10/gosseract — CGO 必須
- EasyOCR: https://github.com/JaidedAI/EasyOCR — Apache-2.0、PyTorch
- EasyOCR の ONNX 書き出し例: https://github.com/itext/itext-pdfocr-java/tree/develop/easyOcr_to_onnx_export
- EasyOCR ONNX（コミュニティ）: https://huggingface.co/asmud/EasyOCR-onnx — CRAFT 79.3 MB / english_g2 14.4 MB
- TrOCR ONNX: https://huggingface.co/onnx-community/trocr-base-printed-ONNX
- TrOCR（原モデル）: https://huggingface.co/microsoft/trocr-base-printed
- docTR: https://github.com/mindee/doctr — Apache-2.0、PyTorch
- Donut: https://huggingface.co/naver-clova-ix/donut-base — MIT
- Pix2Struct: https://huggingface.co/google/pix2struct-docvqa-base — Apache-2.0
- GOT-OCR2.0: https://github.com/Ucas-HaoranWei/GOT-OCR2.0 — Apache-2.0
- Florence-2: https://huggingface.co/microsoft/Florence-2-base — MIT
- Qwen2-VL 2B: https://huggingface.co/Qwen/Qwen2-VL-2B-Instruct — Apache-2.0
- Windows OCR の言語一覧: https://learn.microsoft.com/en-us/uwp/api/windows.media.ocr.ocrengine.availablerecognizerlanguages?view=winrt-28000
- Windows OCR のエンジン生成: https://learn.microsoft.com/en-us/uwp/api/windows.media.ocr.ocrengine.trycreatefromlanguage?view=winrt-28000
- OpenCV テンプレートマッチ: https://docs.opencv.org/4.x/d4/dc6/tutorial_py_template_matching.html
- valoscribe（Valorant VOD 解析の実例）: https://github.com/SphinxNumberNine/valoscribe — MIT、テンプレート + Tesseract
- OpenCV フォーラム（ゲーム数字の NCC 失敗例）: https://forum.opencv.org/t/i-want-opencv-to-recognize-the-numbers-on-the-game-screen/17106

## 10. 外部調査（2026-12・ユーザー提供要約）との突き合わせ

> **この節だけ出所が違う。** 以下はユーザーが提供した外部 deep research の**要約**で、一次資料の URL と原文は
> **未確認**。数値はすべて「提供された要約の記載」として扱い、§5 の実測表（この環境で実行した値）とは**混ぜない**。
> §0 / §6 の結論は**変えない**。

### 10.1 本調査の結論を裏付けた点

| 提供された記載 | §6.1 との関係 |
| --- | --- |
| recognizer 単体の方が det+rec より高精度。CPU ハイブリッド検証で NDLOCR-lite recognizer 単体 **CER 12.08%**、一体型 **22.05%** | §5 の「rec-only 18.1 ms・数値 28/28 / det+rec 432.1 ms・19/28」と同じ向き。小さな欄で det が分割して誤る、という観察の外部側の傍証 |
| PP-OCRv5（0.07B、Apache-2.0）が日本語帳票で **F1 0.9473** | 第一候補の系統（PP-OCRv5）が日本語でも実用水準にあることの傍証 |

一致しているのは**「det を呼ばない」という構成判断**であって、精度の数値ではない。§5 の 28/28（合成 HUD の
完全一致）と CER 12.08%（帳票）は対象も指標も違うので比較しない。帳票の F1 も、HUD のゲームフォントに対する
根拠にはならない（§5 の限界と同じ）。

### 10.2 次候補（PP-OCR rec がゲームフォントで弱かった場合）

§6.1 の 3 案（v4 rec → v5 en rec → v6 tiny rec）が実 VOD で基準に届かなかったときの次候補:

| 候補 | ライセンス | サイズ | 実行 | 扱い |
| --- | --- | ---: | --- | --- |
| NDLOCR-Lite ver.2 | CC BY 4.0（商用可） | 約 200 MB | CPU | **次候補の筆頭**。日本語モデルで、縦書き・手書き・表に対応 |
| Sarashina2.2-OCR | MIT | 約 8 GB | GPU 推奨 | 3B。配布サイズと GPU 前提が §1 の制約に合わない |
| YomiToku | CC BY-NC-SA | — | — | **非商用。採用不可**（配布物なので NC は使えない） |

NDLOCR-Lite ver.2 を実際に採る場合の確認事項（すべて**未検証**）:

- 約 200 MB は PP-OCRv4 rec（10.9 MB）の約 18 倍。初回 DL の許容範囲か、`<DataDir>` の想定に収まるか
- CC BY 4.0 は再配布可だが**表示義務**がある。§7 の Apache-2.0 とは NOTICE の書き方が違う
- 縦書き・手書き・表対応は HUD には不要。その分のサイズと前処理コストを払う価値があるか
- **purego 経由の ORT に載る形か**。ONNX 単体で配布されているか、Python 依存が残るか（§1 の `CGO_ENABLED=0` に影響）

Sarashina2.2-OCR と YomiToku は、上記の理由で**この段階では追わない**。

### 10.3 VLM / 中国語コーパス由来モデルのリスク（必須ルール）

提供された要約の警告:

- **ハルシネーション**。VLM 系は「そこに無い文字」を生成しうる。HUD は 1 桁の誤りがそのまま
  スタッツ・タイムラインに流れる
- **簡体字への誤変換**。中国語コーパス由来のモデルは日本語の漢字を簡体字に寄せる（例: 単 → 单）。
  プレイヤー名・武器名・ラウンド表示で起きうる

HUD の数値読みでは、次を**必須ルール**にする（§6.1 の後処理と重なるが、モデル非依存の制約として独立に明記する）:

1. **許可文字を数字と記号に限定する**。数値欄は `^[0-9]+$` / `^[0-9,]+$` / `^\d:\d{2}$` のような
   ホワイトリストで受け、英字・漢字・全角が 1 文字でも混じったら**その出力は捨てる**。
   簡体字の混入はこの段で落ちる（数値欄に漢字は要らない）
2. **値を範囲検証し、外れは捨てる**。HP 0–150、シールド 0–50、アルティメット 0–8、スコア 0–13、
   ラウンド 1–24（§6.1 と同じ値域）。範囲外・桁数超過・非単調（タイマーの増加など）は棄却する
3. **生出力を保存し、後処理で隠さない**。モデルの生テキストと信頼度をそのままログに残す。後処理が誤りを
   吸収すると原因が追えなくなる。`null` にした理由（文字種 / 値域 / 信頼度 / 時系列）も併せて記録する

この 3 つは PP-OCR rec でも NDLOCR でも同じように掛ける。VLM 系を補助に使う再検討時（§6.3 で今は捨てている）は、
特に 1 と 3 が効く。

### 10.4 この節の扱い

- CER 12.08% / 22.05%、F1 0.9473、0.07B、約 200 MB、3B / 約 8 GB は**すべて提供された要約の記載**。
  一次資料の URL は未確認で、このリポジトリの実測ではない
- §5 の実測表と**合算・平均・比較をしない**。測定条件（合成 HUD / 帳票、完全一致 / CER）が違う
- 候補の採否は §6.4 Phase 0（実フレームでの評価）で決める。本節は選択肢を増やすだけで、
  §6.1 の第一候補（PP-OCRv4 rec）を**変更しない**
- 一次資料を確認したら §9 にリンクを足し、この節の「未確認」を外す

## 付録 A. 再現手順（合成画像ベンチ）

作業ツリーの `output/ocr-probe/`（gitignore 済み）で実行した。実 VOD は使っていない。

1. `generate.py` で 10 フィールド × 4 変種の 40 枚を生成（Pillow、Bahnschrift / Arial Bold）
2. `bench.py` で Tesseract（`--psm 7`, `--oem 1`, eng）と RapidOCR 1.4.4（det+rec / rec-only）を実行
3. `winocr.ps1` で Windows PowerShell から WinRT OCR を実行（ja エンジン）
4. `gowinrt/` の Go プログラムで、同じ Windows OCR を `CGO_ENABLED=0` の Go から実行
5. `final_summary.py` で正規化完全一致と平均時間を集計

この環境の値:

- Tesseract 5.3.3 / tessdata 124 言語 / インストール 563 MB
- Windows OCR: 利用可能言語は `ja` のみ、`MaxImageDimension` 10,000
- ONNX Runtime 1.32.0（v2t の venv）、Python 3.12.12
- Go 1.27.4、`CGO_ENABLED=0`
