# v2 minimap 検出器: 実アセット合成データ + 2chチームヒートマップ

2026-12-19 の v2 小型モデル再学習の記録です。旧 `minimap_7ch*.onnx`（10スロット）は実VODで
検出ゼロだったため、**実際のVALORANTクライアント資産から合成データを作り**、出力ヘッドを
「選手スロット」ではなく **ATK/DEF の2チャンネル・チームヒートマップ** に変えて学習しました。

## 結果（実クリップ評価）

評価: 実VODミニマップクリップ2本（Lotus 30フレーム / Fracture 30フレーム）、YOLO検出を疑似正解、
許容10px、入力128px。旧モデル3本（assets / vod / legacy）は同じ入力で評価。

| モデル | loud (Lotus) P / R / F1 | prx (Fracture) P / R / F1 | team acc (loud / prx) |
|---|---|---|---|
| 旧 `minimap_7ch_assets` | ほぼ0（F1 ≤0.02） | ほぼ0 | — |
| 旧 `minimap_7ch_vod` | ほぼ0 | ほぼ0 | — |
| 旧 `minimap_7ch`（legacy） | 0.04前後 / **F1 0.0245** | ほぼ0 | — |
| **新 2ch step 200** | **0.767 / 0.732 / 0.749** | **0.849 / 0.770 / 0.807** | 0.963 / 0.984 |
| **新 2ch step 300** | 0.715 / 0.662 / 0.688 | 0.926 / 0.777 / 0.845 | 0.934 / 0.979 |
| **新 2ch step 600（現 `v1`・Colab T4）** | **0.732 / 0.671 / 0.7005**（team 1.00, n=117） | **0.901 / 0.887 / 0.8937**（team 1.00, n=207） | 1.00 / 1.00 |

- 旧モデルの `agent_heatmaps` 最大値平均は 0.155〜0.286、ピークは枠外ノイズ中心。
  新モデルは `frame_max` 平均 **0.938 / 0.961**（27/30フレームで >0.9）。
- 合成valは step200 F1 0.970、step300 F1 0.964、step600 F1 **0.9617**（64フレーム・team acc 0.983）。
  **合成→実のドメインギャップ**が残課題。
- 入力解像度を変えると step600 は loud 160px で F1 **0.7357**（P .677 / R .806）、prx は 128px の .894 が最良。
  210pxは両方とも悪化（.581 / .543）。本番は128px想定。
- 実clipの評価詳細・FP/FN監査・オーバーレイ: `output/v2-synth/metrics_real*.json`, `output/v2-synth/overlays/`,
  `output/v2-synth/audit/`, `output/v2-synth/report.md`（ローカル成果物、git管理外）。

## 何を変えたか

1. **実アセット合成** (`render_real.py`)
   - 公式 1024px マップ 13枚（`v2t/data/assets/maps/*.png`, RGBA）と
     64px ミニマップ用エージェントアイコン30枚（`.../agents_minimap/*.png`）を使用。
   - 実クリップの背景/ヘッダ帯をドナー素材として利用（ラベルは描き直し）。
   - 420×420 → 128px、マップ半透明・緑/ゲーム背景・リング・向き矢印・スモーク・スパイク・死亡X・
     ヘッダ・圧縮/ノイズをランダム化。
   - 入力は Go の `encodeRectifiedTensor7CHW` と同じ **7ch [RGB, |観測−クリーンマップfit|, mapAlpha]**。
     実フレーム側も `fit(cleanMap)` で差分を作るため、v2 rectifier の契約と揃う。
2. **2ch チームヒートマップ** (`model_real_2ch.py`, `train_real_2ch.py`)
   - `agent_heatmaps` 10ch（誰がどのスロットか）を廃止し、**`team_heatmap` [1,2,H,W]**
     （0=ATK/赤, 1=DEF/ティール）に変更。選手スロットのランダムシャッフル問題を根本から除去。
   - CenterNet 風の prior bias **−2.19**、σ **3.0**、focal loss。その他 view/ring/spike/death/smoke は補助出力。
   - 入力 `input_7ch [1,7,H,W]`（H/W 動的）、出力は ONNX 6ヘッド。
3. **評価** (`eval_real_2ch.py`): 128/160/210px、閾値sweep、チーム別閾値、FP分類、YOLO疑似GT。
4. **学習の実行履歴（CPU → ローカルCUDA → Colab T4）**
   - 当初ローカルCPUで step300 まで実施（CPU 100%の原因になったため停止、`output/v2-synth/checkpoints/last.pt`）。
   - ユーザー指示でCPU学習を停止し、ローカルRTX 3070 CUDA（ACE-StepのCUDA torch 2.7.1+cu128を借用）で
     step500 まで延長（`output/v2-synth/gpu-ckpt/last.pt`）。
   - 残りは `google-colab-cli`（`colab new --gpu T4`）で **step500→700** まで実行。
     val700で合成F1が step600 を下回ったため step700 で停止し、**step600 を最終 `v1` として採用**。
     Colabセッションは停止済み（残セッション0）。`train_real_2ch.py` は `--device auto|cuda` と
     `--resume <ckpt>` に対応済み。

## ファイル

- 学習・評価: `ml/synth_minimap/{render_real,model_real_2ch,train_real_2ch,postproc,eval_real_2ch,audit_fps,make_synth_compare}.py`
- テスト: `ml/synth_minimap/test_render_real.py`（6件: 実アセット利用・7ch/2ch契約・ONNX出力形状 128/160/210）
- モデル: `models/minimap_7ch_team2ch_v1.onnx`（**step600・Colab T4 最終**）、
  `models/minimap_7ch_team2ch_v1_step200.onnx`（loud最良スナップショット）、
  `models/minimap_7ch_team2ch_v1_step300.onnx`（CPU学習時点）
- チェックポイント・ログ: `output/v2-synth/checkpoints/`, `output/v2-synth/gpu-ckpt/`, `output/v2-synth/train_log.jsonl` ほか
- 合成 vs 実フレームの見比べ: `ml/synth_minimap/artifacts/synth_vs_real.jpg`

## 再現

実アセットは親プロジェクト `..\v2t\data\assets` にあります（既定でそこを参照。`V2T_ASSETS_DIR` で上書き可）。
`output/v2frames/{loud,prx}` と `output/yolo-det-{loud,prx}.json` が必要です。

### ローカル（RTX 3070 + CUDA torch）

```powershell
# 例: ACE-Step の CUDA torch venv を借用する場合
$py = "C:\path\to\cuda-torch-venv\Scripts\python.exe"
uv pip install --python $py onnx onnxruntime opencv-python-headless
& $py ml\synth_minimap\train_real_2ch.py `
  --resume output\v2-synth\gpu-ckpt\last.pt --steps 700 `
  --batch-size 16 --base 24 --levels 3 --workers 8 --threads 8 `
  --device cuda --val-every 100 --val-frames 64 `
  --ckpt-dir output\v2-synth\colab-ckpt `
  --out-onnx models\minimap_7ch_team2ch_v1.onnx
```

### Colab T4（`google-colab-cli`）

`colab` は `uv tool list` に `google-colab-cli` として入っています（OAuthログイン済み）。
実アセット・クリップ・checkpoint を1つのzipにまとめ、セッションへアップロードして実行します。

```powershell
colab new --gpu T4 -s v2train
colab upload -s v2train output\v2-colab-bundle\v2train_bundle.zip /content/v2train_bundle.zip
# 展開（zip内の\を/へ正規化）→ output.v2train2 を cwd にする
colab exec -s v2train --file output\colab_setup2.py
# 学習はバックグラウンド起動、ログを poll
colab exec -s v2train --file output\colab_start_train.py
colab exec -s v2train --file output\colab_tail.py
# 終了後、ONNX/metricsをダウンロード
colab download -s v2train /content/v2train2/models/minimap_7ch_team2ch_colab.onnx output\
colab download -s v2train /content/v2train2/output/eval_colab/metrics_real.json output\
colab stop -s v2train
```

（zip は `Compress-Archive` で作るとWindowsの `\` がLinuxでリテラル名になるため、
`colab_setup2.py` のように `zipfile` で `/` に正規化して展開する必要があります。）

## 既知の失敗・残課題

- **赤（ATK）の再現率が低い**: 真の赤リング色で集計すると loud 0.247 / prx 0.533（DEFは0.877/0.958）。
  赤アイコンは密集し、赤ビーム/スパイクと重なる。合成の最小間隔15.5pxに対し実clipは9.6px間隔も存在。
- **loud の systematic FP**: Cサイト(93.5,221.5)に定格Chamberの右14.5px、ティールビーム上に第2ピーク
  （最大0.89）。他に黒い円形アビリティグリフ上のFP。prxはFP16と少ない。
- 合成val選択のみで実clip性能が単調向上しない（step200→300でloud 0.749→0.688、prx 0.807→0.845）。
  実clipの一部を検証に使う、per-team閾値、NMS半径の調整が必要。
- **Go 未接続**: 現在の v2 CLI は 10ch `agent_heatmaps` 前提。2chを活かすには
  `AgentsTensor="team_heatmap"`・`ApplySigmoidToAgents=false`・per-team閾値、`Peak.Class` を
  チームとして扱う改修が必要。選手IDは既存のクラシカル顔マッチ or 将来の30クラスヘッドで付与。
  このため「公式VCT対応動画」は既存 v2t パイプラインで出力しており、v2 2chはまだ動画本番に未使用。
- 学習は1seed・合成データのみ・step600（700で停止、val700が悪化）。継続学習向きのデータ修正
  （密集/ビーム/グリフ）はレポート §7 に記載。
