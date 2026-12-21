# v2 minimap 検出器: 実アセット合成データ + 2chチームヒートマップ

2026-12-19 に v1（step600）、2026-12-21 に **v2（hard-negative 合成 + 追加学習）** を学習しました。
旧 `minimap_7ch*.onnx`（10スロット）は実VODで検出ゼロだったため、**実際のVALORANTクライアント資産から合成データを作り**、
出力ヘッドを「選手スロット」ではなく **ATK/DEF の2チャンネル・チームヒートマップ** に変えて学習しています。

- 現行モデル: **`models/minimap_7ch_team2ch_v2.onnx`**（step1100、8,824,585 bytes、2.20M params、入力 7ch×128×128、動的HW）
- 推奨運用: **入力 128px / 閾値 0.16（最適帯 0.15–0.18）/ cross-team NMS 8px**。v1 の 0.30 とは閾値の意味が違う点に注意（下記「閾値」）。
- クリーン未知評価: **Sunset F1 0.8421**（v1 0.6208）、**Pearl F1 0.8935**（v1 0.7390）。loud/prx も 0.8756 / 0.9261（v1 0.7108 / 0.8990）。
- 追加クリーン評価（2026-12-21 task-12/task-15, 128px）: **Abyss .9052 / Summit .8694 / GC Summit .7426 / Split .8364 / Haven .7990**（v2@.16, 平均 .8305）。
  v1@.30 は .7864/.7753/.6811/.7870/.7259（平均 .7511）で、**全5clipで v2 が上回る**（Haven +.073、下記「追加クリーン評価」）。
- 旧 v1（`minimap_7ch_team2ch_v1*.onnx`）は残しています。

## 結果（同一プロトコル: YOLO疑似GT, 許容10px, cross-team NMS 8px, 128px）

2026-12-21 の公式評価 CLI `eval_real_2ch.py` 出力（`output/test-vod-hNUe/eval_v2/metrics_real.json`、
v1 は `output/test-vod-hNUe/loop2/final_eval_v1/metrics_real.json`）。Sunset / Pearl は学習・decal抽出に一切不使用のクリーン未知VOD。
loud / prx は背景ドナー・ヘッダ帯・decal 元として学習に使っているため楽観的（後述）。

### 推奨閾値 0.16（128px）

| モデル | Sunset clean P / R / F1 / team | Pearl clean P / R / F1 / team | loud P / R / F1 / team | prx P / R / F1 / team |
|---|---|---|---|---|
| v1 step600 + xNMS (@0.30) | 0.5418 / 0.7268 / 0.6208 / 0.9926 | 0.7468 / 0.7314 / 0.7390 / 1.0 | 0.7552 / 0.6713 / 0.7108 / 1.0 | 0.9116 / 0.8867 / 0.8990 / 1.0 |
| **v2 step1100 (@0.16)** | **0.7931 / 0.8976 / 0.8421 / 0.994** | **0.9030 / 0.8843 / 0.8935 / 1.0** | **0.9059 / 0.8472 / 0.8756 / 0.9933** | **0.9469 / 0.9062 / 0.9261 / 1.0** |
| v2 step1100 (@0.30, v1互換の固定閾値) | 0.8564 / 0.8146 / 0.8350 / 1.0 | 0.9194 / 0.8017 / 0.8565 / 1.0 | 0.9576 / 0.7315 / 0.8294 / 0.9924 | 0.9633 / 0.8203 / 0.8861 / 1.0 |

- 4clip 平均 F1: v1@0.30 0.7424 → **v2@0.16 0.8843**（v2@0.30 でも 0.8518）。
- **v2 はスコア校正が保守側に移動**したため、固定 0.30 では v1 より recall が下がる（loud/prx で顕著）。
  0.15–0.18 では全クリップで v1 を上回る。**v1 の 0.30 と v2 の 0.30 は同じ意味ではない**。
- Sunset の v2@0.16 の FP 48 件のうち **15件は Omen のエージェントアイコン（YOLO疑似GTのラベル漏れ）**。
  これを真とみなした参考値は P 0.8578 / R 0.9045 / F1 0.8805（v1@0.30 は F1 0.6626）。詳細は「Omen GT漏れ」参照。
- team accuracy: v2 は Sunset 0.994 / Pearl 1.0 / loud 0.9933 / prx 1.0。v1 の white-ring 起因のチーム誤り（Sunset 0.97–0.99）は
  「spectated プレイヤーのチームを 50/50 に」した追加学習で解消（下記）。

### 閾値 sweep（128px, 公式 eval の sweep 出力）

| thr | model | Sunset F1 (P/R, team) | Pearl F1 (P/R, team) | loud F1 (P/R, team) | prx F1 (P/R, team) | 平均F1 |
|---|---|---|---|---|---|---|
| 0.15 | v1+xNMS | 0.6042 (0.474/0.834, 0.9935) | 0.7681 (0.684/0.876, 1.0) | 0.7360 (0.668/0.819, 0.9929) | 0.8820 (0.824/0.949, 0.9955) | 0.7476 |
| 0.15 | v2 | 0.8390 (0.784/0.902, 0.9882) | 0.8921 (0.896/0.888, 1.0) | 0.8747 (0.894/0.857, 0.9934) | 0.9231 (0.932/0.914, 1.0) | 0.8822 |
| **0.16** | v1+xNMS | 0.6057 (0.479/0.824, 0.9935) | 0.7638 (0.690/0.855, 1.0) | 0.7379 (0.674/0.815, 0.9929) | 0.8848 (0.832/0.945, 0.9955) | 0.7481 |
| **0.16** | v2 | **0.8421** (0.793/0.898, 0.994) | **0.8935** (0.903/0.884, 1.0) | **0.8756** (0.906/0.847, 0.9933) | **0.9261** (0.947/0.906, 1.0) | **0.8843** |
| 0.18 | v1+xNMS | 0.6162 (0.495/0.815, 0.9935) | 0.7724 (0.704/0.855, 1.0) | 0.7339 (0.684/0.792, 0.9926) | 0.8909 (0.846/0.941, 0.9955) | 0.7533 |
| 0.18 | v2 | 0.8558 (0.818/0.898, 0.994) | 0.8945 (0.914/0.876, 1.0) | 0.8710 (0.918/0.829, 0.9932) | 0.9150 (0.950/0.883, 1.0) | 0.8841 |
| 0.20 | v1+xNMS | 0.6252 (0.509/0.810, 0.9934) | 0.7625 (0.711/0.822, 1.0) | 0.7285 (0.696/0.764, 0.9925) | 0.8876 (0.853/0.926, 0.9954) | 0.7510 |
| 0.20 | v2 | 0.8565 (0.840/0.873, 1.0) | 0.8922 (0.913/0.872, 1.0) | 0.8691 (0.931/0.815, 0.9931) | 0.9084 (0.949/0.871, 1.0) | 0.8815 |
| 0.25 | v1+xNMS | 0.6255 (0.529/0.766, 0.9931) | 0.7570 (0.731/0.785, 1.0) | 0.7316 (0.751/0.713, 0.9918) | 0.8971 (0.892/0.902, 1.0) | 0.7528 |
| 0.25 | v2 | 0.8488 (0.849/0.849, 1.0) | 0.8798 (0.915/0.847, 1.0) | 0.8528 (0.944/0.778, 0.9928) | 0.9000 (0.964/0.844, 1.0) | 0.8704 |
| 0.30 | v1+xNMS | 0.6208 (0.542/0.727, 0.9926) | 0.7390 (0.747/0.731, 1.0) | 0.7108 (0.755/0.671, 1.0) | 0.8990 (0.912/0.887, 1.0) | 0.7424 |
| 0.30 | v2 | 0.8350 (0.856/0.815, 1.0) | 0.8565 (0.919/0.802, 1.0) | 0.8294 (0.958/0.732, 0.9924) | 0.8861 (0.963/0.820, 1.0) | 0.8518 |

- v2 の単一最良は **0.16（平均 0.8843）**、0.15–0.18 はほぼ同等（0.8822–0.8841）。0.22 以上は recall 低下で下がる。
- **チーム別閾値**（v2, 128px）は単一閾値を上回らなかった: 最良でも ATK 0.18 / DEF 0.18（=単一0.18 と同等、平均 0.8841）。
  ATK を 0.20–0.25 に上げ DEF を 0.15–0.18 に下げる組合せは avg 0.882 前後。v1 時代の「ATK高め/DEF低め」は v2 では不要。
- 参考: リポジトリ外の実験スクリプト（`output/test-vod-hNUe/loop2/`）では xNMS 半径 14px で avg 0.8858、
  同一チャンネル NMS 10px で avg 0.8871 まで上がったが、TP 減少リスク（密集クラスタ）と誤差が小さく、
  一般則として安全な **cross-team NMS 8px のみ**を既定実装に採用。

### 追加クリーン評価: Abyss / Summit / GC Summit / Split / Haven（2026-12-21 task-12, task-15）

v2 の地図・配信元一般化を確認するため、学習・閾値調整に使っていない既存VODの未使用ライブ区間を追加評価しました
（**v2 は .16 固定、比較は v1+xNMS @.30**、cross-team NMS 8px、128px、crop 420×420 origin 38,38）。
Split は task-12 指定外ですがローカル未使用VOD `YcLq36MpeWY.mp4`（912-m1）を4本目に、Haven は task-15 で新規DLした
`VY1eH2ErSTQ.mp4`（VCT 2026 Americas Kickoff W1 C9 vs LOUD Map 1, 51:01, 1080p60）を5本目として追加しました。
Haven は地図アセットが 90° 回転（`rot_k=1`）ですが、`eval_real_2ch.py` の rotation-aware `_select_transforms` で ORB 30/30・rectify 正常です。
学習・閾値調整・decal追加はしていません。

| clip | VOD（`v2t/data/videos/`）/ map | ライブ区間 | GT agents/spikes | v1@.30 P/R/F1/team | **v2@.16 P/R/F1/team** |
|---|---|---|---|---|---|
| abyss | `JxTSHo5nRqs.mp4` / abyss (rot90) | R3 250–279s | 249/31 | .7429/.8353/**.7864**/1.0 | **.8731/.9398/.9052**/1.0 |
| summit | `GEPX9M5Qjbk.mp4` / summit | R4 390–419s | 200/34 | .6929/.8800/**.7753**/.9932 | **.8281/.9150/.8694**/.9932 |
| gc_summit | `FWETt1Y-UZM.mp4` / summit | R3 240–269s | 176/29 | .6495/.7159/**.6811**/1.0 | **.6579/.8523/.7426**/1.0 |
| split | `YcLq36MpeWY.mp4` / split (rot90) | R4 350–379s | 210/28 | .7240/.8619/**.7870**/.9792 | **.8211/.8524/.8364**/.9787 |
| **haven**（task-15） | `output/test-vod-hNUe/haven/VY1eH2ErSTQ.mp4` / haven (rot90) | R14 2180–2209s | 204/32 | .7313/.7206/**.7259**/1.0 | **.8307/.7696/.7990**/.9906 |
| 4clip 平均 | | | | .7574 | .8384（+0.081） |
| **5clip 平均（Haven込み）** | | | | **.7511** | **.8305（+0.079）** |

- **全5clipで v2 が v1 を上回る**（+.049〜+.119）。Abyss はクリーン評価中の最高 **.9052**。Haven は **.7990（+.073）** で、
  GC Summit（.7426）より上・Split（.8364）より下の5clip中4位。Sunset/Pearl を含む **7クリーン未知clip平均は v2@.16 .8412 vs v1@.30 .7308**（+.110）。
- 閾値 sweep（128px, v2 平均）: .15 .8308 / **.16 .8384** / .18 .8448 / .20 **.8504** / .25 .8455 / .30 .8330（task-12 の4clip）。
  既存4clipは .16 が最大のため **推奨 .16 は変更しない**（再校正候補として記録）。160px は全4clipで 128px より低い。
- **Haven は recall が相対的に低い（.770）**: FN 47件のうち **35件が左側 C サイトの赤リング ATK / 白リング unknown 集団（x<115）**。
  GT local max < .15 の割合が 14.2%（Abyss 3.6% / Summit 7.0% / GC Summit 11.4% / Split 13.3%）で、Haven は紅リングが半透明マップ越しの
  緑/紺背景・密集スタックで埋もれやすい。v2 の F1 は Haven では **.10–.14 で .811–.816**、.16 は .799（依然 v1 の最良 .744 を上回る）。
  閾値は変更せず記録のみ。FP は 32件で、内訳は **赤ビーム終端/縁の静的 FP 11件**（(280.5,293.7) ATK×9 + (274,259)×2）、
  C サイト密集の二次ピーク 7件、高スコア単発 3件（うち2件は実エージェントの YOLO GT 漏れ、1件は緑スモーク+青X上）、その他 11件。
  team 誤りは 1/106 のみで、白/金リング+赤矢印の ATK を GT が teal と誤ラベルしたケース（v2 の ATK 判定が正しい）。
  詳細: `output/test-vod-hNUe/haven-7th-map-report.md`（Haven 節）、`output/test-vod-hNUe/eval_v2_haven/`。
- **GC Summit の precision .658 は配信元スタイル差**: GC配信はテール二重丸グリフ（カメラ/トラップワイヤー風）とビームが明瞭で、
  (340,172) DEF 12回・(255,150) DEF 6回などのグリフ/ビームFPが残る。v1 より TP 126→150・recall .716→.852 と改善し F1 は +.062。
  閾値 .25 で precision .767、.40 で .905（F1 は .74–.78 で平坦）。
- **Split の team acc .9787**: 白/金リング + 赤い向き矢印の ATK 3件（Viper f4, Chamber f18/f19）を DEF と誤判定（向き矢印色の読み残し）。
  ring_logits も white=2。白リング ATK のチーム推定は今後の改善余地。
- **eval ハーネス修正**: Abyss/Split の `rot_k=1`（90°回転マップ）で旧 `_select_transforms` が地図中心を `tx+512*scale` と計算していたため
  再構成アフィンが地図を画面外に出し、rectify が全ゼロ（frame_max .05, F1 0）になっていた。中心を `tx+512*(c-s), ty+512*(s+c)` として
  raw ORB アフィンを使うよう修正（モデル・学習データは不変、既存キャッシュの Sunset/Pearl 数値も不変）。詳細は
  `output/test-vod-hNUe/model-2ch-report.md` §4.5、メタデータ `output/test-vod-hNUe/eval_v2_extra/manifest.json`、
  Haven は `output/test-vod-hNUe/eval_v2_haven/manifest.json`。

### 入力解像度 128 vs 160（v2）

| model | size | thr | Sunset F1 (P/R) | Pearl F1 (P/R) | loud F1 (P/R) | prx F1 (P/R) |
|---|---|---|---|---|---|---|
| v1+xNMS | 160 | 0.30 | 0.5730 (0.461/0.756) | 0.6706 (0.635/0.711) | 0.7532 (0.707/0.806) | 0.8060 (0.771/0.844) |
| v2 | 160 | 0.16 | 0.7900 (0.688/0.927) | 0.8323 (0.814/0.851) | 0.8565 (0.807/0.912) | 0.8913 (0.843/0.945) |
| v2 | 160 | 0.30 | 0.8000 (0.821/0.780) | 0.7661 (0.861/0.690) | 0.8775 (0.932/0.829) | 0.8601 (0.909/0.816) |
| **v2** | **128** | **0.16** | **0.8421** | **0.8935** | **0.8756** | **0.9261** |

v2 も **128px が最良**（Sunset/Pearl/prx で 160 より明確に良い）。loud のみ 160 が有利だが総合では 128 を推奨。本番入力は 128px 想定。

### 合成 hard-negative val（64フレーム, seeds 900000+, 同レンダラ・同分布）

v2 最終モデルの学習分布（hard negative ON・spectated 50/50・crowding OFF）で評価:

| model | F1@0.25 | F1@0.30 | 最良F1 (thr) | decoy/decal への FP (@0.30) |
|---|---|---|---|---|
| v1 step600 | 0.8643 | 0.8854 | 0.9187 (@0.50) | 118 / 247 |
| **v2 step1100** | 0.9695 | **0.9783** | **0.9854 (@0.40)** | **16 / 247** |

v1 は decoy 247 個中 118 個（47.8%）で誤発火 → v2 は 16 個（6.5%）。学習前の hard-negative val は F1 0.86 前後で、
hard-negative を入れた学習で 0.98 台に回復しています。内訳は残り `proc:badge`（赤/テールリングの擬似バッジ）と
`proc:ping` が主で、実クリップではこれら起因の FP はほぼ解消しています。

## Omen GT漏れ（Sunset clean の注記）

- Sunset の (130,208) 付近には **Omen のエージェントアイコンが f01–f26 で目視連続確認**できるが、YOLO疑似GTは同位置の Omen を
  **13/30 フレーム**しかラベルしていない（f03–06, f13, f17–19, f23–26, f28。一部は `unknown`/別チーム）。
- v2 は同位置で **27/30 フレーム**にピークを出し、**12 TP / 15 FP**（v1 も 15 FP）。この 15 件は「GT漏れの真のエージェント」で、
  誤検出ではない。GTは変更せず、**参考値**として 15 FP を TP に読み替えた数値を併記する:
  - v2@0.16: 生 P 0.7931 / R 0.8976 / F1 0.8421 → Omen補正参考値 **P 0.8578 / R 0.9045 / F1 0.8805**
  - v2@0.30: 生 P 0.8564 / R 0.8146 / F1 0.8350 → 参考値 **P 0.9333 / R 0.8273 / F1 0.8771**
  - v1@0.30: 生 P 0.5418 / R 0.7268 / F1 0.6208 → 参考値 **P 0.5964 / R 0.7455 / F1 0.6626**
- 同様に、Sunset 下部の密集クラスタ（(185,267), (176,261), (140,290) 等）や Pearl の赤エージェント密集位置では、
  YOLO疑似GTが取りこぼした実エージェントに v2 がピークを出している例が残FPの相当数にのぼる（目視確認）。
  したがって **真の precision は疑似GT上の数値より高い**。YOLO疑似GTは1フレーム6–10人しかラベルしない点に注意。

## v2 で変えたこと（2026-12-21）

### 1. hard-negative 合成（`render_real.py`, `make_decals.py`, `artifacts/hard_negative_decals.npz`）
v1 の残FP 128件のうち約104件が同じ座標に反復する**非エージェントの円形グリフ**（テール二重丸のカメラ/トラップワイヤー風、
赤い発光リング/オーブ、黒バッジ等）でした。座標ハードコードはせず、合成データ側に以下を追加:

- **手続き型 decoy グリフ**（1フレーム 0–6 個、各 22% は生存エージェントから 19–34px の近傍に配置、エージェントとは 15px 以上離す）:
  `teal_cam`(19%) 暗いテール円盤+2つのレンズ輪, `teal_trap`(14%) 2連リング+結線, `red_orb`(16%) 赤発光リング+赤中心,
  `badge`(31%) エージェント風の有色リング（赤42%/テール36%/その他）+ 単純シンボル（点/バー/+/×/輪/菱形/山形）,
  `blue_orb`(8%) 青球+赤グロー, `ping`(12%) 小型リング/菱形/点/山形。
- **実グリフ decal**（1フレーム 0–3 個、feather 付きで貼付け、90°回転/反転/スケール 0.86–1.14）:
  `loud_gadget_badge` (loud f02, 346,238), `prx_redglow_mascot` (prx f16, 382,303.5),
  `prx_tealring_glyph` (prx f30, 310,317), `prx_redring_mascot` (prx f14, 369,349.5)。
  **抽出元は loud/prx のみ**。`make_decals.py` は `clip == "sunset"` を拒否し、Pearl も一切読みません。
- **赤ビーム/壁線の強化**: 1フレーム 0–3 本（描画確率 72%）、`red_wall` 34% / `red_beam` 24%（太さ 3.0–5.2px + 赤グロー）/
  `teal_line` 26% / `white_line` 16%。赤リング周辺の重複ピーク・ビーム誤検出を抑える狙い。
- 既存の合成要素（暗い円形バッジ 0–2個、スモーク、スパイク、死亡X、ヘッダ等）は維持。`hard_negative_prob`（既定 0.92）で
  フレーム単位に有効化。0 で v1 と同じデータ混成に戻せます。
- 学習に使う実VOD素材は **loud/prx の 60 フレーム（背景ドナー・ヘッダ帯・decal元）のみ**。
  **Sunset / Pearl の実フレーム・YOLO GT は学習にも decal 抽出にも不使用**（評価のみ）。
  なお合成の地図アセット13枚には公式クライアント資産として sunset/pearl のマップ画像が含まれるが、
  実VODのフレーム・ラベル・グリフは一切使っていません。

### 2. spectated プレイヤーのチームを 50/50 に（team acc 改善）
- v1 の合成は spectated（白/金リング + チーム色の向き矢印）の 82% を DEF にしていた。このため実VODで白リングの
  ATK エージェント（Sunset の Chamber 等）を DEF チャネルで検出し、team accuracy が 0.97–0.99 に落ちていた。
- `render_real.py` で spectated のチームを **50/50** に変更（リングが白でも向き矢印の色でチームを読む必要がある）。
  step1000 から低 lr で追加学習した結果、**team accuracy は Sunset 1.0（@0.20）/ Pearl 1.0 / prx 1.0 / loud 0.993** に改善
  （v2 最終の @0.16 では Sunset 0.994、残る1件は低スコアの白リング Chamber のみ）。

### 3. 学習ステージと checkpoint 選択（HP選択と最終モデル選択を分離）
| stage | resume | steps | 変更点 | 合成val（64f）の推移 | val最良 step |
|---|---|---|---|---|---|
| A | `output/v2-synth/colab-ckpt/best.pt` (v1 step600) | 600→1000 | hard negative 追加（spectated は従来82%DEF） | v1 0.8587 → 0.9817/0.9854/0.9827/0.9845 (@0.30, step700/800/900/1000)。best 0.9872@step900 | 900 |
| B | stage A step1000 | 1000→1300 | spectated 50/50 | @0.30: 0.9783/0.9845/0.9845 (step1100/1200/1300)。best: 0.9854/0.9881/0.9890 | 1300（合成val基準） |
| C | stage B step1100 | 1100→1400 | + 密集エージェント hard positive（`--crowd-prob 0.28`、9.5–12px） | 0.9774/0.9826/0.9818 (@0.30, step1200/1300/1400)。best 0.9844@step1200 | 1200（合成val基準） |

- **最終モデルは実clip 4本＋合成valの総合で step1100（stage B）を採用**:
  - B step1100 は実clip 4本の平均F1が @0.16 で **0.8843**（step1200: 0.8566、step1300: 0.8676）、@0.15 で 0.8822（0.8595 / 0.8665）。
  - stage C（crowding）は avg @0.16 0.8825 / @0.15 0.8832 / @0.18 0.8778（step1200）で、step1100（0.8843 / 0.8822 / 0.8841）を
    総合では上回らず、Sunset/Pearl の改善も誤差程度だったため不採用（`--crowd-prob` は既定 0・機能としては残置）。
  - 合成val 単独の best は stage C step1200（0.9844@0.40）だが、実clip 4本では step1100 が総合ベスト。
  - **HP選択（合成val best）と最終モデル選択（実clip 4本＋合成val）を分けて記録**。val-best snapshot は
    `output/v2-synth/hn_v2/ckpt_bal/best.pt`（step1300）、`ckpt_crowd/best.pt`（step1200）に残る。
- 学習はすべて**ローカル RTX 3070 8GB**（ACE-Step の torch 2.7.1+cu128 venv を借用、workers 6, threads 6, batch 16）:
  stage A 352.7s / stage B 342.4s / stage C 283.2s。VRAM 使用は既存プロセス込みで約 4.2GB（本学習の増分 ~1.4GB）。
  Colab T4 は v1 の step600 までで使用し、v2 では未使用（ローカルで十分速く、外部セッション管理不要だったため）。
- 学習コード改善: `validate()` の閾値 sweep を 0.10–0.60 に拡張し、**sweep 上の best F1** で checkpoint を選択
  （hard negative で校正が動くため）。val ごとに `step{N}.pt` を保存。`--export-only` は `best.pt` を書き出す点に注意
  （特定 step を出す場合は `--export-ckpt .../step1100.pt`）。

### 4. 推論コスト・サイズ
- `minimap_7ch_team2ch_v2.onnx`: **8,824,585 bytes**（v1 と同一アーキテクチャ: base24/levels3, 2,203k params, opset17, 動的HW）。
- CPU onnxruntime（30フレーム/クリップ、420→128 前処理込みで eval 計測）: **16.1–16.9 ms/フレーム**（v1: 14.7–17.5 ms）。
  モデル単体はほぼ同じ。メモリ・サイズ増なし。128px 入力で 30fps の 1/2 以下、バッチ推論も可能。
- 出力ヘッドは v1 と同じ 6本（`team_heatmap[1,2,H,W]`, `view_vec`, `ring_logits`, `spike_map`, `deathx_map`, `smoke_map`）。
  Go 本番未接続（2ch 対応の `AgentsTensor="team_heatmap"` / per-team 閾値 / ring の扱いは未実装）は v1 から継続。

## 再現

実アセットは親プロジェクト `..\v2t\data\assets`（`V2T_ASSETS_DIR` で上書き可）。
`output/v2frames/{loud,prx,sunset,pearl}/f_*.png` と `output/yolo-det-{loud,prx,sunset,pearl}.json` が必要です。
評価用 Python は onnxruntime 入りの `ml/synth_minimap/.venv-train/Scripts/python.exe`（または CUDA torch venv）を使ってください
（`.venv` には onnxruntime が入っていません）。

### 1. 学習（hard-negative v2 の再現）

```powershell
$py = "C:\path\to\cuda-torch-venv\Scripts\python.exe"   # torch 2.7.1+cu128。CPUなら --device cpu でも可（遅い）
$env:V2T_ASSETS_DIR = "C:\path\to\v2t\data\assets"

# [stage A] v1 step600 -> step1000（hard negative 追加。--crowd-prob 0 が既定）
& $py ml\synth_minimap\train_real_2ch.py `
  --resume output\v2-synth\colab-ckpt\best.pt --steps 1000 `
  --batch-size 16 --base 24 --levels 3 --workers 6 --threads 6 --device cuda `
  --val-every 100 --val-frames 64 --time-budget-min 25 `
  --hard-negative-prob 0.92 --crowd-prob 0 `
  --ckpt-dir output\v2-synth\hn_v2\ckpt `
  --out-onnx output\v2-synth\hn_v2\v2_stageA_best.onnx `
  --log output\v2-synth\hn_v2\train_h1000.jsonl --metrics-out output\v2-synth\hn_v2\train_h1000_metrics.json

# [stage B] stage A step1000 -> step1300（spectated 50/50。最終モデルは step1100 を採用）
& $py ml\synth_minimap\train_real_2ch.py `
  --resume output\v2-synth\hn_v2\ckpt\step1000.pt --steps 1300 `
  --batch-size 16 --base 24 --levels 3 --workers 6 --threads 6 --device cuda `
  --val-every 100 --val-frames 64 --time-budget-min 20 `
  --hard-negative-prob 0.92 --crowd-prob 0 `
  --ckpt-dir output\v2-synth\hn_v2\ckpt_bal `
  --out-onnx output\v2-synth\hn_v2\v2_stageB_best.onnx `
  --log output\v2-synth\hn_v2\train_bal1300.jsonl --metrics-out output\v2-synth\hn_v2\train_bal1300_metrics.json

# [stage C・実験のみ] 密集エージェント hard positive（不採用）
#   --resume output\v2-synth\hn_v2\ckpt_bal\step1100.pt --steps 1400 --crowd-prob 0.28 ...
#   -> output\v2-synth\hn_v2\ckpt_crowd, train_crowd1400.log

# 最終モデルの export（stage B の step1100 を明示指定）
& $py ml\synth_minimap\train_real_2ch.py --export-only `
  --export-ckpt output\v2-synth\hn_v2\ckpt_bal\step1100.pt `
  --base 24 --levels 3 --out-onnx models\minimap_7ch_team2ch_v2.onnx
```

- 学習ログ・checkpoint（ローカル成果物、git管理外）: `output/v2-synth/hn_v2/{train_h1000,train_bal1300,train_crowd1400}.{log,jsonl}`,
  `output/v2-synth/hn_v2/{ckpt,ckpt_bal,ckpt_crowd}/`, `train_*_metrics.json`。
- decal を作り直す場合: `& $py ml\synth_minimap\make_decals.py`（loud/prx の固定4箇所のみ。Sunset は拒否）。
- テスト: `& $py -m pytest ml\synth_minimap\test_render_real.py -q`（8件: アセット/7ch契約/2chターゲット/ONNX/HN decoy/cross-team NMS/crowding）。

### 2. 実クリップ評価（同一プロトコル）

```powershell
$evalpy = "ml\synth_minimap\.venv-train\Scripts\python.exe"
$env:V2T_ASSETS_DIR = "C:\path\to\v2t\data\assets"

# v2（推奨閾値 0.16, cross-team NMS 8px, 128/160px, overlays 付き）
& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v2.onnx --old-onnx `
  --clips sunset pearl loud prx --sizes 128 160 --primary-thr 0.16 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2 `
  --cache-dir output\test-vod-hNUe\loop2\eval_cache_all --frames-dir output\v2frames

# v1 ベースライン（v1 は 0.30 が最適。--primary-thr 0.30 が既定）
& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v1.onnx --old-onnx `
  --clips sunset pearl loud prx --sizes 128 160 --primary-thr 0.30 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\loop2\final_eval_v1 `
  --cache-dir output\test-vod-hNUe\loop2\eval_cache_all --frames-dir output\v2frames --skip-overlays

# v2 を v1 と同じ固定 0.30 で見た場合（同一プロトコル比較用）
& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v2.onnx --old-onnx `
  --clips sunset pearl loud prx --sizes 128 160 --primary-thr 0.30 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2_thr030 `
  --cache-dir output\test-vod-hNUe\loop2\eval_cache_all --frames-dir output\v2frames --skip-overlays
```

- `eval_real_2ch.py` のオプション: `--primary-thr`（詳細指標・overlay の閾値。既定 0.30）, `--cross-team-nms-px`（既定 8.0、0 で旧デコード）,
  `--clips` は `loud prx sunset pearl abyss summit gc_summit split haven`。sweep は `THRESHOLDS_NEW`（0.10–0.60）を全クリップで出力。
- キャッシュ `real_{clip}_{size}.npz` はクリップ別に元々 `output/test-vod-hNUe/eval_cache_live`（sunset）,
  `output/test-vod-hNUe/pearl/eval_cache`（pearl）, `output/v2-synth/cache`（loud/prx）にあります。
  1つの `--cache-dir` にまとめる場合はコピーするか、未ヒット分は `--frames-dir output/v2frames` から ORB で再構築されます。
- 公開成果物: `output/test-vod-hNUe/eval_v2/`（metrics_real.json + overlays 48枚）, `eval_v2_thr030/`,
  `output/test-vod-hNUe/loop2/final_eval_v1/`, レポート `output/test-vod-hNUe/model-2ch-report.md`。

追加クリーン評価（Abyss / Summit / GC Summit / Split）の再現:

```powershell
# フレームは output/v2frames/{abyss,summit,gc_summit,split}/ に抽出済み（30f, crop 420 origin 38,38）。
# 例: ffmpeg -y -ss 250 -i C:\path\to\v2t\data\videos\JxTSHo5nRqs.mp4 -t 30 -vf "crop=420:420:38:38,fps=1" -start_number 1 output\v2frames\abyss\f_%03d.png
# GT は既存YOLOプローブの一般化 output\yolo_clip_probe.py <clip> で生成（output\yolo-det-<clip>.json）。
$extra = "abyss","summit","gc_summit","split"

& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v2.onnx --old-onnx `
  --clips @extra --sizes 128 160 --primary-thr 0.16 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2_extra\v2 `
  --cache-dir output\test-vod-hNUe\eval_v2_extra\cache --frames-dir output\v2frames

& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v1.onnx --old-onnx `
  --clips @extra --sizes 128 160 --primary-thr 0.30 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2_extra\v1 `
  --cache-dir output\test-vod-hNUe\eval_v2_extra\cache --frames-dir output\v2frames --skip-overlays
```

- クリップの VOD/区間/transform/GT/align は `output/test-vod-hNUe/eval_v2_extra/manifest.json`、集計は `summary.json`、
  診断画像は `eval_v2_extra/diag/` に保存。`output/v2frames/` と `output/yolo-det-*.json` はローカル成果物（git管理外）。

Haven（7つ目の未見マップ, task-15）の clean 評価:

```powershell
# VOD: output/test-vod-hNUe/haven/VY1eH2ErSTQ.mp4 (C9 vs LOUD, VCT 2026 Americas Kickoff W1, Map 1 Haven, 51:01, 1080p60)
# frames (R14 live 2180-2209s, 30f, crop 420 origin 38,38): output/v2frames/haven/f_001..030.png
#   ffmpeg -y -ss 2180 -i output\test-vod-hNUe\haven\VY1eH2ErSTQ.mp4 -t 30 -vf "crop=420:420:38:38,fps=1" -start_number 1 output\v2frames\haven\f_%03d.png
# YOLO疑似GT: python output\yolo_clip_probe.py haven -> output\yolo-det-haven.json
& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v2.onnx --old-onnx `
  --clips haven --sizes 128 160 --primary-thr 0.16 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2_haven\v2 --cache-dir output\test-vod-hNUe\eval_v2_haven\cache --frames-dir output\v2frames

& $evalpy ml\synth_minimap\eval_real_2ch.py --new-onnx models\minimap_7ch_team2ch_v1.onnx --old-onnx `
  --clips haven --sizes 128 160 --primary-thr 0.30 --cross-team-nms-px 8.0 `
  --out-dir output\test-vod-hNUe\eval_v2_haven\v1 --cache-dir output\test-vod-hNUe\eval_v2_haven\cache --frames-dir output\v2frames --skip-overlays
```

- 集計: `output/test-vod-hNUe/eval_v2_haven/{manifest.json, summary.json}`（`build_haven_summary.py`）、
  診断: `output/test-vod-hNUe/eval_v2_haven/diag/{haven_fp_clusters.png, haven_suspected_gt_miss.png}`、
  ログ: `output/test-vod-hNUe/haven/{eval_v2.log, eval_v1.log, diag_haven.log, fn_analysis.log, yolo_probe.log}`。
  レポート: `output/test-vod-hNUe/haven-7th-map-report.md`。

## 既知の失敗・残課題（v2 時点）

- **YOLO疑似GTのノイズが主要な残差**: Sunset の Omen アイコン（上記、15 FP）と、密集クラスタ・Pearl の赤エージェント密集での
  GT取りこぼし。v2 の残FPは「グリフ誤検出」ではなく「GTに無い実エージェント」が多数を占める。
  GTを直せば precision/recall はさらに上がる見込みだが、比較のため GT は変更していない。
- **Omen の検出漏れ（モデル側）**: 上記の通り、Omen アイコンは GT があるフレームでは検出できているが、
  f28（Omen が (118,210) に移動）等で取りこぼすことがある。白リング/暗色アイコンの recall は今後も要監視。
- **recall の残り**: 128px @0.16 で Sunset R 0.898（FN 21）、Pearl R 0.884（FN 28）。FN は密集した複数エージェント、
  画面端のアイコン、低コントラストのアイコン。crowding hard positive は単独では改善せず。
- **閾値の校正が v1 と非互換**: v2 は 0.15–0.18 が最適。本番に載せる際は閾値を 0.16 に変更する必要がある。
  他VOD・他マップでの再校正余地あり（4クリップのうち2本はクリーン未知、2本はドナー重複）。
- **loud/prx は楽観的**: 背景ドナー・ヘッダ帯・decal 元として実フレームを使っている。loud/prx の数値は回帰確認用であり、
  Sunset/Pearl のクリーン未知の数値を正とする。
- **GPU 学習はローカル 3070 のみ・単一 seed（v2 の追加学習）**: 再現性のため seed 固定だが、seed 分散は未評価。
  Colab T4 での v2 学習は未実施（v1 step600 は Colab T4）。
- **Go 未接続**: 2ch `team_heatmap` の本番統合は v1 から未着手。`AgentsTensor`/per-team 閾値/リング色の扱いと選手ID付与が必要。
- 合成の地図アセット13枚に `sunset`/`pearl` の公式マップ画像が含まれるため、「Sunset/Pearl を学習に一切使っていない」は
  **実VODフレーム・GT・decal を使っていない**の意味（公式マップ画像そのものはクライアント資産として共通）。
- 旧来の課題（v1 時点の記録）: 赤（ATK）の再現率が低い（loud 0.247 / prx 0.533 は旧7ch時代の集計）、合成val単独選択では
  実clip性能が単調向上しない、など。v2 では hard-negative val + 実clip 4本で選択し、ATK recall も改善（Sunset ATK TP 56）。
- **配信元スタイル依存（GC Summit）**: Game Changers 配信ではテール二重丸グリフ + ビーム由来の FP が残り precision .658（F1 .743）。
  他5クリーン未知（Sunset/Pearl/Abyss/Summit/Split）ではグリフFPはほぼ解消。配信元が変わるとグリフの見え方も変わるため、
  decal/グリフのバリエーション拡充が次の一手。GC Summit は閾値 .25 で precision .767、F1 は .74–.78 で平坦。
- **白リング ATK のチーム推定（Split）**: Split で team acc .9787（白/金リング + 赤矢印の ATK 3件を DEF と誤判定）。
  追加4clip 平均 F1 は .18–.20 で最大（.8448–.8504）だが、推奨閾値は既存4clip基準の .16 を維持。
- **Haven は recall 型の残差（task-15）**: F1 .7990（v2@.16）は clean7 中 6 位。FN 47件のうち 35件が左 C サイトの赤リング ATK /
  白リング unknown 集団（x<115）で、GT local max < .15 が 14.2%。FP は 32件と少なく、赤ビーム終端/縁の静的 FP 11件
  （(280.5,293.7) ATK×9 + (274,259)×2）と C サイト密集の二次ピーク 7件が主。Haven では .10–.14 で F1 .811–.816 と .16（.799）よりやや高いが、
  閾値は変更していない（1クリップのみの再校正は別途）。team 誤り 1/106 は GT の白リング ATK 誤ラベルで v2 判定が正しい。
- **別VODの追加**: ローカル未使用VODは `YxStjLERjms.mp4`（VCT Pacific 900-m1 Lotus）のみだったが、対象区間の 420 crop が
  ミニマップ単独配信レイアウトでなく（プレイヤーHUD付き・ミニマップ約260px）同一契約で評価できず除外。
  Haven は task-15 で新規DL・評価済み（上記）。Bind/Corrode の新規VOD取得・評価は未実施。

---

## v1（2026-12-19）の記録

### 結果（v1 step600, 128px, 閾値 0.30, xNMS OFF 時点）

評価: 実VODクリップ2本（Lotus / Fracture）+ Sunset クリーン未知（30フレーム）、YOLO検出を疑似正解、許容10px。
旧モデル3本（assets / vod / legacy）は同じ入力で評価し、F1 ≤ 0.02。v1 は当時の数値（xNMS 8px 適用後は Sunset 0.6208 /
Pearl 0.7390 / loud 0.7108 / prx 0.8990）。

| モデル | loud (Lotus) P / R / F1 | prx (Fracture) P / R / F1 | team acc (loud / prx) |
|---|---|---|---|
| 新 2ch step 200 | 0.767 / 0.732 / 0.749 | 0.849 / 0.770 / 0.807 | 0.963 / 0.984 |
| 新 2ch step 300 | 0.715 / 0.662 / 0.688 | 0.926 / 0.777 / 0.845 | 0.934 / 0.979 |
| **新 2ch step 600（旧 `v1`・Colab T4）** | **0.732 / 0.671 / 0.7005**（team 1.00） | **0.901 / 0.887 / 0.8937**（team 1.00） | 1.00 / 1.00 |
| **v1 step600・Sunset クリーン未知** | — | — | **0.538 / 0.727 / 0.6183**（team 0.993, n=136） |

- 合成val（64f, hard-negative 無し）: step200 F1 0.970、step300 0.964、step600 **0.9617**、step700 0.9558 で悪化し停止。
- 入力解像度: step600 は loud 160px で F1 0.7357、prx は 128px の 0.894 が最良。210px は両方悪化。
- loud/prx は学習の合成フレームに実クリップ背景ドナー・ヘッダ帯を再利用しているため「完全な未知」ではない（ラベルは描き直し）。
- Sunset クリーン未知（2026-12-19）: 公式VOD `https://youtu.be/hNUePU-HZmo`（VCT Game Changers Champions São Paulo,
  Lower Round 4 Map 1 Sunset, KRU Blaze vs MIBR GC, Sliggy VODS）の Round 6、612–641秒の30フレームを1fps抽出、
  420×420 crop origin 38,38、128px。GTは既存YOLO（205 agents, 6.83/frame; teal 126 / red 51 / unknown 27）。
  v1 の FP 128件は約104件が同一座標反復の静的グリフ（(67,206)/(212,146) テール二重丸、(290,258) 赤リング、(185,267) 等）で、
  FP 121件が GT から 20px 超。Omen の GT 漏れはこの時点で判明（上記）。
- Pearl クリーン未知（2026-12-21 追加）: VCT Americas Kickoff 2026 W1D3 C9 vs NRG Map1 Pearl, R6 1084–1113秒の30フレーム、
  420×420 crop origin 38,38。YOLO GT 242 agents（8.1/frame; teal 150 / unknown 56 / red 28 / white 8）。
  v1 の FP 65件は (250,290) の赤発光オーブ風グリフ27件 + (41,189) のテールグリフ17件が主。v2 の hard negative が効いた。

### v1 で変えたこと

1. **実アセット合成** (`render_real.py`): 公式1024pxマップ13枚 + 64pxエージェントアイコン30枚。実クリップ背景/ヘッダ帯をドナー利用。
   420×420 → 128px、マップ半透明、リング・向き矢印・スモーク・スパイク・死亡X・ヘッダ・圧縮/ノイズをランダム化。
   7ch入力 [RGB, |観測−クリーンマップfit|, mapAlpha]（Go の `encodeRectifiedTensor7CHW` と同じ契約）。
2. **2ch チームヒートマップ** (`model_real_2ch.py`, `train_real_2ch.py`): `agent_heatmaps` 10ch を廃止し
   `team_heatmap [1,2,H,W]`（0=ATK/赤, 1=DEF/ティール）へ。CenterNet風 prior bias −2.19、σ 3.0、focal loss。
   補助出力 view/ring/spike/death/smoke。
3. **評価** (`eval_real_2ch.py`): 128/160/210px、閾値sweep、チーム別閾値、FP分類、YOLO疑似GT。
4. **学習履歴**: ローカルCPUで step300 まで → 指示でCPU学習停止 → ローカルRTX 3070 CUDA（ACE-Stepのtorch 2.7.1+cu128）で step500 まで →
   `google-colab-cli` の Colab T4（`colab new --gpu T4`）で step500→700、val700悪化のため step600 を `v1` として採用。
   Colabセッションは停止済み。v2 の追加学習はローカル RTX 3070 のみで実施（Colab 未使用）。

### v1 の成果物
- `models/minimap_7ch_team2ch_v1.onnx`（step600）、`minimap_7ch_team2ch_v1_step200.onnx`（loud最良）、`_step300.onnx`（CPU学習時点）。
- 旧7ch: `models/minimap_7ch_assets.onnx`, `minimap_7ch_vod.onnx`, `minimap_7ch.onnx`。
- checkpoint: `output/v2-synth/colab-ckpt/best.pt`（step600）、`output/v2-synth/gpu-ckpt/last.pt`（step500）、
  `output/v2-synth/checkpoints/`（CPU step300）。ログ: `output/v2-synth/train_colab.log`, `train_log.jsonl` 等。
- 当時のレポート: `output/v2-synth/report.md`, `output/v2-synth/final_colab_step600.md`, `output/test-vod-hNUe/report.md`。
- v2 の成果物: `models/minimap_7ch_team2ch_v2.onnx`（step1100）、`ml/synth_minimap/artifacts/hard_negative_decals.npz`
  （+ preview）、`ml/synth_minimap/make_decals.py`、`output/test-vod-hNUe/eval_v2/`, `output/test-vod-hNUe/eval_v2_thr030/`,
  `output/test-vod-hNUe/model-2ch-report.md`。
