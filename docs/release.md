# リリース手順

バージョンの単一の正はルート直下の `VERSION` です（`version_test.go` と `.github/workflows/release.yml` が `mygo.json` / `packaging/vlreplay.iss` との一致を強制します）。

## 1. リリースを切る

1. `VERSION`・`mygo.json`（`version`）・`packaging/vlreplay.iss`（`AppVersion`）を新しい `MAJOR.MINOR.PATCH` に揃えて PR をマージする。
   - `cmd/wasm`・`internal/replay`・`internal/assets` を変更した場合は先に `go generate ./internal/web` の差分もコミットする。
2. `main` からリリースワークフローを起動する（または一致する `v<version>` タグを push）:
   ```bash
   gh workflow run release.yml --ref main -f tag=v0.6.3
   ```
3. 完了すると GitHub Releases に `vlreplay-setup-<version>-amd64.exe`・`vlreplay-v<version>-windows-amd64.zip`・`SHA256SUMS.txt` が公開される。

## 2. Authenticode 署名（任意）

既定は未署名リリースです（アプリ内更新は `SHA256SUMS.txt` の一致で検証します）。署名を有効にするには、リポジトリの Actions secrets に次を登録します（証明書・パスワードはコミットしないこと）:

| Secret | 内容 |
| --- | --- |
| `WINDOWS_SIGN_CERT_PFX_BASE64` | Authenticode 証明書（PFX）の Base64 |
| `WINDOWS_SIGN_CERT_PASSWORD` | PFX のパスワード |

`release.yml` は両方が設定されている場合のみ `vlreplay.exe` とインストーラにタイムスタンプ付き署名を付与します。ユーザー側で署名を必須にする場合は環境変数 `VLREPLAY_REQUIRE_AUTHENTICODE=1` を設定します。
