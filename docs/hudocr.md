# HUD OCR（ROI レイアウトとモデル pin）

`internal/hudocr` は PP-OCRv4 rec-only ONNX モデルを初回実行時に `<DataDir>/runtime/ppocr-v4-rec.onnx` へ取得し、`internal/hudocr/model.go` の `modelSHA256` と照合してロードします（不一致・未設定時は fail-closed）。

## ROI レイアウト

- 定義元は `internal/hudocr/roi.go` です。`ROIRect` はフレームに対する比率で矩形を持ち、`Bounds(frame)` が実フレームのピクセルへ展開します。
- `VCT2026()` が放送 HUD の表です。`SourceWidth` / `SourceHeight` は実測元の 1920x1080 で、`measured()` が実測ピクセルを比率へ変換します。カードは `cardROIs`（`y0 = 552 + 106*index`、高さ 96 px）で左右 5 枚ずつです。
- 比率で保持するため、同じ表が 720p / 1080p / 1440p で使えます。レイアウトを変えるときは `measured()` の実測値を更新し、`roi_test.go` の 1080p / 720p 期待値も同じ変更で更新してください。

## モデル pin の更新

1. 新しい ONNX モデルの出所とライセンスを確認し、SHA-256 を計算する:
   ```powershell
   curl.exe -L -o "$env:TEMP\ppocr.onnx" "<model-url>"
   (Get-FileHash "$env:TEMP\ppocr.onnx" -Algorithm SHA256).Hash.ToLower()
   ```
2. `internal/hudocr/model.go` の `modelDownloadURL` / `modelSHA256` を更新する（入出力テンソル名が変わった場合は `reader.go` の `modelInputName` / `modelOutputName` も合わせる）。
3. 既存の `<DataDir>\runtime\ppocr-v4-rec.onnx` を削除して再取得を確認し、`packaging/THIRD-PARTY-NOTICES.md` を更新する。
4. `go test -count=1 ./internal/hudocr/...` を実行する。

## 実モデルのゲート付きテスト

- `reader_real_test.go` の `TestReaderRealModel` は、`VLREPLAY_HUDOCR_MODEL`（モデル）と `VLREPLAY_ONNXRUNTIME_DLL`（ONNX Runtime）の両方が設定されたときだけ実行され、未設定なら skip します。CI はどちらもダウンロード・同梱しません。
- 入力は合成フォント画像です。前処理・ONNX Runtime・CTC 復号・正規化・範囲チェック付き解釈の配線を検証するもので、放送フォントでの認識精度までは保証しません。
- `bench_test.go` の実推論ベンチも同じ 2 つの環境変数で opt-in します。
