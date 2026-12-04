# パッケージング: ビルド・アセット同梱・インストーラ・データ配置

Windows x64 向け配布物（`vlreplay.exe` + Inno Setup 6 インストーラ + ポータブル ZIP）の
作られ方を説明する。バージョン規則・リリースワークフロー・署名・アップデータの信頼モデルは
[release.md](release.md) を参照。

- 正となる実装: [`packaging/vlreplay.iss`](../packaging/vlreplay.iss)、
  [`.github/workflows/release.yml`](../.github/workflows/release.yml)、`internal/config`。
- 対象: Windows amd64 のみ。アセット（約 20 MB）はコミットせず、ビルド時に取得・pre-bake する。

---

## 1. ビルドコマンド

| コマンド | 何をするか | 出力 |
| --- | --- | --- |
| `go run .` | 開発用にデスクトップ UI を起動（バージョンは `VERSION`） | — |
| `go generate ./internal/web` | `cmd/wasm` から `internal/web/static/vlreplay.wasm` と `wasm_exec.js` を再生成（**コミット必須**） | `internal/web/static/` |
| `go build -trimpath -ldflags="-H windowsgui" -o build/windows-amd64/vlreplay.exe .` | 単体 exe。PE のアイコン・版情報は無い | `build/windows-amd64/` |
| `go tool mygo build -skip-installer -platform windows/amd64 -o build` | **配布用 exe**。`mygo.json` から PE のアイコン・FileVersion・ProductName・PerMonitorV2 manifest を埋め込む | `build/windows-amd64/vlreplay.exe` |
| `go run . sync-assets --out <dir>` | valorant-api.com から地図・エージェント・武器データと画像を取得 | `<dir>/` |
| `iscc "/DAppVersion=$v" "/DStageDir=..." "/DOutputDir=..." packaging/vlreplay.iss` | インストーラをビルド（Inno Setup 6 が必要） | `vlreplay-setup-<v>-amd64.exe` |

`mygo build` は `mygo.json` の `buildCommand`（未設定）を実行せず、`resources/` の内容
（`resources/icon.png`）を exe の隣にコピーし、PE リソースを生成する。インストーラは
`-skip-installer` で抑止し、Inno Setup 側で自前のレイアウトを作る。

`go build` でも `--version` は正しい（`VERSION` を `go:embed`）。配布物として Explorer の
プロパティ・`.vrf` アイコン・アンインストール表示に版情報とアイコンが要るため、
リリースは `mygo build` を使う。

---

## 2. リリース用ステージング

`release.yml` が作る `dist-release/stage/`:

```
stage/
├── vlreplay.exe                  mygo build の成果物（PE リソース付き）
├── vrfkit.exe                    v0.7.0（packaging/vrfkit.sha256 で検証）
├── README.md                     利用者向け README
├── THIRD-PARTY-NOTICES.md        vrfkit / VALORANT データ等の帰属
└── resources/
    ├── icon.png                  ウィンドウアイコン（実行時読み込み）
    └── assets/local/             pre-bake した VALORANT データ（maps/agents/weapons JSON + PNG）
```

インストーラは `{#StageDir}\*` を丸ごと `{app}` にコピーする。ポータブル ZIP は同じステージを
圧縮したもので、インストーラだけを含まない。

### 2.1 アセットの pre-bake

`go run . sync-assets --out <stage>/resources/assets/local` が
`valorant-api.com/v1/version` で差分を検知し、maps/agents/weapons JSON と画像を書き出す。
`internal/assets` は「同梱アセット → 開発用兄弟ディレクトリ」の順で解決するため、同梱した
アセットが常に優先される（開発機で配布ビルドを起動しても同じ結果になる）。

ステップは終了コードと生成ファイル数を検査し、失敗・0 件ならリリースを止める
（「pre-baked assets 同梱」を約束しながら空のインストーラを出さないため）。

### 2.2 vrfkit.exe

`yakisoba0728/vrfkit` の `v0.7.0` アーカイブ（`vrfkit-v0.7.0-windows-x64.zip`）を取得し、
[`packaging/vrfkit.sha256`](../packaging/vrfkit.sha256) の固定ハッシュと照合してから
`vrfkit.exe` を抽出する。上流リリースの `.sha256` は使わない（同一オリジンの差し替えに
追随しないため）。帰属は `packaging/THIRD-PARTY-NOTICES.md` を同梱する。

---

## 3. インストーラ（`packaging/vlreplay.iss`）

Inno Setup 6 用スクリプト。主な設定:

| 設定 | 値 | 意味 |
| --- | --- | --- |
| `AppId` | 固定 GUID | アップグレードで同じアプリとして扱う |
| `DefaultDirName` | `{autopf}\vlreplay` | ユーザー単位なら `%LOCALAPPDATA%\Programs\vlreplay`、管理者実行なら `%ProgramFiles%\vlreplay` |
| `PrivilegesRequired` | `lowest` + `PrivilegesRequiredOverridesAllowed=dialog` | 既定は UAC 不要。ダイアログで全ユーザー導入も選べる |
| `ArchitecturesAllowed` | `x64compatible` | Windows x64 |
| `ChangesAssociations` | `yes` | 関連付け変更の通知 |
| `CloseApplications` / `RestartApplications` | `yes` / `no` | 実行中の exe を検出して終了を促す |
| `UninstallDisplayIcon` | `{app}\vlreplay.exe` | 「設定 > アプリ」のアイコン |
| `VersionInfo*` | `vlreplay` / `sitne` | インストーラ exe 自身のプロパティ |

### 3.1 インストールモードとレジストリ

旧版は「管理者実行でも導入先が `{localappdata}` のまま、関連付けだけ HKLM に書く」という
不整合があった。現在は `{autopf}` を使い、**導入先と `HKA`（= モードに応じて HKCU/HKLM）の
関連付けが同じモードに揃う**。管理者実行時のスタートメニュー／デスクトップは
`{autoprograms}` / `{autodesktop}` で自動的に全ユーザー側になる。

### 3.2 `.vrf` 関連付け（任意タスク）

- インストール時（`ssPostInstall`）に `vrfassoc` タスクが選ばれていれば、
  `HKCU\Software\Classes\.vrf`（全ユーザー導入時は HKLM）の既定値を
  `vlreplay.VRFFile` に設定する。
- 設定前に **既存の関連付けをバックアップ**する（`HKCU\Software\vlreplay\vrf-association-backup`
  に「元の値」「存在したか」「管理者モードか」）。アップグレード時はバックアップを
  上書きしないため、最初のインストール前の関連付けが保持される。
- アンインストール時、`.vrf` がまだ `vlreplay.VRFFile` を指している場合だけ削除し、
  バックアップがあれば元のハンドラへ戻す。**インストール後に利用者が別のハンドラへ
  変更していた場合は触らない**。
- ハンドラ本体 `Software\Classes\vlreplay.VRFFile`（表示名・`DefaultIcon`・
  `shell\open\command`）は [Registry] セクションで登録し、アンインストールで削除する。

### 3.3 インストーラの中身とサイズ

実行時にインストールされるもの: `vlreplay.exe`、`vrfkit.exe`、`README.md`、
`THIRD-PARTY-NOTICES.md`、`resources/icon.png`、`resources/assets/local/` の全ファイル。
アンインストーラは `{app}` 配下の導入ファイルと、上記の関連付けを削除する。
ユーザーデータ（`%APPDATA%\vlreplay`）はアンインストールでは消さない。

---

## 4. ユーザーデータの配置と移行

### 4.1 データディレクトリ

- 既定: `%APPDATA%\vlreplay`（`session`・`imported`・`replay_titles.json`・`assets/`・
  `native_state.json` など）
- exe の隣には書き込まない（Program Files 配下でも安全）。
- 上書き: `VLREPLAY_DATA_DIR`（旧 `V2T_GO_DATA_DIR` も後方互換で受理）。

### 4.2 旧バージョンからの移行

デスクトップ / `--web` / `mcp` / `scouting` の共通ブートストラップ（`main.go` の
`bootstrapPaths`）が、**`%APPDATA%\vlreplay` を作る前に** `internal/config.MigrateLegacyDataDir`
を実行する。

- 旧ディレクトリ: `%APPDATA%\v2t`（旧 MyGo デスクトップ。`native_state.json`、
  `sessions/`、`window-state.json`）と `%APPDATA%\v2t-go`（旧 CLI/Web フォールバック。
  `sessions/`、`imported/`、`replay_titles.json`、`assets/`）。
- ターゲットが無ければ **最初の旧ディレクトリを rename**。既にある場合や rename できない
  場合（旧ビルドが先に空ディレクトリを作っていた等）は **足りないファイルだけコピー**する。
  既存ファイルは上書きしない。`v2t` が `v2t-go` より優先。
- 両方の旧ディレクトリを統合対象にする。rename 失敗はエラーではなくコピー経路へフォールバック。
- 移行結果は起動ログに出す（`migrated legacy user data into ... renamed=... copied=...`）。
  完了すると `%APPDATA%\vlreplay\.legacy-data-migration.json` を書き、次回以降は再走査しない。
- 旧ディレクトリは削除しない（コピー経路）。rename 経路では移動済み。

関連コード: `internal/config/migrate.go`、`main.go`。テストは
`internal/config/migrate_test.go`（不在 / 空 / 両方 / rename 失敗 / マーカー / 特殊ファイル）。

---

## 5. 実行時の解決順と環境変数

`config.ResourceDirs()`（バンドルリソースのルート候補、優先順）:

1. `VLREPLAY_RESOURCES_DIR`（設定時は**これだけ**。`V2T_RESOURCES_DIR` も後方互換）
2. exe のディレクトリ
3. exe のディレクトリ `/resources`（ステージ配置・macOS の `Contents/Resources`）
4. カレントディレクトリ
5. カレントディレクトリ `/resources`（`go run` / `go test` の開発配置）

アセットの解決順（優先度の高い順）:

1. `V2T_ASSETS_DIR` / `VLRR_ASSETS_DIR`（開発用の上書き。最優先）
2. バンドル: `<リソースルート>/assets/v2t` と `<リソースルート>/assets/vlrr`
3. 開発用兄弟: `../v2t/data/assets/gs`、`../vlrr/cache/assets`

インストーラは `resources/assets/local` に pre-bake データを置き、`internal/assets` が
`BundledAssetsDir` として読む。

| 変数 | 既定 | 意味 |
| --- | --- | --- |
| `VLREPLAY_DATA_DIR` | `%APPDATA%\vlreplay` | ユーザーデータ |
| `V2T_GO_DATA_DIR` | （旧名、後方互換） | 同上 |
| `VLREPLAY_RESOURCES_DIR` | （無し） | バンドルリソースのルート固定 |
| `V2T_RESOURCES_DIR` | （旧名、後方互換） | 同上 |
| `V2T_LIBRARY_DIR` | `../v2t/outputs/library` | v2t ライブラリ |
| `V2T_ASSETS_DIR` | バンドル→兄弟 | v2t アセット |
| `VLRR_ROOT_DIR` | `../vlrr` | vlrr リポジトリ |
| `VLRR_REPLAYS_DIR` | `../vlrr/cache/replays` | replay ディレクトリ |
| `VLRR_ASSETS_DIR` | バンドル→兄弟 | vlrr アセット |
| `V2T_SERVER_URL` | `http://127.0.0.1:8000` | 取り込みに使う外部サーバ |
| `VLREPLAY_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN` | （無し） | private リポジトリの更新確認用トークン（この順） |

---

## 6. アイコンとアプリ識別情報

- アイコンは `resources/icon.png`（1024×1024 PNG）。`mygo.json` の `icon` 未指定時の既定で、
  `mygo build` が exe のリソース #1（グループアイコン）・PerMonitorV2 DPI manifest・
  バージョン情報を埋め込む。ウィンドウ／タスクバーのアイコンは `internal/nativeui` が
  `resources/icon.png` を読み込んで設定する（exe にアイコンリソースが無い `go build` でも表示される）。
- `mygo.json` の識別情報: `name` / `slug` = `vlreplay`、`identifier` = `dev.sitne.vlreplay`、
  `publisher` = `sitne`。PE の ProductName / CompanyName / FileVersion に反映される。
- バージョンは `mygo.json` の `version`（= `VERSION`）。`main_test.go` が一致を検証する。

`go build` 単体では PE リソースが入らない（`.rsrc` セクション無し）。配布用は `mygo build` を
使うこと。自前の `.syso` を置くと mygo がリソース生成を止めるため採用していない。

---

## 7. 検証レシピ

```powershell
# 1) バージョンの単一の正とメタデータ
go test ./...                                  # TestVersionSingleSource を含む
go vet ./...

# 2) アップデータ（チェックサム必須・署名検証・トークン処理）
go test -count=1 ./internal/updater ./internal/config

# 3) 配布用 exe の PE リソース確認（ISCC 不要）
$env:MYGO_LDFLAGS = "-X main.appVersionOverride=$((Get-Content VERSION -Raw).Trim())"
go tool mygo build -skip-installer -platform windows/amd64 -o build
(Get-Item build/windows-amd64/vlreplay.exe).VersionInfo   # FileVersion / ProductName / CompanyName
.\build\windows-amd64\vlreplay.exe --version              # vlreplay 0.3.4
```

ISCC がある環境では、`release.yml` のステップ 2〜6（ステージ作成、vrfkit 検証、pre-bake、
ISCC）をそのまま手で実行してインストーラを再現できる。ISCC が無い場合はインストーラの
コンパイルのみスキップされる（リリース CI は `windows-latest` 上で実行し、無ければ
`choco install innosetup --version=6.7.1`）。

---

## 8. 既知の制約

- **未署名が既定**。SmartScreen 警告が出る。アプリ内アップデータは SHA-256 を必須検証し、
  未署名でも一致すれば実行できる。`VLREPLAY_REQUIRE_AUTHENTICODE=1` で署名必須
  （手動更新は常に可能）。署名手順は [release.md §4](release.md)。
- **インストーラは Inno Setup 6.7.1 前提**（`ArchitecturesAllowed=x64compatible` など）。
  `release.yml` は choco のバージョンを固定している。
- **アセットはビルド時にネットワークから取得**する。pre-bake が失敗したリリースは作られない。
- **Windows x64 のみ**。ポータブル版はインストーラを使わないため、更新も手動で置き換える。
- **アップデータの UX は未完**: 更新後の自動再起動・ロールバック・ポータブル検出・
  `%TEMP%\vlreplay-update` の即時削除（次回起動時に掃除）は未実装。
- **`.vrf` 関連付けのバックアップは HKCU** に置く。管理者が別アカウントでアンインストール
  した場合、バックアップが無いため元の関連付けは復元されない。
- `resources/assets` と `resources/dist` は untracked（`.gitignore` 済み）。
- `/api/assets/metadata` の JSON に大文字小文字だけが違うマップキーが 2 つある
  （`/Game/Maps/FoxTrot/Foxtrot` と `/Game/Maps/Foxtrot/Foxtrot`）。Node / ブラウザは
  問題ないが PowerShell の `ConvertFrom-Json` は重複キーとして失敗する（上流アセット由来）。
