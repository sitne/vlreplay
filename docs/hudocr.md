# HUD OCR（PP-OCRv4 rec-only / ONNX Runtime）

`internal/hudocr` は VOD フレームの固定 ROI から HUD の数値を読むパッケージです。
[OCR 選定調査（`docs/ocr-survey.md`）](ocr-survey.md) の結論に従い、**検出（det）を挟まず
PP-OCRv4 の認識モデルだけ**を `internal/infer`（purego / CGO なし）で実行します。

- det を挟むと `9,900` や `13 - 7` が小さな欄で分割され、精度も速度も落ちる（調査 §5）
- 固定 ROI の数値は rec-only で 28/28。18 ms/crop（調査時の合成画像、ORT 1.32.0）
- モデルは初回のみ `<DataDir>\runtime\` へ取得し、SHA-256 を検証して以降はオフライン

> 実 VOD のゲームフォントでの精度は**未検証**です。本ドキュメントの実測はすべて合成画像です。

## 構成

```text
VOD frame (1920x1080 / 1280x720)
  └─ Layout の ROIRect（比率）で crop
       └─ image.Image
            └─ preprocess: 高さ 48・アスペクト維持・幅 320 上限・灰色パディング
                 └─ [1,3,48,W] float32、(x/255-0.5)/0.5、BGR 順
                      └─ internal/infer.Session.Run（ORT CPU）
                           └─ CTC greedy decode（blank=0、HUD 文字集合外は blank 扱い）
                                └─ Reader.Read → Raw{Text, Decoded, Confidence}
                                     └─ NormalizeText（ASCII 大文字・数字・記号に制限）
                                          └─ Interpret(raw, kind)（項目別の範囲検証）
```

## モデル

| 項目 | 値 |
| --- | --- |
| モデル | PP-OCRv4 **rec**（ONNX、PaddleOCR 由来） |
| 配布 | `https://huggingface.co/SWHL/RapidOCR/resolve/main/PP-OCRv4/ch_PP-OCRv4_rec_infer.onnx` |
| SHA-256 | `48fc40f24f6d2a207a2b1091d3437eb3cc3eb6b676dc3ef9c37384005483683b` |
| サイズ | 10,857,958 bytes（約 10.35 MiB） |
| 保存先 | `<DataDir>\runtime\ppocr-v4-rec.onnx`（`internal/infer` の `onnxruntime.dll` と同じディレクトリ） |
| 入力 | `x`: `[N, 3, 48, W]` float32（W は動的） |
| 出力 | `softmax_11.tmp_0`: `[N, T, 6625]` float32（CTC） |
| 文字数 | 6625 = blank 1 + モデル同梱 6623 文字 + 末尾スペース 1 |
| ライセンス | Apache-2.0 |

出所:

- 原モデル: [PaddlePaddle/PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR)（PP-OCRv4、Apache-2.0）
- ONNX 変換・配布: [RapidAI/RapidOCR](https://github.com/RapidAI/RapidOCR)（Apache-2.0、1.4.4 の wheel に同梱）
- 取得先: [Hugging Face `SWHL/RapidOCR`](https://huggingface.co/SWHL/RapidOCR)（モデルカードのライセンスは Apache-2.0）

このリポジトリには**モデルを置きません**。`EnsureModel` が初回起動時にダウンロードし、
`internal/hudocr/model.go` の `modelSHA256` と一致した場合だけ `<DataDir>/runtime` に配置します。
pin が空なら `ErrModelPinMissing` を返して**ダウンロードしません**（fail-closed）。
インストール済みのモデルも毎回ハッシュを再検証し、不一致なら削除して再取得を促します。

`VLREPLAY_HUDOCR_MODEL` を設定すると、そのパスをモデルとして使います（ローカル評価・実モデルテスト用。
SHA-256 検証は行いません）。ONNX Runtime は `internal/infer` と同じく
`VLREPLAY_ONNXRUNTIME_DLL` → `<DataDir>\runtime\onnxruntime.dll`（初回 NuGet 取得・pin 検証）の順で解決します。

### 文字辞書

PP-OCR の辞書はモデル内の ONNX メタデータ `character`（改行区切りの文字列）に埋め込まれています。
`LoadCharset` が ModelProto の `metadata_props`（protobuf field 14）から読み、CTC の blank を先頭、
PP-OCR のスペースを末尾に足して 6625 クラスにします。RapidOCR と同じ出所を使うため、
別途 `keys.txt` を同梱してモデルとずれる心配がありません。メタデータが無いモデルは
`ErrCharsetMissing` で失敗します。

### pin の更新手順

1. 新しい ONNX を取得し、サイズとライセンスを確認する
2. SHA-256 を計算する（PowerShell）:
   ```powershell
   curl.exe -L -o "$env:TEMP\ppocr.onnx" `
     "https://huggingface.co/SWHL/RapidOCR/resolve/main/PP-OCRv4/ch_PP-OCRv4_rec_infer.onnx"
   (Get-FileHash "$env:TEMP\ppocr.onnx" -Algorithm SHA256).Hash.ToLower()
   ```
3. `modelDownloadURL` / `modelSHA256` を更新する。入力・出力名が変わったら `reader.go` の
   `modelInputName` / `modelOutputName` も合わせる
4. 既存の `<DataDir>\runtime\ppocr-v4-rec.onnx` は削除する（ハッシュ不一致で失敗するため）
5. `go test ./internal/hudocr/`（ネットワーク不要）
6. 実モデルで確認する（下記「実モデル推論」）
7. このファイルの表と `packaging/THIRD-PARTY-NOTICES.md` を更新する

## 前処理

`preprocess` は次を行います（`internal/hudocr/preprocess.go`）。

1. ROI を高さ **48** にアスペクト比を保ってリサイズ（`golang.org/x/image/draw` の
   `ApproxBiLinear`）。幅は **320** を上限とし、超える場合は高さも比例して縮める
2. 残りを灰色（`padGray = 128` → 正規化後ほぼ 0）でパディング。RapidOCR の
   ゼロ初期化パディングと等価
3. `[1,3,48,W]` の CHW、`(x/255-0.5)/0.5`。チャネル順は **BGR**
   （PaddleOCR が OpenCV の BGR を入力にするため。Go の RGB から R/B を入れ替える）

反転（白黒反転）は行いません。合成画像では白文字 on 黒背景・黒文字 on 白背景の両方で
同じ結果が得られています（下記実測）。実 VOD での要否は未検証です。

## 後処理

- **CTC の許可文字**: 数字 `0-9`、`:` `,` `.` `/` `-`、空白、英大文字（`A-Z`。小文字は
  正規化で大文字化する）だけを採用する。モデルの辞書は中国語コーパス由来で、認識器が
  数字を簡体字に化けさせることがあるため、**それ以外のクラスは blank として扱い**、
  文字としても信頼度としても数えない（`Charset.Decode`）
- CTC greedy decode: 各タイムステップの argmax を取り、blank（0）を除去し、連続する同じ
  クラスを 1 文字に畳む。信頼度は出力した文字の確率の平均（RapidOCR と同じ）
- `NormalizeText`: 全角数字・英字・記号を ASCII に畳み、小文字を大文字化し、空白を 1 つに詰め、
  `0-9 A-Z : / , . - 空白` 以外を捨てる。カンマは残す（`9,900` は `ParseNumber` で解釈）
- `ParseNumber`: カンマ・ピリオド・空白を桁区切りとして除去。`9,900` と、モデルが
  カンマを読み違えた `9.900` の両方を 9900 にする。`O→0`, `I/l/L→1`, `S→5`, `B→8` などの
  誤読補正も行う。`DEF 0 - 2 ATK` のようなラベル付き文字列は失敗（推測で埋めない）
- `ParseTimer`: `M:SS` を秒に変換（`0:39` → 39、`1:40` → 100）。コロンの代わりに
  ピリオド・セミコロンで読まれた場合も時刻として解釈し、秒が 60 未満の場合だけ採用する。
  残り 15 秒の `14.64` は小数として 14 秒に切り捨てる
- `ParseScore`: `13 - 7` や `DEF 0 - 2 ATK` から左右のスコアを取り出す

### 値域検証

`Interpret(raw, kind)` はパース後に**項目ごとの許容範囲**を検査し、外れたら `ok=false` を
返します。範囲外・パース不能は「読めなかった」であり、クランプも補間もしません。
信頼度は脱字があっても高く出るため、**採用判断は信頼度ではなく値の妥当性**で行います。

| Kind | 範囲 | 備考 |
| --- | --- | --- |
| `KindHP` | 0..100 | HP |
| `KindShield` | 0..50 | シールド |
| `KindMoney` | 0..9,000 | `9,900` はパースできるが範囲外なので捨てる |
| `KindTimer` | 0..599 秒（`0:00`..`9:59`） | 10 分以上は範囲外 |
| `KindScore` | 左右それぞれ 0..30 | 1 側だけ範囲外でも捨てる |

本 PR では時系列投票は実装していません（調査 §6.1 の Phase 1 のうち、フレーム横断の
投票・レイアウト JSON・UI 接続は未対応）。

## API

```go
layout := hudocr.VCT2026()

reader, err := hudocr.Open(ctx, dataDir) // 初回はモデルと ORT DLL を取得
if err != nil {
    // ErrModelMissing / ErrModelPinMissing / ErrRuntimeMissing など
}
defer reader.Close()

// フレームは image.Image（*image.RGBA / *image.YCbCr など）。
roi := layout.Timer.Bounds(frame.Bounds())
crop := image.NewRGBA(image.Rect(0, 0, roi.Dx(), roi.Dy()))
draw.Draw(crop, crop.Bounds(), frame, roi.Min, draw.Src)

raw, err := reader.Read(ctx, crop) // 解釈前の生の結果
value, ok := hudocr.Interpret(raw, hudocr.KindTimer)
if !ok {
    // 読めなかった、または範囲外。補間しない。
}
seconds := value.Number
```

`Raw` は `Text`（正規化後）、`Decoded`（正規化前のデコード結果。HUD 文字集合外は既に
blank 扱い）、`Confidence`（出力文字の平均確率）を持ちます。後から「後処理が誤りを
隠していないか」を検証できるよう、両方の文字列を保持します。

`Reader.Run` は `Read` の省略形で、正規化文字列と信頼度だけを返します。フィールド値が
必要な場合は必ず `Read` → `Interpret` を通してください。

## ROI レイアウト

`VCT2026()` は v2t の `src/v2t/hud/profile.py`（`VCT_2026_1080P`）の実測値を
**1920x1080 の比率**に変換して保持します。`ROIRect.Bounds(frame)` が任意の解像度へ
スケールするため、1280x720 でも同じレイアウトが使えます。

トップバー（1920x1080 のピクセル座標）:

| 名前 | x1 | y1 | x2 | y2 | 用途 |
| --- | ---: | ---: | ---: | ---: | --- |
| `score.left` | 800 | 10 | 854 | 54 | 左チームのスコア |
| `score.right` | 1068 | 10 | 1122 | 54 | 右チームのスコア |
| `round` | 918 | 7 | 1002 | 28 | `ROUND N` |
| `timer` | 920 | 26 | 1000 | 68 | ラウンドタイマー |
| `topbar` | 760 | 0 | 1160 | 50 | コンパクトレイアウトのフォールバック |

プレイヤーカードは左右 5 枚ずつ。カードの `y0 = 552 + 106 * index`（index は 0..4）で、
OCR 対象の欄は次のとおりです（x は左右で固定、y は `y0 + offset`）。

| 欄 | 左 x1..x2 | 右 x1..x2 | y offset |
| --- | --- | --- | --- |
| `hp` | 280..326 | 1594..1640 | +6..+32 |
| `armor`（シールド） | 244..278 | 1642..1676 | +6..+30 |
| `ult` | 21..67 | 1853..1899 | +44..+90 |
| `money` | 250..328 | 1592..1670 | +66..+90 |
| `name` | 78..232 | 1688..1842 | +6..+32 |
| `weapon` | 196..284 | 1636..1724 | +44..+74 |

`Layout.Cells()` で全矩形を列挙できます。ROI は配信・トーナメント・パッチで動くため、
実運用ではレイアウトを差し替えられるよう JSON 化する作業が別途必要です（本 PR では
VCT 2026 固定）。

## テスト

ネットワークを使わないユニットテスト:

- `TestPreprocess*`: 高さ 48・幅 320 上限・BGR 順・正規化・灰色パディング・空 ROI
- `TestCharsetDecode*`: CTC の blank / 連続重複 / 信頼度平均 / 不正 shape /
  HUD 文字集合外（CJK）を blank として捨てる
- `TestLoadCharset*` / `TestParseModelMetadata*`: ONNX メタデータの protobuf 読み取り、
  CRLF、メタデータ欠落、破損
- `TestParseNumber` / `TestParseTimer` / `TestParseScore`: `0:39`, `1:40`, `9,900`,
  `9.900`, `DEF 0 - 2 ATK` など
- `TestInterpret*`: 上限・下限の採用と、HP 101 / シールド 51 / 所持金 9,900 /
  タイマー 10:00 / スコア 31 の `ok=false`
- `TestVCT2026Layout*`: 1920x1080 の実測値、1280x720 のスケール、全矩形の frame 内
- `TestEnsureModel*` / `TestResolveModel*`: `httptest` によるダウンロード、ハッシュ不一致、
  pin 空の fail-closed、既存ファイルの再検証
- `TestReaderRead*`: fake session で入力 shape・前処理・デコード・`Raw` の保持を確認

実モデル推論（環境変数ゲート。無ければ `t.Skip`）:

```powershell
$env:VLREPLAY_HUDOCR_MODEL = "<path>\ppocr-v4-rec.onnx"
$env:VLREPLAY_ONNXRUNTIME_DLL = "<path>\onnxruntime.dll"
go test -run TestReaderRealModel -v ./internal/hudocr/
```

ベンチマーク:

```powershell
go test -run '^$' -bench 'BenchmarkPreprocess|BenchmarkInterpret|BenchmarkReaderRun' -benchtime=30x ./internal/hudocr/
```

この環境（Windows 10 / Core i7-12700KF / ORT **1.23.2**）での実測例:

| 入力（合成画像） | 出力 | 信頼度 | Interpret |
| --- | --- | --- | --- |
| `8` | `8` | 0.986 | `KindHP` → 8 |
| `42` | `42` | 1.000 | `KindHP` → 42 |
| `100` | `100` | 0.999 | `KindHP` → 100 |
| `1:40` | `1:40` | 0.956 | `KindTimer` → 100 |
| `9,000` | `9,000` | 0.963 | `KindMoney` → 9000 |
| `9,900` | `9.900` | 0.943 | `KindMoney` → **ok=false**（9,000 超） |
| `DEF 0 - 2 ATK` | `DEF 0 - 2 ATK` | 0.938 | `KindScore` → 0 - 2 |

`BenchmarkReaderRun`: 約 6.2 ms/crop、`BenchmarkPreprocess`: 約 88 µs（30 回、合成画像）。
**実 VOD のゲームフォント・圧縮・半透明背景での値ではありません。**

## 未検証・未対応

- **実 VOD のゲームフォント**での精度。合成画像（Go bitmap font）だけを確認している
- HUD の半透明背景、JPEG 再圧縮、配信ごとの UI 差、1280x720 実配信での ROI ずれ
- VCT 2026 以外のレイアウト（トーナメント・パッチ・観戦 UI）
- 時系列投票（3〜5 フレームの最頻値、タイマーの単調減少）と UI への接続
- det を必要とするキルフィード・スコアボードの可変テキスト
- PP-OCRv5 en / v6 tiny との精度比較（調査 §6.1 の Phase 2）
- 数字テンプレート方式のフォールバック
