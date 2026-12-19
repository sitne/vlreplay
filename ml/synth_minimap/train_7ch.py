#!/usr/bin/env python3
"""Compact NMS-free 7-channel U-Net trainer for vlreplay v2 minimap perception."""

from __future__ import annotations

import argparse
import math
import sys
from pathlib import Path
from typing import Any

import numpy as np

try:
    import torch
    import torch.nn as nn
    import torch.nn.functional as F

    HAS_TORCH = True
except ImportError:
    torch = None  # type: ignore[assignment]
    nn = None  # type: ignore[assignment]
    F = None  # type: ignore[assignment]
    HAS_TORCH = False

OUTPUT_ORDER = ("agent_heatmaps", "view_vec", "ring_logits", "spike_map", "deathx_map", "smoke_map")
RING_ATK, RING_DEF, RING_SPECTATED_WHITE = 0, 1, 2
IGNORE_INDEX = -100


def _draw_gaussian(canvas: np.ndarray, cx: float, cy: float, sigma: float) -> None:
    h, w = canvas.shape
    r = max(1, int(math.ceil(3.0 * sigma)))
    x0, x1 = max(0, int(math.floor(cx - r))), min(w, int(math.ceil(cx + r)) + 1)
    y0, y1 = max(0, int(math.floor(cy - r))), min(h, int(math.ceil(cy + r)) + 1)
    if x0 >= x1 or y0 >= y1:
        return
    yy, xx = np.ogrid[y0:y1, x0:x1]
    g = np.exp(-((xx - cx) ** 2 + (yy - cy) ** 2) / (2.0 * sigma * sigma)).astype(np.float32)
    np.maximum(canvas[y0:y1, x0:x1], g, out=canvas[y0:y1, x0:x1])


def sample_7ch_batch(batch_size: int, size: int, num_agents: int = 10, sigma: float = 2.0, seed: int = 42) -> tuple[np.ndarray, dict[str, np.ndarray]]:
    here = str(Path(__file__).resolve().parent)
    if here not in sys.path:
        sys.path.insert(0, here)
    from renderer import ObserverMinimapRenderer

    renderer = ObserverMinimapRenderer(canvas_size=size, base_seed=seed)
    xs = []
    hm_list, vec_list, ring_list, spike_list, death_list, smoke_list = [], [], [], [], [], []
    for i in range(batch_size):
        frame = renderer.render(seed=seed + i)
        rgb = frame.rgb.astype(np.float32) / 255.0
        bg = frame.background_rgb.astype(np.float32) / 255.0
        delta = np.clip(rgb - bg, -1.0, 1.0)
        alpha = frame.map_alpha.astype(np.float32)
        x = np.concatenate([rgb.transpose(2, 0, 1), delta.transpose(2, 0, 1), alpha[None]], axis=0)
        xs.append(x)

        hm = np.zeros((num_agents, size, size), dtype=np.float32)
        vec = np.zeros((3, size, size), dtype=np.float32)
        ring = np.full((size, size), IGNORE_INDEX, dtype=np.int64)
        spike = np.zeros((1, size, size), dtype=np.float32)
        death = np.zeros((1, size, size), dtype=np.float32)
        smoke = np.zeros((1, size, size), dtype=np.float32)

        for p in frame.label.players:
            if not p.alive:
                continue
            cx, cy = p.u * size, p.v * size
            slot = p.slot % num_agents
            _draw_gaussian(hm[slot], cx, cy, sigma)
            ix, iy = min(size - 1, max(0, int(round(cx)))), min(size - 1, max(0, int(round(cy))))
            hm[slot, iy, ix] = 1.0
            ring_cls = RING_SPECTATED_WHITE if p.ring_type == "spectated_white" else (RING_ATK if p.team == "atk" else RING_DEF)
            ring[iy, ix] = ring_cls
            vec[0, iy, ix] = math.cos(p.view_angle_rad)
            vec[1, iy, ix] = math.sin(p.view_angle_rad)
            vec[2, iy, ix] = 1.0

        if frame.label.spike_pos is not None:
            _draw_gaussian(spike[0], frame.label.spike_pos.u * size, frame.label.spike_pos.v * size, sigma)
        for d in frame.label.death_xs:
            _draw_gaussian(death[0], d.u * size, d.v * size, sigma)
        for s in frame.label.smoke_discs:
            _draw_gaussian(smoke[0], s.u * size, s.v * size, max(2.0, s.radius * size * 0.5))

        hm_list.append(hm)
        vec_list.append(vec)
        ring_list.append(ring)
        spike_list.append(spike)
        death_list.append(death)
        smoke_list.append(smoke)

    return np.stack(xs, axis=0), {
        "agent_heatmaps": np.stack(hm_list, axis=0),
        "view_vec": np.stack(vec_list, axis=0),
        "ring_target": np.stack(ring_list, axis=0),
        "spike_map": np.stack(spike_list, axis=0),
        "deathx_map": np.stack(death_list, axis=0),
        "smoke_map": np.stack(smoke_list, axis=0),
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="vlreplay v2 7ch NMS-free perception trainer.")
    parser.add_argument("--steps", type=int, default=100)
    parser.add_argument("--batch-size", type=int, default=2)
    parser.add_argument("--size", type=int, default=128)
    parser.add_argument("--num-agents", type=int, default=10)
    parser.add_argument("--sigma", type=float, default=2.0)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--lr", type=float, default=1e-3)
    parser.add_argument("--out", type=Path, default=Path("model.onnx"))
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args(argv)

    x, t = sample_7ch_batch(1, args.size, args.num_agents, args.sigma, args.seed)
    expected = {
        "agent_heatmaps": (1, args.num_agents, args.size, args.size),
        "view_vec": (1, 3, args.size, args.size),
        "ring_logits": (1, 3, args.size, args.size),
        "spike_map": (1, 1, args.size, args.size),
        "deathx_map": (1, 1, args.size, args.size),
        "smoke_map": (1, 1, args.size, args.size),
    }
    assert x.shape == (1, 7, args.size, args.size), f"unexpected input shape {x.shape}"
    assert t["agent_heatmaps"].shape == expected["agent_heatmaps"]
    assert t["view_vec"].shape == expected["view_vec"]
    assert t["ring_target"].shape == (1, args.size, args.size)
    assert t["spike_map"].shape == expected["spike_map"]
    assert t["deathx_map"].shape == expected["deathx_map"]
    assert t["smoke_map"].shape == expected["smoke_map"]

    print(f"=== train_7ch.py contract check (torch={HAS_TORCH}) ===")
    print(f"input_7ch={tuple(x.shape)} dtype={x.dtype} min={float(x.min()):.3f} max={float(x.max()):.3f}")
    for name in OUTPUT_ORDER:
        print(f"  - {name}: {expected[name]}")
    if args.dry_run or not HAS_TORCH:
        print("Contract verification: PASS")
        return 0

    class ConvBlock(nn.Module):
        def __init__(self, c_in: int, c_out: int) -> None:
            super().__init__()
            self.net = nn.Sequential(
                nn.Conv2d(c_in, c_out, 3, padding=1, bias=False),
                nn.BatchNorm2d(c_out),
                nn.SiLU(inplace=True),
                nn.Conv2d(c_out, c_out, 3, padding=1, bias=False),
                nn.BatchNorm2d(c_out),
                nn.SiLU(inplace=True),
            )

        def forward(self, inp: Any) -> Any:
            return self.net(inp)

    class MinimapUNet7ch(nn.Module):
        def __init__(self, num_agents: int = 10, base: int = 32) -> None:
            super().__init__()
            self.e1 = ConvBlock(7, base)
            self.e2 = ConvBlock(base, base * 2)
            self.e3 = ConvBlock(base * 2, base * 4)
            self.b = ConvBlock(base * 4, base * 4)
            self.d2 = ConvBlock(base * 6, base * 2)
            self.d1 = ConvBlock(base * 3, base)
            self.h_agents = nn.Conv2d(base, num_agents, 1)
            self.h_view = nn.Conv2d(base, 3, 1)
            self.h_ring = nn.Conv2d(base, 3, 1)
            self.h_spike = nn.Conv2d(base, 1, 1)
            self.h_death = nn.Conv2d(base, 1, 1)
            self.h_smoke = nn.Conv2d(base, 1, 1)

        def forward(self, inp: Any) -> tuple[Any, ...]:
            c1 = self.e1(inp)
            c2 = self.e2(F.max_pool2d(c1, 2))
            c3 = self.e3(F.max_pool2d(c2, 2))
            mid = self.b(c3)
            u2 = F.interpolate(mid, size=c2.shape[-2:], mode="bilinear", align_corners=False)
            c2d = self.d2(torch.cat([u2, c2], dim=1))
            u1 = F.interpolate(c2d, size=c1.shape[-2:], mode="bilinear", align_corners=False)
            feat = self.d1(torch.cat([u1, c1], dim=1))
            return (
                torch.sigmoid(self.h_agents(feat)),
                self.h_view(feat),
                self.h_ring(feat),
                torch.sigmoid(self.h_spike(feat)),
                torch.sigmoid(self.h_death(feat)),
                torch.sigmoid(self.h_smoke(feat)),
            )

    def focal_hm_loss(pred: Any, target: Any) -> Any:
        eps = 1e-6
        p = pred.clamp(eps, 1.0 - eps)
        pos = target.eq(1.0).float()
        neg = (1.0 - target).pow(4)
        loss_pos = -torch.log(p) * (1.0 - p).pow(2) * pos
        loss_neg = -torch.log(1.0 - p) * p.pow(2) * neg * (1.0 - pos)
        denom = pos.sum().clamp(min=1.0)
        return (loss_pos.sum() + loss_neg.sum()) / denom

    device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    print(f"Training MinimapUNet7ch on {device} for {args.steps} steps (size={args.size}, bs={args.batch_size})")
    model = MinimapUNet7ch(num_agents=args.num_agents).to(device)
    opt = torch.optim.AdamW(model.parameters(), lr=args.lr)

    model.train()
    for step in range(1, args.steps + 1):
        bx, bt = sample_7ch_batch(args.batch_size, args.size, args.num_agents, args.sigma, args.seed + step * args.batch_size)
        tx = torch.from_numpy(bx).to(device)
        t_hm = torch.from_numpy(bt["agent_heatmaps"]).to(device)
        t_vec = torch.from_numpy(bt["view_vec"]).to(device)
        t_ring = torch.from_numpy(bt["ring_target"]).to(device)
        t_spike = torch.from_numpy(bt["spike_map"]).to(device)
        t_death = torch.from_numpy(bt["deathx_map"]).to(device)
        t_smoke = torch.from_numpy(bt["smoke_map"]).to(device)

        p_hm, p_vec, p_ring, p_spike, p_death, p_smoke = model(tx)
        loss_hm = focal_hm_loss(p_hm, t_hm)
        mask_vec = t_vec[:, 2:3] > 0.5
        loss_vec = F.smooth_l1_loss(p_vec[:, :2] * mask_vec, t_vec[:, :2] * mask_vec)
        loss_ring = F.cross_entropy(p_ring, t_ring, ignore_index=IGNORE_INDEX) if (t_ring != IGNORE_INDEX).any() else tx.sum() * 0.0
        loss_obj = F.binary_cross_entropy(p_spike, t_spike) + F.binary_cross_entropy(p_death, t_death) + F.binary_cross_entropy(p_smoke, t_smoke)
        loss = loss_hm + 0.5 * loss_vec + 0.5 * loss_ring + loss_obj

        opt.zero_grad()
        loss.backward()
        opt.step()
        if step == 1 or step % max(1, args.steps // 5) == 0 or step == args.steps:
            print(f"  step {step:4d}/{args.steps}: loss={loss.item():.4f} (hm={loss_hm.item():.4f} vec={loss_vec.item():.4f} ring={loss_ring.item():.4f} obj={loss_obj.item():.4f})")

    args.out.parent.mkdir(parents=True, exist_ok=True)
    model.eval()
    dummy = torch.zeros(1, 7, args.size, args.size, device=device)
    torch.onnx.export(
        model,
        dummy,
        str(args.out),
        input_names=["input_7ch"],
        output_names=list(OUTPUT_ORDER),
        opset_version=17,
        dynamic_axes={"input_7ch": {0: "batch", 2: "height", 3: "width"}},
        dynamo=False,
    )
    print(f"Exported single-file ONNX model to {args.out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
