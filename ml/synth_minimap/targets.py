"""Build 7ch training tensors and NMS-free Gaussian heatmap targets (DATA-002)."""

from __future__ import annotations

import math
import numpy as np

from renderer import MinimapLabel, RenderedFrame

RING_INDEX: dict[str, int] = {"atk": 0, "def": 1, "spectated_white": 2}


def build_7ch_input(frame: RenderedFrame) -> np.ndarray:
    """Return float32 NCHW tensor (7, H, W): [RGB (3), ΔI (3), map_alpha (1)]."""
    rgb = frame.rgb.astype(np.float32) / 255.0
    bg = frame.background_rgb.astype(np.float32) / 255.0
    diff = np.abs(rgb - bg)
    alpha = frame.map_alpha.astype(np.float32)[..., None]
    stacked = np.concatenate([rgb, diff, alpha], axis=-1)
    return np.ascontiguousarray(np.transpose(stacked, (2, 0, 1)))


def _draw_gaussian(plane: np.ndarray, cx: float, cy: float, sigma: float) -> None:
    h, w = plane.shape
    radius = max(1, int(math.ceil(3.0 * sigma)))
    x0, x1 = max(0, int(math.floor(cx)) - radius), min(w, int(math.ceil(cx)) + radius + 1)
    y0, y1 = max(0, int(math.floor(cy)) - radius), min(h, int(math.ceil(cy)) + radius + 1)
    if x1 <= x0 or y1 <= y0:
        return
    yy, xx = np.ogrid[y0:y1, x0:x1]
    g = np.exp(-((xx - cx) ** 2 + (yy - cy) ** 2) / (2.0 * sigma * sigma)).astype(np.float32)
    np.maximum(plane[y0:y1, x0:x1], g, out=plane[y0:y1, x0:x1])


def build_targets(label: MinimapLabel, out_size: int | None = None, sigma_px: float = 2.5) -> dict[str, np.ndarray]:
    """Generate NMS-free dense multi-task targets for a rendered frame."""
    size = label.canvas_size if out_size is None else int(out_size)
    agent_hm = np.zeros((10, size, size), dtype=np.float32)
    view_vec = np.zeros((3, size, size), dtype=np.float32)
    ring_cls = np.full((size, size), -1, dtype=np.int64)
    spike_map = np.zeros((1, size, size), dtype=np.float32)
    deathx_map = np.zeros((1, size, size), dtype=np.float32)
    smoke_map = np.zeros((1, size, size), dtype=np.float32)

    for p in label.players:
        if not p.alive:
            continue
        cx, cy = p.u * size - 0.5, p.v * size - 0.5
        _draw_gaussian(agent_hm[p.slot], cx, cy, sigma_px)
        ix, iy = min(size - 1, max(0, int(round(cx)))), min(size - 1, max(0, int(round(cy))))
        view_vec[0, iy, ix] = math.cos(p.view_angle_rad)
        view_vec[1, iy, ix] = math.sin(p.view_angle_rad)
        view_vec[2, iy, ix] = 1.0
        ring_cls[iy, ix] = RING_INDEX[p.ring_type]

    if label.spike_pos is not None:
        _draw_gaussian(spike_map[0], label.spike_pos.u * size - 0.5, label.spike_pos.v * size - 0.5, sigma_px)
    for d in label.death_xs:
        _draw_gaussian(deathx_map[0], d.u * size - 0.5, d.v * size - 0.5, sigma_px)
    for s in label.smoke_discs:
        _draw_gaussian(smoke_map[0], s.u * size - 0.5, s.v * size - 0.5, max(sigma_px, s.radius * size * 0.5))

    return {
        "agent_heatmaps": agent_hm,
        "view_vec": view_vec,
        "ring_cls": ring_cls,
        "spike_map": spike_map,
        "deathx_map": deathx_map,
        "smoke_map": smoke_map,
    }
