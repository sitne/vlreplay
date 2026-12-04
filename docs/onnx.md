# ONNX Runtime（purego / CGO なし）スパイク

`internal/infer` は ONNX Runtime の C API を `github.com/ebitengine/purego` 経由で呼び、
CGO なしで `onnxruntime.dll` をロードして float32 の 1 入力 → 1 出力推論を行うスパイクです。
DirectML / GPU は対象外（CPU Execution Provider のみ）です。

> HUD の OCR に何を載せるかの比較は [OCR 選定調査（`docs/ocr-survey.md`）](ocr-survey.md) を参照。
> その実装（PP-OCRv4 rec-only の HUD 読み取り）は [`docs/hudocr.md`](hudocr.md)。

## 初回ダウンロード

- ランタイム: Microsoft 公式の CPU 版 NuGet パッケージ `Microsoft.ML.OnnxRuntime` **1.23.2**
  - `https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/1.23.2/microsoft.ml.onnxruntime.1.23.2.nupkg`
  - パッケージ内の `runtimes/win-x64/native/onnxruntime.dll` を抽出
- 保存先: `<DataDir>\runtime\onnxruntime.dll`
  - `DataDir` は `internal/config.Resolve` の既定で `%APPDATA%\vlreplay`。`VLREPLAY_DATA_DIR` で上書き可
- 検証: ダウンロードした nupkg 全体と、抽出した DLL の両方を SHA-256 で照合し、
  成功時のみ一時ファイル + rename で配置する。既存の DLL も毎回ハッシュを再検証し、
  不一致なら「削除して再試行」を促すエラーにする
- pin が空: `ErrRuntimePinMissing` を返して**ダウンロードしない**（fail-closed）
- ダウンロードは初回のみ。以降はオフラインで起動できる

pin 値は `internal/infer/download.go`:

| 定数 | 値 |
| --- | --- |
| `runtimeVersion` | `1.23.2` |
| `runtimeArchiveSHA256` | `25fe172f7fcdf34f2b5b02c8b997f6b88abc282956849d4af4335af23d0c4e4a` |
| `runtimeDLLSHA256` | `dec964ab1ee36cc9b0ae247d13b376627992fc57dec0454354017ab8fd84f1ea` |

> NuGet の nupkg は約 120MB（全プラットフォーム同梱）で、そのうち Windows x64 DLL は約 14MB。
> GitHub の release ZIP の方が小さいが、この環境では release asset を取得してハッシュを
> 確認できなかったため、実際に検証できた NuGet を採用している。将来 release ZIP の
> URL/ハッシュを確認できたら差し替えてよい（`runtimeArchiveMember` も合わせる）。

## pin の更新手順

1. `runtimeVersion` / `runtimeDownloadURL` を上げる
2. 新しい nupkg を取得してハッシュを計算する
   - nupkg: `Get-FileHash -Algorithm SHA256 .\microsoft.ml.onnxruntime.<v>.nupkg`
   - 展開した DLL: `Get-FileHash -Algorithm SHA256 .\onnxruntime.dll`
3. `runtimeArchiveSHA256` / `runtimeDLLSHA256` を小文字 hex で更新する
4. 既存の DLL は新しい pin と一致しないため、`%APPDATA%\vlreplay\runtime\onnxruntime.dll`
   を削除してから再取得させる（初回は「delete the installed file and retry」エラーになる）
5. `go test ./internal/infer/`（ネットワーク不要）
6. 実 DLL で確認する:
   ```
   $env:VLREPLAY_ONNXRUNTIME_DLL = "<...>\onnxruntime.dll"
   $env:VLREPLAY_ONNX_MODEL = "<...>\model.onnx"
   go test -run TestRunRealModel -v ./internal/infer/
   ```
7. このファイルの表も更新する

## モデル

- モデルは**同梱も自動ダウンロードもしない**。VL 用モデルの URL/ハッシュが未確定のため
- 解決順:
  1. `VLREPLAY_ONNX_MODEL`（`.onnx` へのパス）
  2. `<DataDir>\runtime\model.onnx`
- 無い場合は `ErrModelMissing`。`internal/infer/model.go` に TODO を置いてある
- 入力/出力名は `NewSession` / `Open` の引数。既定は `input` / `output`。
  実推論テストでは `VLREPLAY_ONNX_INPUT_NAME` / `VLREPLAY_ONNX_OUTPUT_NAME` で上書きできる
- 実推論テストは入力 shape `[1,3]` を仮定している（スパイク用）

## テスト

`internal/infer/download_test.go` は `httptest` で完結し、ネットワークを使わない:

- ダウンロード成功
- archive ハッシュ不一致
- DLL ハッシュ不一致
- pin 空で拒否
- 既存ファイルの再検証（改ざん検出、再ダウンロードしない）
- archive に DLL が無い
- HTTP エラー

`internal/infer/runtime_windows_test.go`:

- DLL 不在で `ErrRuntimeMissing`
- `TestRunRealModel` は `VLREPLAY_ONNXRUNTIME_DLL` と `VLREPLAY_ONNX_MODEL` の
  両方が設定されている時だけ実行し、無ければ `t.Skip`（モデルは同梱しない）

非 Windows では `internal/infer/runtime_other.go` の stub が `ErrUnsupported` を返す。

## 制約

- CGO 無効（`CGO_ENABLED=0`）でビルドできる
- `onnxruntime.dll` と `.onnx` はリポジトリに置かない（`*.dll` は `.gitignore` 済み）
- DirectML は別パッケージ（このスパイクは CPU Execution Provider のみ）
