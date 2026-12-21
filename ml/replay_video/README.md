# 公式VCT VOD → 2Dリプレイ 横並び比較動画

公式VCTの**フル試合VOD**から既存の v2t フル試合抽出データ（`rib.gg` 互換 2D リプレイ）を描画し、
元VODのミニマップ切り抜きと**同じ時刻で横並び**にした比較動画を作るツールです。

この動画の右側は **v2t（親プロジェクト）のフル試合抽出パイプライン + HTML5 2D ビューア** です。
別系統の 2ch 検出モデル（`models/minimap_7ch_team2ch_v2.onnx`、2026-12-21 に hard-negative 学習で
クリーン7マップ平均 F1 .8412 まで改善）はまだ Go 本番/動画パイプラインには接続していません
（`ml/synth_minimap/README_REAL_2CH.md` 参照）。動画・イベント・2D位置は v2t の結果を使います。

## 出力済み（2026-12-21 最終版: overlay / plant-defuse-winType / ult武器 / tracking 修正後）

最終修正（overlay誤検出修正・plant/defuse/winType・ability武器 hunters-fury・tracking JAWGEMO/valyn修正・
viewer tail-kill修正）を反映した **final** リプレイで作り直した比較動画です。
旧動画（2026-12-19、修正前）は上書きせず残しています（末尾の「旧版」参照）。

| 動画 | 試合 / マップ / ラウンド | 長さ | ソースVODの範囲 |
|---|---|---|---|
| **`output/vod-v2-replay/sunset-r6-final-30fps/sunset-r6-final-30fps.mp4`** | VCT Game Changers Champions · KRU Blaze vs MIBR GC · SUNSET · Round 6 | 105.3s（3159 frames @30fps） | `hNUePU-HZmo.mp4` 10:07.8–11:53.0 |
| **`output/vod-v2-replay/split-r3-final-30fps/split-r3-final-30fps.mp4`** | VCT Americas · G2 vs LEV · SPLIT · Round 3 | 102.5s（3076 frames @30fps） | `YcLq36MpeWY.mp4` 03:25.5–05:08.0 |
| **`output/vod-v2-replay/pearl-r6-final-30fps/pearl-r6-final-30fps.mp4`**（未見VOD） | VCT Americas Kickoff 2026 · C9 vs NRG · PEARL · Round 6 | 90.6s（2718 frames @30fps） | `pearl/kiYcTvxJuKk.mp4` 17:59.0–19:29.6 |
| **`output/vod-v2-replay/lotus-r6-final-30fps/lotus-r6-final-30fps.mp4`** | VCT Pacific · GEN vs T1 · LOTUS · Round 6 | 58.0s（1741 frames @30fps） | `YxStjLERjms.mp4` 09:58.5–10:56.5 |
| `output/vod-v2-replay/sunset-r6-final-10fps/sunset-r6-final-10fps.mp4`（軽量版） | 同上 | 105.4s（1054 frames @10fps） | 同上 |
| `output/vod-v2-replay/split-r3-final-10fps/split-r3-final-10fps.mp4`（軽量版） | 同上 | 102.6s（1026 frames @10fps） | 同上 |
| `output/vod-v2-replay/pearl-r6-final-10fps/pearl-r6-final-10fps.mp4`（軽量版） | 同上 | 90.7s（907 frames @10fps） | 同上 |
| `output/vod-v2-replay/lotus-r6-final-10fps/lotus-r6-final-10fps.mp4`（軽量版） | 同上 | 58.1s（581 frames @10fps） | 同上 |

- 4本とも **1760×1000 / H.264 High / yuv420p / 音声なし**。30fps版は元VODの動きをそのまま30fpsでキャプチャした本編、
  10fps版は軽量な確認用です。
- コンタクトシートは各動画と同じディレクトリの `<動画名>_contact.png`。
  リポジトリ同梱の縮小版（1600×1379 JPEG）: `ml/replay_video/artifacts/final_sunset_r6_contact.jpg`,
  `final_split_r3_contact.jpg`, `final_pearl_r6_contact.jpg`, `final_lotus_r6_contact.jpg`。
- 入力は親プロジェクト `..\v2t` の final リプレイ:
  - `outputs/test_hNUe/sunset_r6_final.json` + `.timing.json`
  - `outputs/test_hNUe/split_r3_final.json` + `.timing.json`
  - `outputs/test_hNUe/pearl_r6_final.json` + `.timing.json`
  - `outputs/test_hNUe/lotus_r6_final.json` + `.timing.json`
  - 元VOD: `output/test-vod-hNUe/hNUePU-HZmo.mp4`, `data/videos/YcLq36MpeWY.mp4`,
    `output/test-vod-hNUe/pearl/kiYcTvxJuKk.mp4`, `data/videos/YxStjLERjms.mp4`
- **旧動画との主な差分**（詳細は `output/test-vod-hNUe/video-refresh-report.md`、QA画像は `output/test-vod-hNUe/video-refresh/`）:
  - **Sunset**: 旧6/8 → **8/8キル**。旧で欠落していた `waved→tok1o`（704.75s）/ `waved→antG`（707.75s）が
    HUD alive `ATK 1 v 2 DEF` → `ATK 0 v 2 DEF` と死亡Xで表示。plant 672.0s は Aサイトに金スパイクマーカー、
    defuse 713.0s は最終フレームで `SPIKE DEFUSED`（旧は defuse 前に終了）。
  - **Split**: JAWGEMO が 40.3–42.0s の全サンプルで **クラスタ内**（旧は約30–40px下の空き床）。
    plant 61.5s は Aサイト（trent位置）に金マーカー、defuse 308.0s は最終フレームで `SPIKE DEFUSED`（旧は defuse 前に終了）。
  - **Pearl**（新規・未見VOD）: **9/9キル**。plant 1151.1s は **Bサイト（Ethan位置）** に金マーカー、
    終盤3キル（1169.118s）で **`ATK 1 v 0 DEF` = elimination終了**。v2t viewer の tail-kill 修正（v2t `ae7cbf1`）により
    最終3キルまで表示（旧viewerの clamp では 6/9・2v2 で終わっていた）。
  - **Lotus**（4本目）: 旧7/8 → **8/8キル**。defuse 655.0s で `SPIKE DEFUSED`、defuse後の trailing kill
    `iZu→Karon`（656.0s）も表示（`+1.5s` 延長）。
- 生成コマンド・ffprobe・QA詳細・既知の制約: `output/test-vod-hNUe/video-refresh-report.md`。
  - 注意: 右パネルのキャプチャには killfeed / 武器アイコン / サイドバーが映らないため、**hunters-fury の修正は動画の見た目には出ません**
    （JSON weapon と `v2t_eval_final.md` の weapon 8/8 で確認）。plant は金ダイヤの位置（A/B/C）と直上の選手アイコン、
    elimination は HUD の alive 数（`ATK 1 v 0 DEF`）で確認します（viewer に WIN バナーは無く、Pearl は SPIKE カウントダウンが継続）。

### 旧版（2026-12-19、修正前・参考として残置）

| 動画 | 試合 / マップ / ラウンド | 長さ | ソースVODの範囲 |
|---|---|---|---|
| `output/vod-v2-replay/split-r3-30fps/split-r3-30fps.mp4` | VCT Americas · G2 vs LEV · SPLIT · Round 3 | 102.0s（3061 frames @30fps） | `YcLq36MpeWY.mp4` 03:25.5–05:07.5 |
| `output/vod-v2-replay/lotus-r6-30fps/lotus-r6-30fps.mp4` | VCT Pacific · GEN vs T1 · LOTUS · Round 6 | 56.5s（1696 frames @30fps） | `YxStjLERjms.mp4` 09:58.5–10:55.0 |
| `output/vod-v2-replay/sunset-r6-30fps/sunset-r6-30fps.mp4` | VCT Game Changers Champions · KRU Blaze vs MIBR GC · SUNSET · Round 6 | 105.0s（3151 frames @30fps） | `https://youtu.be/hNUePU-HZmo` 10:07.8–11:52.8 |
| `output/vod-v2-replay/v2t_split_r3_compare.mp4` / `v2t_lotus_r6_compare.mp4` | 旧10fps軽量版 | — | 同上 |

- 旧動画の既知の欠落: Sunset 6/8キル・defuseバッジ無し、Lotus 7/8キル、Split JAWGEMOの約30–40pxずれ。
- 親プロジェクトのフル試合リプレイ（旧版の入力）: `outputs/loop/full3/912_m1_split_full.json`（23R）,
  `outputs/loop/full3_900/900_m1_lotus_full.json`（18R）。

## 仕組み

```
v2t フル試合 VOD (1080p60)
  └─ 既存 v2t extract → replay JSON（1秒ごとの全選手座標・視線・アビリティ・キル）
       └─ v2t export-viewer → 単一HTMLの2Dビューア
            └─ Playwright(Chromium) で指定ラウンドを10/30fps連続キャプチャ（右パネル）

同じ VOD（元ファイル）────────────────────────────────────────────
  └─ ffmpeg で同じ絶対時刻・同じfpsでミニマップ領域を固定クロップ（左パネル）

左パネル + 右パネル + 時刻/凡例 → Pillowで1760×1000に合成 → ffmpegでH.264 MP4
```

- ラウンド内の時刻は `timing.json` の `roundT0Sec` とビューアのスクラバー時刻（`freezetimeEndT=28600ms` 基準）から
  絶対VOD秒へ変換しています: `VOD秒 = roundT0Sec + state.t/1000`。
- この2ラウンドは 1秒ごとの参照テンプレートスコアが最小 0.506（Split R3）/ 0.503（Lotus R6）で、
  放送のコンパクトHUD（ミニマップ縮小・移動）区間は含まれていません。固定クロップで問題ありません。
- ただし他区間にはコンパクトHUDが存在します（v2t の `MinimapNormalizer` が正規化している）。その場合は
  固定425pxクロップでは左パネルがずれるので、下記の「残課題」参照。

## 一括実行（v2t の replay JSON から）

上の手順を `make_match_video.py` にまとめてあります。v2t の既存フル試合 replay JSON と
`timing.json`、元VODがあれば、ビューア書き出し → キャプチャ → 元ミニマップ切り抜き → 合成 → MP4
までを1コマンドで実行します:

```powershell
$V2T = "<path-to-v2t>"        # 親プロジェクト
$REPO = "<path-to-v2t-go>"    # このリポジトリ
# 普段使っている playwright-core / Chromium に合わせて設定（`npm i playwright-core` でも可）
$env:PLAYWRIGHT_CORE = "<path-to-playwright-core>"
$env:CHROMIUM_PATH    = "$env:LOCALAPPDATA\ms-playwright\chromium-1217\chrome-win64\chrome.exe"

python ml\replay_video\make_match_video.py `
  --v2t-repo "$V2T" `
  --replay outputs\loop\full3\912_m1_split_full.json `
  --round 3 --map SPLIT --match "G2 vs LEV" --event "VCT Americas" `
  --out-dir output\vod-v2-replay\auto-split-r3
```

- ラウンド番号（1始まり）から `timing.json` の `roundT0Sec` / `freezetimeEndMs` / `transform` を読み、
  ビューアのキャプチャ範囲はスクラバー最大へ自動clamp、元VODの切り抜きは transform の中心に
  425pxを合わせます。
- Lotus R6 で手順どおり作った動画と自動版のMD5が一致することを確認済み（`7DAFAF2D...`）。
- viewer を再利用する場合は `--skip-export --viewer <既存HTML>` を付けます。

## 再現手順

前提: 親プロジェクト `..\v2t` の `.venv`、ffmpeg、Node.js、Chromium、Python + Pillow。
`playwright-core` と Chromium はこの環境では以下にありました（環境に合わせて `PLAYWRIGHT_CORE` / `CHROMIUM_PATH` を設定）:

```powershell
$V2T = "<path-to-v2t>"
$REPO = "<path-to-v2t-go>"
$env:PLAYWRIGHT_CORE = "<path-to-playwright-core>"   # または npm i playwright-core
$env:CHROMIUM_PATH    = "$env:LOCALAPPDATA\ms-playwright\chromium-1217\chrome-win64\chrome.exe"
```

### 1) ビューアHTMLを作る（親プロジェクト）

```powershell
cd "$V2T"
.\.venv\Scripts\python.exe -m v2t.cli export-viewer `
  --replay outputs\loop\full3\912_m1_split_full.json `
  --out outputs\export\splendid_912_split_full_viewer.html
```

### 2) 右パネル: ビューアの連続フレーム

```powershell
cd "$REPO"
node ml\replay_video\capture_viewer.js `
  "$V2T\outputs\export\splendid_912_split_full_viewer.html" `
  2 28600 999999 10 output\vod-v2-replay\r3\view 1000
```

- `2` は 0始まりのラウンドindex（R3）。`28600` はスクラバー最小（フリーズタイム終了）。
- 終了はビューアのスクラバー最大（R3=130600）に自動でclampされます（1021 frames）。
- ヘッダ・サイドバー・再生バーはCSSで隠し、1000×1000のマップ+HUDのみ撮影。

### 3) 左パネル: 元VODのミニマップ切り抜き

Split R3: `roundT0Sec=176.9`, 開始 28.6s → 絶対 `205.5s`。`transform={x0:41,y0:41,size:415}` なので
5pxの余白を足した 425px を (36,36) から切り抜き:

```powershell
ffmpeg -y -ss 205.5 -i "$V2T\data\videos\YcLq36MpeWY.mp4" `
  -t 102.1 -vf "fps=10,crop=425:425:36:36" -q:v 1 -start_number 0 `
  output\vod-v2-replay\r3\orig\orig_%05d.jpg
```

Lotus R6: `roundT0Sec=569.9`, 開始 28.6s → 絶対 `598.5s`。`transform={x0:38,y0:38,size:380}` を
425px四方の中央に置くため (16,16) から:

```powershell
ffmpeg -y -ss 598.5 -i "$V2T\data\videos\YxStjLERjms.mp4" `
  -t 56.6 -vf "fps=10,crop=425:425:16:16" -q:v 1 -start_number 0 `
  output\vod-v2-replay\lotus-r6\orig\orig_%05d.jpg
```

元VODは音声トラックを持たないので音声はmuxしていません（音声付きVODなら `render_compare.py` に
`-i audio -map 1:a?` を足せば載せられます）。

### 4) 合成とエンコード

```powershell
C:\Python313\python.exe ml\replay_video\render_compare.py `
  --view-dir output\vod-v2-replay\r3\view `
  --orig-dir output\vod-v2-replay\r3\orig `
  --round-t0 176.9 --match "G2 vs LEV" --event "VCT Americas" --map "SPLIT" `
  --out output\vod-v2-replay\v2t_split_r3_compare.mp4 `
  --frames-dir output\vod-v2-replay\r3\final_frames --keep-frames `
  --contact output\vod-v2-replay\v2t_split_r3_contact.png
```

`--no-encode --out <dir>` でPNG連番のみ、`--contact` で6カットのコンタクトシートも作れます。

## 自分で元VODと比較した結果（2026-12-19）

実際にフル解像度のフレームを並べて確認:

- **Split R3**
  - +0:00（開始）: 両者10人。BサイトのNeon、中央のSova/kiNgg/spikeziN、A方面のBlowz/leaf、
    左下のtrent/BABYBAY/JAWGEMOなど、アイコンの相対配置が一致。
  - +0:55（最初のキル後）: ビューアは `ATK 4 v 5 DEF`、BABYBAYが死亡X。元ミニマップでも同位置から
    BABYBAYのアイコンが消えている。生存9人の配置も一致。
  - +1:01（プラント）: ビューアは `SPIKE 45.0s` 表示。元ミニマップのスパイク/スモーク/突入位置と整合。
  - +1:15（複数キル後）: `ATK 3 v 5 DEF`。死亡したBABYBAY/valynのXと、生存8人の位置が一致。
  - 参考: 親プロジェクトの既存ベンチマークでは 912-m1 全23R で検出Recall 98.8%・位置誤差中央値6.83px。
- **Lotus R6**
  - +0:30.5（プラント）: `ATK 5 v 3 DEF`。Cサイト付近の5人クラスタ、CホールのZuz/Buzz、A方面の無人、
    死亡2名の位置が元ミニマップと一致。スパイクの表示位置もCサイト付近で整合。
- **差分として見えたもの（バグではなく表現差）**
  - 元ミニマップ: スパイク所持者に黄色アイコン、死亡は赤X/淡いX、スキルは紫/ピンクの塗り。
  - ビューア: 死亡は赤X（名前付き）、スパイクは赤破線リング+`SPIKE`タイマー、スキルは円/線分で描画。
    utility の見た目は一致しないため、細かいスモーク形状を比較する用途には向かない。
  - 元VODでは観戦者や発話者でミニマップ上の表示が重なる/省略される瞬間がある。ビューアは追跡結果から
    10人を個別に描くため、重なりが解消されて見えることがある。
  - 1fps のクリップではなく元VODのフレームを直接使い、30fps版では30fpsで動きを確認できる。

### 独立レビュー（別エージェントによる全フレーム検証）

`video-review` が10fps版2本を元VODから独立に切り出したミニマップと突き合わせ、HUD/フッターをOCR・目視で確認:

- **時刻・ラウンド・VODクロック・HUD: 一致**。開始/終了、0.5秒刻みのサンプル、スパイクのカウントダウン切替、
  アライブ数遷移（Split 5v5→4v5→3v5→2v4→2v2→1v2→0v1、Lotus 5v3→1v2 等）にズレなし。
- **フレーム整合性: 問題なし**。全フレームデコード可、黒/グリッチ/取り残しなし。Split終盤の静止は元VOD側も静止。
- **実バグ1件（Medium）**: Split R3 の **t=40.3〜42.0秒（VOD 04:05.8〜04:07.5）** に、2Dリプレイの
  **JAWGEMO** アイコンが元ミニマップでは誰もいない床（右下Aロビーのクラスタから約70px離れた位置）に描かれる。
  HUDは`ATK 5 v 5 DEF`、他の9人は元アイコンと一致しているため、v2t側の追跡/重なり対応の誤り。
  動画ツール（切り抜き・合成・時刻）の問題ではなく、リプレイJSON側の既知の限界。
- 詳細: `output/review-video/report.md`（作業ログ・拡大画像・オーバーレイは `output/review-video/`）。
  30fps版は同じキャプチャ・同じ時刻グリッドの高fps版で、内容は同一。

## 未知VODテスト: Sunset R6（2026-12-19 追加）

学習にも合成ドナーにも使っていない公式VOD（[youtu.be/hNUePU-HZmo](https://youtu.be/hNUePU-HZmo)、
VCT Game Changers Champions São Paulo Lower Round 4 / Map 1 Sunset / KRU Blaze vs MIBR GC /
Sliggy VODS のリアクション付き配信、56:00・1080p60）で、既存v2t経路を最初から通しました。

- `v2t extract --map sunset --rounds 6` → replay/timing 生成。Sliggyの小窓はミニマップを覆っておらず、
  ミニマップ変換 (41,41,415,rot0) を検出。`v2t validate` は 762 snapshots で
  wall_jump 1件（antG/Omen, 20.1m/1s）以外は違反なし（warps 0 / OOB 0 / revive 0 / transform mismatch 0）。
- `make_match_video.py --fps 30` → **1760×1000 / 30fps / 105.03s** の比較動画。
  VOD 10:07.8–11:52.8。+0:50 で `ATK 4 v 3 DEF`、+1:44 で `ATK 1 v 2 DEF`・`SPIKE 5.3s`、
  直後のdefuseと整合。6カットの目視確認のみで、全フレームの独立QAは未実施。
- 同じVODのSunsetライブ区間30フレームで、新2chモデル単体の**クリーン未知評価**も実施:
  **P 0.538 / R 0.727 / F1 0.618 / team acc 0.993**（@128px, YOLO疑似GT）。
  loud/prx の 0.70 / 0.89 は評価クリップの背景を合成ドナーに使っていたため楽観的で、
  Sunsetの0.62が現時点の未知VODでの実力に近い。旧7chは同条件でF1 0.005。
  FPはティール系アビリティグリフと赤リング周辺の重複が主因（precisionが課題）。
- 詳細レポート: `output/test-vod-hNUe/report.md`、証拠: `output/test-vod-hNUe/eval_sunset_live/`、
  `ml/synth_minimap/README_REAL_2CH.md`。
  右パネルは既存v2tの出力であり、新2chモデルはまだ動画生成に使っていません。

## 外部VOD解析（kogni.pro VOD LAB）との比較（2026-12-20 追加）

[kogni.pro](https://kogni.pro/vods.html) の公開 VOD LAB データ（`https://kogni.pro/vod-review/data/match-<vlrId>.json`、
無料・静的JSON）を取得して確認しました。2026-12-20時点で **1045試合 / 42イベント / 56,012ラウンド**
（2025-09-12〜2026-12-19）をカバーし、**我々の3テストVODすべて**（`vlr-734311` Split G2-LEV、
`vlr-742485` Lotus GEN-T1、`vlr-773443` Sunset KRU-MIBR GC）が含まれます。

- kogni のイベント認識は高精度: ランダム20試合・50マップ・1080ラウンドで **round 1080/1080 (100%)、
  kill 7477/7480 (99.96%)** が公式値と一致。ラウンドごとの confidence と plant/defuse の source 付き。
- 我々の v2t 抽出との直接比較（3ラウンド）: キル **23/25**（Split 9/9, Lotus 8/8, Sunset 6/8）、
  一致分の killer/victim は 23/23 正しい。
- **キルの絶対時刻・ラウンド終了は kogni とほぼ一致**（キル時刻で位置合わせした残差は平均 +0.1s、
  最大 1.3s。ラウンド終了差は −0.45/+0.26/−0.12s）。以前「v2tが1〜2秒遅い」と書いたのは、
  v2t の `buyEndSec`（1:39遷移−1.0s＝バリア解除相当）と kogni の `combatStart`（≒1:39表示）という
  **異なる開始アンカーを比較した見かけの差**だった。開始アンカーは kogni より 0.35〜1.43s 早い。
- 差の本体は次の3点:
  1. **Sunset R6 の終盤キル2件欠落（waved→tok1o, waved→antG）は、SliggyのWebカメラによる
     `_is_team_comms_overlay` の誤検出**。右中の暗いWebカメラ映像を TEAM COMMS パネルと誤認し、
     6フレームで killfeed OCR をスキップ＋サイドバー生死を固定＋overlay直後の死亡遷移を抑制。
     実測: tok1o のキルフィードは1フレームしか見えず、antG は一度も見えず、サイドバー死亡が
     2.5〜6.2s遅れ、resume抑制で消えた。**overlay判定を無効にして再抽出すると 8/8 キル**（検証済み）。
     公式VCTの単独配信（Split/Lotus）では発生しないコストリーム特有のバグ。
  2. **plant の planter/site と defuse は未実装**（plant は `actorId: None` 固定、defuseイベント無し）。
  3. **ult武器アイコンの誤認**（Sova `hunters-fury` → `phantom`）と、1fpsサンプリングによる最大1sの量子化。
- **ただし公開データに選手座標は無い**（position/trajectory/track は0件）。kogni の Pro 向け2Dリプレイ窓は
  `/api/vod-review/round-tracks` から座標を取るが未認証では **401** で、データも VOD のミニマップ認識ではなく
  kogni のリプレイ/パーサー系。→ **「VODミニマップから毎秒の位置」は引き続き自前CVが担当**。
- **kogniの2Dリプレイは動画認識ではなく「マッチリプレイ（ゲームデータ）」**: features に
  "Every player, utility and kill of the round on the tactical map, **from the match replay**"、
  "Attach the match replay, or let Sidekick capture it"、`twod.js` に「built from the App's replay core」。
  `replay2d.js` のトラックは `t/u/v/jump/sup/bend/death/abilities` の連続データで `kind:"pro"`。
  位置の一致率が高いのはCVではなく**正解データを再生している**から。VOD LABの動画認識は
  ラウンド/キル/キャストのタイムライン同期のみ。**2Dの精度を我々のCVと直接比較するのは土俵が違う**。
- 我々の内訳: 本番の v2t（NCCポートレート＋リング＋多フレーム追跡、YOLOではない）は rib.gg 評価で
  Split全23R **Recall 98.8% / 位置誤差中央値 6.83px**、Lotus **99.8% / 7.11px**（RMSE 118/84px と
  少数の追跡外れあり。独立QAの Split R3 JAWGEMO 70pxずれがその例）。未見Sunset 30フレームの
  YOLO疑似GT比較では **Recall 86.8% / 中央値 3.05px / エージェント一致97.2% / チーム一致100%**
  （Precision 0.625 は疑似GTが10人中6〜8人しか見えていないため過小評価）。
  **低いのは新2chモデル（同条件で P 0.538 / R 0.727 / F1 0.618）** のほうで、単一フレーム・
  128px・チーム2chのみ（IDなし）・合成のみ学習・YOLO疑似GTラベル・実ドナー2本・step600/1seed が理由。
  → 本番は v2t NCC+追跡を維持し、2chは研究用。2Dをゲームデータに置き換えられるならそれが最速
  （kogni Pro 2Dトラックの利用可否は要確認）。詳細: `output/test-vod-hNUe/kogni-2d-replay-source.md`。
- 他の選択肢: Valoscribe（OSS, CV+OCRでイベント・選手状態、ミニマップ位置なし、1080p固定・20–40分/マップ・
  71マップ中62が検証通過）、valab.gg（`.vrf` リプレイファイル解析でVODではない）、
  Apify VOD timeline API（$180/1000本、ラウンド単位）。
- 提案: イベント/タイムラインは kogni 公開データを正解オラクルにして v2t を改善（カバー試合は置き換えも可）。
  座標は自前2chモデルを継続。kogni Pro アカウントがあれば2Dトラックの利用可否を確認する価値あり。
- 詳細: `output/test-vod-hNUe/kogni-comparison.md`、取得データ `output/test-vod-hNUe/kogni/`。

## コスト・時間（この環境の実測）

- 右パネル: 10fps版 1021 frame の Playwright キャプチャ = **37.9秒**、30fps版 3061 frame = **122.1秒**
  （1000×1000、Split R3）。
- 合成・エンコード: 10fps版 1021 frame で約1〜2分、30fps版 3061 frame で約6分（1760×1000）。
- 推論・抽出はすべてローカル（v2t は RTX 3070 の CUDA+NVDEC、README実測で約17.4秒/ラウンド）。
  動画生成で**API課金は0円**。2 VOD/日でも追加コストは電気代・ストレージ程度。
- v2t の既存 `extract` を回す場合は 1試合あたり数分（既存出力がある場合は export-viewer だけで可）。

## 小型2chモデルの現在地（2026-12-21）

- 旧 `models/minimap_7ch_assets.onnx` / `minimap_7ch_vod.onnx`（10スロット）は実VODで全フレーム空（2026-12-19）。
  その後、実アセット合成データ + 2chチームヒートマップへ変更し、2026-12-21 に **hard-negative 合成**（非エージェントの
  円形グリフ、実loud/prx由来decal、赤ビーム等）・spectatedチーム50/50化・cross-team NMS を追加して再学習しました。
- 最終モデル **`models/minimap_7ch_team2ch_v2.onnx`**（step1100, 128px, 8.8MB, CPU 16–17ms/frame, 推奨閾値 **.16**）。
  **クリーン未知7マップ平均 F1 .8412（v1 .7308）**: Abyss .9052 / Pearl .8935 / Summit .8694 / Sunset .8421 /
  Split .8364 / Haven .7990 / GC Summit .7426（YOLO疑似GT 10px）。ドナー付き loud .8756 / prx .9261。
  Sunset/Pearl/Abyss/Summit/GC Summit/Split/Haven の実フレームは学習・val・decalに不使用。
- **この動画の右パネルは引き続き v2t（NCC/顔マッチ + 追跡 + 補正）の結果**で、2ch v2 はまだ Go 本番/動画パイプラインに
  接続していません。2chはチームヒートマップのみ（選手ID・視線・ロールなし）なので、既存YOLOやv2t trackerとの統合設計が必要です。
  詳細: `ml/synth_minimap/README_REAL_2CH.md`、`output/test-vod-hNUe/model-2ch-report.md`。

## イベント精度の回帰評価ハーネス（kogniオラクル / YOLO疑似GT、2026-12-21）

v2t の改善（overlay誤検出、plant/defuse、ult武器、2D追跡など）を即検証するための再利用CLI。
どちらも stdlib のみ・システムの Python 3.10+ で動く（`eval_kogni.py` は v2t リポジトリ不要、
`eval_tracker_yolo.py` は地図メタデータだけ sibling `v2t/data/assets/{maps,agents}.json` を読む）。

### 1. kogni.pro オラクル比較: `eval_kogni.py`

```powershell
# ベースライン（Split R3 / Lotus R6 / Sunset R6 / Pearl R6 の4ラウンド）
python ml\replay_video\eval_kogni.py `
  --suite ml\replay_video\eval_suites\kogni_baseline.json `
  --out output\test-vod-hNUe\v2t_eval_baseline.json `
  --markdown output\test-vod-hNUe\v2t_eval_baseline.md

# 修正後4ラウンド（plant/defuse/winType修正の plantfix 再抽出。同じ4ラウンド・同じkogni GT）
python ml\replay_video\eval_kogni.py `
  --suite ml\replay_video\eval_suites\kogni_after_fix.json `
  --out output\test-vod-hNUe\v2t_eval_after_fix.json `
  --markdown output\test-vod-hNUe\v2t_eval_after_fix.md

# 最終4ラウンド（plant/defuse/winType + ult武器 + tracking最終 の final 再抽出）
python ml\replay_video\eval_kogni.py `
  --suite ml\replay_video\eval_suites\kogni_final.json `
  --out output\test-vod-hNUe\v2t_eval_final.json `
  --markdown output\test-vod-hNUe\v2t_eval_final.md

# 任意リプレイ＋オラクル（単一ラウンド／複数ラウンド）
python ml\replay_video\eval_kogni.py `
  --replay <v2t>\outputs\test_hNUe\pearl_r6.json `
  --timing <v2t>\outputs\test_hNUe\pearl_r6.timing.json `
  --kogni output\test-vod-hNUe\kogni\kogni-match-vlr-596402.json `
  --map Pearl --rounds 6 --out result.json --markdown result.md
```

- 比較内容: round の winner / winType / attacker（kogni `elimination/defuse/spike/time` ↔ v2t
  `opponentEliminated/bombDefused/bombExploded/timeExpired` を正規化）、kill の killer/victim/weapon と時刻、
  plant の time/planter/site/source、defuse の time/source、kill の recall/precision/F1、kogni 自身の
  coverage（read/official）と confidence/endSource。roster ID→name は自動、`JAWGEMO`/`jawgemo` 等は
  case-insensitive、`spikeziN`→`spike` は既定alias（`--alias v2t=kogni` で追加可）。
- **時刻**: `offset = median(kogni_t − v2t_abs_t)`（v2t abs = `roundT0Sec + t/1000`）、
  `residual = (v2t_abs_t + offset) − kogni_t`（**+ = v2tが後ろ**）。offset 自体は VOD/配信の
  timeline 差なので精度指標ではなく、residual と aligned boundary diff を見る。
  start anchor は v2t `buyEndSec` vs kogni `combatStart`（`roundT0Sec` ではない）、
  end は `endSec` vs kogni `end`。
- plant/defuse はフィールド単位で `match` / `mismatch` / `not_implemented` / `v2t_missing` を出す。
  **source は diagnostic**: kogni の `seen`/`display` と v2t の `inferred` は観測手法ラベルの差なので、
  差は `checks.source.status="diff"` + `notes` + round `warnings` に残し、overall status は
  plant = presence+time+planter+site、defuse = presence+time で判定する（source 差だけでは mismatch にしない）。
  JSON `parameters.source_policy` にも明記。ベースライン時点の v2t は plant の planter/site/source 無し
  （`actorId: null`）→ `partial`、defuse イベント無し → `not_implemented`（v2t end 時刻は defuse が
  無いラウンドの fallback reference として併記、defuse イベント扱いしない）。
- `--rounds` は `6` / `1,3` / `1-5` / `all`。`--suite` で複数リプレイを一括（`eval_suites/kogni_baseline.json`
  参照。`${V2T_REPO}` / `${V2T_GO_REPO}` 展開可）。`--kill-scope counted`（既定）は kogni の
  runItBack/teamKill/null-killer を除き `coverage.kills.read` と一致、`all` は全 kill を評価。

### 2. 2Dトラッカー vs YOLO疑似GT: `eval_tracker_yolo.py`

```powershell
python ml\replay_video\eval_tracker_yolo.py `
  --suite ml\replay_video\eval_suites\tracker_yolo_baseline.json `
  --out output\test-vod-hNUe\v2t_tracker_yolo_baseline.json `
  --markdown output\test-vod-hNUe\v2t_tracker_yolo_baseline.md
# 単一クリップ: --replay/--timing/--yolo/--round/--map/--start-sec/--crop-x/--crop-y/--tol
```

- 旧 `compare_v2t_vs_yolo_sunset.py` の一般化（world→正規化→回転/scale/offset→crop px、
  スナップショット線形補間、greedy 1-to-1・`tol=10px`・Spike除外）。TP/FP/FN、P/R/F1、
  distance median/mean/p90/max、agent identity、team、worst frames を JSON/Markdown 出力。
- **GTはYOLO疑似GT**（10人中6〜8人しか映らない。Sunset: 205 boxes/30f、Pearl: 242 boxes/30f）で、
  検出漏れはそのまま v2t の FP になるため **Precision は過小評価**。Recall・distance・identity を主に見る。
- ベースライン（2026-12-21 09:09 JST）: Sunset R6 TP178 FP107 FN27 / P.625 R.868 F1.727 /
  median 3.05px mean 3.61px / identity .972 / team 1.000。Pearl R6 TP222 FP47 FN20 /
  P.825 R.917 F1.869 / median 2.12px mean 2.82px / identity .946 / team 1.000。

### 3. ベースライン（修正前・4ラウンド、`v2t_eval_baseline.json`）

| ラウンド | kill一致 | 欠落/余分 | weapon | 残差 mean / maxabs | anchorΔ | endΔ | round meta |
|---|---|---|---|---|---|---|---|
| Split R3 | 9/9 | 0/0 | 9/9 | +0.158s / 1.308s | −0.353s | −0.453s | OK |
| Lotus R6 | 8/8 | 0/0 | 8/8 | +0.079s / 0.986s | −1.427s | +0.256s | OK |
| Sunset R6 | 6/8 | 2/0 | 5/6 (hunters-fury→phantom) | +0.085s / 0.632s | −1.288s | −0.121s | OK |
| Pearl R6（未見） | 9/9 | 0/0 | 8/8（kogni 1件 weapon null） | +0.137s / 1.050s | −1.572s | −0.735s | **winType NG** (v2t bombExploded / kogni elimination) |
| 合計 | **32/34** (R .941 / P 1.000 / F1 .970) | 2/0 | 30/31 (96.8%) | +0.119s / 1.308s | mean −1.160s | mean −0.263s | 3/4 OK |

- 3本の既存ラウンドは `kogni-comparison.md` の手動比較（23/25、+0.16/+0.08/+0.09s、
  max 1.31/0.99/0.63s、anchor −0.35/−1.43/−1.29s、end −0.45/+0.26/−0.12s）と一致。
  `dbg_nooverlay_r6` の検算も 8/8・残差 mean +0.033s / max 0.578s・anchor −1.343s・end −0.175s で
  メモの overlay 修正後行と一致（`v2t_eval_overlay_off_reference.json`）。
- Pearl R6 の **winType mismatch** は実バグ候補: spike planted 後に elimination で終了したラウンドを
  v2t が `bombExploded` と推定。kill 9/9・weapon 比較8/8は一致。plant は時刻整合（aligned −0.218s）だが
  planter/site/source 未実装 → `partial`、defuse は両者なし。
- 詳細・使い方・残課題: `output/test-vod-hNUe/eval-harness-report.md`。単体テスト:
  `python ml\replay_video\test_eval_harness.py`（26 tests、synthetic fixtures）。

### 4. 修正後 after-fix（4ラウンド、`v2t_eval_after_fix.json`）

plant planter/site/source・defuse イベント・winType 修正を反映した再抽出 replay
（`split_r3_plantfix`, `lotus_r6_plantfix`, `kru_vs_mibr_sunset_r6_plantfix`, `pearl_r6_plantfix`）。
同じ kogni GT・同じ tolerance / kill scope で比較。overlay修正も反映され Sunset は 8/8。ult武器は未修正。

| ラウンド | kill一致 | weapon | 残差 mean / maxabs | anchorΔ | endΔ | plant | defuse | round meta |
|---|---|---|---|---|---|---|---|---|
| Split R3 | 9/9 | 9/9 | +0.025s / 0.398s | −0.263s | −0.363s | match（source diff: kogni inferred / v2t seen） | match（source match） | OK |
| Lotus R6 | 8/8 | 8/8 | +0.018s / 0.688s | −1.363s | +0.320s | match（source diff） | match（source diff: display / inferred） | OK |
| Sunset R6 | 8/8 | 7/8 (hunters-fury→phantom) | +0.033s / 0.578s | −1.343s | −0.175s | match（source match: seen） | match（source diff: seen / inferred） | OK |
| Pearl R6（未見） | 9/9 | 8/8※ | +0.109s / 1.134s | −1.488s | −0.651s | match（Ethan / B / seen） | both_absent | OK（v2t opponentEliminated = kogni elimination） |
| **合計** | **34/34** (R 1.000 / P 1.000 / F1 1.000) | 32/33 (97.0%)※ | **+0.048s / 1.134s** | mean −1.114s | mean −0.217s | 4/4 match（source diff 2） | 3/3 match + both_absent 1（source diff 2） | **4/4 OK** |

- 修正前 → 修正後: kills 32/34 → **34/34**、missing 2 → **0**、Sunset 6/8 → **8/8**、
  weapon 30/31 → **32/33**（残る1件は Sunset の hunters-fury→phantom、ult武器は未修正）、
  residual mean +0.119s → **+0.048s** / maxabs 1.308s → **1.134s**（Pearl mada→OXYの +1.134s は1fps量子化）、
  round meta 3/4 → **4/4**（Pearl winType 修正）、plant match 0/4 → **4/4**、defuse match 0/3 → **3/3**。
- source diff は overall match を妨げない（Split/Lotus plant、Lotus/Sunset defuse）。`checks.source.status="diff"`・
  notes・warnings に残る。kogni GT は 4ラウンドとも counted、coverage は baseline と同じ。
- この after-fix は **pre-ult スナップショット**（plantfix 再抽出）として保存。ult武器対応後の最終版は §5。
- 詳細: `output/test-vod-hNUe/v2t_eval_after_fix.md`、`eval-harness-report.md` §9。

### 5. 最終 final（4ラウンド、`v2t_eval_final.json`）

plant/defuse/winType（v2t `d69bc00`）＋ ult武器アイコン（v2t `8aa0832`）＋ tracking最終（v2t `9648285`）を
含む最終再抽出 replay（`split_r3_final`, `lotus_r6_final`, `sunset_r6_final`, `pearl_r6_final`）。
`_plantfix` は pre-ult スナップショットとして保持し、after-fix の結果も上書きしていない。

| ラウンド | kill一致 | weapon | 残差 mean / maxabs | anchorΔ | endΔ | plant | defuse | round meta |
|---|---|---|---|---|---|---|---|---|
| Split R3 | 9/9 | 9/9 | +0.025s / 0.398s | −0.263s | −0.363s | match（source diff: inferred / seen） | match（source match） | OK |
| Lotus R6 | 8/8 | 8/8 | +0.018s / 0.688s | −1.363s | +0.320s | match（source diff） | match（source diff: display / inferred） | OK |
| Sunset R6 | 8/8 | **8/8**（hunters-fury修正） | +0.033s / 0.578s | −1.343s | −0.175s | match（source match: seen） | match（source diff: seen / inferred） | OK |
| Pearl R6（未見） | 9/9 | 8/8※ | +0.109s / 1.134s | −1.488s | −0.651s | match（Ethan / B / seen） | both_absent | OK（opponentEliminated = elimination） |
| **合計** | **34/34** (R 1.000 / P 1.000 / F1 1.000) | **33/33 (100.0%)**※ | **+0.048s / 1.134s**（±1s 33/34） | mean −1.114s | mean −0.217s | **4/4 match**（source diff 2） | **3/3 match** + both_absent（source diff 2） | **4/4 OK** |

- 修正前 → after-fix（pre-ult）→ **final**: kills 32/34 → 34/34 → **34/34**、weapon 30/31 → 32/33 → **33/33**、
  exact 30/32 → 32/34 → **33/34**（唯一の非exactは Pearl の kogni weapon null 1件）、
  round meta 3/4 → 4/4 → **4/4**、plant 0/4 → 4/4 → **4/4**、defuse 0/3 → 3/3 → **3/3**。
- after-fix からの差分は Sunset R6 の `ponix→mizzy` が `phantom`→`hunters-fury` になった点のみ
  （Sunset weapon 7/8→8/8、exact 7/8→8/8、全体 weapon 32/33→33/33・exact 32/34→33/34）。他3ラウンドの core metrics は同一。
- source diff は diagnostic のまま overall match（Split/Lotus plant、Lotus/Sunset defuse）。残差 max 1.134s は Pearl の1fps量子化。
- 詳細: `output/test-vod-hNUe/v2t_eval_final.md`、`eval-harness-report.md` §10。

### 6. 追加検証（2026-12-21）: 7マップ・フルマッチ・2ch v2

- **追加マップ（kogniオラクル、最終コード）**:
  - **Abyss R2–4**: kills **21/21**（旧19/21）、weapon 20/21、plant 2/2、残差 +0.106 / max 0.740s（旧 +0.66/3.65s）。R2の武器差は kogni `Neon→valyn headhunter`（agent能力名として不整合） vs v2t `classic` の1件。
  - **Summit R2–4**: kills **25/25**（+ spike自己kill 1件は counted外）、weapon **25/25**（ability誤認修正後）、plant 2/2、残差 −0.030 / 0.762s、roundOK 3/3。
  - **Haven R8/13/14/18**（新規未見VOD `VY1eH2ErSTQ` 51:01, C9 vs LOUD, kogni `vlr-596398`）: counted kills **25/25**（extra 3 = R14 spike爆発死）/ `--kill-scope all` で **28/28**、weapon 24/25（R18 classic→marshalのみ）、**site match3 / not_implemented1**（R18なし）、**planter match1 / mismatch2 / not_implemented1**（R14のみmatch; R8/R13はC密集で誤帰属、R18はv2t無し）、validate全0、roundOK 4/4。新銃 outlaw/bandit は一致。
  - 全詳細: `extra-maps-v2t-eval.md`、`haven-7th-map-report.md`。
- **Split 全23Rフルマッチ**（fresh scan, `split_all23_final_v3.json`、`863f460`+`6b610c2`+`ec4aec1`+`f5c5347`）:
  - 2D GT: **recall 96.89% / median 7.1233px / RMSE 53.5742px / alive 98.55%**（同一full3 23R: 96.95% / 7.23 / 74.24px。旧READMEの98.8/6.83/118.33は別抽出）。worst RMSE R5 222.7px（既知外れ値）。
  - events: **kills 148/149（R .993 / P .967 / F1 .980, missing 1, extra 5）**、weapon **146/148（98.7%）**（ability override前139/148）、exact 146/148、残差 +0.013 / max 1.386s。plant 17/17 present（site 17/17, planter 15/17, time 14/17）。**defuse 6/6 match**（scanfix前は 2 match/4 mismatch）。**round meta 23/23**（R17は `6b610c2` `timeExpired`、R6は `f5c5347` 43.5s境界のdetonationで解消）。**validate exit0・全項目0**（12,331 snapshots）。
  - `scan_rounds` 修正（`5a5931d`+`863f460`）: post-plantでcoarseがnon_gameになってもfine窓を延長（最大+50s/次ラウンド初回まで）し、HUDカットアウェイ（選手カム）時のみ次ラウンド `buyEndSec−36.5s` でfallback補正。**end mean −1.357→+0.035s**（R10 −7.05→−.05, R11 −6.48→−.48, R18 −6.62→+.39, R19 −11.67→+.33）。|diff|>0.8は R8 −3.56（次R9のbuyが異常に長くガード拒否）, R16 +1.05, R21 +1.60, R23 +2.13 のみ。詳細 `scan-end-fix-report.md`。
  - 残差: **missing 1 = R8 `Neon→valyn phantom`（1379.211s）**、**extra 5 = R2 Neon→Neon / Blowz→Blowz、R5 JAWGEMO→Sato guardian、R6 kiNgg→kiNgg、R15 trent→Sato phantom**（spike自己kill等、kogni counted scope外）。weapon mismatch残2（R9 overdrive→phantom, R13 headhunter→classic; ability overrideで9件中7件解消）。
  - **Split R3（full final replay）**: kills 9/9、JAWGEMO 40.8s = (702,466)（GT 710,476）、42.0s = (702,466)（GT 705,473）。R3 2D: **recall 99.88% / median 7.84px / RMSE 15.95px**。
- **Sunset 全24Rフルマッチ**（`sunset_all24_final_v3`、ability override+winType+scanfix2後; 詳細 `full-match-v2t-eval.md`）: kills **169/173（R .977 / P .955）**、weapon **165/169 (97.6%)**（初回153/169）、**defuse 9 match /1 mismatch**（初回7/3）、end mean **+0.318s**（初回−0.432）、round meta **23/24**（残R9のみ）。残: killer帰属4・extra8・weapon4・plant planter2（R16/R18）・time2（R9/R24）・未検出1（R4）・R9 winType。
- **2ch v2 追加クリーン評価**: 上記7マップ平均 **.8412**（v1 .7308）。Havenは .12–.14 で最高 .811–.816 だが単一閾値 .16 を維持（記録のみ）。GC Summit .7426 は GC配信のテール二重丸グリフ/ビームFPが主因、Havenは左Cサイト密集 recall .770、Splitは白リングATK team .979。詳細 `model-2ch-report.md` §4.5。
- **動画**: §「出力済み（2026-12-21 最終版）」参照。Sunset 8/8、Split JAWGEMO修正、Pearl 9/9（viewer tail-kill修正）、Lotus 8/8（旧7/8）。

### 7. フルマッチ（全ラウンド）結果サマリ（2026-12-21 最終）

| 試合 | 全R | kills | weapon | defuse | round meta | end mean | 備考 |
|---|---:|---|---|---|---|---:|---|
| **Sunset**（KRU vs MIBR GC, co-stream） | 24 | **169/173**（R .977 / P .955 / F1 .966, miss4/extra8） | **165/169 (97.6%)** | **9 match/1 mismatch**（R24 −1.23s） | **23/24**（R9のみ） | +0.318s | 2D GT未評価; validate: wall_jump1（既知R6）+ zombie3（Phoenix復活のfalse positive） |
| **Split**（G2 vs LEV） | 23 | **148/149**（R .993 / P .967 / F1 .980, miss1/extra5） | **146/148 (98.7%)** | **6/6 match** | **23/23** | +0.035s | 2D **96.89% / 7.1233px / RMSE 53.5742px**; validate全0; R6/R17 winType解消、R9/R13 weapon漏れ |
| **Lotus**（GEN vs T1） | 18 | **117/119**（R .983 / P 1.000 / F1 .992, miss2/extra0） | 108/117 (92.3%) | 2 match/1未実装/15 absent | 16/18（R3/R4 winType） | +0.124s | validate 10,205 snapshots: zombie2（R4; 要調査）、他0。plant 7 match/4 mismatch/2未実装（R3 plant未検出、R5はkogni plant tがkogni endより+3.57s後のoracle側post-endアーティファクト疑い） |
| **Pearl**（NRG vs C9） | 15 | **103/104**（R .990 / P .963 / F1 .976, miss1/extra4） | 96/101 (95.0%) | 15 both_absent | **15/15** | +0.140s | validate全0（8,236 snapshots）; plant **10/10 match**; R4 spike self-kill3はextra、R7 killer帰属、R2 classic→vandal（旧headhunter誤上書きは `d1dd75d` で解消）、R1 headhunter漏れ |
| **Abyss**（G2 vs LEV, 2nd map） | 22 | **149/149**（R 1.000 / P .987 / F1 .993, miss0/extra2） | **145/149 (97.3%)** | 5 match/3 mismatch/14 absent | **22/22** | +0.453s | validate全0（10,942 snapshots）; plant 13 match/3 mismatch/6 absent; R14 classic→ghost/bulldog、R18 sheriff→stinger×2、R11 plant time +2.83s。R18 attackerTeam反転は `be4a49d` のハーフ内連続性ガードで解消（初回146/149・meta21/22 → 149/149・22/22） |
| **Summit**（G2 vs LEV, 3rd map） | 21 | **137/137**（R 1.000 / P .993 / F1 .996, miss0/extra1） | **137/137 (100.0%)** | 2 match/19 absent | 20/21（R4 winType） | +0.064s | validate全0（12,898 snapshots）; extra1=R4 spike自己kill; plant 5 match/2 mismatch/1未実装; R7 planter, R18 time −1.10s |

- **6フルマッチ計（123R）: kills 823/831（99.0% recall, missing8/extra23）、weapon 797/818 (97.4%)、exact 797/820 (97.2%)、round meta 119/123 (96.7%)、round-end mean 約+0.20s**。validateはSplit/Pearl/Abyss/Summit exit0全0、Lotus zombie2・Sunset wall_jump1+zombie3のみ（68,943 snapshots）。

- 4R curated final（Split R3 / Lotus R6 / Sunset R6 / Pearl R6）は kills **34/34**・weapon **33/33** の完全一致。フルマッチは全Rで見ると上表の通りで、残差は主に **killer帰属ミス（同時kill: Sunset R4/R5/R10/R24, Pearl R7）**・spike自己killのextra・ability/特殊武器の一部（Lotusのheadhunter/tour/overdrive/shorty等、Pearlのheadhunter/bandit/outlaw、Abyssのclassic→ghost/bulldog・sheriff→stinger）・HUDカットアウェイ区間のend/defuse（Sunset R24、Split R8、Abyss R3/R17/R20）・plant planter（密集）・Lotus R3 plant未検出・winType（Sunset R9, Lotus R3/R4, Summit R4）。**Abyss R18はattackerチームのハーフ内連続性ガード（`be4a49d`）でwinner/attacker/killer帰属すべて解消**。
- 詳細: `full-match-v2t-eval.md`、`scan-end-fix-report.md`、`ability-override-report.md`。再現は `eval_kogni.py --rounds all` と `v2t validate`。

## 残課題

1. **v2 小型モデルのGo接続**: 2ch `team_heatmap` を `perceive`/`solver` に接続（`Peak.Class` はチーム、
   選手IDは顔マッチ等で別途）。v2でF1は大きく改善したが、Go未接続。他VODでの閾値再校正・単一seedも残る。
2. **1fps量子化**: curated 4Rのキル残差 max 1.13s（Pearl）、full-match max **10.531s（Abyss R17）**・5.202s（Sunset）・2.153s（Lotus）・1.685s（Pearl）・1.386s（Split）・1.050s（Summit）、plant max ±2s、tail killがdurationMs+1–2s（viewer修正済み）。2fps化・補間が候補。
3. **round-end検出**: post-plant `non_game` でfine窓が切れる問題は `5a5931d`+`863f460` で修正済み（Haven 4R 全±1s、Split defuse 6/6・end mean +0.035s）。残: Split R8 (−3.56s; 次R9のbuyが異常に長くshiftガード拒否)、Sunset R24 (−1.23s)、Sunset R9 (end +4.2s→winType残差)。
4. **2D追跡の残差**: Split R4 valynの既存decoy誤追跡、R3 valyn 17–25s、all23 worst RMSE R5 222.7px。viewer stale-hold仕様も別件。
5. **イベント残差**: Haven R8/R13 planter（C密集）、R18 classic→marshal、Abyss R2 kogni headhunter不整合、Split R4/R12 planter・plant time R1/R10/R22、Lotus R3 plant未検出（R5はoracle post-endアーティファクト疑い）・R4 zombie kills、Summit R4 winType（elim 44.38s vs det 44.0sの境界トレードオフ）、killer帰属（Sunset R4/R5/R10/R24, Pearl R7）、各試合の残差は `full-match-v2t-eval.md` 参照。**Abyss R18のattackerTeam反転は `be4a49d` で解消済み**。
6. **未検証マップ**: Bind / Corrode / Breeze / Ascent 等。7マップ（Split/Lotus/Sunset/Pearl/Abyss/Summit/Haven）+ GC Summitまで。**full match評価は6試合123R**（Sunset24, Split23, Lotus18, Pearl15, Abyss22, Summit21）。2ch v2のGo統合設計は `go-2ch-integration-design.md`。
7. **kogni Pro 2Dトラックは未検証**（401・アカウント必要）。kogniの2Dはマッチリプレイ（ゲームデータ）由来でVOD CVとは別物。
8. **音声**: ソースVODに音声があれば mux 対応（現在は無音VOD）。
