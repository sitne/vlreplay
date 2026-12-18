# ONNX Minimap Model Audit & Dual-Model / v5 Retraining Specification

**Date:** 2026-12-18  
**Repo:** `github.com/sitne/vlreplay` (`feat/vod-board-pipeline`)  
**Audited Sources:**
- Google Drive Colab notebook: `vlreplay_minimap_lab.ipynb` (`1vw_xRxM9cmnXF_tvP3Rg3DLABas_EVaj`)
- Local model artifacts & metrics: `%APPDATA%\vlreplay\models\` (`v1_backup`, `v2`, `v3`, `v32`, `v34`, `v4`)
- Real VOD benchmark & sweep logs: `%APPDATA%\vlreplay\logs\` (`2026-12-09` through `2026-12-17`), `C:\Temp\vlreplay_bench\`, `C:\Temp\vlreplay_sweep\`
- Inference & utility pipeline: `internal/minimap/onnx.go`, `internal/vodanalyze/minimap_util.go`

---

## 1. Model History & Exact Version Comparison (v1 → v4)

All six model checkpoints share the same **YOLO11s** (`640×640` FP32 ONNX, `~37.97–38.02 MB`, `images → output0`) architecture trained on synthetic minimap composites. Across versions, the class taxonomy expanded from 31 to 57 classes and then reverted to 31 classes in v4.

### 1.1 Artifact, Class Taxonomy & Synthetic Metric Comparison

| Version | ONNX File (Size, Timestamp) | Classes | Schema Format | Utility / Extra Classes | Synthetic Precision | Synthetic Recall | Synthetic mAP50 | Synthetic mAP50-95 |
| :--- | :--- | :---: | :--- | :--- | :---: | :---: | :---: | :---: |
| **v1** | `v1_backup/valorant-minimap.onnx` (`37,975,064 B`, 2026-12-10 03:39) | **31** | Object array (`id, displayName, developerName, slug, path`) | None (30 agents + `Spike`) | N/A | N/A | N/A | N/A |
| **v2** | `valorant-minimap-v2.onnx` (`37,989,096 B`, 2026-12-16 14:44) | **40** | Object array (`id, displayName, developerName, slug, iconPath`) | +9 coarse classes: `death_x`, `smoke_atk`, `smoke_def`, `wall_line`, `deployable_turret`, `deployable_gadget`, `zone_scan`, `summon_drone`, `spike_planted` | **0.9873** | **0.9107** | **0.9533** | **0.8839** |
| **v3** | `valorant-minimap-v3.onnx` (`38,014,368 B`, 2026-12-16 15:52) | **56** | Flat string array | Dropped v2's 9 coarse classes; added +9 `possessable_*` + 16 `icon_*` fine-grained ability classes | 0.9848 | 0.8705 | 0.9232 | 0.8672 |
| **v3.2** | `valorant-minimap-v32.onnx` (`38,015,944 B`, 2026-12-16 17:45) | **57** | Flat string array | Same 56 as v3 + `player_dot_numbered` (ID 56) | 0.9729 | 0.8537 | 0.9126 | 0.8440 |
| **v3.4** | `valorant-minimap-v34.onnx` (`38,015,944 B`, 2026-12-17 09:13) | **57** | Flat string array | Identical 57 classes to v3.2 | N/A | N/A | N/A | N/A |
| **v4** *(active)* | `valorant-minimap-v4.onnx` / `valorant-minimap.onnx` (`37,974,973 B`, 2026-12-17 10:09) | **31** | Object array (`id, displayName, slug`) | None (reverted to 30 agents + `Spike`) | N/A | N/A | N/A | N/A |

**Notes on v2 per-class synthetic mAP50 (`metrics_v2.json`):**
- **30 Agent classes (IDs 0–29):** Range from `0.9294` (Cypher, ID 5) to `0.9693` (Omen, ID 17); mean `~0.948`.
- **Spike (ID 30):** `0.9443`; **Spike Planted (ID 39):** `1.0000`.
- **Coarse utilities (IDs 31–38):** `Death X` `0.9467`, `Smoke (ATK)` `0.9880`, `Smoke (DEF)` `0.9900`, `Wall / Curtain` `0.9834`, `Deployable Turret` `0.9587`, `Deployable Gadget` `0.9294`, `Zone / Scan Pulse` `0.9901`, `Summon / Drone` `0.9668`.

### 1.2 Real Broadcast VOD Benchmark Progression (`vlreplay_bench` & `vlreplay_sweep`)

Controlled 90-second VOD slices at `2 fps` (Abyss: Fnatic vs. LOUD, Red Bull Home Ground 2026 SF, `3569–3659s`, 180 frames; Lotus: Sentinels vs. G2, `29055–29145s`, 168–180 frames):

| Run / Model | Map & Stream | `alignScore` | `detectMisses` | `detectMissRate` | `[detect]` Time | Roster / Duplicate Warnings |
| :--- | :--- | :---: | :---: | :---: | :---: | :--- |
| `abyss_v1` | Abyss 720p @ 488 kb/s | 0.6712 | 20 / 180 | 0.1111 | 23.1s | Duplicate DEF: `Harbor (2)` |
| `abyss_v2` | Abyss 720p @ 488 kb/s | 0.6712 | 28 / 180 | 0.1556 | 23.5s | Duplicate DEF: `Harbor (2)`, `Sova (2)` |
| `abyss_v34` | Abyss 720p @ 488 kb/s | 0.6712 | 40 / 180 | **0.2222** | 21.0s | Duplicate DEF: `Astra (2)` |
| `abyss_v4` | Abyss 720p @ 488 kb/s | 0.6712 | 30 / 180 | 0.1667 | 20.3s | **None** |
| `abyss_c18_ug` (v4) | Abyss 720p @ 488 kb/s | 0.6712 | 28 / 180 | 0.1556 | 44.1s | **None** |
| `abyss_1080_c18_ug` (v4) | Abyss 1080p @ 2151 kb/s | **0.7631** | 29 / 180 | 0.1611 | 45.6s | **None** |
| `lotus_v1` | Lotus 720p @ 324 kb/s | 0.5625 | 0 / 168 | 0.0000 | 37.9s | None |
| `lotus_v2` | Lotus 720p @ 324 kb/s | 0.5625 | 2 / 168 | 0.0119 | 21.0s | None |
| `lotus_v34` | Lotus 720p @ 324 kb/s | 0.5625 | 29 / 168 | **0.1726** | 23.6s | None |
| `lotus_v4` | Lotus 720p @ 324 kb/s | 0.5625 | 1 / 168 | 0.0060 | 20.7s | None |
| `lotus_1080_c18_ug` (v4) | Lotus 1080p @ 511 kb/s | **0.6507** | **0 / 168** | **0.0000** | 24.7s | None |
| `lotus_1080_c25` (v4) | Lotus 1080p @ 511 kb/s | **0.6507** | **0 / 168** | **0.0000** | 24.4s | None |

### 1.3 Why v4 Dropped All Utility Classes

1. **Backbone capacity dilution and recall collapse:** Keeping a fixed `YOLO11s` backbone (~38 MB) while expanding from 31 → 40 → 56 → 57 classes monotonically hurt synthetic recall (`0.9107 → 0.8705 → 0.8537`) and `mAP50-95` (`0.8839 → 0.8672 → 0.8440`). On real broadcast VODs, the regression was severe: `v3.4` doubled the Abyss miss rate (`0.1111 → 0.2222`) and spiked Lotus misses from `0.0000` (v1) / `0.0119` (v2) to `0.1726` (29/168 frames).
2. **Class-head competition corrupted player identities:** In `v2` and `v3.4`, small utility icons and `player_dot_numbered` competed with agent portraits in YOLO's per-anchor argmax, causing duplicate-agent roster assignments on Abyss (`Harbor (2)`, `Sova (2)` in v2; `Astra (2)` in v3.4). Reverting to 31 focused classes in v4 eliminated all duplicate-agent warnings immediately.
3. **Runtime already discarded ONNX utility outputs:** Commit `8aa770e` added `isNonPlayerAbilitySlug()` in `internal/minimap/onnx.go` (lines 227–238, 522–524), explicitly dropping all `possessable_*`, `icon_*`, `smoke_*`, `deployable_*`, `death_x`, `wall_line`, `zone_scan`, and `summon_drone` predictions inside `decodeYOLOOutput()` so they would not pollute the 10-slot player tracker. Meanwhile, `internal/vodanalyze/minimap_util.go` already extracted smokes via pixel-level temporal luma/tint clustering (`minimapUtilCollector`). Training v4 on utility classes that the Go runtime ignored only wasted model capacity.

---

## 2. Root Causes of the Synthetic-to-Broadcast Domain Gap

Cross-referencing `vlreplay_minimap_lab.ipynb` (Cells 3, 5, 7, 9, 11, 13) with the real VOD logs and `internal/minimap/onnx.go` reveals six concrete failure mechanisms behind the gap between `~0.95` synthetic mAP50 and real broadcast performance (which currently requires lowering `onnxDefaultConf` to `0.18` with `onnxUniverseBoost=1.15` and `onnxScoreFloor=0.05`):

1. **Flat synthetic backgrounds vs. live 3D game bleed-through & tournament chrome:**
   - Cell 7 renders maps over a uniform dark-slate fill `(bg_val, bg_val+4, bg_val+10)` (`bg_val ∈ [14, 34]`).
   - Real VCT / Red Bull Home Ground minimaps are semi-transparent over live 3D POV gameplay (flashbangs, muzzle flashes, skyboxes, smokes, rapid camera pans) and sit adjacent to tournament overlays, map callout labels, and spectator banners.
   - During non-gameplay broadcast cuts (replays, tactical timeouts, caster desks), the detector has zero training exposure to negative frames. On Abyss, `ocrFailures=34` consecutive unreadable HUD frames directly coincide with `detectMisses=28–30`.
2. **Severe broadcast compression, 4:2:0 chroma subsampling, and tiny 720p icon footprints:**
   - Cell 7 simulates degradation by resizing `640×640` down to `360–520 px` (`0.56×–0.81×`) and saving JPEG `quality ∈ [68, 92]`.
   - Real VOD logs show `1280×720 @ 324 kb/s` (Lotus) and `1280×720 @ 488 kb/s` (Abyss) H.264 `yuv420p` streams, where the minimap ROI is only `~280×280 px` and agent icons shrink to `~14–18 px` wide. Even at `1920×1080`, Lotus ran at `511 kb/s` (60 fps). Heavy `4:2:0` chroma subsampling smears the 2-pixel red/teal team rings into neighboring portrait pixels—explaining why switching from 720p to 1080p immediately improved `alignScore` by `+0.088` on Lotus (`0.5625 → 0.6507`) and `+0.092` on Abyss (`0.6712 → 0.7631`).
3. **PIL asset rendering vs. Riot observer shader fidelity:**
   - Cell 7 pastes raw `valorant-api.com` `displayIcon` portraits into PIL circles (`diam ∈ [24, 34]`), draws plain `ImageDraw.text` digits (`1–0`), flat white `pieslice` cones `(255,255,255,42)`, and a hand-drawn yellow diamond polygon for the Spike.
   - Real observer HUDs use custom directional vision wedges with radial alpha falloff, spectator double-glow rings, ult-ready/firing indicators, custom tournament color palettes, and occasional `player_dot_numbered` mode.
4. **Unrealistic utility distractors & missing real ability iconography:**
   - Cell 7 only draws `0–4` simple solid-color translucent ellipses as smoke distractors. It omits real VALORANT minimap ability icons (Cypher trips/cams, Killjoy turret cones, Sova recon pulses, Viper/Harbor walls, Astra stars, multi-smoke overlaps). Cell 12–13 explicitly acknowledged this gap by adding frame-differencing (`ability_diff_samples`) to harvest real broadcast utility patches.
5. **Small synthetic dataset & short schedule with zero real frames:**
   - Cell 7–9 generates only `2,000 train / 300 val` purely synthetic images and trains `yolo11s.pt` for `30 epochs`. Without real broadcast frames or hard negatives, the model overfits to clean PIL circle edges and synthetic Spike geometry.
6. **Operational bottleneck observed in logs (software decode + CPU/ORT latency):**
   - Every recent log hits `Failed to create Direct3D device (-1313558101)` and falls back to software decode (`[extract] done 67–72s` for 180 frames), while `[detect]` takes `20.3–46.6s` for 180 frames (`~113–259 ms/frame`). Any dual-model design must therefore share preprocessing and avoid running two full-rate sessions unconditionally.

---

## 3. Immediate Dual-Model Strategy (Zero Retraining Required)

Without waiting for v5 retraining, `vlreplay` can restore full utility telemetry immediately while preserving v4's clean player tracking by pairing the existing ONNX checkpoints already present in `%APPDATA%\vlreplay\models\`.

### 3.1 Model Pairing & Role Split

| Role | Checkpoint | Active Classes Used | Ignored Classes | Primary Purpose |
| :--- | :--- | :--- | :--- | :--- |
| **Primary (Always-On)** | `valorant-minimap-v4.onnx` (`classes_v4.json`, 31 cls) | `0–29` (30 agents), `30` (`spike`) | None | 10-slot player tracking, roster-gated agent ID, base Spike position (`conf=0.18`, `onnxUniverseBoost=1.15`). |
| **Secondary Default (Macro Utility)** | `valorant-minimap-v2.onnx` (`classes_v2.json`, 40 cls) | `31–39`: `death_x`, `smoke_atk`, `smoke_def`, `wall_line`, `deployable_turret`, `deployable_gadget`, `zone_scan`, `summon_drone`, `spike_planted` | `0–30` (all agents + base spike) | High-precision macro utilities (`mAP50: 0.929–1.000` synthetic): validates/augments `minimapUtilCollector` smokes, adds walls/zones/turrets/gadgets/drones, `death_x` death corroboration, and `spike_planted` confirmation. |
| **Secondary Optional (Fine-Grained Icons)** | `valorant-minimap-v34.onnx` (`classes_v34.json`, 57 cls) | `31–55` (9 `possessable_*` + 16 `icon_*`), optionally `56` (`player_dot_numbered`) | `0–30` | Opt-in fine-grained agent utility telemetry (Sova drone/recon, Fade prowler/haunt, Cypher trip/cam/cage, KJ turret/alarmbot, Astra star, Yoru TP, Gekko wingman/thrash, etc.) when detailed sentinel/initiator icon breakdown is desired. |

**Why `v2` is the recommended default secondary over `v34`:**
- `v2` is the **only** existing checkpoint that detects **smokes (`smoke_atk`, `smoke_def`), walls (`wall_line`), scan zones (`zone_scan`), `death_x`, and `spike_planted`**—the highest-value tactical layers on a 2D coaching board.
- `v2` has higher synthetic mAP50 (`0.9533` vs. `v3.2`'s `0.9126`) and far cleaner broadcast stability (`lotus_v2` `0.0119` vs. `lotus_v34` `0.1726`).
- `v34` should be exposed as an optional fine-grained mode (or 3rd sparse pass) because it contains **zero** smoke/wall classes and requires strict roster gating to avoid false positives.

### 3.2 Shared Preprocessing & Latency-Bounded Execution Schedule

Because `valorant-minimap-v4.onnx` and `valorant-minimap-v2.onnx`/`v34.onnx` share the exact `[1, 3, 640, 640]` letterbox input format (`onnxInputSize = 640`, `onnxPadGray = 114/255`):

1. **Single Letterbox Pass:** Call `preprocessYOLO640(frame, roi)` **once per frame** and pass the exact same `[]float32` tensor buffer to both `onnxRunner` sessions.
2. **Cadence Decoupling (50–75% cost reduction):**
   - Run **Primary (`v4`)** on every extracted frame (e.g. `2 fps`).
   - Run **Secondary (`v2` or `v34`)** on a **strided cadence** (default `utilStride = 2`, i.e. `1 Hz` at `2 fps`, or adaptive: trigger immediately when inter-frame ROI luma delta outside `v4` player boxes exceeds threshold, otherwise every `2nd` frame). Persistent utilities (smokes 14–20s, walls 10–30s, turrets/trips, planted spike) are captured cleanly at `1 Hz`, keeping added inference time to **~10–12s per 90s clip** instead of doubling `[detect]`.
3. **Optional Parallel ORT Execution:** When CPU cores permit (e.g., i7-12700KF with 12C/20T), run Primary and Secondary sessions concurrently on the same `input` slice via a bounded worker goroutine (reducing wall-clock latency overhead to near zero on strided frames).

### 3.3 Cross-Model Fusion, Spatial Suppression & Roster Gating

To guarantee that secondary detections never degrade player tracking or flood the replay with phantom utilities:

1. **Hard Class Partitioning:**
   - Primary (`v4`) exclusively owns `Candidate` player outputs and base `LastSpike()`.
   - Secondary (`v2`/`v34`) decodes **only** `isNonPlayerAbilitySlug(cls.Slug)` (plus `spike_planted` in `v2`); classes `0–29` are skipped before NMS.
2. **Player-Box Spatial Suppression:**
   - Suppress any small secondary utility detection (`icon_*`, `possessable_*`, `deployable_*`, `summon_drone`, `death_x`) whose center lies within `0.75 × playerIconRadius` of an accepted `v4` player box.
   - **Exception:** Macro area classes (`smoke_atk`, `smoke_def`, `wall_line`, `zone_scan`) with box area `> 3×` player icon area are **not** suppressed when overlapping players (players frequently stand inside smokes/zones).
3. **Roster-Gated Utility Filtering (Critical for `v34`, Helpful for `v2`):**
   - Maintain a static slug-to-owner map for `v34` (`possessable_sova_drone` → `sova`, `icon_cypher_*` → `cypher`, `icon_kj_*` → `killjoy`, `icon_astra_star` → `astra`, `icon_fade_*` → `fade`, `icon_gekko_*` → `gekko`, `icon_skye_*` → `skye`, `icon_kayo_*` → `kayo`, `icon_omen_paranoia` → `omen`, `icon_reyna_leer` → `reyna`, `icon_iso_undercut` → `iso`, `icon_raze_boombot` → `raze`, `icon_tejo_drone` → `tejo`, `icon_yoru_tp` → `yoru`, `icon_hush_flash` → `hush`).
   - Discard any secondary detection whose owning agent is absent from `d.universe` (`AttackAgents ∪ DefenseAgents`).
   - For `v2`, gate `deployable_turret` on `killjoy` in roster, and map `smoke_atk`/`smoke_def` team ownership against controller agents on each side.
4. **Temporal Persistence & `minimapUtilCollector` Fusion:**
   - **Smokes (`v2` `smoke_atk`/`smoke_def`):** Feed into `internal/vodanalyze/minimap_util.go` as high-confidence `utilSmokeObs` observations (weighted alongside pixel-diff clusters) using existing `utilSmokeClusterRadiusCm = 440.0` and `replay.SmokeDurationRangeMs()` bounds—eliminating single-frame false positives while recovering smokes missed by static background differencing.
   - **Deployables / Walls / Zones / Icons:** Require `≥ 2` consecutive secondary hits (or `≥ 1.0s` persistence for walls/turrets/traps; `≥ 1` high-conf hit `≥ 0.40` for transient flashes/recon) before emitting `replay.Ability` / `replay.GroundVolume` events.
   - **`death_x` & `spike_planted` (`v2`):** Use `death_x` as a corroborating signal for player death timestamps during HUD OCR outages, and `spike_planted` (`conf ≥ 0.35`, `≥ 2` frames) to confirm plant state alongside `v4`'s `spike`.
5. **Proposed Go Integration Surface (for follow-up implementation lane):**
   - Env / config: `VLREPLAY_MINIMAP_UTIL_ONNX` (default auto-discovery: `%APPDATA%\vlreplay\models\valorant-minimap-v2.onnx` + `classes_v2.json`; `none` to disable) and `VLREPLAY_MINIMAP_UTIL_STRIDE` (default `2`).
   - API in `internal/minimap/onnx.go`: Add `UtilityDetection` struct (`Slug`, `ClassID`, `Conf`, `PX`, `PY`, `W`, `H`, `Team`) and a `DualONNXDetector` (or optional secondary `utilSession onnxRunner` + `utilClasses []onnxClass` inside `ONNXDetector`) exposing `LastUtilities() []UtilityDetection` so the `minimap.Detector` interface stays backwards-compatible.

---

## 4. Concrete Hard-Negative Retraining Specification for v5

To close the synthetic-to-broadcast domain gap permanently without reintroducing v3.x's class-head dilution, v5 should be trained with **real VOD frames, explicit hard negatives, and broadcast-accurate degradation**.

### 4.1 Model Architecture & Taxonomy Decision

**Recommended: Decoupled v5 Pair** (avoids repeating the v3.x 57-class recall collapse on a 38 MB backbone):
- **`valorant-minimap-v5-players.onnx` (`YOLO11s` + P2 stride-4 head or `YOLO11m`):** **32 classes** — 30 playable agents (`0–29`) + `spike` (`30`) + `player_dot_numbered` (`31`, for observer dot-mode broadcasts). Adding a P2 (`/4`) detection head specifically targets `14–18 px` icons in 720p minimap crops.
- **`valorant-minimap-v5-util.onnx` (`YOLO11s`):** **26–28 curated classes** — combines v2's high-value macro geometry (`smoke_atk`, `smoke_def`, `wall_line`, `zone_scan`, `death_x`, `spike_planted`) with the top high-signal real-minimap ability icons/possessables verified via Cell 13's `ability_diff_samples` catalog (dropping indistinguishable micro-icons).
- *(Alternative single-model option: If a single ONNX file is strictly required, upgrade backbone to `YOLO11m` at `imgsz=640` or `768` and cap total classes at `≤ 45`, with class-balanced focal weighting so player classes retain `≥ 65%` of total box loss gradient.)*

### 4.2 Dataset Composition (Target: 12,000–15,000 Train / 1,000 Val)

| Split / Tier | Share | Count | Source & Labeling Method |
| :--- | :---: | :---: | :--- |
| **Tier A: Real Broadcast Gameplay (Semi-Supervised + Gold)** | 25–30% | `3,500–4,000` train | Harvested across **≥ 8 distinct tournament broadcasts** (VCT Americas/EMEA/Pacific/CN, Masters, Champions, Red Bull Home Ground) and **all active competitive maps** (including Abyss, Lotus, Sunset, Ascent, Bind, Haven, Split, Pearl, Fracture, latest pool) at both **1080p and 720p**. Auto-pseudo-labeled using `v4` + VLR roster + 10-slot tracker consensus (keep only frames where all alive players match roster with high temporal consistency), plus manual correction of crowded executes and Spike states. |
| **Tier B: Hard-Negative Broadcast Frames (Empty & Distractor)** | 15–20% | `2,000–2,500` train | **(1) Zero-box negative frames (`~1,200`):** Observer replays, tactical timeouts, caster desks, stinger transitions, map-ban screens, post-round scoreboards, and HUD-outage spans (directly fixing Abyss's 34-frame HUD outage false-positive/miss burst). **(2) Hard-distractor gameplay frames (`~1,000`):** Multi-smoke/Viper-wall site executes, 4–6 overlapping icons, out-of-map minimap borders, and oversampled confuser pairs observed in logs (`Harbor`, `Sova`, `Astra`, `Cypher`). |
| **Tier C: Broadcast-Degraded Synthetic (Upgraded Lab Pipeline)** | 50–55% | `6,500–8,500` train | Upgraded version of `vlreplay_minimap_lab.ipynb` Cell 7 with live-frame bleed-through, H.264/YUV420p degradation, and real cut-and-paste ability patches (spec in §4.3). |
| **Gold Real Broadcast Val Set (Strict Holdout)** | 100% real | `600–800` val | **Zero synthetic images in primary validation.** Human-verified frames from **2 unseen tournament VODs** (one 1080p, one 720p, including Abyss & Lotus) + 100 non-gameplay negative frames. All checkpoint selection (`best.pt`) and release gates evaluate on this real val set. |

### 4.3 Upgrading the Synthetic Generator (`vlreplay_minimap_lab.ipynb` Cell 7 → v5)

Replace the current flat-slate PIL generator with four targeted domain-randomization upgrades:

1. **Live 3D Gameplay Background Bleed-Through:**
   - Maintain a pool of ~500 cropped `640×640` live 3D POV gameplay frames (bright skyboxes, flashes, dark corners, firefights) and composite the minimap PNG over them at `alpha ∈ [0.55, 0.88]` instead of flat `(14..34)` slate.
   - Randomly overlay tournament HUD chrome/banners along ROI edges (`10–15%` probability) and vary minimap zoom (`scale ∈ [0.75, 1.10]`), crop offset (`±28 px`), and arbitrary rotation (`0°, 90°, 180°, 270°` + `±2°` jitter).
2. **True Broadcast Video Degradation (H.264 + YUV420p Chroma Subsampling):**
   - Replace `down ∈ [360, 520]` + `JPEG 68–92` with realistic broadcast encoding:
     - Downscale to `240–440 px` (covering both 720p `~280 px` and 1080p `~430 px` minimap ROIs) using randomized `AREA / BILINEAR / BICUBIC`, then upscale to `640×640`.
     - Apply **YUV420p chroma subsampling** (`cv2.cvtColor(..., COLOR_BGR2YUV_I420)` → back to BGR) to reproduce the exact red/teal ring color bleed seen in YouTube/Twitch streams.
     - Apply H.264-like block/ringing degradation: `50%` fast `cv2` JPEG `quality ∈ [35, 78]` + unsharp-mask ringing; `20%` actual `ffmpeg -c:v libx264 -crf [26..36] -pix_fmt yuv420p` batch pass on synthetic clips.
3. **Riot Observer Shader & Icon Fidelity:**
   - Render radial-gradient directional vision cones (not flat uniform alpha), spectator double-ring glow, ult-ready ring pulse, anti-aliased TrueType observer digits (`1–0`), realistic icon diameters (`16–36 px` at 640 canvas), and `15%` tournament colorblind/custom team palettes.
   - Include `player_dot_numbered` mode (`10%` of synthetic frames) and realistic Spike states (carried glow, dropped icon, planted pulsing red ring).
4. **Real Cut-and-Paste Utility Augmentation:**
   - Feed verified real ability crops harvested by Cell 13 (`ability_diff_samples`) into synthetic scenes via Poisson/alpha blending (`copy_paste`), ensuring both `v5-players` (as realistic distractors) and `v5-util` (as positive targets) see authentic in-game ability pixels.

### 4.4 Training Hyperparameters & ONNX Export

- **Runtime:** Google Colab Pro L4 (24 GB, `batch=32`) or A100 (40/80 GB, `batch=64`).
- **Schedule:** `epochs=90`, `patience=15`, `cos_lr=True`, `optimizer="AdamW"`, `lr0=1e-3`, `lrf=0.01`, `warmup_epochs=3`, `close_mosaic=15`, `imgsz=640`, `amp=True`.
- **Augmentations (CRITICAL fixes for minimap geometry):**
  - **`fliplr=0.0`, `flipud=0.0`** — Disable horizontal/vertical flips! Agent portraits are asymmetric and numbered badges (`1–0`) become mirrored gibberish if flipped. Rely on explicit 90° map rotations in data generation instead.
  - `hsv_h=0.015`, `hsv_s=0.35`, `hsv_v=0.35`, `scale=0.30`, `translate=0.10`, `mosaic=0.75` (closed final 15 epochs), `mixup=0.05`.
- **Iterative Hard-Negative Mining Loop (Round 2 Fine-Tune):**
  1. Train v5 Round 1 (`90 epochs`) on Tier A + Tier B + Tier C.
  2. Run inference on 500 unlabeled frames from 3 held-out VODs; mine every frame with `conf ≥ 0.15` false positives on non-gameplay cuts, out-of-map borders, or duplicate-agent confusions.
  3. Add mined hard negatives back to Tier B and fine-tune for `20 epochs` at `lr0=2e-4` (`freeze=0`).
- **ONNX Export:**
  - `model.export(format="onnx", imgsz=640, opset=17, simplify=True, dynamic=False)` producing static `[1, 3, 640, 640]` (`images` → `output0`) compatible with `internal/minimap/onnx.go` without code changes.
  - Persist `metrics_v5_real.json` (real Gold Val metrics, per-class AP50, and empty-frame FPR) alongside `classes_v5.json` in `%APPDATA%\vlreplay\models\`.

### 4.5 Release Acceptance Gates (v5 Must Beat v4 on Real Broadcasts)

| Metric | Benchmark | Current v4 Baseline | v5 Release Gate |
| :--- | :--- | :---: | :---: |
| **Real Gold Val mAP50 (Players)** | 600–800 real broadcast frames | Unmeasured (synthetic only) | **≥ 0.90** |
| **Real Gold Val mAP50 (Spike)** | 600–800 real broadcast frames | Unmeasured | **≥ 0.85** |
| **Empty-Frame False Positive Rate** | 100 transition/timeout/desk frames (`conf=0.18`) | Unmeasured | **< 1.0%** |
| **Lotus 1080p `detectMissRate`** | `lotus_1080` 90s clip | `0.0000` (`align=0.6507`) | **≤ 0.0050** (`align ≥ 0.68`) |
| **Abyss 1080p `detectMissRate`** | `abyss_1080` 90s clip (gameplay frames excl. HUD outage) | `0.1611` total (`align=0.7631`) | **≤ 0.0500** gameplay (`align ≥ 0.78`) |
| **Duplicate-Agent Roster Warnings** | Abyss + Lotus + Sunset 90s benchmarks | `0` | **0** |
| **Single-Frame Inference Time (CPU ORT)** | 180 frames @ 640×640 | `~113–137 ms/frame` | **≤ 150 ms/frame** (`v5-players`) |
