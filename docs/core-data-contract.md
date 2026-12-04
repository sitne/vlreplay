# Core Data Contract (`vlreplay` ⇄ `vlrr` / `v2t`)

`vlreplay` の共通コア（`internal/replay`, `internal/assets`, `internal/library`, `internal/ingest`,
`internal/vrf`）が受け取るデータ契約と、未知・破損データの扱いを定義します。この文書は実装
（`a33d914` 以降の `fix/vrf`）と一致する範囲だけを記述します。

## 1. `vlrr` ReplayBundle (`replay.json` + `rounds/rXX.bin`)

- **Schema version**: `version == 7`（`replay.BundleVersion`）。`replay.LoadVLRR` は 7 以外を
  `UnsupportedBundleVersionError`（`errors.Is(err, replay.ErrUnsupportedBundleVersion)`）で拒否します。
  `summary.json` にも `version` を書き、キャッシュ判定は両方のバージョン一致を要求します。
- **Rounds**: 各時刻は非負、`resetMs <= startMs <= buyEndMs <= endMs`、`resetMs` は単調非減少。
  違反は `errors.Is(err, replay.ErrInvalidReplay)` で拒否します。`plantMs/defuseMs/explodeMs/
  postRoundMs` は任意（`null` 可）。
- **最終ラウンドの `endMs`**: `max(manifest.duration_ms, (postRoundMs ?? buyEndMs) + 7000)`。
  vlrr の `_build_rounds` と同じ規則です。
- **`sideSwitch`**: フェーズ 6（サイドスイッチ）を含むラウンドに `true` が立ち、翌ラウンド以降の
  `attackerStartTeam` が反転します（vlrr の `sideSwitch` 規約）。
- **Movement binary (`rounds/rXX.bin`)**:
  - 16 バイトヘッダ `numFrames, startMs, stepMs, numPlayers`（各 `uint32 LE`）＋
    `numFrames * numPlayers * 5` 個の `float32 LE`（`x, y, z, yaw, flags`）。
  - マジックナンバー・バージョンフィールドはありません。`replay` パッケージはヘッダが示す
    バイト長と実ファイル長が完全一致することを要求し、不一致は `errBadMovement` として拒否します。
  - `flags` は bit0=有効ポーズ、bit1=しゃがみ、bit2=落下（Abyss の落下ポイント、`z < -3000`）。
  - 生成規則（`internal/vrf/movement.go`）: 25 Hz グリッド、直近サンプル間の線形補間、
    `dt > 500ms` または XY 移動 >1500cm でのスナップ、yaw は最短弧補間、
    有効区間は先頭サンプル -200ms 〜 末尾 +5000ms かつ最近傍 <15000ms（vlrr と同一）。
- **Canonical catalogs**（`go:embed`）:
  - アビリティ分類: `internal/replay/abilities.json`
  - UE アクタークラス分類: `internal/replay/actor_catalog.json`（`vlrr/backend/ability_catalog.py` 由来）
  - マップドア・スイッチ定義: `internal/replay/map_doors.json`（`vlrr/backend/map_doors.py` 由来）
  - コールアウト補正表: `internal/assets/callout_overrides.json`

### Bundle semantics（`internal/vrf` が埋める値）

| フィールド | 由来（vrfkit 0.7.0 export） |
|---|---|
| `damages` | `MulticastNotifyDamage_{Point,Base}` 呼び出し 1 回 = 1 行。`DamageDealt`（`DamageTaken` ではない）、`DamageOrigin`/`DamageImpactLocation` を `origin`/`impact` に、`RegionalDamage` を `region` に、`bDamageKilledTarget`/`bIsWallPenetration` を反映。utility 被害は `victimSlot: null`。 |
| `kills` | `events.parquet` の `characterDeath`（`word0`=killer, `word1`=victim）を基準に、`[-20ms, +100ms]` の killing blow と対応付け。爆発 ±1500ms 以内は `Spike`（killer=null）、武器なし自死は `Fall`。 |
| `shots` | `ReplayPlayContinuousEffectAtLocation` / `MulticastPlayContinuousEffectFromClient` / `MulticastPlayOneShotEffectFromClient` の `VectorValues`（`FiringState.AttackVector.*`）＋ `248`（原点）＋ `ObjectValues`（発砲者/武器）。着弾点は同時刻 ±45ms の damage impact。 |
| `hpTimeline` | `DamageableComponent_ClassNetCache` の `LifeChangeEvents[N].*`（health/shield/overheal/bloodarmor）＋ 防具 actor（HeavyArmorItem=50, LightArmorItem/PlasmaArmorItem=25）＋ `characterDeath`。100−damage 近似は使いません。 |
| `spike.carrierTimeline` | `BombEquippable_C.Owner` 書き込みの区間。owner が player / proxy（Instigator）/ loose（GroundPickup・PickupProjectile）/ unknown。 |
| `spike.progressTimeline` | `BombDestination_*` の `HighestProgress`（/4）と `TimedBomb` の `DefuseProgress`（/7）を 0..1 に正規化。0.03 刻みで間引き。`CurrentDefuser` でスロットを付与。 |
| `spike.plantedEvents` | `spikePlanted` 時刻＋`TimedBomb` open 位置（最近傍）＋`PlanterSlot`（carrier 区間）＋`DefuserSlot`。site はマップ callout 最近傍 → `PlantedAtSite` enum の順で推定。 |
| `abilities` | `actors.parquet` の open/close ライフタイムを `classify_ability_actor` 相当で分類。`Ability_`/`Gun_` リーフは除外（phantom 防止）。slot/team/icon は owner と assets から、tracks は `ReplicatedMovement`（JSON または raw bits デコード）＋移動ストリームの適応間引き＋しきい値スプライン（TidalWave/MovingCover）、wallPoints は壁 RPC と Tripwire ペア。 |
| `groundVolumes` | `GroundVolumeComponent` の FastArray `FragmentInfo` を raw bits から完全デコード（マニフェスト＋checkpoint export の宣言スキーマ、`compatible_checksum` は u32 正規化）。デコード不能 window は拒否し、部分データを出しません。 |
| `statusEffects` | `EffectManagerComponent_ClassNetCache` の `MulticastPlayContinuousEffect` / `MulticastStopContinuousEffect` を `EffectID` で対応付け、blind/nearsight/concuss/suppress/detain/slow/revealed/tethered/fragile/decayed の区間を出力。 |
| `mapDoors` | `map_doors.json` の既知ドア（shutter/rotating/breakable）に、persistent level actor のチャネル field から events（state/hp/duration/actor/switch）と presses を付与。既知マップ外は静的定義のみ。 |

## 2. `.vrf` → Parquet → Bundle パイプライン（Pure Go、`internal/vrf`）

- **vrfkit**: `v0.7.0` に固定。`vrfkit --version` を実行し、`0.7.0` 以外は拒否します
  （`VRFKIT_EXPECTED_VERSION` env で明示的に上書きした場合のみ続行し、stderr に警告）。
- **探索順**（信頼できる場所のみ。CWD は使いません）:
  1. `VRFKIT_BIN`
  2. `<DataDir>/bin/vrfkit.exe`（初回 DL のインストール先）
  3. 実行ファイル隣接（`<exe>/resources` 含む）
  4. `VLRR_ROOT_DIR/vendor/vrfkit/target/release/`
  5. `PATH`
- **ダウンロード**: GitHub Releases の zip と `.sha256` を取得して照合。zip の SHA-256 は
  `<DataDir>/bin/vrfkit.exe.sha256` に記録し、以降の起動でインストール済みバイナリを再検証します。
- **export**: `vrfkit validate`（exit 1 = 検証失敗は許容し export 続行、exit >=2 は致命）→
  `vrfkit export <vrf> --out <staging> --checkpoints`。staging に全必須テーブルと
  `.complete` を書いてから rename で確定します。
- **Parquet schema 契約**: `internal/vrf/parquet.go` の `tableContract` が「必須列 + 物理型」を
  宣言し、読む前に検証します。欠落・型不一致は `ErrSchemaMismatch` で失敗し、**ゼロ埋めしません**。
  必須テーブルは `fields/movement/actors/events/net_guids`（+ 任意で `checkpoint_fields`,
  `checkpoint_export_{groups,fields}`）。`internal/vrf` のビルドは全テーブル存在を要求します。
- **メモリ**: `fields.parquet` は読みながら不要行・不要 `raw_bits` を落として保持します
  （`readFieldsBounded`）。`checkpoint_fields` も必要な field 名だけ保持。movement テーブルは
  移動バイナリとアビリティ tracks を構築した時点で解放します。
- **キャッシュ/原子性**: `<DataDir>/replays/<id>/{vrfkit_export,bundle}`。bundle は
  `bundle.building` に構築して rename で差し替え。bundle 再利用は
  `version == 7 && mapUrl != "" && 10 players && movement サンプルあり && summary.version == 7`。
  同一 replay ID の並行パースはプロセス内ロックで直列化し、ingest 側はセマフォで同時実行数を
  2..4 に制限します。
- **失敗時**: staging/export を削除し、1 回だけ export から再試行します。ローカル `.vrf` は
  512 MiB を上限とし、それを超える入力は解析前に拒否します。
- **`summary.json`**: `version`, `replayId`, `mapUrl`, `mapName`, `durationMs`, `roundCount`。

## 3. `v2t` ReplayDocument (`{"replayData": {...}}`)

- `replayData`: `map`, `agents`, `roster`, `rounds`（`events`, `playerStates`, `utilityVisuals`,
  `utilityTrajectories`, `winType`）をデコードし、`Bundle`（v7 互換）へ正規化します。
- 対応イベント: `snapshot`, `kill`, `plant`, `defuse`, `explode`。
- 未知のイベント種別や未知の `mapUrl` は例外で落とさず `Bundle.Warnings` に記録して HUD に表示します。

## 4. `v2t` Companion Files (`analytics.json` / `timing.json` / `slides`)

- `analytics.json`（`replay.AnalyticsDocument`）:
  - トップレベル: `map`, `nRounds`, `rounds`, `playbookSummary`, `teams`, `players`, `zones`
  - ラウンド別: `roundNum`, `attackerTeam`, `buyTypeA`, `buyTypeB`, `winProbTimeline`,
    `keySwings`, `classification`, `rotations`, `openingShapes`, `utilities`, `kills`,
    `tradeability`, `decisions`, `featureVector`
- `timing.json`（`replay.TimingDocument`）: `video`, `rounds`, `segments`, `transform`
- コンパニオンファイルが破損している場合、リプレイ本体の再生は継続しつつ `Extras.Warnings` に
  記録します。

## 5. 外部プロデューサとの境界

- **`.vrf` パース**: 既定は Pure Go + vrfkit パイプライン（上記）。`VRFKIT_BIN`/`<DataDir>/bin` に
  バイナリが無い非 Windows 環境のみ、従来どおり `vlrr`（`VLRR_ROOT_DIR` 配下の
  `.venv/Scripts/vlrr.exe` または `uv run`）へフォールバックします。`VLRR_ROOT_DIR` が無い
  場合は存在しないディレクトリを `cmd.Dir` にせず明示的なエラーを返します。
- **VOD 抽出**: `v2t` サーバ（`V2T_SERVER_URL`, 既定 `http://127.0.0.1:8000`）へ委譲します。
- **VLR.gg の試合情報取得**: Pure Go（`internal/ingest/vlr.go`）。v2t サーバーが無くても動作し、
  マッチページの構造が変わった場合は空の結果ではなく理由付きのエラーを返します。
