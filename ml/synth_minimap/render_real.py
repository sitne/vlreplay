"""Real-asset synthetic minimap renderer for the v2 7-channel perception model.

Unlike ``renderer.py`` (which draws procedural maps, flat rings and flat
backgrounds), this module renders training frames from the *real* VALORANT
client assets that ship with v2t / vlreplay:

* 1024x1024 official map display PNGs (RGBA) from ``data/assets/maps``
  (fallback: ``%APPDATA%/vlreplay/assets/images/maps/*_display.png``),
* 30 real 64x64 agent minimap portraits from ``data/assets/agents_minimap``,
* real 420x420 clip crops (``output/v2frames/{loud,prx}``) used **only** as
  background texture donors (map + header inpainted out) and as header strips.
  No real label is ever copied into training data.

Each rendered frame mimics the VCT broadcast minimap observed in the two
evaluation clips:

* 420x420 crop, map asset scaled to ~0.36..0.43 and placed near (38..42, 38..42),
  map opacity 0.78..0.96 over a gameplay/foliage background,
  bold A/B/C site labels derived from the tinted site blobs in the map asset,
* 5 red-ringed attackers + 5 teal-ringed defenders (portraits from the real
  agent icons), ~18-20 px outer icon diameter, thick coloured ring + facing
  wedge, optional pale-gold ring + team-coloured wedge for the spectated player,
  ~6..10 alive, dead players as team-coloured X marks,
* planted Spike (yellow triangle), team dots, smokes, ability glyphs, wall/tracer
  lines, HUD header text, blur / JPEG / noise / photometric jitter.
* hard negatives (v2): non-agent circular glyphs that mimic real ability/gadget
  badges — procedural teal camera/trapwire discs, red orbs, blue orbs with red
  glow, agent-like coloured-ring badges, small pings — plus 4 real glyph decals
  cropped from the local loud/prx clips only (``make_decals.py``; the unseen
  Sunset/Pearl VOD frames are never read for training).  Also stronger red
  beams, balanced spectated-team selection and optional hard-positive crowding.

The 7-channel input matches what ``internal/rectify/rectify.go`` +
``internal/adapters/adapters.go::encodeRectifiedTensor7CHW`` feed the Go model:

    [ R, G, B,  |obs - fit(clean_map)|_R, ..._G, ..._B,  clean_map_alpha ]

where ``fit`` is a per-channel robust affine fit of the clean map RGB to the
observed crop over map pixels (the same contract as ``fitColorPlanes``).
``rectify_7ch`` implements that contract; ``real_frame_7ch`` applies it to a
real clip frame using an ORB alignment of the real map asset.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import sys
from pathlib import Path
from typing import Any, Iterable

import cv2
import numpy as np
from PIL import Image, ImageDraw, ImageFont

FRAME = 420
MAP_NATIVE = 1024

# Team encoding shared by labels / heatmap channels / ring head.
TEAM_ATK = 0  # red ring   (YOLO ring_team "red")
TEAM_DEF = 1  # teal ring  (YOLO ring_team "teal")
RING_ATK, RING_DEF, RING_WHITE = 0, 1, 2

# Colours sampled from the real clip frames (0-255 RGB).
ATK_RGB = (232, 72, 78)
DEF_RGB = (72, 206, 184)
WHITE_RGB = (250, 236, 152)  # pale gold ring of the spectated player
SPIKE_RGB = (232, 214, 52)
LABEL_RGB = (66, 64, 50)

DEFAULT_AGENTS = (
    "astra", "breach", "brimstone", "chamber", "clove", "cypher", "deadlock", "fade",
    "gekko", "harbor", "hush", "iso", "jett", "kayo", "killjoy", "miks", "neon", "omen",
    "phoenix", "raze", "reyna", "sage", "skye", "sova", "tejo", "veto", "viper", "vyse",
    "waylay", "yoru",
)

# Clip-name -> map asset used by the real clips (only used to build background donors).
CLIP_MAPS = {"loud": "lotus", "prx": "fracture"}

_REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_V2T_ASSETS = Path(
    os.environ.get(
        "V2T_ASSETS_DIR",
        Path(__file__).resolve().parents[2].parent / "v2t" / "data" / "assets",
    )
)
DEFAULT_FRAMES_DIR = _REPO_ROOT / "output" / "v2frames"
HERE = Path(__file__).resolve().parent
DEFAULT_DECALS_PATH = HERE / "artifacts" / "hard_negative_decals.npz"


# ---------------------------------------------------------------------------
# Asset discovery
# ---------------------------------------------------------------------------


def _resolve_asset_dirs(assets_dir: str | os.PathLike[str] | None = None) -> tuple[Path, Path]:
    base = Path(assets_dir) if assets_dir else Path(os.environ.get("V2T_ASSETS_DIR", DEFAULT_V2T_ASSETS))
    maps = base / "maps"
    agents = base / "agents_minimap"
    if maps.is_dir() and agents.is_dir():
        return maps, agents
    # Fallback: vlreplay installed assets (uuid-named display maps / 1024 icons).
    app = Path(os.environ.get("APPDATA", "")) / "vlreplay" / "assets" / "images"
    if (app / "maps").is_dir() and (app / "agents").is_dir():
        return app / "maps", app / "agents"
    raise FileNotFoundError(f"no VALORANT map/agent assets found under {base} or {app}")


def _load_rgba(path: Path) -> np.ndarray:
    im = Image.open(path).convert("RGBA")
    return np.asarray(im, dtype=np.uint8)


def load_map_assets(assets_dir: str | os.PathLike[str] | None = None) -> dict[str, np.ndarray]:
    """Return ``{map_slug: RGBA uint8 1024x1024}`` for every real map asset."""
    maps_dir, _ = _resolve_asset_dirs(assets_dir)
    out: dict[str, np.ndarray] = {}
    for p in sorted(maps_dir.glob("*.png")):
        name = p.stem
        if name.endswith("_display"):
            name = name[: -len("_display")]
        # uuid-named fallback assets have no human slug; skip them unless nothing else.
        if len(name) >= 32 and "-" in name:
            continue
        arr = _load_rgba(p)
        if arr.shape[:2] == (MAP_NATIVE, MAP_NATIVE):
            out[name] = arr
    if not out:
        # UUID display maps: key by index so the renderer still works.
        for i, p in enumerate(sorted(maps_dir.glob("*_display.png"))):
            arr = _load_rgba(p)
            if arr.shape[:2] == (MAP_NATIVE, MAP_NATIVE):
                out[f"map{i:02d}"] = arr
    if not out:
        raise FileNotFoundError(f"no 1024x1024 map PNGs in {maps_dir}")
    return out


def load_icon_assets(assets_dir: str | os.PathLike[str] | None = None) -> dict[str, np.ndarray]:
    """Return ``{agent_slug: RGBA uint8 64x64}`` for the real minimap portraits."""
    _, agents_dir = _resolve_asset_dirs(assets_dir)
    out: dict[str, np.ndarray] = {}
    for p in sorted(agents_dir.glob("*.png")):
        name = p.stem
        if name in ("icon",) or name.endswith("_icon") or name.endswith("_killfeed"):
            continue
        arr = _load_rgba(p)
        if arr.shape[0] == arr.shape[1] and arr.shape[0] >= 32:
            out[name] = arr
    if not out:
        # Fallback: 1024 appdata agent icons keyed by uuid; use them as an anonymous pool.
        for i, p in enumerate(sorted(agents_dir.glob("*_icon.png"))):
            arr = _load_rgba(p)
            out[f"agent{i:02d}"] = arr
    if not out:
        raise FileNotFoundError(f"no agent icons in {agents_dir}")
    return out


def load_decal_assets(path: str | os.PathLike[str] | None = None) -> dict[str, np.ndarray]:
    """Return ``{name: RGB uint8 [28,28,3]}`` real non-agent glyph decals (made by ``make_decals.py``).

    The decals are cropped from the local loud/prx clips only (never the unseen
    Sunset VOD) and are pasted as hard negatives by the synthetic renderer.
    Returns ``{}`` when the artifact is absent so the renderer still works.
    """
    p = Path(path) if path is not None else DEFAULT_DECALS_PATH
    if not p.is_file():
        return {}
    z = np.load(p)
    decals = z["decals"]
    names = [str(n) for n in z["names"]] if "names" in z.files else [f"decal{i}" for i in range(decals.shape[0])]
    return {name: np.ascontiguousarray(decals[i]) for i, name in enumerate(names)}


# ---------------------------------------------------------------------------
# Geometry helpers
# ---------------------------------------------------------------------------


def _affine_from_scale_rot(scale: float, rot_rad: float, cx: float, cy: float) -> np.ndarray:
    """2x3 affine mapping native map coords -> frame coords, rotating around (512, 512).

    ``cx, cy`` is where the native map centre (512, 512) lands in the frame.
    For rot=0 this gives x' = scale*x + tx with tx = cx - 512*scale.
    """
    c, s = math.cos(rot_rad) * scale, math.sin(rot_rad) * scale
    return np.array(
        [[c, -s, cx - (c * 512.0 - s * 512.0)], [s, c, cy - (s * 512.0 + c * 512.0)]],
        dtype=np.float64,
    )


def _warp_rgba(rgba: np.ndarray, M: np.ndarray, size: int = FRAME) -> tuple[np.ndarray, np.ndarray]:
    """Warp an RGBA uint8 asset into the frame. Returns (premultiplied rgb float 0..255, alpha 0..1)."""
    f = rgba.astype(np.float32)
    a = f[..., 3] / 255.0
    prem = np.concatenate([f[..., :3] * a[..., None], f[..., 3:4]], axis=-1)
    w = cv2.warpAffine(prem, M, (size, size), flags=cv2.INTER_LINEAR, borderMode=cv2.BORDER_CONSTANT, borderValue=0)
    wa = np.clip(w[..., 3] / 255.0, 0.0, 1.0)
    wrgb = np.zeros((size, size, 3), dtype=np.float32)
    nz = wa > 1e-4
    wrgb[nz] = w[..., :3][nz] / wa[nz, None]
    return np.clip(wrgb, 0.0, 255.0), wa.astype(np.float32)


def _warp_point(M: np.ndarray, x: float, y: float) -> tuple[float, float]:
    return float(M[0, 0] * x + M[0, 1] * y + M[0, 2]), float(M[1, 0] * x + M[1, 1] * y + M[1, 2])


def _site_labels(map_rgba: np.ndarray) -> list[tuple[float, float]]:
    """Find the tinted bomb-site blobs of a map asset; sorted right-to-left => A, B, C."""
    rgb = map_rgba[..., :3].astype(np.int32)
    a = map_rgba[..., 3]
    tint = (a > 128) & (rgb[..., 0] - rgb[..., 2] > 14) & (rgb[..., 1] - rgb[..., 2] > 6) & (rgb[..., 0] > 90)
    n, _lab, st, cen = cv2.connectedComponentsWithStats(tint.astype(np.uint8), 8)
    comps = sorted(((int(st[i, 4]), float(cen[i][0]), float(cen[i][1])) for i in range(1, n) if st[i, 4] > 700), reverse=True)
    merged: list[list[float]] = []
    for area, x, y in comps:
        for m in merged:
            if (m[0] - x) ** 2 + (m[1] - y) ** 2 < 70.0 ** 2:
                m[2] += area
                break
        else:
            merged.append([x, y, float(area)])
    merged.sort(key=lambda m: -m[0])
    return [(m[0], m[1]) for m in merged[:3]]


# ---------------------------------------------------------------------------
# Backgrounds
# ---------------------------------------------------------------------------


def procedural_background(rng: np.random.Generator, size: int = FRAME) -> np.ndarray:
    """Synthesize a gameplay-like backdrop: foliage/stone/effects, value-noise + blobs."""
    palettes = np.array(
        [
            [(34, 54, 28), (72, 102, 46), (130, 148, 94), (26, 38, 24), (164, 170, 128)],   # foliage
            [(70, 68, 64), (118, 112, 102), (158, 146, 124), (40, 38, 36), (198, 180, 140)],  # stone/tan
            [(22, 34, 46), (48, 74, 96), (96, 130, 158), (18, 22, 30), (130, 170, 200)],      # dark cave/sky
            [(60, 46, 36), (120, 92, 64), (176, 140, 96), (32, 26, 22), (214, 186, 130)],     # sandstone
            [(48, 28, 62), (98, 58, 120), (160, 110, 176), (24, 18, 32), (220, 160, 210)],    # VFX purple
        ]
    )
    pal = palettes[int(rng.integers(0, len(palettes)))]
    # low-frequency value noise
    coarse = rng.random((5, 5, 3)).astype(np.float32)
    coarse = cv2.resize(coarse, (size, size), interpolation=cv2.INTER_CUBIC)
    mid = rng.random((14, 14, 3)).astype(np.float32)
    mid = cv2.resize(mid, (size, size), interpolation=cv2.INTER_CUBIC)
    fine = rng.random((48, 48, 3)).astype(np.float32)
    fine = cv2.resize(fine, (size, size), interpolation=cv2.INTER_CUBIC)
    field = np.clip(0.55 * coarse + 0.30 * mid + 0.15 * fine, 0.0, 1.0)
    img = np.zeros((size, size, 3), dtype=np.float32)
    # map field -> palette gradient between dark and light tones
    for c in range(3):
        dark, light = float(pal[3, c]), float(pal[2, c])
        img[..., c] = dark + (light - dark) * field[..., c]
    # soft colour blobs (foliage clumps / stone patches / light pools)
    for _ in range(int(rng.integers(4, 11))):
        col = pal[int(rng.integers(0, 5))].astype(np.float32) * rng.uniform(0.8, 1.25)
        cx, cy = rng.uniform(0, size, 2)
        rx, ry = rng.uniform(size * 0.06, size * 0.32, 2)
        ang = rng.uniform(0, math.pi)
        yy, xx = np.mgrid[0:size, 0:size].astype(np.float32)
        dx, dy = xx - cx, yy - cy
        u = (dx * math.cos(ang) + dy * math.sin(ang)) / rx
        v = (-dx * math.sin(ang) + dy * math.cos(ang)) / ry
        g = np.exp(-(u * u + v * v) * 1.8) * rng.uniform(0.25, 0.75)
        img = img * (1 - g[..., None]) + col[None, None, :] * g[..., None]
    # a couple of straight structural edges (walls / ledges / beams)
    for _ in range(int(rng.integers(0, 4))):
        x0, y0 = rng.uniform(-40, size), rng.uniform(-40, size)
        ang = rng.uniform(0, math.pi)
        ln = rng.uniform(size * 0.3, size * 1.3)
        x1, y1 = x0 + math.cos(ang) * ln, y0 + math.sin(ang) * ln
        col = tuple(float(v) for v in (pal[int(rng.integers(0, 5))] * rng.uniform(0.55, 1.1)))
        ov = img.copy()
        cv2.line(ov, (int(x0), int(y0)), (int(x1), int(y1)), col, int(rng.integers(4, 26)), cv2.LINE_AA)
        a = rng.uniform(0.25, 0.65)
        img = img * (1 - a) + ov * a
    # foliage speckle (small elliptical leaves), only for green-ish palettes
    if pal[0, 1] > pal[0, 0] + 12 and rng.random() < 0.8:
        ov = img.copy()
        for _ in range(int(rng.integers(40, 160))):
            cx, cy = rng.uniform(0, size, 2)
            rx, ry = rng.uniform(2, 11), rng.uniform(1, 5)
            ang = rng.uniform(0, 180)
            col = pal[int(rng.integers(0, 5))] * rng.uniform(0.7, 1.3)
            cv2.ellipse(ov, (int(cx), int(cy)), (int(rx), int(ry)), float(ang), 0, 360, tuple(float(v) for v in col), -1, cv2.LINE_AA)
        img = img * 0.35 + ov * 0.65
    # real broadcast backdrops are mostly muted/dark (foliage, stone, VFX); pull the
    # synthetic palette toward that range rather than neon clouds.
    img = cv2.GaussianBlur(np.clip(img, 0, 255), (0, 0), float(rng.uniform(1.6, 5.0)))
    gray = img.mean(axis=2, keepdims=True)
    img = gray + (img - gray) * float(rng.uniform(0.55, 0.9))
    img *= float(rng.uniform(0.72, 1.0))
    return np.clip(img, 0, 255).astype(np.uint8)


def _inpaint_donor(frame_rgb: np.ndarray, map_rgba: np.ndarray, M: np.ndarray) -> np.ndarray:
    """Remove map + header from a real frame, leaving a realistic scene backdrop."""
    _, alpha = _warp_rgba(map_rgba, M, FRAME)
    mask = (alpha > 0.02).astype(np.uint8) * 255
    mask = cv2.dilate(mask, np.ones((11, 11), np.uint8))
    mask[0:36, :] = 255
    bgr = cv2.cvtColor(frame_rgb, cv2.COLOR_RGB2BGR)
    out = cv2.inpaint(bgr, mask, 7, cv2.INPAINT_TELEA)
    return cv2.cvtColor(out, cv2.COLOR_BGR2RGB)


def build_donors(
    frames_dir: str | os.PathLike[str] | None,
    map_assets: dict[str, np.ndarray],
    cache_path: str | os.PathLike[str] | None = None,
) -> list[np.ndarray]:
    """Return inpainted background donors built from the real clip frames (RGB 420x420).

    Results are cached to ``cache_path`` (default ``output/v2-synth/cache/donors_v1.npy``)
    because inpainting 60 frames takes ~12 s per process.
    """
    root = Path(frames_dir) if frames_dir else DEFAULT_FRAMES_DIR
    donors: list[np.ndarray] = []
    cache = Path(cache_path) if cache_path else (_REPO_ROOT / "output" / "v2-synth" / "cache" / "donors_v1.npy")
    if cache.is_file():
        try:
            arr = np.load(cache)
            if arr.ndim == 4 and arr.shape[1:] == (FRAME, FRAME, 3):
                return [arr[i] for i in range(arr.shape[0])]
        except Exception:
            pass
    if not root.is_dir():
        return donors
    for clip_dir in sorted(p for p in root.iterdir() if p.is_dir()):
        clip = clip_dir.name
        map_name = CLIP_MAPS.get(clip)
        frames = sorted(clip_dir.glob("f_*.png"))
        if not frames or map_name not in map_assets:
            continue
        map_rgba = map_assets[map_name]
        M: np.ndarray | None = None
        for p in frames:
            rgb = np.asarray(Image.open(p).convert("RGB"), dtype=np.uint8)
            if M is None:
                M = estimate_map_transform(rgb, map_rgba)
            donors.append(_inpaint_donor(rgb, map_rgba, M))
    if donors:
        try:
            cache.parent.mkdir(parents=True, exist_ok=True)
            np.save(cache, np.stack(donors, axis=0).astype(np.uint8))
        except Exception:
            pass
    return donors


# ---------------------------------------------------------------------------
# Real-frame map alignment + Go-rectify-compatible 7ch inputs
# ---------------------------------------------------------------------------


def estimate_map_transform(frame_rgb: np.ndarray, map_rgba: np.ndarray) -> np.ndarray:
    """ORB+RANSAC affine (scale/rot/translation) aligning a map asset to a real frame."""
    a = map_rgba[..., 3]
    mask = (a > 128).astype(np.uint8) * 255
    gray = cv2.cvtColor(map_rgba[..., :3], cv2.COLOR_RGB2GRAY)
    gray = cv2.bitwise_and(gray, gray, mask=mask)
    orb = cv2.ORB_create(nfeatures=5000, scaleFactor=1.15, nlevels=10)
    kp1, des1 = orb.detectAndCompute(gray, mask)
    kp2, des2 = orb.detectAndCompute(cv2.cvtColor(frame_rgb, cv2.COLOR_RGB2GRAY), None)
    fallback = _affine_from_scale_rot(0.39, 0.0, 40.0 + 512 * 0.39, 40.0 + 512 * 0.39)
    if des1 is None or des2 is None or len(kp1) < 8 or len(kp2) < 8:
        return fallback
    bf = cv2.BFMatcher(cv2.NORM_HAMMING, crossCheck=True)
    matches = sorted(bf.match(des1, des2), key=lambda m: m.distance)[:400]
    if len(matches) < 8:
        return fallback
    src = np.float32([kp1[m.queryIdx].pt for m in matches]).reshape(-1, 1, 2)
    dst = np.float32([kp2[m.trainIdx].pt for m in matches]).reshape(-1, 1, 2)
    M, inliers = cv2.estimateAffinePartial2D(src, dst, method=cv2.RANSAC, ransacReprojThreshold=2.5, maxIters=10000, confidence=0.999)
    if M is None or inliers is None or int(inliers.sum()) < 7:
        return fallback
    return M.astype(np.float64)


def _robust_affine_fit(clean: np.ndarray, obs: np.ndarray, mask: np.ndarray, iters: int = 5) -> tuple[np.ndarray, np.ndarray]:
    """Per-channel robust fit ``obs ~= gain*clean + bias`` on ``mask`` pixels. Returns (gain[3], bias[3])."""
    gains = np.ones(3, dtype=np.float32)
    biases = np.zeros(3, dtype=np.float32)
    for c in range(3):
        x = clean[..., c][mask].astype(np.float64)
        y = obs[..., c][mask].astype(np.float64)
        if x.size < 16 or float(x.std()) < 1e-3:
            # constant clean channel: affine fit is degenerate -> predict the observed median
            gains[c] = 0.0
            biases[c] = float(np.median(y) if y.size else 0.0)
            continue
        keep = np.ones(x.size, dtype=bool)
        for _ in range(iters):
            xk, yk = x[keep], y[keep]
            if xk.size < 8:
                break
            var = float(xk.var())
            if var < 1e-6:
                break
            g = float(((xk - xk.mean()) * (yk - yk.mean())).mean() / var)
            b = float(yk.mean() - g * xk.mean())
            resid = np.abs(y - (g * x + b))
            mad = float(np.median(resid[keep])) if keep.any() else 0.0
            thresh = max(6.0, 2.8 * 1.4826 * mad)
            new_keep = resid <= thresh
            if new_keep.sum() < 8 or np.array_equal(new_keep, keep):
                keep = new_keep if new_keep.sum() >= 8 else keep
                break
            keep = new_keep
        xk, yk = x[keep], y[keep]
        var = float(xk.var())
        if xk.size >= 8 and var > 1e-6:
            g = float(((xk - xk.mean()) * (yk - yk.mean())).mean() / var)
            b = float(yk.mean() - g * xk.mean())
        else:
            g, b = 0.0, float(np.median(y))
        gains[c], biases[c] = np.float32(g), np.float32(b)
    return gains, biases


def rectify_7ch(
    obs_rgb: np.ndarray,
    clean_rgb: np.ndarray,
    map_alpha: np.ndarray,
    size: int | None = None,
    alpha_threshold: float = 0.1,
) -> np.ndarray:
    """Build the Go-rectify-compatible 7ch tensor ``[RGB, |obs-fit(clean)|, alpha]``.

    All inputs are at FRAME resolution (420x420). Returns float32 ``[7, size, size]``
    (or ``[7, 420, 420]`` when ``size is None``); RGB/diff are scaled to 0..1,
    alpha stays 0..1. Matches ``rectify.RectifyAndDiff``:
    diff is zero where ``alpha < 0.1`` and colour-fit is robust affine per channel
    over ``alpha >= 0.5``.
    """
    obs = obs_rgb.astype(np.float32)
    clean = clean_rgb.astype(np.float32)
    alpha = map_alpha.astype(np.float32)
    fit_mask = alpha >= 0.5
    gains, biases = _robust_affine_fit(clean, obs, fit_mask)
    fitted = clean * gains[None, None, :] + biases[None, None, :]
    diff = np.abs(obs - fitted)
    diff[alpha < alpha_threshold] = 0.0
    planes = [obs[..., 0], obs[..., 1], obs[..., 2], diff[..., 0], diff[..., 1], diff[..., 2], alpha * 255.0]
    out = np.stack(planes, axis=0).astype(np.float32) / 255.0
    if size is not None and size != out.shape[1]:
        resized = np.stack(
            [cv2.resize(p, (size, size), interpolation=cv2.INTER_AREA) for p in out], axis=0
        )
        out = resized
    return np.ascontiguousarray(out, dtype=np.float32)


def real_frame_7ch(
    frame_rgb: np.ndarray,
    map_rgba: np.ndarray,
    M: np.ndarray,
    size: int | None = None,
) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
    """Apply the rectify contract to a real clip frame. Returns (7ch, clean_rgb 420, map_alpha 420)."""
    clean_rgb, map_alpha = _warp_rgba(map_rgba, M, FRAME)
    return rectify_7ch(frame_rgb, clean_rgb, map_alpha, size), clean_rgb, map_alpha


# ---------------------------------------------------------------------------
# Synthetic frame renderer
# ---------------------------------------------------------------------------


class RealAssetMinimapRenderer:
    """Renders synthetic 420x420 VCT-style minimap frames from real assets."""

    def __init__(
        self,
        assets_dir: str | os.PathLike[str] | None = None,
        frames_dir: str | os.PathLike[str] | None = None,
        *,
        size: int = FRAME,
        use_real_donors: bool = True,
        use_real_headers: bool = True,
        real_background_prob: float = 0.55,
        map_weights: dict[str, float] | None = None,
        real_only_maps: Iterable[str] | None = None,
        blur_sigma: tuple[float, float] = (0.45, 0.95),
        jpeg_prob: float = 0.7,
        donors_cache: str | os.PathLike[str] | None = None,
        hard_negative_prob: float = 0.92,
        decals_path: str | os.PathLike[str] | None = None,
        use_real_decals: bool = True,
        crowd_prob: float = 0.0,
    ) -> None:
        self.size = int(size)
        self.maps = load_map_assets(assets_dir)
        self.agents = load_icon_assets(assets_dir)
        self.agent_names = [a for a in DEFAULT_AGENTS if a in self.agents] or sorted(self.agents)
        self.site_cache = {name: _site_labels(arr) for name, arr in self.maps.items()}
        # pre-resize portraits once: store RGBA float 64x64 (portrait image itself)
        self.icons = {name: arr.astype(np.float32) for name, arr in self.agents.items()}

        if map_weights is None:
            weights: dict[str, float] = {name: 1.0 for name in self.maps}
            for m in ("lotus", "fracture"):
                if m in weights:
                    weights[m] = 6.0
            if real_only_maps is not None:
                weights = {m: (weights.get(m, 1.0)) for m in real_only_maps if m in self.maps}
            self.map_names = list(weights.keys())
            w = np.array([weights[m] for m in self.map_names], dtype=np.float64)
            self.map_probs = w / w.sum()
        else:
            self.map_names = [m for m in self.maps if m in map_weights]
            w = np.array([map_weights[m] for m in self.map_names], dtype=np.float64)
            self.map_probs = w / w.sum()

        self.donors: list[np.ndarray] = []
        self.headers: list[np.ndarray] = []
        self.header_alpha: np.ndarray | None = None
        if use_real_donors:
            self.donors = build_donors(frames_dir, self.maps, cache_path=donors_cache)
        if use_real_headers:
            self.headers = self._load_headers(frames_dir)
        self.real_background_prob = float(real_background_prob) if self.donors else 0.0
        self.use_real_headers = bool(use_real_headers and self.headers)
        self.blur_sigma = blur_sigma
        self.jpeg_prob = jpeg_prob
        # Hard negatives: non-agent circular glyphs (ability/gadget badges, orb markers)
        # that dominate the remaining false positives on unseen VODs.  Both the
        # procedural style families and the real loud/prx decals are enabled per frame
        # with probability ``hard_negative_prob`` (set 0.0 for the legacy v1 data mix).
        self.hard_negative_prob = float(hard_negative_prob)
        self.decals = load_decal_assets(decals_path) if use_real_decals else {}
        # Hard-positive crowding: with probability ``crowd_prob`` the alive player
        # icons are packed at 9.5..12 px spacing (real clips show ~9.6 px clusters)
        # instead of the usual >=15.5 px.  The draw is derived from the seed hash
        # rather than the frame RNG, so enabling it does not perturb the RNG stream.
        self.crowd_prob = float(crowd_prob)
        self._font_cache: dict[int, ImageFont.FreeTypeFont] = {}

    # -- resources ---------------------------------------------------------
    def _load_headers(self, frames_dir: str | os.PathLike[str] | None) -> list[np.ndarray]:
        root = Path(frames_dir) if frames_dir else DEFAULT_FRAMES_DIR
        strips: list[np.ndarray] = []
        if not root.is_dir():
            return strips
        for clip_dir in sorted(p for p in root.iterdir() if p.is_dir()):
            frames = sorted(clip_dir.glob("f_*.png"))
            if not frames:
                continue
            for p in frames[::5]:
                rgb = np.asarray(Image.open(p).convert("RGB"), dtype=np.uint8)
                strips.append(rgb[0:34].copy())
        return strips

    def _font(self, px: int) -> ImageFont.FreeTypeFont:
        if px not in self._font_cache:
            for cand in (r"C:\Windows\Fonts\arialbd.ttf", r"C:\Windows\Fonts\segoeuib.ttf", r"C:\Windows\Fonts\arial.ttf"):
                try:
                    self._font_cache[px] = ImageFont.truetype(cand, px)
                    break
                except OSError:
                    continue
            else:
                self._font_cache[px] = ImageFont.load_default()
        return self._font_cache[px]

    # -- pieces ------------------------------------------------------------
    def _background(self, rng: np.random.Generator) -> np.ndarray:
        if self.donors and rng.random() < self.real_background_prob:
            img = self.donors[int(rng.integers(0, len(self.donors)))].copy()
            if rng.random() < 0.5:
                img = img[:, ::-1].copy()
            # random zoom / shift of the donor
            if rng.random() < 0.6:
                z = float(rng.uniform(1.0, 1.16))
                ang = float(rng.uniform(-6, 6))
                M = cv2.getRotationMatrix2D((self.size / 2, self.size / 2), ang, z)
                M[0, 2] += float(rng.uniform(-22, 22))
                M[1, 2] += float(rng.uniform(-22, 22))
                img = cv2.warpAffine(img, M, (self.size, self.size), flags=cv2.INTER_LINEAR, borderMode=cv2.BORDER_REFLECT)
            img = img.astype(np.float32)
            img *= float(rng.uniform(0.85, 1.15))
            img += float(rng.uniform(-12, 12))
            return np.clip(img, 0, 255).astype(np.uint8)
        img = procedural_background(rng, self.size).astype(np.float32)
        img *= float(rng.uniform(0.82, 1.12))
        img += float(rng.uniform(-10, 10))
        return np.clip(img, 0, 255).astype(np.uint8)

    def _draw_header(self, rng: np.random.Generator, img: np.ndarray, map_name: str) -> None:
        """Overlay a HUD header strip (real strip or synthetic tournament text)."""
        size = self.size
        use_real = self.use_real_headers and rng.random() < 0.55
        if use_real:
            strip = self.headers[int(rng.integers(0, len(self.headers)))].astype(np.float32)
            strip = strip * float(rng.uniform(0.9, 1.08)) + float(rng.uniform(-6, 6))
            strip = np.clip(strip, 0, 255)
            fade = np.ones((34, 1, 1), dtype=np.float32)
            fade[27:34, 0, 0] = np.linspace(1.0, 0.0, 7)
            img[0:34] = (img[0:34].astype(np.float32) * (1 - fade) + strip * fade).astype(np.uint8)
            return
        # synthetic broadcast header
        overlay = Image.new("RGBA", (size, 34), (0, 0, 0, 0))
        dr = ImageDraw.Draw(overlay)
        # subtle dark gradient band behind text
        band = np.zeros((34, size, 4), dtype=np.uint8)
        band[..., 3] = np.linspace(135, 0, 34, dtype=np.uint8)[:, None]
        overlay = Image.alpha_composite(overlay, Image.fromarray(band, "RGBA"))
        dr = ImageDraw.Draw(overlay)
        font = self._font(int(rng.integers(14, 17)))
        white = (245, 245, 240, 255)
        display = map_name.replace("_", " ").upper()
        other = self.map_names[int(rng.integers(0, len(self.map_names)))].replace("_", " ").upper()
        if rng.random() < 0.35:
            other = "SPLIT" if display != "SPLIT" else "ASCENT"
        score_a, score_b = int(rng.integers(0, 14)), int(rng.integers(0, 14))
        team = str(rng.choice(["SUMMIT", "LEV", "PRX", "LOUD", "VIT", "G2", "SEN", "GEN", "FNC", "TH", "EDG", "T1"]))
        if rng.random() < 0.5:
            # "TEAM  [logo]  a - b  [>]        CURRENT: MAP [logo]"
            x = 14
            dr.text((x, 4), team, font=font, fill=white)
            x += int(dr.textlength(team, font=font)) + 16
            dr.polygon([(x, 5), (x + 8, 11), (x, 17)], fill=(240, 210, 60, 255))
            dr.line([(x + 4, 5), (x + 4, 17)], fill=(40, 30, 20, 255), width=1)
            x += 20
            sc = f"{score_a} - {score_b}"
            dr.text((x, 4), sc, font=font, fill=white)
            x += int(dr.textlength(sc, font=font)) + 14
            dr.polygon([(x, 6), (x + 11, 11), (x, 16)], fill=(70, 190, 90, 255))
            x = int(rng.integers(245, 290))
            txt = f"CURRENT: {display}"
            dr.text((x, 4), txt, font=font, fill=white)
            x += int(dr.textlength(txt, font=font)) + 10
            dr.polygon([(x, 5), (x + 7, 11), (x, 17)], fill=(240, 210, 60, 255))
        else:
            # "CURRENT: MAP [logo]     NEXT: MAP [logo]"
            txt = f"CURRENT: {display}"
            dr.text((14, 4), txt, font=font, fill=white)
            x = 14 + int(dr.textlength(txt, font=font)) + 10
            dr.polygon([(x, 5), (x + 8, 11), (x, 17)], fill=(245, 245, 245, 255))
            x2 = int(size * rng.uniform(0.52, 0.62))
            txt2 = f"NEXT: {other}"
            dr.text((x2, 4), txt2, font=font, fill=white)
            x2 += int(dr.textlength(txt2, font=font)) + 10
            dr.ellipse([x2, 4, x2 + 14, 18], fill=(70, 150, 220, 255))
            dr.polygon([(x2 + 4, 11), (x2 + 10, 7), (x2 + 10, 15)], fill=(20, 30, 40, 255))
        img[:34] = np.asarray(Image.alpha_composite(Image.fromarray(img[:34]).convert("RGBA"), overlay).convert("RGB"), dtype=np.uint8)

    def _walkable_points(self, alpha: np.ndarray, n: int, rng: np.random.Generator, edge_margin: float = 12.0) -> list[tuple[float, float]]:
        """Rejection-sample n visible points inside the warped map (not too close to its edge)."""
        m = (alpha > 0.9).astype(np.uint8)
        if m.sum() == 0:
            return [(float(rng.uniform(80, self.size - 80)), float(rng.uniform(80, self.size - 60))) for _ in range(n)]
        dist = cv2.distanceTransform(m, cv2.DIST_L2, 3)
        ys, xs = np.where(dist >= edge_margin)
        if len(xs) == 0:
            ys, xs = np.where(m > 0)
        # keep away from the header band and frame borders
        keep = (ys > 42) & (ys < self.size - 14) & (xs > 14) & (xs < self.size - 14)
        if keep.sum() >= n:
            ys, xs = ys[keep], xs[keep]
        idx = rng.choice(len(xs), size=min(n, len(xs)), replace=False)
        return [(float(xs[i]) + 0.5, float(ys[i]) + 0.5) for i in idx]

    def _draw_site_letters(self, rng, img: np.ndarray, map_name: str, M: np.ndarray, scale: float) -> None:
        pts = self.site_cache.get(map_name, [])
        if not pts:
            return
        base = Image.fromarray(img).convert("RGBA")
        dr = ImageDraw.Draw(base)
        font = self._font(max(12, int(round(23.0 * scale / 0.37))))
        for i, (nx, ny) in enumerate(pts):
            x, y = _warp_point(M, nx, ny)
            x += float(rng.uniform(-4, 4))
            y += float(rng.uniform(-4, 4))
            if not (10 < x < self.size - 12 and 40 < y < self.size - 12):
                continue
            letter = "ABC"[i]
            col = (LABEL_RGB[0] + int(rng.integers(-8, 9)), LABEL_RGB[1] + int(rng.integers(-8, 9)), LABEL_RGB[2] + int(rng.integers(-8, 9)), 205)
            dr.text((x, y), letter, font=font, fill=col, anchor="mm")
        img[:] = np.asarray(base.convert("RGB"), dtype=np.uint8)

    def _draw_player_icon(
        self,
        img: np.ndarray,
        rng: np.random.Generator,
        cx: float,
        cy: float,
        team: int,
        agent: str,
        ang: float,
        spectated: bool,
        s_norm: float,
        blur_hint: float,
        *,
        z: int = 1,
    ) -> None:
        """Draw one real-portrait minimap icon: ring + facing wedge + circular portrait."""
        size = self.size
        # Outer ring radius tracks the map scale like the broadcast (loud 18.2px, prx 20px).
        r_out = 9.15 * s_norm + float(rng.uniform(-0.35, 0.35))
        thick = 2.35 * s_norm + float(rng.uniform(-0.15, 0.2))
        p_len = 5.2 * s_norm + float(rng.uniform(-0.4, 0.6))
        p_half = 5.6 * s_norm + float(rng.uniform(-0.4, 0.5))
        team_col = ATK_RGB if team == TEAM_ATK else DEF_RGB
        ring_col = WHITE_RGB if spectated else team_col
        ring_col = tuple(int(np.clip(c + rng.normal(0, 9), 0, 255)) for c in ring_col)
        wedge_col = tuple(int(np.clip(c + rng.normal(0, 9), 0, 255)) for c in team_col)

        x0, y0 = int(math.floor(cx - r_out - p_len - 3)), int(math.floor(cy - r_out - p_len - 3))
        x1, y1 = int(math.ceil(cx + r_out + p_len + 3)), int(math.ceil(cy + r_out + p_len + 3))
        x0c, y0c, x1c, y1c = max(0, x0), max(0, y0), min(size, x1), min(size, y1)
        if x1c <= x0c or y1c <= y0c:
            return
        # draw into a tiny local patch at 3x supersampling for anti-aliased rings/wedges
        ss = 3
        pw, ph = (x1c - x0c) * ss, (y1c - y0c) * ss
        layer = np.zeros((ph, pw, 4), dtype=np.float32)

        def P(x: float, y: float) -> tuple[int, int]:
            return int(round((x - x0c) * ss)), int(round((y - y0c) * ss))

        # facing wedge: triangle from the ring out to the facing tip
        cxp, cyp = P(cx, cy)
        ux, uy = math.cos(ang), math.sin(ang)
        vx, vy = -uy, ux
        bx, by = cx + ux * (r_out * 0.75), cy + uy * (r_out * 0.75)
        tipx, tipy = cx + ux * (r_out + p_len), cy + uy * (r_out + p_len)
        tri = np.array(
            [P(tipx, tipy), P(bx + vx * p_half, by + vy * p_half), P(bx - vx * p_half, by - vy * p_half)],
            dtype=np.int32,
        )
        cv2.fillConvexPoly(layer, tri, (*wedge_col, 255.0), lineType=cv2.LINE_AA)
        # dark outline ring for contrast, then coloured ring
        cv2.circle(layer, (cxp, cyp), int(round((r_out + 0.9) * ss)), (18, 20, 22, 150.0), -1, cv2.LINE_AA)
        cv2.circle(layer, (cxp, cyp), int(round(r_out * ss)), (*ring_col, 255.0), -1, cv2.LINE_AA)
        r_in = max(1.5, r_out - thick)
        cv2.circle(layer, (cxp, cyp), int(round(r_in * ss)), (26, 28, 30, 255.0), -1, cv2.LINE_AA)

        # portrait: real minimap icon resized into the circular hole
        icon = self.icons.get(agent)
        if icon is None:
            icon = next(iter(self.icons.values()))
        d = max(2, int(round(2.0 * r_in * ss)))
        # asset alpha is circular; resize with area averaging in its own square
        interp = cv2.INTER_AREA if d < icon.shape[0] else cv2.INTER_LINEAR
        port = cv2.resize(icon, (d, d), interpolation=interp)
        pa = np.clip(port[..., 3:4] / 255.0, 0.0, 1.0)
        px0, py0 = cxp - d // 2, cyp - d // 2
        # clip to layer bounds
        sx0, sy0 = max(0, -px0), max(0, -py0)
        dx0, dy0 = max(0, px0), max(0, py0)
        dx1, dy1 = min(pw, px0 + d), min(ph, py0 + d)
        if dx1 > dx0 and dy1 > dy0:
            sub = port[sy0 : sy0 + (dy1 - dy0), sx0 : sx0 + (dx1 - dx0)]
            sa = pa[sy0 : sy0 + (dy1 - dy0), sx0 : sx0 + (dx1 - dx0)]
            region = layer[dy0:dy1, dx0:dx1]
            region[..., :3] = region[..., :3] * (1 - sa) + sub[..., :3] * sa
            region[..., 3:4] = np.maximum(region[..., 3:4], sa * 255.0)

        # downsample local patch and alpha-composite onto img
        small = cv2.resize(layer, (x1c - x0c, y1c - y0c), interpolation=cv2.INTER_AREA)
        a = np.clip(small[..., 3:4] / 255.0, 0.0, 1.0)
        dst = img[y0c:y1c, x0c:x1c].astype(np.float32)
        img[y0c:y1c, x0c:x1c] = np.clip(dst * (1 - a) + small[..., :3] * a, 0, 255).astype(np.uint8)

    # -- hard negatives: non-agent circular glyphs / badges -----------------
    def _draw_one_decoy(self, img: np.ndarray, rng: np.random.Generator, cx: float, cy: float, style: str) -> None:
        """Draw one non-agent glyph at (cx, cy) in a 3x supersampled local patch.

        Style families mirror the real minimap distractions seen on unseen VODs:
        teal camera/trapwire lens badges, red orb markers, blue orbs with a red
        glow, and agent-like coloured-ring badges whose interior is a simple
        symbol instead of a portrait.
        """
        size = self.size
        ss = 3
        half = 24.0
        x0, y0 = max(0, int(math.floor(cx - half))), max(0, int(math.floor(cy - half)))
        x1, y1 = min(size, int(math.ceil(cx + half))), min(size, int(math.ceil(cy + half)))
        if x1 <= x0 or y1 <= y0:
            return
        pw, ph = (x1 - x0) * ss, (y1 - y0) * ss
        layer = np.zeros((ph, pw, 4), dtype=np.float32)
        ox, oy = (cx - x0) * ss, (cy - y0) * ss

        def P(dx: float, dy: float) -> tuple[int, int]:
            return int(round(ox + dx * ss)), int(round(oy + dy * ss))

        def R(v: float) -> int:
            return max(1, int(round(v * ss)))

        def col(base: tuple[float, float, float], jit: float = 8.0) -> tuple[float, float, float]:
            return tuple(float(np.clip(c + rng.normal(0, jit), 0, 255)) for c in base)

        def disc(dx: float, dy: float, r: float, color: tuple[float, float, float], alpha: float = 255.0) -> None:
            cv2.circle(layer, P(dx, dy), R(r), (*color, float(alpha)), -1, cv2.LINE_AA)

        def ring(dx: float, dy: float, r: float, color: tuple[float, float, float], th: float, alpha: float = 255.0) -> None:
            cv2.circle(layer, P(dx, dy), R(r), (*color, float(alpha)), max(1, int(round(th * ss))), cv2.LINE_AA)

        if style in ("teal_cam", "teal_trap"):
            r = float(rng.uniform(8.6, 11.2))
            dark = col((24, 46, 44), 8)
            teal = col((74, 192, 174), 14)
            disc(0, 0, r + 1.4, (12, 16, 16), 105)
            disc(0, 0, r, dark, 242)
            ring(0, 0, r - 0.6, col((62, 112, 104), 10), 1.0, 190)
            if style == "teal_cam":
                ang = float(rng.uniform(-math.pi, math.pi))
                sep = float(rng.uniform(5.6, 8.4))
                pts = [(-sep * 0.5 * math.cos(ang), -sep * 0.5 * math.sin(ang)), (sep * 0.5 * math.cos(ang), sep * 0.5 * math.sin(ang))]
                ro = float(rng.uniform(2.9, 3.9))
                for tx, ty in pts:
                    ring(tx, ty, ro, teal, float(rng.uniform(1.35, 1.9)), 245)
                    ring(tx, ty, ro * 0.42, teal, 1.25, 235)
                if rng.random() < 0.35:
                    disc(float(rng.uniform(-r * 0.5, r * 0.5)), float(rng.uniform(-r * 0.5, r * 0.5)), float(rng.uniform(0.9, 1.5)), col((212, 196, 84), 12), 220)
            else:
                ang = float(rng.uniform(-0.5, 0.5)) + (math.pi if rng.random() < 0.5 else 0.0)
                sep = float(rng.uniform(6.2, 8.8))
                pts = [(-sep * 0.5 * math.cos(ang), -sep * 0.5 * math.sin(ang)), (sep * 0.5 * math.cos(ang), sep * 0.5 * math.sin(ang))]
                ro = float(rng.uniform(2.8, 3.7))
                cv2.line(layer, P(*pts[0]), P(*pts[1]), (*teal, 235.0), R(float(rng.uniform(1.2, 1.9))), cv2.LINE_AA)
                for tx, ty in pts:
                    ring(tx, ty, ro, teal, float(rng.uniform(1.35, 1.85)), 245)
                    ring(tx, ty, ro * 0.4, teal, 1.2, 230)
        elif style == "red_orb":
            r = float(rng.uniform(8.8, 11.4))
            dark = col((54, 22, 26), 7)
            hot = col((196, 44, 48), 14)
            for rr_, a_ in ((r + 5.2, 26.0), (r + 3.6, 34.0), (r + 2.0, 44.0)):
                disc(0, 0, rr_, (214, 52, 56), a_)
            disc(0, 0, r + 1.2, (16, 12, 12), 120)
            disc(0, 0, r, dark, 246)
            ring(0, 0, r - 1.25, col((156, 50, 56), 14), float(rng.uniform(1.9, 2.6)), 242)
            br = float(rng.uniform(3.4, 4.9))
            disc(float(rng.uniform(-0.6, 0.6)), float(rng.uniform(-0.6, 0.6)), br, hot, 238)
            if rng.random() < 0.75:
                disc(float(rng.uniform(-1.4, -0.4)), float(rng.uniform(-1.6, -0.4)), float(rng.uniform(1.1, 2.0)), col((236, 92, 92), 10), 210)
            if rng.random() < 0.5:
                cv2.line(layer, P(-br * 0.6, 0), P(br * 0.6, 0), (*dark, 170.0), R(1.1), cv2.LINE_AA)
        elif style == "badge":
            r_out = float(rng.uniform(8.6, 11.0))
            thick = float(rng.uniform(2.0, 2.8))
            kind = rng.random()
            if kind < 0.42:
                rc = col((232, 72, 78), 12)
            elif kind < 0.78:
                rc = col((72, 206, 184), 12)
            else:
                rc = col([(238, 230, 160), (240, 150, 52), (176, 112, 222), (78, 110, 240), (230, 230, 230)][int(rng.integers(0, 5))], 10)
            dark = col((26, 28, 32), 6)
            disc(0, 0, r_out + 1.5, (12, 12, 14), 95)
            disc(0, 0, r_out + 0.4, (20, 22, 24), 230)
            disc(0, 0, r_out - 0.5, rc, 248)
            r_in = max(2.2, r_out - thick - 0.3)
            disc(0, 0, r_in, dark, 250)
            sym = int(rng.integers(0, 8))
            sc = col([(232, 232, 226), (250, 224, 110), rc][int(rng.integers(0, 3))], 12)
            th = float(rng.uniform(1.5, 2.3))
            q = r_in * float(rng.uniform(0.42, 0.62))
            if sym == 0:  # two camera-like dots
                disc(-q * 0.8, 0, q * 0.48, sc, 240)
                disc(q * 0.8, 0, q * 0.48, sc, 240)
            elif sym == 1:  # horizontal bar
                cv2.line(layer, P(-q * 1.15, 0), P(q * 1.15, 0), (*sc, 240.0), R(th), cv2.LINE_AA)
            elif sym == 2:  # plus
                cv2.line(layer, P(-q, 0), P(q, 0), (*sc, 240.0), R(th), cv2.LINE_AA)
                cv2.line(layer, P(0, -q), P(0, q), (*sc, 240.0), R(th), cv2.LINE_AA)
            elif sym == 3:  # X
                cv2.line(layer, P(-q, -q), P(q, q), (*sc, 240.0), R(th), cv2.LINE_AA)
                cv2.line(layer, P(-q, q), P(q, -q), (*sc, 240.0), R(th), cv2.LINE_AA)
            elif sym == 4:  # concentric ring
                ring(0, 0, q * 1.1, sc, th * 0.85, 240)
                disc(0, 0, q * 0.3, sc, 235)
            elif sym == 5:  # diamond
                d = q * 1.15
                cv2.fillConvexPoly(layer, np.array([P(0, -d), P(d, 0), P(0, d), P(-d, 0)], dtype=np.int32), (*sc, 235.0), cv2.LINE_AA)
            elif sym == 6:  # three dots
                for a_ in (-0.9, 0.0, 0.9):
                    disc(q * a_, q * 0.35 * (1 if a_ else -1), q * 0.34, sc, 235)
            else:  # chevron
                cv2.line(layer, P(-q, -q * 0.8), P(0, 0), (*sc, 240.0), R(th), cv2.LINE_AA)
                cv2.line(layer, P(0, 0), P(q, q * 0.8), (*sc, 240.0), R(th), cv2.LINE_AA)
            if rng.random() < 0.18:  # short tail stub makes some decoys resemble icon wedges
                ang = float(rng.uniform(0, 2 * math.pi))
                cv2.line(layer, P(math.cos(ang) * r_out, math.sin(ang) * r_out), P(math.cos(ang) * (r_out + 3.6), math.sin(ang) * (r_out + 3.6)), (*rc, 220.0), R(2.2), cv2.LINE_AA)
        elif style == "blue_orb":
            r = float(rng.uniform(8.4, 10.6))
            for rr_, a_ in ((r + 5.5, 26.0), (r + 3.8, 38.0)):
                disc(-1.5, -2.0, rr_, (212, 56, 62), a_)
            disc(0, 0, r + 1.2, (14, 14, 20), 110)
            disc(0, 0, r, col((44, 48, 132), 12), 246)
            disc(-r * 0.22, -r * 0.24, r * 0.62, col((88, 100, 214), 14), 220)
            disc(r * 0.30, r * 0.34, r * 0.45, col((22, 26, 82), 10), 190)
            for _ in range(int(rng.integers(2, 6))):
                disc(float(rng.uniform(-r * 0.5, r * 0.5)), float(rng.uniform(-r * 0.5, r * 0.5)), float(rng.uniform(0.6, 1.4)), col((150, 160, 245), 20), 170)
        else:  # ping: smaller utility markers (rings / diamonds / dots / chevrons)
            kind = int(rng.integers(0, 5))
            palette = [(72, 206, 184), (232, 72, 78), (240, 208, 80), (230, 230, 225)]
            c = col(palette[int(rng.integers(0, 4))], 12)
            if kind == 0:
                r = float(rng.uniform(4.5, 7.0))
                ring(0, 0, r, c, float(rng.uniform(1.3, 2.0)), 235)
                disc(0, 0, r * 0.32, c, 230)
            elif kind == 1:
                r = float(rng.uniform(4.0, 6.2))
                cv2.fillConvexPoly(layer, np.array([P(0, -r), P(r, 0), P(0, r), P(-r, 0)], dtype=np.int32), (*c, 235.0), cv2.LINE_AA)
            elif kind == 2:
                r = float(rng.uniform(2.2, 4.2))
                disc(0, 0, r + 1.2, (16, 16, 18), 180)
                disc(0, 0, r, c, 246)
            elif kind == 3:
                ang = float(rng.uniform(0, 2 * math.pi))
                r = float(rng.uniform(5.0, 8.0))
                cc = col((236, 232, 180), 14)
                for sgn in (-1.0, 1.0):
                    cv2.line(layer, P(math.cos(ang + sgn * 0.6) * r, math.sin(ang + sgn * 0.6) * r), P(0, 0), (*cc, 235.0), R(1.8), cv2.LINE_AA)
            else:
                r = float(rng.uniform(4.5, 6.5))
                cc = col((232, 72, 78), 14)
                ring(0, 0, r, cc, float(rng.uniform(1.3, 1.9)), 230)
                cv2.line(layer, P(-r * 0.7, 0), P(r * 0.7, 0), (*cc, 230.0), R(1.3), cv2.LINE_AA)

        small = cv2.resize(layer, (x1 - x0, y1 - y0), interpolation=cv2.INTER_AREA)
        a = np.clip(small[..., 3:4] / 255.0, 0.0, 1.0)
        dst = img[y0:y1, x0:x1].astype(np.float32)
        img[y0:y1, x0:x1] = np.clip(dst * (1 - a) + small[..., :3] * a, 0, 255).astype(np.uint8)

    def _draw_decoys(self, img: np.ndarray, rng: np.random.Generator, pts: list[tuple[float, float]], players: list[dict[str, Any]]) -> list[tuple[float, float, str]]:
        """Draw 0-6 procedural non-agent glyphs per frame (never agent targets)."""
        if self.hard_negative_prob <= 0.0 or rng.random() >= self.hard_negative_prob:
            return []
        alive = [p for p in players if p["alive"]]
        n_dec = int(rng.choice([0, 1, 2, 3, 4, 5, 6], p=[0.03, 0.10, 0.20, 0.27, 0.22, 0.12, 0.06]))
        styles = ["teal_cam", "teal_trap", "red_orb", "badge", "blue_orb", "ping"]
        probs = [0.19, 0.14, 0.16, 0.31, 0.08, 0.12]
        placed: list[tuple[float, float, float]] = []
        out: list[tuple[float, float, str]] = []
        for _ in range(n_dec):
            style = str(rng.choice(styles, p=probs))
            rad = 12.0 if style in ("badge", "red_orb", "teal_cam", "teal_trap", "blue_orb") else 9.0
            cx = cy = 0.0
            for _attempt in range(30):
                u = rng.random()
                if style in ("teal_cam", "teal_trap", "ping") and u < 0.55:
                    cx, cy = pts[int(rng.integers(0, len(pts)))]
                    cx += float(rng.uniform(-14, 14))
                    cy += float(rng.uniform(-14, 14))
                elif alive and u < 0.85:
                    p = alive[int(rng.integers(0, len(alive)))]
                    ang = float(rng.uniform(0, 2 * math.pi))
                    dd = float(rng.uniform(19.0, 34.0))
                    cx, cy = p["x"] + math.cos(ang) * dd, p["y"] + math.sin(ang) * dd
                else:
                    cx, cy = pts[int(rng.integers(0, len(pts)))]
                    cx += float(rng.uniform(-6, 6))
                    cy += float(rng.uniform(-6, 6))
                cx = float(np.clip(cx, 16, self.size - 16))
                cy = float(np.clip(cy, 48, self.size - 14))
                # keep clear of agent icons so decoys stay hard negatives, not occluders
                if any(math.hypot(cx - p["x"], cy - p["y"]) < 15.0 for p in alive):
                    continue
                if any(math.hypot(cx - qx, cy - qy) < (rad + qr + 2.0) for qx, qy, qr in placed):
                    continue
                break
            self._draw_one_decoy(img, rng, cx, cy, style)
            placed.append((cx, cy, rad))
            out.append((round(cx, 1), round(cy, 1), style))
        return out

    def _paste_decals(self, img: np.ndarray, rng: np.random.Generator, pts: list[tuple[float, float]], players: list[dict[str, Any]]) -> list[tuple[float, float, str]]:
        """Paste 0-3 real glyph decals (loud/prx only) with a feathered mask."""
        if not self.decals or self.hard_negative_prob <= 0.0 or rng.random() >= self.hard_negative_prob:
            return []
        alive = [p for p in players if p["alive"]]
        names = sorted(self.decals)
        n = int(rng.choice([0, 1, 2, 3], p=[0.30, 0.44, 0.20, 0.06]))
        S = 28
        yy, xx = np.mgrid[0:S, 0:S].astype(np.float32)
        rr2 = np.sqrt((xx - (S - 1) / 2) ** 2 + (yy - (S - 1) / 2) ** 2)
        feather = np.clip((13.2 - rr2) / 3.2, 0.0, 1.0)
        feather = feather * feather * (3.0 - 2.0 * feather)
        out: list[tuple[float, float, str]] = []
        for _ in range(n):
            name = str(rng.choice(names))
            d = self.decals[name]
            rot = int(rng.integers(0, 4))
            if rot:
                d = np.ascontiguousarray(np.rot90(d, rot))
            if rng.random() < 0.5:
                d = np.ascontiguousarray(d[:, ::-1])
            ds = int(round(S * float(rng.uniform(0.86, 1.14))))
            if ds != S:
                d = cv2.resize(d, (ds, ds), interpolation=cv2.INTER_LINEAR)
            cx = cy = 0.0
            for _attempt in range(30):
                if alive and rng.random() < 0.45:
                    p = alive[int(rng.integers(0, len(alive)))]
                    ang = float(rng.uniform(0, 2 * math.pi))
                    dd = float(rng.uniform(19.0, 36.0))
                    cx, cy = p["x"] + math.cos(ang) * dd, p["y"] + math.sin(ang) * dd
                else:
                    cx, cy = pts[int(rng.integers(0, len(pts)))]
                    cx += float(rng.uniform(-8, 8))
                    cy += float(rng.uniform(-8, 8))
                cx = float(np.clip(cx, 20, self.size - 20))
                cy = float(np.clip(cy, 52, self.size - 20))
                if any(math.hypot(cx - p["x"], cy - p["y"]) < 16.0 for p in alive):
                    continue
                break
            x0 = max(0, min(self.size - ds, int(round(cx - ds / 2))))
            y0 = max(0, min(self.size - ds, int(round(cy - ds / 2))))
            f = cv2.resize(feather, (ds, ds), interpolation=cv2.INTER_LINEAR) if ds != S else feather
            patch = d.astype(np.float32) * float(rng.uniform(0.86, 1.12)) + float(rng.uniform(-10, 10))
            a = np.clip(f * float(rng.uniform(0.72, 0.98)), 0.0, 1.0)[..., None]
            dst = img[y0 : y0 + ds, x0 : x0 + ds].astype(np.float32)
            img[y0 : y0 + ds, x0 : x0 + ds] = np.clip(dst * (1 - a) + patch * a, 0, 255).astype(np.uint8)
            out.append((round(cx, 1), round(cy, 1), name))
        return out

    def _draw_effects(self, rng: np.random.Generator, img: np.ndarray, alpha: np.ndarray, pts: list[tuple[float, float]], players: list[dict[str, Any]]) -> tuple[list[tuple[float, float, float]], list[tuple[float, float, int]], tuple[float, float] | None]:
        """Draw smokes, wall/tracer lines, team dots, ability glyphs, Spike and death X marks."""
        size = self.size
        smokes: list[tuple[float, float, float]] = []
        glyphs: list[tuple[float, float, int]] = []
        spike_xy: tuple[float, float] | None = None
        ov = img.astype(np.float32)

        # --- translucent smoke / zone discs ---
        for _ in range(int(rng.integers(0, 4))):
            if rng.random() < 0.55:
                cx, cy = pts[int(rng.integers(0, len(pts)))]
            else:
                cx, cy = float(rng.uniform(40, size - 40)), float(rng.uniform(50, size - 30))
            r = float(rng.uniform(10, 26))
            col = np.array(rng.choice([[46, 46, 48], [54, 50, 44], [70, 80, 86], [88, 60, 56], [120, 120, 118]]), dtype=np.float32)
            op = float(rng.uniform(0.32, 0.62))
            layer = ov.copy()
            cv2.circle(layer, (int(cx), int(cy)), int(r), tuple(float(v) for v in col), -1, cv2.LINE_AA)
            soft = cv2.GaussianBlur(layer, (0, 0), max(0.6, r * 0.12))
            ov = ov * (1 - op) + soft * op
            smokes.append((cx, cy, r))

        # --- wall / tracer / beam lines (red beams are a common FP magnet: their
        #     glow + thickness can look like a red ring or spawn duplicate peaks) ---
        for _ in range(int(rng.integers(0, 4))):
            if rng.random() > 0.72:
                continue
            kind = str(rng.choice(["red_wall", "red_beam", "teal_line", "white_line"], p=[0.34, 0.24, 0.26, 0.16]))
            p0 = pts[int(rng.integers(0, len(pts)))]
            ang = float(rng.uniform(0, 2 * math.pi))
            ln = float(rng.uniform(35, 180))
            p1 = (float(np.clip(p0[0] + math.cos(ang) * ln, 8, size - 8)), float(np.clip(p0[1] + math.sin(ang) * ln, 42, size - 8)))
            if kind == "red_wall":
                col, th, op = (226, 46, 54), float(rng.uniform(2.0, 3.4)), 0.9
            elif kind == "red_beam":
                col, th, op = (248, 58, 62), float(rng.uniform(3.0, 5.2)), 0.92
            elif kind == "teal_line":
                col, th, op = (76, 214, 190), float(rng.uniform(1.4, 2.6)), 0.85
            else:
                col, th, op = (236, 236, 228), float(rng.uniform(1.2, 2.2)), 0.75
            if kind == "red_beam":
                glow = ov.copy()
                cv2.line(glow, (int(p0[0]), int(p0[1])), (int(p1[0]), int(p1[1])), (226, 50, 56), int(th * 2.8 + 5), cv2.LINE_AA)
                glow = cv2.GaussianBlur(glow, (0, 0), 2.4)
                ov = ov * 0.55 + glow * 0.45
            layer = ov.copy()
            cv2.line(layer, (int(p0[0]), int(p0[1])), (int(p1[0]), int(p1[1])), (10, 10, 12), int(th + 2), cv2.LINE_AA)
            cv2.line(layer, (int(p0[0]), int(p0[1])), (int(p1[0]), int(p1[1])), col, int(max(1, round(th))), cv2.LINE_AA)
            ov = ov * (1 - op) + layer * op

        # --- small team dots (teammate pings / orbs) ---
        for _ in range(int(rng.integers(0, 6))):
            cx, cy = pts[int(rng.integers(0, len(pts)))]
            col = ATK_RGB if rng.random() < 0.5 else DEF_RGB
            col = tuple(int(np.clip(c + rng.normal(0, 12), 0, 255)) for c in col)
            r = int(rng.integers(2, 5))
            cv2.circle(ov, (int(cx), int(cy)), r + 1, (20, 20, 22), -1, cv2.LINE_AA)
            cv2.circle(ov, (int(cx), int(cy)), r, col, -1, cv2.LINE_AA)

        # --- non-agent ability glyphs (dark circular badges, diamonds, etc.) ---
        for _ in range(int(rng.integers(0, 3))):
            cx, cy = pts[int(rng.integers(0, len(pts)))]
            r = float(rng.uniform(5.5, 8.0))
            kind = int(rng.integers(0, 4))
            col = [(40, 44, 48), (242, 242, 238), (250, 210, 70), (70, 200, 190), (220, 70, 76)][int(rng.integers(0, 5))]
            cv2.circle(ov, (int(cx), int(cy)), int(r + 1.5), (16, 18, 20), -1, cv2.LINE_AA)
            cv2.circle(ov, (int(cx), int(cy)), int(r), col, -1, cv2.LINE_AA)
            if kind == 0:  # concentric target
                cv2.circle(ov, (int(cx), int(cy)), max(2, int(r * 0.55)), (16, 18, 20), 1, cv2.LINE_AA)
                cv2.circle(ov, (int(cx), int(cy)), max(1, int(r * 0.2)), (16, 18, 20), -1, cv2.LINE_AA)
            elif kind == 1:  # white glyph
                cv2.line(ov, (int(cx - r * 0.5), int(cy)), (int(cx + r * 0.5), int(cy)), (24, 26, 30), 2, cv2.LINE_AA)
                cv2.line(ov, (int(cx), int(cy - r * 0.5)), (int(cx), int(cy + r * 0.5)), (24, 26, 30), 2, cv2.LINE_AA)
            elif kind == 2:  # small triangle
                tri = np.array([[int(cx), int(cy - r * 0.6)], [int(cx + r * 0.6), int(cy + r * 0.5)], [int(cx - r * 0.6), int(cy + r * 0.5)]], dtype=np.int32)
                cv2.fillConvexPoly(ov, tri, (24, 26, 30), cv2.LINE_AA)
            glyphs.append((cx, cy, r))

        # --- death X marks for dead players ---
        death_marks: list[tuple[float, float]] = []
        for p in players:
            if p["alive"]:
                continue
            cx, cy = p["x"], p["y"]
            death_marks.append((cx, cy))
            col = ATK_RGB if p["team"] == TEAM_ATK else DEF_RGB
            col = tuple(int(np.clip(c + rng.normal(0, 8), 0, 255)) for c in col)
            r = 4.6 * p["s_norm"]
            for (a0, b0, a1, b1) in ((cx - r, cy - r, cx + r, cy + r), (cx - r, cy + r, cx + r, cy - r)):
                cv2.line(ov, (int(a0), int(b0)), (int(a1), int(b1)), (16, 16, 18), 4, cv2.LINE_AA)
                cv2.line(ov, (int(a0), int(b0)), (int(a1), int(b1)), col, 2, cv2.LINE_AA)

        # --- planted Spike: yellow triangle with dark core ---
        if rng.random() < 0.72:
            cx, cy = pts[int(rng.integers(0, len(pts)))]
            cx += float(rng.uniform(-3, 3))
            cy += float(rng.uniform(-3, 3))
            r = 8.0 * float(rng.uniform(0.9, 1.12))
            spike_col = (int(np.clip(SPIKE_RGB[0] + rng.normal(0, 10), 0, 255)), int(np.clip(SPIKE_RGB[1] + rng.normal(0, 10), 0, 255)), int(np.clip(SPIKE_RGB[2] + rng.normal(0, 10), 0, 255)))
            tri = np.array([[int(cx), int(cy - r)], [int(cx + r * 1.02), int(cy + r * 0.78)], [int(cx - r * 1.02), int(cy + r * 0.78)]], dtype=np.int32)
            cv2.fillConvexPoly(ov, tri, (24, 24, 18), cv2.LINE_AA)
            tri_in = np.array([[int(cx), int(cy - r + 2.2)], [int(cx + r * 0.74), int(cy + r * 0.62)], [int(cx - r * 0.74), int(cy + r * 0.62)]], dtype=np.int32)
            cv2.fillConvexPoly(ov, tri_in, spike_col, cv2.LINE_AA)
            cv2.circle(ov, (int(cx), int(cy + 1)), max(2, int(r * 0.34)), (22, 24, 24), -1, cv2.LINE_AA)
            cv2.circle(ov, (int(cx), int(cy + 1)), max(1, int(r * 0.14)), spike_col, -1, cv2.LINE_AA)
            spike_xy = (cx, cy)

        img[:] = np.clip(ov, 0, 255).astype(np.uint8)
        return smokes, glyphs, spike_xy

    # -- main render -------------------------------------------------------
    def render(self, seed: int, *, map_name: str | None = None, debug_no_post: bool = False) -> dict[str, Any]:
        rng = np.random.default_rng(int(seed))
        size = self.size
        h_seed = (int(seed) * 2654435761 + 0x9E3779B9) & 0xFFFFFFFF
        crowd = (h_seed & 0xFF) < int(round(255.0 * float(np.clip(self.crowd_prob, 0.0, 1.0))))
        crowd_sep = 9.5 + 2.5 * (((h_seed >> 8) & 0xFF) / 255.0)  # 9.5..12.0 px at s=0.37
        if map_name is None:
            map_name = str(rng.choice(self.map_names, p=self.map_probs))
        map_rgba = self.maps[map_name]

        # --- geometry of the map inside the 420x420 crop ---
        if rng.random() < 0.88:
            rot_deg = 0.0
        else:
            rot_deg = float(rng.choice([90.0, 180.0, 270.0]))
        s = float(np.clip(rng.normal(0.385, 0.016), 0.345, 0.435))
        if rng.random() < 0.12:
            s = float(rng.uniform(0.33, 0.45))
        rot_jitter = float(np.clip(rng.normal(0.0, 0.55), -2.0, 2.0))
        if rot_deg != 0.0:
            rot_jitter = 0.0
        # native map centre lands near (tx+512*s, ty+512*s) with tx,ty ~ 38..41 (loud 38.5, prx 39.8)
        base_off = 39.0 + (s - 0.39) * 30.0
        tx = float(base_off + rng.uniform(-2.5, 3.0))
        ty = float(base_off + rng.uniform(-2.5, 3.0))
        if rng.random() < 0.08:
            tx += float(rng.uniform(-22, 22))
            ty += float(rng.uniform(-22, 22))
        rot_rad = math.radians(rot_deg + rot_jitter)
        cx, cy = tx + 512.0 * s, ty + 512.0 * s
        M = _affine_from_scale_rot(s, rot_rad, cx, cy)

        bg = self._background(rng).astype(np.float32)
        clean_raw, map_alpha = _warp_rgba(map_rgba, M, size)
        # map grade: grey gain + slight tint; real maps appear opaque-ish grey over the scene
        g_gain = float(rng.uniform(0.90, 1.10))
        tint = np.array([rng.uniform(0.97, 1.04), rng.uniform(0.97, 1.04), rng.uniform(0.99, 1.08)], dtype=np.float32)
        clean_rgb = np.clip(clean_raw * g_gain * tint[None, None, :] + rng.uniform(-5, 6), 0.0, 255.0).astype(np.float32)
        opacity = float(rng.uniform(0.76, 0.95))
        a_eff = (map_alpha * opacity)[..., None]
        # note clean_rgb is un-premultiplied; composite uses alpha of asset
        img = np.clip(bg * (1.0 - a_eff) + clean_rgb * a_eff, 0.0, 255.0).astype(np.uint8)

        # --- header, site labels ---
        self._draw_header(rng, img, map_name)
        self._draw_site_letters(rng, img, map_name, M, s)

        # --- walkable points on the map ---
        walk = self._walkable_points(map_alpha, 48, rng, edge_margin=11.0)
        if not walk:
            walk = [(float(rng.uniform(90, size - 90)), float(rng.uniform(90, size - 60))) for _ in range(48)]

        # --- roster / alive / positions ---
        atk = [str(a) for a in rng.choice(self.agent_names, size=5, replace=False)]
        dfn = [str(a) for a in rng.choice(self.agent_names, size=5, replace=False)]
        roster = [(a, TEAM_ATK) for a in atk] + [(a, TEAM_DEF) for a in dfn]
        # alive count skewed to 7..10 (YOLO real clips show 6..10 agent icons)
        n_alive = int(rng.choice([6, 7, 8, 9, 10], p=[0.08, 0.17, 0.25, 0.25, 0.25]))
        alive_idx = set(int(i) for i in rng.choice(10, size=n_alive, replace=False))
        alive_list = sorted(alive_idx)

        # sample positions: alive icons with min separation; dead players anywhere
        positions: list[tuple[float, float]] = [(0.0, 0.0)] * 10
        chosen: list[tuple[float, float]] = []
        for slot in range(10):
            if slot not in alive_idx:
                positions[slot] = (float(rng.uniform(70, size - 55)), float(rng.uniform(80, size - 35)))
                continue
            best: tuple[float, float] | None = None
            for attempt in range(80):
                cand = walk[int(rng.integers(0, len(walk)))]
                px, py = cand[0] + float(rng.uniform(-2.5, 2.5)), cand[1] + float(rng.uniform(-2.5, 2.5))
                min_sep = (crowd_sep if crowd else 15.5) * (s / 0.37) * (0.88 if attempt > 40 else 1.0)
                ok = True
                for qx, qy in chosen:
                    if (px - qx) ** 2 + (py - qy) ** 2 < min_sep * min_sep:
                        ok = False
                        break
                if ok:
                    best = (px, py)
                    break
            if best is None:
                best = walk[int(rng.integers(0, len(walk)))]
            positions[slot] = best
            chosen.append(best)

        # spectated player: either team, pale-gold ring, team-coloured wedge.  The white
        # ring hides the team colour, so the team channel must learn to read the facing
        # wedge; keep the spectated team balanced (a 82% defender prior made white-ring
        # attacker icons default to the DEF channel on real VODs).
        players: list[dict[str, Any]] = []
        alive_players = [i for i in range(10) if i in alive_idx]
        spec_slot = -1
        if rng.random() < 0.88 and alive_players:
            defs = [i for i in alive_players if roster[i][1] == TEAM_DEF]
            atks = [i for i in alive_players if roster[i][1] == TEAM_ATK]
            pool = defs if (defs and rng.random() < 0.50) or not atks else atks
            spec_slot = int(pool[int(rng.integers(0, len(pool)))])
        for slot, (agent, team) in enumerate(roster):
            px, py = positions[slot]
            ang = float(rng.uniform(-math.pi, math.pi))
            alive = slot in alive_idx
            players.append(
                {
                    "slot": slot,
                    "agent": agent,
                    "team": int(team),
                    "x": round(px, 2),
                    "y": round(py, 2),
                    "ang": round(ang, 4),
                    "alive": bool(alive),
                    "spectated": bool(slot == spec_slot),
                    "s_norm": s / 0.37,
                }
            )
        # dead slots: cluster deaths near a plausible spot (the sampled position is fine)
        for p in players:
            if not p["alive"]:
                p["x"] = round(float(rng.uniform(70, size - 50)), 2)
                p["y"] = round(float(rng.uniform(80, size - 30)), 2)

        # --- effects layer ---
        smokes, glyphs, spike_xy = self._draw_effects(rng, img, map_alpha, walk, players)

        # --- hard negatives: real loud/prx glyph decals + procedural decoy badges ---
        # Drawn after effects and before player icons (like real minimap ability glyphs,
        # which sit under the team-ringed portraits).
        decal_glyphs = self._paste_decals(img, rng, walk, players)
        decoy_glyphs = self._draw_decoys(img, rng, walk, players)

        # --- player icons (shuffled draw order; spectated last) ---
        order = [p for p in players if p["alive"]]
        order.sort(key=lambda p: (1 if p["spectated"] else 0, float(rng.random())))
        for p in order:
            self._draw_player_icon(
                img, rng, p["x"], p["y"], p["team"], p["agent"], p["ang"], p["spectated"], p["s_norm"], 0.0
            )

        # --- post-processing: photometric jitter, blur, noise, JPEG ---
        if not debug_no_post:
            obs = img.astype(np.float32)
            obs = (obs - 127.5) * float(rng.uniform(0.90, 1.10)) + 127.5 + float(rng.normal(0, 5.0))
            # saturation jitter
            sat = float(rng.uniform(0.86, 1.16))
            gray = obs.mean(axis=2, keepdims=True)
            obs = gray + (obs - gray) * sat
            if rng.random() < 0.5:
                gamma = float(rng.uniform(0.92, 1.08))
                obs = 255.0 * np.power(np.clip(obs, 0, 255) / 255.0, gamma)
            img = np.clip(obs, 0, 255).astype(np.uint8)
            sigma = float(rng.uniform(*self.blur_sigma))
            if rng.random() < 0.18:
                # emulate an upscaled 720p broadcast crop: downsample then upsample
                f = float(rng.uniform(0.72, 0.88))
                small = cv2.resize(img, (int(size * f), int(size * f)), interpolation=cv2.INTER_AREA)
                img = cv2.resize(small, (size, size), interpolation=cv2.INTER_LINEAR)
            if sigma > 0.05:
                img = cv2.GaussianBlur(img, (0, 0), sigma)
            noise_std = float(rng.uniform(0.4, 2.8))
            if noise_std > 0.05:
                img = np.clip(img.astype(np.float32) + rng.normal(0, noise_std, img.shape).astype(np.float32), 0, 255).astype(np.uint8)
            if rng.random() < self.jpeg_prob:
                q = int(rng.integers(52, 93))
                ok, enc = cv2.imencode(".jpg", cv2.cvtColor(img, cv2.COLOR_RGB2BGR), [int(cv2.IMWRITE_JPEG_QUALITY), q])
                if ok:
                    dec = cv2.imdecode(enc, cv2.IMREAD_COLOR)
                    if dec is not None:
                        img = cv2.cvtColor(dec, cv2.COLOR_BGR2RGB)

        label: dict[str, Any] = {
            "seed": int(seed),
            "width": size,
            "height": size,
            "map": map_name,
            "scale": round(s, 5),
            "tx": round(tx, 2),
            "ty": round(ty, 2),
            "rot_deg": round(rot_deg + rot_jitter, 3),
            "opacity": round(opacity, 3),
            "crowd": bool(crowd),
            "crowd_sep": round(crowd_sep, 2) if crowd else None,
            "players": [
                {
                    "slot": p["slot"], "agent": p["agent"], "team": p["team"], "x": p["x"], "y": p["y"],
                    "ang": p["ang"], "alive": p["alive"], "spectated": p["spectated"],
                }
                for p in players
            ],
            "spike": [round(spike_xy[0], 2), round(spike_xy[1], 2)] if spike_xy is not None else None,
            "smokes": [[round(x, 2), round(y, 2), round(r, 2)] for x, y, r in smokes],
            "deaths": [[p["x"], p["y"], p["team"]] for p in players if not p["alive"]],
            "glyphs": [[round(x, 2), round(y, 2), round(r, 2)] for x, y, r in glyphs],
            "decoy_glyphs": [[x, y, style] for x, y, style in decoy_glyphs],
            "decal_glyphs": [[x, y, name] for x, y, name in decal_glyphs],
        }
        return {"rgb": img, "label": label, "clean_rgb": clean_rgb, "map_alpha": map_alpha, "M": M}

    def render_7ch(self, seed: int, size: int = 128, **kw: Any) -> tuple[np.ndarray, np.ndarray, dict[str, Any]]:
        """Render and return (7ch float32 [7,size,size], obs rgb 420, label)."""
        out = self.render(seed, **kw)
        seven = rectify_7ch(out["rgb"], out["clean_rgb"], out["map_alpha"], size)
        return seven, out["rgb"], out["label"]


# ---------------------------------------------------------------------------
# Targets for the 2-channel team heatmap model
# ---------------------------------------------------------------------------


def draw_gaussian(plane: np.ndarray, cx: float, cy: float, sigma: float) -> None:
    """Max-blend a 2D Gaussian into ``plane`` at continuous pixel coordinate (cx, cy).

    The nearest pixel is snapped to exactly 1.0 so the CenterNet focal loss
    positive mask (``target >= 0.999``) has exactly one positive per centre even
    when the centre falls between pixels.
    """
    h, w = plane.shape
    iy, ix = int(np.clip(round(cy), 0, h - 1)), int(np.clip(round(cx), 0, w - 1))
    if float(cy) > -1.0 and float(cy) < h and float(cx) > -1.0 and float(cx) < w:
        plane[iy, ix] = 1.0
    r = max(1, int(math.ceil(3.0 * sigma)))
    x0, x1 = max(0, int(math.floor(cx)) - r), min(w, int(math.ceil(cx)) + r + 1)
    y0, y1 = max(0, int(math.floor(cy)) - r), min(h, int(math.ceil(cy)) + r + 1)
    if x1 <= x0 or y1 <= y0:
        return
    yy, xx = np.ogrid[y0:y1, x0:x1]
    g = np.exp(-((xx - cx) ** 2 + (yy - cy) ** 2) / (2.0 * sigma * sigma)).astype(np.float32)
    np.maximum(plane[y0:y1, x0:x1], g, out=plane[y0:y1, x0:x1])


def build_targets_2ch(label: dict[str, Any], size: int = 128, sigma: float = 3.0, sigma_obj: float = 3.0) -> dict[str, np.ndarray]:
    """Dense targets at model output resolution.

    * ``team_heatmap`` [2, size, size]: channel 0 = ATK (red), channel 1 = DEF (teal)
    * ``ring_target``  [size, size] int64: 0 ATK / 1 DEF / 2 white at alive centres, -100 elsewhere
    * ``view_target``  [3, size, size]: cos, sin, 1 at alive centres
    * ``spike_map``, ``deathx_map``, ``smoke_map`` [1, size, size]: gaussian centre targets
    """
    scale = float(size) / float(label["width"])
    hm = np.zeros((2, size, size), dtype=np.float32)
    ring = np.full((size, size), -100, dtype=np.int64)
    view = np.zeros((3, size, size), dtype=np.float32)
    spike = np.zeros((1, size, size), dtype=np.float32)
    death = np.zeros((1, size, size), dtype=np.float32)
    smoke = np.zeros((1, size, size), dtype=np.float32)

    for p in label["players"]:
        if not p["alive"]:
            continue
        cx = p["x"] * scale - 0.5
        cy = p["y"] * scale - 0.5
        team = int(p["team"])
        draw_gaussian(hm[team], cx, cy, sigma)
        ix = int(np.clip(round(cx), 0, size - 1))
        iy = int(np.clip(round(cy), 0, size - 1))
        ring_cls = RING_WHITE if p.get("spectated") else (RING_ATK if team == TEAM_ATK else RING_DEF)
        ring[iy, ix] = ring_cls
        view[0, iy, ix] = math.cos(float(p["ang"]))
        view[1, iy, ix] = math.sin(float(p["ang"]))
        view[2, iy, ix] = 1.0
    for d in label.get("deaths", []):
        draw_gaussian(death[0], d[0] * scale - 0.5, d[1] * scale - 0.5, sigma_obj)
    for s in label.get("smokes", []):
        draw_gaussian(smoke[0], s[0] * scale - 0.5, s[1] * scale - 0.5, sigma_obj)
    if label.get("spike") is not None:
        draw_gaussian(spike[0], label["spike"][0] * scale - 0.5, label["spike"][1] * scale - 0.5, sigma_obj)
    return {
        "team_heatmap": hm,
        "ring_target": ring,
        "view_target": view,
        "spike_map": spike,
        "deathx_map": death,
        "smoke_map": smoke,
    }


# ---------------------------------------------------------------------------
# CLI: preview grid + contract check
# ---------------------------------------------------------------------------


def _to_pil(rgb: np.ndarray) -> Image.Image:
    return Image.fromarray(np.clip(rgb, 0, 255).astype(np.uint8), "RGB")


def _draw_overlay(rgb: np.ndarray, label: dict[str, Any]) -> Image.Image:
    im = _to_pil(rgb).resize((FRAME * 2, FRAME * 2), Image.LANCZOS)
    dr = ImageDraw.Draw(im)
    for p in label["players"]:
        if not p["alive"]:
            continue
        col = (255, 70, 70) if p["team"] == TEAM_ATK else (70, 255, 240)
        if p.get("spectated"):
            col = (255, 240, 120)
        x, y = p["x"] * 2, p["y"] * 2
        dr.ellipse([x - 24, y - 24, x + 24, y + 24], outline=col, width=2)
        dr.text((x + 20, y - 28), f'{p["agent"]} {"ATK" if p["team"] == 0 else "DEF"}', fill=col)
    if label.get("spike") is not None:
        x, y = label["spike"][0] * 2, label["spike"][1] * 2
        dr.rectangle([x - 14, y - 14, x + 14, y + 14], outline=(255, 230, 60), width=2)
        dr.text((x + 16, y - 8), "spike", fill=(255, 230, 60))
    for d in label.get("deaths", []):
        dr.line([d[0] * 2 - 8, d[1] * 2 - 8, d[0] * 2 + 8, d[1] * 2 + 8], fill=(255, 120, 120), width=2)
        dr.line([d[0] * 2 - 8, d[1] * 2 + 8, d[0] * 2 + 8, d[1] * 2 - 8], fill=(255, 120, 120), width=2)
    return im


def preview_grid(renderer: RealAssetMinimapRenderer, seeds: list[int], out_path: Path, overlays: bool = True) -> None:
    tiles = []
    for seed in seeds:
        out = renderer.render(seed)
        tiles.append(_draw_overlay(out["rgb"], out["label"]) if overlays else _to_pil(out["rgb"]).resize((FRAME * 2, FRAME * 2), Image.LANCZOS))
    cols = min(4, len(tiles))
    rows = (len(tiles) + cols - 1) // cols
    tw, th = tiles[0].size
    grid = Image.new("RGB", (cols * tw, rows * th), (10, 10, 10))
    for i, t in enumerate(tiles):
        grid.paste(t, ((i % cols) * tw, (i // cols) * th))
    out_path.parent.mkdir(parents=True, exist_ok=True)
    grid.save(out_path)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Real-asset synthetic VALORANT minimap renderer (task-4).")
    ap.add_argument("--out", type=Path, default=Path("output/v2-synth/synth_preview"))
    ap.add_argument("--n", type=int, default=8)
    ap.add_argument("--seed", type=int, default=1000)
    ap.add_argument("--assets-dir", type=str, default=None)
    ap.add_argument("--frames-dir", type=str, default=None)
    ap.add_argument("--maps", nargs="*", default=None, help="restrict map assets (e.g. lotus fracture)")
    ap.add_argument("--no-post", action="store_true")
    ap.add_argument("--size7", type=int, default=128)
    args = ap.parse_args(argv)

    renderer = RealAssetMinimapRenderer(args.assets_dir, args.frames_dir, real_only_maps=args.maps, map_weights=None if args.maps is None else {m: 1.0 for m in args.maps})
    args.out.mkdir(parents=True, exist_ok=True)
    summary = []
    seeds = [args.seed + i for i in range(args.n)]
    preview_grid(renderer, seeds, args.out / "grid_overlay.png", overlays=True)
    preview_grid(renderer, seeds, args.out / "grid_raw.png", overlays=False)
    for i, seed in enumerate(seeds):
        out = renderer.render(seed, debug_no_post=args.no_post)
        seven = rectify_7ch(out["rgb"], out["clean_rgb"], out["map_alpha"], args.size7)
        tgt = build_targets_2ch(out["label"], args.size7)
        if i < 4:
            Image.fromarray(out["rgb"]).save(args.out / f"f_{seed:05d}.png")
            # 7ch channels visualisation
            ch = np.concatenate(
                [
                    np.clip(seven[0:3].transpose(1, 2, 0) * 255, 0, 255).astype(np.uint8),
                    np.clip(seven[3:6].transpose(1, 2, 0) * 255, 0, 255).astype(np.uint8),
                    np.repeat((seven[6:7].transpose(1, 2, 0) * 255).astype(np.uint8), 3, axis=2),
                ],
                axis=1,
            )
            Image.fromarray(ch).save(args.out / f"f_{seed:05d}_7ch_rgb_diff_alpha.png")
        summary.append(
            {
                "seed": seed,
                "map": out["label"]["map"],
                "alive": sum(1 for p in out["label"]["players"] if p["alive"]),
                "spike": out["label"]["spike"] is not None,
                "sevench_shape": list(seven.shape),
                "hm_max": float(tgt["team_heatmap"].max()),
            }
        )
    (args.out / "summary.json").write_text(json.dumps({"assets": {"maps": len(renderer.maps), "agents": len(renderer.agents), "donors": len(renderer.donors), "headers": len(renderer.headers)}, "frames": summary}, indent=1), encoding="utf-8")
    print(json.dumps({"out": str(args.out), "assets": {"maps": len(renderer.maps), "agents": len(renderer.agents), "donors": len(renderer.donors)}, "first": summary[0]}, indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
