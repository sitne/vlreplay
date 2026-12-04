[English](README.md) | **日本語**

# vlreplay (Pure Go Edition)

VALORANT の 2D リプレイビューア／コーチングツールです。**TypeScript / Node.js / WebView を完全に撤去した Pure Go 構成**で、デスクトップ版とチーム共有 Web 版の両方を **単一の Go バイナリ（`vlreplay`）** で提供します。

- **デスクトップ版（既定起動）**: MyGo `ui` による完全ネイティブ UI（1 プロセス・約 80 MB）
- **チーム共有 Web 版（`--web`）**: `internal/replay` をそのまま `GOOS=js GOARCH=wasm` でコンパイルした **Go WASM 2D エンジン**＋ `go:embed` 埋め込み HTML によるゼロビルド共有ビューア（`?replay=...&round=...&t=...` で URL 共有、単一バイナリでそのまま Web デプロイ可能）

配布対象は **Windows x64** です。リリースは GitHub Releases（`sitne/vlreplay`）で公開します。

## インストール

1. Releases から `vlreplay-setup-<version>-amd64.exe`（インストーラ）または `vlreplay-windows-amd64.zip`（ポータブル）を取得します。
2. `SHA256SUMS.txt` と突き合わせて検証します。

   ```powershell
   (Get-FileHash .\vlreplay-setup-0.3.4-amd64.exe -Algorithm SHA256).Hash.ToLower()
   # SHA256SUMS.txt の該当行と一致すること
   ```

3. インストーラを実行します（既定は **ユーザー単位・UAC 不要**で `%LOCALAPPDATA%\Programs\vlreplay` に導入）。管理者として実行した場合は `%ProgramFiles%\vlreplay` への全ユーザー導入になります。
4. `.vrf` ファイルの関連付けは任意タスクです。インストール前に別のハンドラが設定されていた場合は記録され、アンインストール時に元へ戻します（インストール後に利用者が変更した関連付けは上書きしません）。

インストーラ・exe は現状 **未署名** のため、初回実行時に SmartScreen の警告が出ます（「詳細情報」→「実行」）。配布物の真正性は GitHub Releases と `SHA256SUMS.txt`、および（署名を設定したリリースでは）Authenticode 署名で確認してください。

インストール先の中身: `vlreplay.exe`（PE の FileVersion/ProductName/アイコン/DPI manifest 付き）、`vrfkit.exe`、`README.md`、`THIRD-PARTY-NOTICES.md`、`resources/icon.png`、`resources/assets/local/`（ビルド時に取得した VALORANT の地図・エージェント・武器データ）。

## アップデート

- 起動時にバックグラウンドで GitHub Releases を確認し、新しければツールバーに「更新あり」を表示します。**クリックするまでダウンロードも実行もしません**（サイレント更新はありません）。
- ダウンロード後は `SHA256SUMS.txt` の SHA-256 を**必須**で検証します（欠落・取得不能・該当行なし・不一致は実行せず失敗）。
- Windows では Authenticode 署名も検証します。署名が有効ならそのまま実行し、**未署名でも SHA-256 が一致していればアプリ内更新を実行できます**（`VLREPLAY_REQUIRE_AUTHENTICODE=1` を設定すると署名必須）。改ざん・信頼できない証明書は失敗します。
- 配布物は現状未署名のため SmartScreen 警告は残ります。署名を有効にする手順は [docs/release.md](docs/release.md) を参照してください。
- private リポジトリのまま更新確認する場合、次の環境変数のいずれかに GitHub トークンを設定します（優先順）: `VLREPLAY_GITHUB_TOKEN` → `GITHUB_TOKEN` → `GH_TOKEN`。無ければ `gh auth token` を利用します。トークンは GitHub API への `Authorization` ヘッダにのみ使用し、ログにも子プロセスにも渡しません（起動するインストーラの環境からは 3 変数とも削除されます）。
- リポジトリが public になればトークンは不要です。トークンが無効でも、匿名で再試行して成功すれば更新確認は継続します。

## CLI / 起動オプション

```powershell
vlreplay.exe                          # デスクトップ（ネイティブ UI）
vlreplay.exe --version                # バージョン表示（"vlreplay 0.3.4"）
vlreplay.exe version                  # 同上（サブコマンド形式）
vlreplay.exe --web --addr 127.0.0.1:8765   # 共有 Web サーバ（WASM ビューア）
vlreplay.exe mcp                      # MCP サーバ（stdio）
vlreplay.exe scouting <analyze|inspect|lint|export> ...  # スカウティング CLI
vlreplay.exe sync-assets --out <dir>  # VALORANT アセットの事前取得（リリースビルド用）
```

デスクトップの起動フック（スモークテスト・スクリーンショット自動化用）: `--replay <id>`、`-t <ms>`、`--drawer`、`--picker library|import`、`--export`、`--help`、`--palette`、`--settings`、`--detail`。位置引数の `.vrf` は起動時に開きます。

`--web` は既定で `127.0.0.1` を推奨します。LAN に公開する場合は認証付きリバースプロキシを前段に置いてください。Web 版は共有ビューア（再生・地図・HUD・タイムライン・メモ・URL 共有・ライブラリの名前変更／削除／絞り込み）で、デスクトップ版の分析ドロワー・動画出力・取り込み・詳細設定は未移植です。

Web 版の操作部は 44 px タッチターゲットを基準にしています（幅 901 px 以上かつ高さ 840 px 以上のデスクトップ、および余裕のある coarse pointer）。幅 900 px 以下・高さ 840 px 未満では固定ツールレールが全コマンドを保持できるよう 40 px のコンパクト段に切り替わり（高さ 760 px 以下ではさらに縮小）、レールの色スウォッチ（28 px）とラウンドタイル（36×32）は 26 ラウンドの帯／固定レールに収めるための文書化済み例外です（`internal/web/static/styles/web.css` 冒頭のコメント参照）。

ブラウザ側の受け入れチェックは Playwright で再現できます（読取専用が既定。`--mutations` は使い捨ての `VLREPLAY_DATA_DIR` に対してのみ）:

```powershell
npm i -g playwright; playwright install chromium
node tools/webui-check.mjs --base-url http://127.0.0.1:8765 --replay <id> --round 6 --t 760000
```

## データディレクトリ

- 既定: `%APPDATA%\vlreplay`（ライブラリ・セッション・タイトル・取り込み・キャッシュ・`native_state.json`）
- 上書き: `VLREPLAY_DATA_DIR`（旧 `V2T_GO_DATA_DIR` も後方互換で受け付けます）
- **旧バージョンからの移行**: 起動時（デスクトップ / `--web` / `mcp` / `scouting`）に `%APPDATA%\v2t`（旧デスクトップ）と `%APPDATA%\v2t-go`（旧 CLI/Web）を検査し、`%APPDATA%\vlreplay` が無ければ rename、既にある場合は **足りないファイルだけをコピー**して統合します。既存ファイルは上書きしません。移行結果はログに出て、完了後は `%APPDATA%\vlreplay\.legacy-data-migration.json` が残ります。
- その他の環境変数: `VLREPLAY_RESOURCES_DIR`（旧 `V2T_RESOURCES_DIR`）でバンドルリソースのルートを固定、`V2T_LIBRARY_DIR` / `V2T_ASSETS_DIR` / `VLRR_ROOT_DIR` / `VLRR_REPLAYS_DIR` / `VLRR_ASSETS_DIR` は従来どおり開発用の上書きです。

## ビルドと実行

必要なもの: Go 1.27+（および動画出力用の `ffmpeg`）。Node.js / pnpm / TypeScript は不要です。

```powershell
# 開発（デスクトップ ネイティブ UI）
go run .

# Web 版 WASM エンジンの再ビルド（internal/replay や cmd/wasm 変更時のみ）
go generate ./internal/web

# 単体 exe（バージョンは VERSION から自動で埋め込まれる）
go build -trimpath -ldflags="-H windowsgui" -o build/windows-amd64/vlreplay.exe .

# PE のバージョン情報・アイコン・DPI manifest 付きの配布用 exe（要 go tool mygo）
go tool mygo build -skip-installer -platform windows/amd64 -o build

# チーム共有 Web サーバとして起動（単一バイナリのみで完結）
.\build\windows-amd64\vlreplay.exe --web --addr 127.0.0.1:8765
```

`go build` / `go run` でも `VERSION`（`go:embed`）から正しいバージョンが表示されます。配布用 exe の PE リソースが必要な場合だけ `mygo build` を使ってください。リリース手順は [docs/release.md](docs/release.md)、インストーラ定義は [packaging/vlreplay.iss](packaging/vlreplay.iss) を参照してください。

## バージョン

- **単一の正はリポジトリ直下の [`VERSION`](VERSION)**（現在 `0.3.4`）。`main.go` が `go:embed` して `appVersion` に使い、`vlreplay --version`・`--web` の起動ログ・アプリ内アップデータが同じ値を使います。
- `mygo.json` の `version`（PE の FileVersion）と `packaging/vlreplay.iss` の既定 `AppVersion`（手動 ISCC 実行時のみ）は `VERSION` と一致していなければ [`main_test.go`](main_test.go) が失敗します。
- リリースタグは `v` + `VERSION`（例 `v0.3.4`）。GitHub Actions のリリースワークフローがタグと `VERSION` の一致を検証してからビルドします。
- バージョンを上げるときは `VERSION` を書き換えてコミットし、`vX.Y.Z` タグを push します（`mygo.json` / `.iss` の既定値も同じコミットで更新）。

## セキュリティ / 信頼モデル

- **更新の取得元は GitHub のみ**: ダウンロード URL とリダイレクトは HTTPS + GitHub ホスト（`github.com`, `api.github.com`, `*.githubusercontent.com` など）に限定し、それ以外は拒否します。ダウンロードはサイズ上限付き、チェックサムは必須です。
- **整合性**: `SHA256SUMS.txt` が無い・取得できない・インストーラ行が無い・ハッシュ不一致はすべて致命エラーで、ダウンロード／実行しません。
- **真正性**: Windows では `WinVerifyTrust` による Authenticode 検証を行います。署名済みは検証し、未署名は SHA-256 一致時のみ許可します。改ざん・信頼できない証明書は実行しません（他 OS では検証不能として失敗）。`VLREPLAY_REQUIRE_AUTHENTICODE=1` で署名を必須にできます。リリースへの署名手順は [docs/release.md](docs/release.md) を参照。
- **トークン**: 環境変数の GitHub トークンは Authorization ヘッダにのみ使い、ログ・エラーメッセージ・起動したインストーラの環境には出しません。
- 未署名配布のため SmartScreen 警告と「発行元不明」表示は残ります。配布物は必ず `SHA256SUMS.txt` と Authenticode 署名（設定時）で確認してください。

## テスト

```powershell
go vet ./...
go test ./...
# リリース前に必ず走る対象:
go test ./internal/updater ./internal/config .
```

## 構成

```
VERSION                  バージョンの単一の正（main.go が go:embed）
main.go                  vlreplay 本体（既定: デスクトップ / --web: 共有 Web サーバ）
cmd/wasm                 ブラウザ版 Go WASM リプレイエンジン＆Canvas 2D 描画
internal/nativeui        MyGo ネイティブ UI（View・Canvas 描画・状態永続化）
internal/replay          共有リプレイコア（v2t/vlrr・FrameState・abilities.json）
internal/assets          アセット解決・callout_overrides.json・valorant-api 自己同期
internal/web             HTTP API ＋ go:embed 済み WASM/HTML/CSS
internal/updater         GitHub Releases ベースの更新確認・検証付きダウンロード
packaging/vlreplay.iss   Inno Setup 6 インストーラ定義
internal/{config,ingest,library,procutil,service,session,titles,videoexport}
```
