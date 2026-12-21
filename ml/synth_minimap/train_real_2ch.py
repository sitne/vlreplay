#!/usr/bin/env python3
"""Train the v2 2-channel team-heatmap minimap detector on real-asset synthetic data.

Pipeline
--------
* ``render_real.RealAssetMinimapRenderer`` renders 420x420 VCT-like minimap crops from
  the real VALORANT map/agent assets on real clip-frame background donors.
* The 7ch input is the Go-rectify contract ``[RGB, |obs - fit(clean_map)|, map_alpha]``
  resized to ``--size`` (default 128x128, same as the old v2 models).
* Targets: 2-channel team heatmap (ATK/DEF, sigma 3.0), ring 3-class, view cos/sin/conf,
  and Spike / death-X / smoke centre maps.
* Focal loss (CenterNet style) with head bias init -2.19.
* NO per-agent-slot assignment / shuffle: the heatmap is just team x position.
* v2 (2026-12-21): the renderer adds hard-negative non-agent glyphs (procedural
  teal camera/trap badges, red orbs, agent-like coloured badges + 4 real
  loud/prx decals; ``--hard-negative-prob``) and balanced spectated teams;
  optional hard-positive crowding (``--crowd-prob``) packs agents to 9.5..12 px.
  Validation sweeps 0.10..0.60 and selects the best-F1 checkpoint, saving
  ``step{N}.pt`` snapshots.  ``--out-onnx`` exports ``best.pt``; use
  ``--export-only --export-ckpt <ckpt>`` to export a specific step.

Usage (from repo root)::

    ml/synth_minimap/.venv-train/Scripts/python.exe ml/synth_minimap/train_real_2ch.py \
        --steps 1500 --batch-size 10 --base 24 --workers 8 \
        --out-onnx models/minimap_7ch_team2ch_v1.onnx \
        --time-budget-min 24

``--device auto`` (default) uses CUDA when torch.cuda.is_available(), so the same
command runs unchanged on a Colab T4 / local CUDA torch install; on the CPU-only
`.venv-train` it stays on CPU.

Run ``--dry-run`` for a 2-step smoke test (no ONNX export unless ``--out-onnx`` given).
"""

from __future__ import annotations

import argparse
import json
import math
import multiprocessing as mp
import sys
import time
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import numpy as np

import render_real as rr
from postproc import match_peaks, peaks_from_team_heatmap, prf, summarize_scores

IGNORE_INDEX = -100

# ---- worker state -----------------------------------------------------------
_W: dict[str, Any] = {}


def _init_worker(
    assets_dir: str | None,
    frames_dir: str | None,
    donors_cache: str | None,
    size: int,
    maps: list[str] | None,
    crowd_prob: float = 0.0,
    hard_negative_prob: float = 0.92,
) -> None:
    import torch

    torch.set_num_threads(1)
    weights = {m: 1.0 for m in maps} if maps else None
    _W["renderer"] = rr.RealAssetMinimapRenderer(
        assets_dir,
        frames_dir,
        real_only_maps=maps,
        map_weights=weights,
        donors_cache=donors_cache,
        hard_negative_prob=float(hard_negative_prob),
        crowd_prob=float(crowd_prob),
    )
    _W["size"] = int(size)


def _render_batch(seeds: list[int]) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    """Render a batch of synthetic frames + dense targets in a worker process."""
    R: rr.RealAssetMinimapRenderer = _W["renderer"]
    size = _W["size"]
    xs, hms, rings, views, objs = [], [], [], [], []
    for seed in seeds:
        out = R.render(int(seed))
        seven = rr.rectify_7ch(out["rgb"], out["clean_rgb"], out["map_alpha"], size)
        t = rr.build_targets_2ch(out["label"], size)
        xs.append(seven.astype(np.float16))
        hms.append(t["team_heatmap"].astype(np.float16))
        rings.append(t["ring_target"].astype(np.int16))
        views.append(t["view_target"].astype(np.float16))
        objs.append(np.stack([t["spike_map"][0], t["deathx_map"][0], t["smoke_map"][0]], axis=0).astype(np.float16))
    return (
        np.stack(xs, axis=0),
        np.stack(hms, axis=0),
        np.stack(rings, axis=0),
        np.stack(views, axis=0),
        np.stack(objs, axis=0),
    )


# ---- losses -----------------------------------------------------------------


def focal_heatmap_loss(pred: Any, target: Any) -> Any:
    """CenterNet-style penalty-reduced focal loss (alpha=2, beta=4), normalised by #centres.

    ``pred`` is sigmoid probability in (0,1); ``target`` is a max-blended Gaussian
    with exact 1.0 at each centre pixel.
    """
    import torch

    eps = 1e-6
    p = pred.clamp(eps, 1.0 - eps)
    pos = (target >= 0.999).to(p.dtype)
    neg = (1.0 - target).pow(4)
    pos_loss = -((1.0 - p).pow(2) * torch.log(p)) * pos
    neg_loss = -(p.pow(2) * torch.log(1.0 - p)) * neg * (1.0 - pos)
    num_pos = pos.sum().clamp(min=1.0)
    return (pos_loss.sum() + neg_loss.sum()) / num_pos


def compute_losses(preds: tuple[Any, ...], batch: tuple[Any, ...], weights: dict[str, float]) -> tuple[Any, dict[str, Any]]:
    import torch
    import torch.nn.functional as F

    p_team, p_view, p_ring, p_spike, p_death, p_smoke = preds
    t_hm, t_ring, t_view, t_obj = batch
    hm = focal_heatmap_loss(p_team, t_hm)
    spike = focal_heatmap_loss(p_spike, t_obj[:, 0:1])
    death = focal_heatmap_loss(p_death, t_obj[:, 1:2])
    smoke = focal_heatmap_loss(p_smoke, t_obj[:, 2:3])
    ring = F.cross_entropy(p_ring, t_ring.long(), ignore_index=IGNORE_INDEX) if bool((t_ring != IGNORE_INDEX).any()) else p_ring.sum() * 0.0
    mask = (t_view[:, 2:3] > 0.5).to(p_view.dtype)
    ncent = mask.sum().clamp(min=1.0)
    vec = (F.smooth_l1_loss(p_view, t_view, reduction="none") * mask).sum() / (ncent * 3.0)
    terms = {"hm": hm, "spike": spike, "death": death, "smoke": smoke, "ring": ring, "view": vec}
    total = (
        terms["hm"]
        + weights["spike"] * terms["spike"]
        + weights["death"] * terms["death"]
        + weights["smoke"] * terms["smoke"]
        + weights["ring"] * terms["ring"]
        + weights["view"] * terms["view"]
    )
    return total, terms


# ---- validation on synthetic labels ----------------------------------------


def _gt_from_targets(hm: np.ndarray, frame_size: int = 420) -> list[dict[str, Any]]:
    """Derive exact centres/team from the target heatmap (peak == 1.0 pixels)."""
    _, h, w = hm.shape
    gts: list[dict[str, Any]] = []
    for c in range(hm.shape[0]):
        ys, xs = np.nonzero(hm[c] >= 0.999)
        for x, y in zip(xs, ys):
            gts.append({"x": (float(x) + 0.5) * frame_size / w, "y": (float(y) + 0.5) * frame_size / h, "team": c})
    return gts


def validate(model: Any, val: tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray, np.ndarray], weights: dict[str, float], thresholds: tuple[float, ...] = (0.10, 0.15, 0.20, 0.25, 0.30, 0.35, 0.40, 0.50, 0.60), device: Any = None) -> dict[str, Any]:
    import torch

    dev = device if device is not None else next(model.parameters()).device
    vx, vhm, vring, vview, vobj = val
    model.eval()
    with torch.no_grad():
        preds = model(torch.from_numpy(vx.astype(np.float32)).to(dev))
        total, terms = compute_losses(preds, (torch.from_numpy(vhm.astype(np.float32)).to(dev), torch.from_numpy(vring.astype(np.int64)).to(dev), torch.from_numpy(vview.astype(np.float32)).to(dev), torch.from_numpy(vobj.astype(np.float32)).to(dev)), weights)
    team_prob = preds[0].detach().cpu().numpy()
    res: dict[str, Any] = {"loss": round(float(total.item()), 5), "terms": {k: round(float(v.item()), 5) for k, v in terms.items()}}
    per_frame_max = [float(team_prob[i].max()) for i in range(team_prob.shape[0])]
    res["frame_max"] = summarize_scores(per_frame_max)
    for thr in thresholds:
        tp = fp = fn = team_ok = team_n = 0
        for i in range(team_prob.shape[0]):
            gts = _gt_from_targets(vhm[i])
            preds_i = peaks_from_team_heatmap(team_prob[i], threshold=thr)
            m = match_peaks(preds_i, gts, tol=10.0)
            tp += len(m["matches"])
            fp += len(m["fps"])
            fn += len(m["fns"])
            for mm in m["matches"]:
                if mm["pred"]["team"] in (0, 1):
                    team_n += 1
                    team_ok += int(mm["pred"]["team"] == mm["gt"]["team"])
        d = prf(tp, fp, fn)
        d["team_acc"] = round(team_ok / team_n, 4) if team_n else None
        res[f"thr_{thr:.2f}"] = d
    # Threshold-free-ish model selection: the operating point drifts when hard
    # negatives change the score calibration, so select by the best F1 over the
    # threshold sweep (ties broken by F1 at the default 0.30 operating point).
    cand = [(float(res[f"thr_{thr:.2f}"]["f1"]), float(thr)) for thr in thresholds if f"thr_{thr:.2f}" in res]
    if cand:
        best_f1, best_thr = max(cand, key=lambda kv: (kv[0], -abs(kv[1] - 0.30)))
        res["best"] = {"threshold": round(best_thr, 3), **res[f"thr_{best_thr:.2f}"]}
    model.train()
    return res


# ---- ONNX export ------------------------------------------------------------


def export_onnx(model: Any, out_path: Path, input_size: int = 128, prior_bias: float = -2.19) -> dict[str, Any]:
    import onnxruntime as ort
    import torch

    model.to("cpu")
    model.eval()
    out_path.parent.mkdir(parents=True, exist_ok=True)
    dummy = torch.zeros(1, 7, input_size, input_size, dtype=torch.float32)
    torch.onnx.export(
        model,
        dummy,
        str(out_path),
        input_names=["input_7ch"],
        output_names=list(rr_output_order()),
        opset_version=17,
        dynamic_axes={"input_7ch": {0: "batch", 2: "height", 3: "width"}},
        dynamo=False,
    )
    info: dict[str, Any] = {"path": str(out_path), "bytes": out_path.stat().st_size, "opset": 17, "dynamic_hw": True, "shapes": {}}
    sess = ort.InferenceSession(str(out_path), providers=["CPUExecutionProvider"])
    info["inputs"] = [[i.name, i.shape] for i in sess.get_inputs()]
    info["outputs"] = [[o.name, o.shape] for o in sess.get_outputs()]
    for sz in (128, 160, 210):
        rng = np.random.default_rng(7)
        x = rng.normal(0.3, 0.25, size=(1, 7, sz, sz)).astype(np.float32)
        with torch.no_grad():
            ref = [o.numpy() for o in model(torch.from_numpy(x))]
        got = sess.run(None, {"input_7ch": x})
        diffs = [float(np.abs(a - b).max()) for a, b in zip(ref, got)]
        info["shapes"][str(sz)] = {"input": [1, 7, sz, sz], "outputs": [list(g.shape) for g in got], "max_abs_diff_vs_torch": round(max(diffs), 7)}
    model.train()
    return info


def rr_output_order() -> tuple[str, ...]:
    return ("team_heatmap", "view_vec", "ring_logits", "spike_map", "deathx_map", "smoke_map")


# ---- main -------------------------------------------------------------------


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Train v2 2ch team-heatmap minimap detector on real-asset synthetic data.")
    ap.add_argument("--steps", type=int, default=1500)
    ap.add_argument("--batch-size", type=int, default=10)
    ap.add_argument("--size", type=int, default=128)
    ap.add_argument("--base", type=int, default=24)
    ap.add_argument("--levels", type=int, default=3)
    ap.add_argument("--workers", type=int, default=8)
    ap.add_argument("--lr", type=float, default=2.5e-3)
    ap.add_argument("--min-lr-frac", type=float, default=0.04)
    ap.add_argument("--warmup", type=int, default=60)
    ap.add_argument("--weight-decay", type=float, default=1e-4)
    ap.add_argument("--seed", type=int, default=1234)
    ap.add_argument("--prior-bias", type=float, default=-2.19)
    ap.add_argument("--sigma", type=float, default=3.0)
    ap.add_argument("--hard-negative-prob", type=float, default=0.92, help="per-frame probability of drawing non-agent glyph decoys/decals")
    ap.add_argument("--crowd-prob", type=float, default=0.0, help="fraction of frames with tightly packed agents (9.5..12 px, hard positives); 0 disables. Stage-3 experiment used 0.28 (no net real-clip gain).")
    ap.add_argument("--val-every", type=int, default=150)
    ap.add_argument("--val-frames", type=int, default=64)
    ap.add_argument("--time-budget-min", type=float, default=24.0)
    ap.add_argument("--maps", nargs="*", default=None, help="restrict training maps (default: all 13, lotus/fracture upweighted)")
    ap.add_argument("--assets-dir", type=str, default=None)
    ap.add_argument("--frames-dir", type=str, default=None)
    ap.add_argument("--donors-cache", type=str, default=None)
    ap.add_argument("--ckpt-dir", type=Path, default=Path("output/v2-synth/checkpoints"))
    ap.add_argument("--out-onnx", type=Path, default=Path("models/minimap_7ch_team2ch_v1.onnx"))
    ap.add_argument("--log", type=Path, default=Path("output/v2-synth/train_log.jsonl"))
    ap.add_argument("--metrics-out", type=Path, default=Path("output/v2-synth/train_metrics.json"))
    ap.add_argument("--threads", type=int, default=12)
    ap.add_argument("--device", type=str, default="auto", choices=["auto", "cpu", "cuda"], help="auto: cuda when available, else cpu")
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--export-only", action="store_true", help="skip training; export --export-ckpt (or --ckpt-dir/last.pt) to --out-onnx")
    ap.add_argument("--export-ckpt", type=Path, default=None)
    ap.add_argument("--resume", type=Path, default=None, help="resume model/optimizer from a checkpoint, continue to --steps")
    args = ap.parse_args(argv)

    import torch

    sys.path.insert(0, str(HERE))
    from model_real_2ch import MinimapTeamUNet, OUTPUT_ORDER, count_parameters

    if args.dry_run:
        args.steps = min(args.steps, 3)
        args.val_every = 2
        args.val_frames = 6
        args.warmup = min(args.warmup, 1)

    torch.set_num_threads(int(args.threads))
    torch.manual_seed(int(args.seed))
    np.random.seed(int(args.seed))
    if args.device == "auto":
        device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    elif args.device == "cuda":
        if not torch.cuda.is_available():
            raise SystemExit("[train] --device cuda requested but torch.cuda.is_available() is False (install a CUDA torch wheel)")
        device = torch.device("cuda")
    else:
        device = torch.device("cpu")
    started = time.time()
    args.log.parent.mkdir(parents=True, exist_ok=True)
    args.ckpt_dir.mkdir(parents=True, exist_ok=True)
    log_f = args.log.open("w", encoding="utf-8")

    def log_step(rec: dict[str, Any]) -> None:
        rec = dict(rec)
        rec["elapsed_s"] = round(time.time() - started, 1)
        log_f.write(json.dumps(rec) + "\n")
        log_f.flush()

    # aux object heads share the encoder; keep them visible but subordinate to the
    # 2-channel team heatmap (their focal losses are normalised by few positives).
    weights = {"spike": 0.25, "death": 0.2, "smoke": 0.15, "ring": 0.3, "view": 0.2}
    generator = torch.Generator().manual_seed(int(args.seed) + 1)
    model = MinimapTeamUNet(base=int(args.base), levels=int(args.levels), prior_bias=float(args.prior_bias)).to(device)
    opt = torch.optim.AdamW(model.parameters(), lr=float(args.lr), weight_decay=float(args.weight_decay))
    n_params = count_parameters(model)
    resume_step = 0
    if args.resume is not None and not args.export_only:
        resume_state = torch.load(args.resume, map_location="cpu", weights_only=False)
        cfg_ck = resume_state.get("cfg", {})
        if int(cfg_ck.get("base", args.base)) != int(args.base) or int(cfg_ck.get("levels", args.levels)) != int(args.levels):
            raise SystemExit("[train] --resume architecture differs from --base/--levels")
        model.load_state_dict(resume_state["model"])
        opt.load_state_dict(resume_state["opt"])
        resume_step = int(resume_state.get("step", 0))
        print(f"[train] resumed {args.resume} at step {resume_step}; continuing to {args.steps}", flush=True)
    if args.export_only:
        ck = args.export_ckpt or (args.ckpt_dir / "last.pt")
        state = torch.load(ck, map_location="cpu", weights_only=False)
        cfg_ck = state.get("cfg", {})
        if int(cfg_ck.get("base", args.base)) != int(args.base) or int(cfg_ck.get("levels", args.levels)) != int(args.levels):
            model = MinimapTeamUNet(base=int(cfg_ck["base"]), levels=int(cfg_ck["levels"]), prior_bias=float(cfg_ck.get("prior_bias", args.prior_bias)))
        model.load_state_dict(state["model"])
        info = export_onnx(model, Path(args.out_onnx), int(args.size), float(args.prior_bias))
        print(f"[export-only] ckpt={ck} step={state.get('step')} -> {info['path']} ({info['bytes']} bytes) shapes={info['shapes']}", flush=True)
        return 0
    print(f"[train] model MinimapTeamUNet base={args.base} levels={args.levels} params={n_params/1e3:.0f}k input={args.size} bs={args.batch_size} steps={args.steps} workers={args.workers} device={device}", flush=True)
    log_step({"event": "start", "params": n_params, "args": {k: (str(v) if isinstance(v, Path) else v) for k, v in vars(args).items()}})

    # ---- render validation set once (parallel) ----
    val_seeds = [900000 + i for i in range(int(args.val_frames))]
    ctx = mp.get_context("spawn")
    pool = ctx.Pool(
        processes=max(1, int(args.workers)),
        initializer=_init_worker,
        initargs=(args.assets_dir, args.frames_dir, args.donors_cache, int(args.size), args.maps, args.crowd_prob, args.hard_negative_prob),
    )
    try:
        t0 = time.time()
        chunks = [val_seeds[i : i + 8] for i in range(0, len(val_seeds), 8)]
        val_parts = pool.map(_render_batch, chunks)
        val_x = np.concatenate([p[0] for p in val_parts], 0).astype(np.float32)
        val_hm = np.concatenate([p[1] for p in val_parts], 0).astype(np.float32)
        val_ring = np.concatenate([p[2] for p in val_parts], 0).astype(np.int64)
        val_view = np.concatenate([p[3] for p in val_parts], 0).astype(np.float32)
        val_obj = np.concatenate([p[4] for p in val_parts], 0).astype(np.float32)
        val = (val_x, val_hm, val_ring, val_view, val_obj)
        print(f"[train] rendered val set: {len(val_seeds)} frames in {time.time()-t0:.1f}s (maps={sorted(set())})", flush=True)

        # ---- training batches fed by workers ----
        n_tasks = max(1, int(args.steps) - resume_step) + 8
        seed_base = (1_000_000 if resume_step == 0 else 2_000_000) + int(args.seed) * 100_000
        tasks = [list(range(seed_base + s * args.batch_size, seed_base + (s + 1) * args.batch_size)) for s in range(n_tasks)]
        batch_iter = pool.imap(_render_batch, tasks, chunksize=1)

        best_key = (-1.0, -1.0)
        best_val: dict[str, Any] | None = None
        best_step = 0
        history: list[dict[str, Any]] = []
        smoothed: dict[str, float] = {}
        t_data = 0.0
        t_train = 0.0
        last_val: dict[str, Any] | None = None

        def lr_at(step: int) -> float:
            if step < args.warmup:
                return float(args.lr) * (0.1 + 0.9 * step / max(1, args.warmup))
            prog = (step - args.warmup) / max(1, args.steps - args.warmup)
            prog = min(1.0, max(0.0, prog))
            return float(args.lr) * (args.min_lr_frac + (1.0 - args.min_lr_frac) * 0.5 * (1.0 + math.cos(math.pi * prog)))

        step = resume_step
        stopped_early = False
        for step in range(resume_step + 1, int(args.steps) + 1):
            if (time.time() - started) > float(args.time_budget_min) * 60.0:
                stopped_early = True
                print(f"[train] time budget reached at step {step-1}; stopping early", flush=True)
                break
            t0 = time.time()
            raw = next(batch_iter)
            tx = torch.from_numpy(raw[0].astype(np.float32)).to(device)
            t_hm = torch.from_numpy(raw[1].astype(np.float32)).to(device)
            t_ring = torch.from_numpy(raw[2].astype(np.int64)).to(device)
            t_view = torch.from_numpy(raw[3].astype(np.float32)).to(device)
            t_obj = torch.from_numpy(raw[4].astype(np.float32)).to(device)
            t_data += time.time() - t0

            for g in opt.param_groups:
                g["lr"] = lr_at(step)
            model.train()
            t0 = time.time()
            preds = model(tx)
            total, terms = compute_losses(preds, (t_hm, t_ring, t_view, t_obj), weights)
            opt.zero_grad(set_to_none=True)
            total.backward()
            torch.nn.utils.clip_grad_norm_(model.parameters(), 5.0)
            opt.step()
            t_train += time.time() - t0

            for k, v in terms.items():
                smoothed[k] = 0.92 * smoothed.get(k, float(v.item())) + 0.08 * float(v.item())
            smoothed["total"] = 0.92 * smoothed.get("total", float(total.item())) + 0.08 * float(total.item())

            if step == 1 or step % 25 == 0 or step == args.steps:
                rec = {"event": "step", "step": step, "lr": round(lr_at(step), 6), "total": round(float(total.item()), 4), "smooth_total": round(smoothed["total"], 4), **{f"s_{k}": round(smoothed[k], 4) for k in ("hm", "spike", "death", "smoke", "ring", "view")}, "t_data": round(t_data, 1), "t_train": round(t_train, 1)}
                print(f"[train] step {step:4d}/{args.steps} lr={lr_at(step):.2e} loss={float(total.item()):.3f} smooth={smoothed['total']:.3f} hm={smoothed['hm']:.3f} spike={smoothed['spike']:.3f} death={smoothed['death']:.3f} smoke={smoothed['smoke']:.3f} ring={smoothed['ring']:.3f} view={smoothed['view']:.3f} data={t_data:.0f}s train={t_train:.0f}s", flush=True)
                log_step(rec)

            if step % int(args.val_every) == 0 or step == args.steps:
                last_val = validate(model, val, weights, device=device)
                rec = {"event": "val", "step": step, **last_val}
                b = last_val.get("best", last_val["thr_0.30"])
                print(f"[val] step {step:4d}: loss={last_val['loss']:.4f} frame_max_mean={last_val['frame_max']['mean']} best_thr={b.get('threshold', 0.30):.2f} best={dict((k, b[k]) for k in ('precision', 'recall', 'f1', 'tp', 'fp', 'fn'))} thr0.30={last_val['thr_0.30']}", flush=True)
                log_step(rec)
                history.append({"step": step, **last_val})
                v30 = last_val["thr_0.30"]
                # select by best F1 across the sweep (calibration can drift with hard
                # negatives); F1@0.30 and recall break ties.
                key = (float(b["f1"]), float(v30["f1"]), float(v30["recall"]))
                ckpt = {
                    "model": model.state_dict(),
                    "opt": opt.state_dict() if not args.dry_run else None,
                    "step": step,
                    "cfg": {"base": args.base, "levels": args.levels, "size": args.size, "prior_bias": args.prior_bias, "sigma": args.sigma, "output_order": list(OUTPUT_ORDER), "team_channels": ["atk_red", "def_teal"], "hard_negative_prob": args.hard_negative_prob, "crowd_prob": args.crowd_prob},
                    "val": last_val,
                }
                torch.save(ckpt, args.ckpt_dir / "last.pt")
                if not args.dry_run:
                    torch.save(ckpt, args.ckpt_dir / f"step{step}.pt")
                if key > best_key:
                    best_key, best_val, best_step = key, last_val, step
                    torch.save({**ckpt, "val": last_val}, args.ckpt_dir / "best.pt")
                    print(f"[val] new best at step {step}: best_f1={key[0]:.3f} (thr {b.get('threshold', 0.30):.2f}) f1@0.30={key[1]:.3f}", flush=True)
    finally:
        pool.close()
        pool.join()

    steps_done = step if "step" in dir() else 0
    checkpoint_path = args.ckpt_dir / "best.pt"
    if not checkpoint_path.is_file():
        checkpoint_path = args.ckpt_dir / "last.pt"
    state = torch.load(checkpoint_path, map_location="cpu", weights_only=False)
    model.load_state_dict(state["model"])
    model.to("cpu")
    onnx_info: dict[str, Any] | None = None
    if not args.dry_run or str(args.out_onnx) != "models/minimap_7ch_team2ch_v1.onnx":
        onnx_info = export_onnx(model, Path(args.out_onnx), int(args.size), float(args.prior_bias))
        print(f"[export] {onnx_info['path']} ({onnx_info['bytes']} bytes) shapes={onnx_info['shapes']}", flush=True)
    metrics = {
        "params": n_params,
        "steps_done": steps_done,
        "stopped_early": stopped_early,
        "elapsed_s": round(time.time() - started, 1),
        "t_data_s": round(t_data if "t_data" in locals() else 0.0, 1),
        "t_train_s": round(t_train if "t_train" in locals() else 0.0, 1),
        "best_step": best_step,
        "best_val": best_val,
        "last_val": last_val,
        "history": history,
        "onnx": onnx_info,
        "checkpoint": str(checkpoint_path),
        "args": {k: (str(v) if isinstance(v, Path) else v) for k, v in vars(args).items()},
    }
    args.metrics_out.parent.mkdir(parents=True, exist_ok=True)
    args.metrics_out.write_text(json.dumps(metrics, indent=1), encoding="utf-8")
    log_step({"event": "done", "steps_done": steps_done, "best_step": best_step, "best_val": best_val, "onnx": onnx_info})
    log_f.close()
    print(f"[done] steps={steps_done} best_step={best_step} elapsed={time.time()-started:.1f}s metrics={args.metrics_out}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
