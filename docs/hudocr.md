# HUD OCR モデル pin 更新手順

`internal/hudocr` は PP-OCRv4 rec-only ONNX モデルを初回実行時に `<DataDir>/runtime/ppocr-v4-rec.onnx` へ取得し、`internal/hudocr/model.go` の `modelSHA256` と照合してロードします（不一致・未設定時は fail-closed）。

## モデル pin の更新

1. 新しい ONNX モデルの出所とライセンスを確認し、SHA-256 を計算する:
   ```powershell
   curl.exe -L -o "$env:TEMP\ppocr.onnx" "<model-url>"
   (Get-FileHash "$env:TEMP\ppocr.onnx" -Algorithm SHA256).Hash.ToLower()
   ```
2. `internal/hudocr/model.go` の `modelDownloadURL` / `modelSHA256` を更新する（入出力テンソル名が変わった場合は `reader.go` の `modelInputName` / `modelOutputName` も合わせる）。
3. 既存の `<DataDir>\runtime\ppocr-v4-rec.onnx` を削除して再取得を確認し、`packaging/THIRD-PARTY-NOTICES.md` を更新する。
4. `go test -count=1 ./internal/hudocr/...` を実行する（ローカルモデルで実推論する場合は `VLREPLAY_HUDOCR_MODEL` にパスを指定）。
