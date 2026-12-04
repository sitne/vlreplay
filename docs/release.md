# リリース手順（バージョン・ワークフロー・配布物・署名）

`vlreplay` を配布可能な状態にするための手順書。バージョンの単一の正、GitHub Actions
によるリリースビルド、成果物の検証、署名と SmartScreen、アプリ内アップデータの
信頼モデルを扱う。インストーラの中身・データディレクトリ・移行の詳細は
[packaging.md](packaging.md)、UI は [native-ui.md](native-ui.md) を参照。

- 対象: **Windows amd64**（デスクトップ exe + Inno Setup 6 インストーラ + ポータブル ZIP）
- リポジトリ: `sitne/vlreplay`（remote `https://github.com/sitne/vlreplay.git`、branch `main`）
- このドキュメントは `v0.3.4`（`VERSION`）時点の実装に合わせている。

---

## 1. バージョンの単一の正

### 1.1 正は `VERSION` だけ

| 場所 | 役割 |
| --- | --- |
| [`VERSION`](../VERSION)（リポジトリ直下） | **唯一の正**。`0.3.4` のような `MAJOR.MINOR.PATCH`（`v` は付けない） |
| `main.go`（`go:embed VERSION`） | `appVersion` に埋め込み。`vlreplay --version`、`--web` の起動ログ、アプリ内アップデータの現在バージョンがこれを使う |
| `.github/workflows/release.yml` | `VERSION` を読み、タグ（`v` + `VERSION`）との一致を検証し、`-X main.appVersionOverride=$version` でも同じ値を注入する |
| `mygo.json` の `version` | `mygo build` が PE の FileVersion/ProductVersion に使う。`VERSION` と一致必須（テストで検証） |
| `packaging/vlreplay.iss` の `#define AppVersion` | **手動 ISCC 実行時のみ**のフォールバック。`VERSION` と一致必須（テストで検証） |

`go build` / `go run` / `mygo build` のどれでビルドしてもバージョンは `VERSION` から
決まるため、README に書かれた素の `go build` でも「0.1.0 のまま更新を要求され続ける」
ことはない。

`main_test.go` の `TestVersionSingleSource` が次を検証する:

- `VERSION` が `MAJOR.MINOR.PATCH`
- `appVersion == VERSION`（テストバイナリに `-X` を付けていないこと）
- `mygo.json` の `version` / `name` / `slug` / `identifier` が `0.3.4` / `vlreplay` / `vlreplay` / `dev.sitne.vlreplay`
- `.iss` の `AppVersion` フォールバックが `VERSION` と一致

### 1.2 バージョン規則

- `MAJOR.MINOR.PATCH` の数字のみ。`-beta.1` などの prerelease 接尾辞はリリースタグに使わない
  （PE の FileVersion とインストーラ名が食い違うため）。
- `0.x` の間: 利用者に見える機能追加は MINOR、バグ修正・文言・依存更新は PATCH。
  データ形式を壊す変更は MINOR で行い、`internal/replay` の `Bundle.Version` と同時にリリースする。
- バンプは **`VERSION` の 1 ファイル**を書き換えるだけ。`mygo.json` と `.iss` の既定値も
  同じコミットで揃える（テストが落ちるので忘れられない）。

### 1.3 バージョンを持つ表面（v0.3.4 時点）

| 表面 | 値 | どこから |
| --- | --- | --- |
| `VERSION` | `0.3.4` | リポジトリ |
| `vlreplay.exe --version` | `vlreplay 0.3.4` | `go:embed VERSION`（`-X` はリリースビルドで同じ値を上書き） |
| `--web` 起動ログ | `vlreplay 0.3.4 web server listening at ...` | 同上 |
| exe の PE FileVersion / ProductVersion | `0.3.4` / `0.3.4` | `mygo.json`（`mygo build` が埋め込み） |
| exe の ProductName / CompanyName | `vlreplay` / `sitne` | `mygo.json` |
| インストーラ名 | `vlreplay-setup-0.3.4-amd64.exe` | `/DAppVersion`（`VERSION`） |
| 「設定 > アプリ」の DisplayVersion | `0.3.4` | インストーラの `AppVersion` |
| アプリ内アップデータの現在バージョン | `0.3.4` | `appVersion` |

---

## 2. リリース手順

```powershell
# 1) バージョンを上げる（VERSION と、それに追従する 2 ファイル）
#    VERSION / mygo.json の version / packaging/vlreplay.iss の AppVersion
go test ./...            # TestVersionSingleSource を含む
git add VERSION mygo.json packaging/vlreplay.iss
git commit -m "chore(release): v0.2.3"

# 2) タグを push（ワークフローのトリガー）
git tag v0.2.3
git push origin main --tags
```

タグ push で `.github/workflows/release.yml` が動き、**preflight**（整形・vet・build・
単体テスト・タグ == VERSION の検証）が通ってから Windows ビルドが始まる。失敗した
場合、リリースは作られない。手動でやり直すときは `workflow_dispatch` に
`tag`（例 `v0.2.3`）を渡す。`tag` を空にすると `latest` のローリングリリースを更新する。

**タグを打ち直さない**: 一度 publish したタグの成果物は不変ではないため、差し替えは
新しい PATCH バージョンで行う（`v0.2.3` を `v0.2.4` にする）。

### 2.1 ワークフローの中身

`preflight`（`ubuntu-latest`）:

1. `gofmt -l main.go cmd internal` が空
2. `go vet ./...`
3. `go build ./...`
4. `go test -count=1 ./internal/updater/... ./internal/config/... .`
   （CI のパッケージ一覧に無い `internal/updater` とバージョンテストをリリース側でも実行）
5. タグ == `VERSION`（`workflow_dispatch` の `tag` 入力も同様）

`release-windows`（`windows-latest`、`needs: preflight`）:

1. **WASM の鮮度**: `go generate ./internal/web` → `git diff --exit-code -- internal/web/static`。
   コミット済み WASM が `cmd/wasm` / `internal/replay` とずれていれば **リリースを止める**。
2. **exe ビルド**: `go tool mygo build -skip-installer -platform windows/amd64 -o dist-release/mygo`。
   `mygo` が `mygo.json` から PE のアイコン・バージョン情報・PerMonitorV2 manifest を埋め込む。
   ビルド後に `VersionInfo.FileVersion` と `ProductName=vlreplay` を検査し、空なら失敗させる。
   バージョンは `VERSION`（`-X main.appVersionOverride`）と `mygo.json` の両方から一致させる。
   ローリングビルドのみ `0.0.0-<sha>` を exe バージョンに使う（後述）。
3. **ステージング**: `vlreplay.exe` + `README.md` + `packaging/THIRD-PARTY-NOTICES.md` +
   `resources/icon.png` + `resources/assets/local/`（後述の pre-bake）。
4. **vrfkit.exe**: `yakisoba0728/vrfkit` の `v0.7.0` アーカイブを取得し、リポジトリに固定した
   [`packaging/vrfkit.sha256`](../packaging/vrfkit.sha256) と照合（同一リリースから取得した
   `.sha256` ではなく **リポジトリ固定値** と比較する）。
5. **アセット pre-bake**: `go run . sync-assets --out $stageDir/resources/assets/local`。
   **終了コードを検査**し、0 件なら失敗させる（「pre-baked assets 同梱」を約束しながら
   空のインストーラを出さない）。
6. **Inno Setup 6**: `ISCC /DAppVersion=... /DStageDir=... /DOutputDir=... packaging/vlreplay.iss`。
   Runner に ISCC が無ければ `choco install innosetup --version=6.7.1`（バージョン固定）。
7. **任意の署名**: `WINDOWS_SIGN_CERT_PFX_BASE64` / `WINDOWS_SIGN_CERT_PASSWORD` が設定されて
   いれば、exe とインストーラを `signtool sign`（SHA-256 + RFC3161 タイムスタンプ）し、
   `signtool verify /pa /all` で検証する。未設定なら警告を出し、未署名で公開する（§4）。
8. **ポータブル ZIP**: ステージと同じ内容を `vlreplay-<tag>-windows-amd64.zip` に圧縮。
9. **`SHA256SUMS.txt`**: 公開する 2 アセットの SHA-256 を列挙。
10. **公開**: タグリリースは作成（既存ならアップロードで置換）。ローリングの `latest` は
    既存アセットのうち今回公開しないもの（古い `vlreplay-setup-*` 等）を削除してから
    `SHA256SUMS.txt` と 2 アセットをアップロードする。

並行実行は `concurrency: release-${{ github.ref }}` で直列化し、`cancel-in-progress: false`。
公開途中のキャンセルで新旧アセットが混ざる事故を防ぐ。

### 2.2 ローリング `latest`

`main` への push、または `workflow_dispatch`（tag 空）では **prerelease `latest`** を更新する。

- タグは `latest`、インストーラ名は `vlreplay-setup-0.0.0-<sha>-amd64.exe`。
- exe のバージョンも `0.0.0-<sha>`（`-X main.appVersionOverride`）。この値は semver として
  リリース版より常に古い扱いになり、**アップデータはローリングビルドを更新先として提示しない**
  （prerelease は対象外）。
- `SHA256SUMS.txt` は同じリリースの 3 ファイルだけを対象にする。古いアセットは削除する。

---

## 3. 配布物と検証

タグリリースの 3 アセット:

| アセット | 内容 |
| --- | --- |
| `vlreplay-setup-<version>-amd64.exe` | Inno Setup 6 インストーラ（exe・vrfkit・同梱アセット・README・THIRD-PARTY-NOTICES・任意の `.vrf` 関連付け） |
| `vlreplay-<tag>-windows-amd64.zip` | 同じ内容のポータブル ZIP（インストーラ無し） |
| `SHA256SUMS.txt` | 上記 2 ファイルの SHA-256（`<hash>  <name>` 形式、`sha256sum -b` の `*name` も解釈） |

検証:

```powershell
Get-FileHash .\vlreplay-setup-0.3.4-amd64.exe -Algorithm SHA256   # → SHA256SUMS.txt と一致
Get-AuthenticodeSignature .\vlreplay-setup-0.3.4-amd64.exe       # 署名リリースのみ Status=Valid
(Get-Item .\vlreplay.exe).VersionInfo                            # FileVersion/ProductName/CompanyName
.\vlreplay.exe --version                                         # vlreplay 0.3.4
```

インストーラ・exe・アンインストーラは、署名を設定しない限り **未署名**。SmartScreen の警告
（「Windows によって PC が保護されました」）が出た場合は「詳細情報」→「実行」。
`SHA256SUMS.txt` は同じ GitHub リリース上にあるため、リポジトリ／リリースが侵害された場合の
最終防衛線にはならない。真正性の担保は署名（§4）で行う。

---

## 4. コード署名と SmartScreen

現状のリリースは **未署名** で運用できる。未署名の場合:

- SmartScreen の警告と「発行元不明」表示が出る。
- アプリ内アップデータは **SHA-256 が一致すれば未署名インストーラも実行できる**（§5）。署名を必須にするには `VLREPLAY_REQUIRE_AUTHENTICODE=1` を設定するか、署名済みリリースを配布する。

署名を有効にするには、リポジトリの Actions secrets に次を登録する（証明書・秘密鍵・
パスワードは **リポジトリにコミットしない**）:

| secret | 内容 |
| --- | --- |
| `WINDOWS_SIGN_CERT_PFX_BASE64` | Authenticode 証明書（PFX）を base64 にしたもの |
| `WINDOWS_SIGN_CERT_PASSWORD` | PFX のパスワード |

`release.yml` は両方が設定されているときだけ exe とインストーラに署名し、検証に失敗したら
リリースを止める。OV/EV 証明書のどちらでもよいが、SmartScreen の評判が付くまでの間は警告が
残ることがある。タイムスタンプ署名を付けているため、証明書の有効期限後も検証できる。

---

## 5. アプリ内アップデータの信頼モデル

コード: `internal/updater/updater.go`（確認・ダウンロード・検証）+ `internal/nativeui/updater.go`
（起動時チェック・UI）。起動時に確認するだけで、**インストールはユーザーが「更新あり」を
クリックしたときだけ**。サイレントインストール（`/SILENT` 等）は渡さない。

インストーラーは `/CLOSEAPPLICATIONS` と `/LOG`（`%TEMP%` に日付入りのログ。閉じられなかった
アプリの記録が残る）付きで起動する。起動に成功したら、アプリは実行中の書き出し（ffmpeg）を
止めて状態を保存し、`updateExitDelay`（約 0.6 秒）後に `os.Exit(0)` する。入れ替え対象の
`vlreplay.exe` が動いたままだと Restart Manager がそれを閉じられず、「セットアップはすべての
アプリケーションを自動的に終了することができませんでした」になるため、アプリ側から先に終了する。
インストーラーの起動に**失敗**したときは終了せず、エラーを UI に出す（アプリもインストーラーも
無い状態にしない）。インストール完了後は `.iss` の `[Run]` が vlreplay を起動し直す
（`RestartApplications=no` のまま。アプリは Restart Manager に閉じられたのではなく自分で
終了したので、Inno 側に再起動の対象が無い）。

Fail-closed の検証（すべて失敗時に **ダウンロード／実行しない**）:

1. **リリースの選択**: draft / prerelease を除外し、semver が現在より新しいものだけを提示。
2. **取得元の制限**: `https` かつ GitHub のホスト（`github.com`, `api.github.com`,
   `*.githubusercontent.com` など）のみ。リダイレクトも各ホップで同じ検証（最大 5 回）。
3. **サイズ上限**: インストーラは 300 MiB、`SHA256SUMS.txt` は 256 KiB（超過は失敗）。
4. **チェックサム必須**: `SHA256SUMS.txt` が無い／取得できない／解析できない／
   インストーラ行が無い／ハッシュ形式が不正 → 失敗。ハッシュは **無条件に** 照合する。
5. **Authenticode 検証**: Windows は `WinVerifyTrust`（`WTD_UI_NONE`, `WTD_REVOKE_NONE`）で
   署名チェーンとダイジェストを検証する。署名済みは検証を通す。未署名は SHA-256 一致時のみ
   許可し、`VLREPLAY_REQUIRE_AUTHENTICODE=1` のときは署名を必須にする。改ざん・信頼できない
   証明書は失敗。Windows 以外では「検証不能」として失敗する。
6. **失敗時の後始末**: ダウンロード中の一時ファイルはすべての失敗経路で削除。過去に
   ダウンロードした古いインストーラも次の実行時に掃除する。
7. **トークンの取り扱い**: `VLREPLAY_GITHUB_TOKEN` → `GITHUB_TOKEN` → `GH_TOKEN` →
   `gh auth token` の順で取得。トークンは GitHub API への `Authorization` ヘッダにのみ
   使用し、ログ・エラーメッセージに出さない。**起動するインストーラの環境からは 3 変数とも
   除去**する。トークン付きリクエストが 401/403/404 の場合は匿名で 1 回再試行し、
   匿名でも 401/404（401/403/404 でトークン使用時）なら「認証が必要」として Releases ページを開く。

署名済みリリースでは **Authenticode 署名** が信頼の最終的な根拠であり、`SHA256SUMS.txt` は
同一リリース由来の完全性チェック（TLS 改ざん・部分的な破損・取り違えの検出）に留まる。
未署名リリースを許可するモードでは、SHA-256 と GitHub/TLS が実質的な根拠になるが、
リポジトリやトークンが侵害された場合にコード実行を防げるのは署名だけである
（未署名を避けたい場合は `VLREPLAY_REQUIRE_AUTHENTICODE=1` を設定する）。

---

## 6. ローカルでのリリースビルド再現（ISCC が無い環境）

Inno Setup が無くても、exe とステージ内容までは再現・検証できる。

```powershell
$version = (Get-Content VERSION -Raw).Trim()
$env:MYGO_LDFLAGS = "-X main.appVersionOverride=$version"
go tool mygo build -skip-installer -platform windows/amd64 -o dist-release/mygo
(Get-Item dist-release/mygo/windows-amd64/vlreplay.exe).VersionInfo   # PE リソースの確認
```

ISCC がある環境では:

```powershell
iscc "/DAppVersion=$version" "/DStageDir=$PWD\dist-release\stage" "/DOutputDir=$PWD\dist-release" packaging/vlreplay.iss
```

`go generate ./internal/web` は `internal/web/static/vlreplay.wasm` と `wasm_exec.js` を
書き換えるため、実行後は必ず差分をコミットする（リリースワークフローが鮮度を検査する）。

---

## 7. 既知の制約

- **未署名が既定**: 署名 secrets を設定しない場合も、SHA-256 一致を条件にアプリ内更新を
  実行できる。`VLREPLAY_REQUIRE_AUTHENTICODE=1` を設定すると署名必須（手動更新は常に可能）。
  §4 を参照。
- **アップデータの UX**: インストーラ起動時にアプリは自動で終了しない（Inno の
  `CloseApplications=yes` が検出して促す）。更新後の自動再起動・ロールバック・
  ポータブル配置の検出は未実装。ダウンロード済みインストーラは
  `%TEMP%\vlreplay-update` に残る（次回実行時に掃除）。
- **署名検証はオンライン失効確認なし**（`WTD_REVOKE_NONE`）。オフライン環境でも更新できる
  ようにするためのトレードオフで、証明書チェーンとファイルダイジェストは検証される。
- **vrfkit.exe は第三者の成果物**。バージョン（v0.7.0）とアーカイブの SHA-256 は
  リポジトリで固定しているが、ビルド時にネットワークから取得する。同梱物のライセンス・
  帰属は `packaging/THIRD-PARTY-NOTICES.md` を同梱している。
- **アセットはビルド時に valorant-api.com から取得**する。再現性は完全ではなく、
  オフラインビルドでは pre-bake が失敗する（その場合リリースは止まる）。
- **Windows x64 のみ**。macOS/Linux のパッケージは作っていない。
- **CI とリリースの関係**: `.github/workflows/ci.yml` は push/PR のゲート、リリースは
  preflight で同じ必須チェックを再実行してからビルドする。CI に `internal/updater` を
  追加するのは別変更（`ci.yml` はこのリポジトリ変更の対象外）。
- **未解決**: MCP サーバの `serverInfo.version` は `internal/mcp` 内に `0.1.0` として
  ハードコードされたまま（`appVersion` を渡す変更は別途必要）。
