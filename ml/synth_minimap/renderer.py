"""Synthetic observer-view VALORANT minimap renderer (DATA-002)."""

from __future__ import annotations

import json
import math
from dataclasses import asdict, dataclass, field
from typing import Literal

import cv2
import numpy as np

Team = Literal["atk", "def"]
RingType = Literal["atk", "def", "spectated_white"]
SmokeTeam = Literal["atk", "def", "neutral"]

RESOLUTIONS: dict[str, tuple[int, int]] = {"720p": (1280, 720), "1080p": (1920, 1080), "1440p": (2560, 1440)}
SIMULATED_MINIMAP_SIZES: dict[str, int] = {"720p": 172, "1080p": 258, "1440p": 344}
ROTATIONS: tuple[int, ...] = (0, 90, 180, 270)
DEFAULT_ATK_AGENTS: tuple[str, ...] = ("jett", "omen", "sova", "breach", "killjoy")
DEFAULT_DEF_AGENTS: tuple[str, ...] = ("raze", "viper", "fade", "kayo", "cypher")

ATK_RING_RGB = (235, 86, 86)
DEF_RING_RGB = (64, 212, 196)
SPECTATED_WHITE_RGB = (250, 250, 250)
SPIKE_PLANTED_RGB = (255, 65, 65)
SPIKE_CARRIED_RGB = (245, 212, 66)
SMOKE_COLORS_RGB: dict[SmokeTeam, tuple[int, int, int]] = {"atk": (148, 92, 118), "def": (72, 138, 132), "neutral": (126, 132, 144)}
AGENT_BADGE_COLORS_RGB: dict[str, tuple[int, int, int]] = {
    "jett": (128, 216, 255), "omen": (118, 98, 196), "sova": (76, 152, 232), "breach": (224, 136, 72), "killjoy": (245, 214, 78),
    "raze": (236, 112, 64), "viper": (82, 196, 116), "fade": (112, 118, 148), "kayo": (108, 178, 198), "cypher": (212, 206, 194),
}


def wrap_angle(angle_rad: float) -> float:
    return (angle_rad + math.pi) % (2.0 * math.pi) - math.pi


def rotate_uv_ccw(u: float, v: float, rotation_deg: int) -> tuple[float, float]:
    k = (rotation_deg // 90) % 4
    if k == 0:
        return u, v
    if k == 1:
        return v, 1.0 - u
    if k == 2:
        return 1.0 - u, 1.0 - v
    return 1.0 - v, u


def rotate_angle_ccw(angle_rad: float, rotation_deg: int) -> float:
    return wrap_angle(angle_rad - math.radians(rotation_deg))


@dataclass(frozen=True)
class PlayerLabel:
    slot: int
    agent: str
    team: Team
    u: float
    v: float
    view_angle_rad: float
    ring_type: RingType
    alive: bool

    def to_dict(self) -> dict[str, object]:
        return asdict(self)


@dataclass(frozen=True)
class SmokeDisc:
    u: float
    v: float
    radius: float
    team: SmokeTeam
    opacity: float

    def to_dict(self) -> dict[str, object]:
        return asdict(self)


@dataclass(frozen=True)
class DeathMarker:
    u: float
    v: float
    team: Team
    agent: str

    def to_dict(self) -> dict[str, object]:
        return asdict(self)


@dataclass(frozen=True)
class SpikeLabel:
    u: float
    v: float
    planted: bool

    def to_dict(self) -> dict[str, object]:
        return asdict(self)


@dataclass(frozen=True)
class MinimapLabel:
    seed: int
    map_name: str
    canvas_size: int
    resolution_name: str
    resolution: tuple[int, int]
    simulated_crop_px: int
    rotation_deg: int
    players: list[PlayerLabel]
    spike_pos: SpikeLabel | None
    smoke_discs: list[SmokeDisc]
    death_xs: list[DeathMarker]

    def to_dict(self) -> dict[str, object]:
        return {
            "seed": self.seed, "map_name": self.map_name, "canvas_size": self.canvas_size,
            "resolution_name": self.resolution_name, "resolution": list(self.resolution),
            "simulated_crop_px": self.simulated_crop_px, "rotation_deg": self.rotation_deg,
            "players": [p.to_dict() for p in self.players],
            "spike_pos": self.spike_pos.to_dict() if self.spike_pos is not None else None,
            "smoke_discs": [s.to_dict() for s in self.smoke_discs],
            "death_xs": [d.to_dict() for d in self.death_xs],
        }

    def to_json(self, indent: int = 2) -> str:
        return json.dumps(self.to_dict(), indent=indent)


@dataclass(frozen=True)
class RenderedFrame:
    rgb: np.ndarray
    background_rgb: np.ndarray
    map_alpha: np.ndarray
    label: MinimapLabel


@dataclass(frozen=True)
class RandomizationConfig:
    enable_photometric_jitter: bool = True
    enable_compression_noise: bool = True
    enable_resolution_scaling: bool = True
    enable_rotation: bool = True
    enable_view_cones: bool = True
    enable_smokes: bool = True
    enable_death_xs: bool = True
    enable_spike: bool = True
    spectated_white_prob: float = 0.95
    stack_prob: float = 0.65
    stack_size_range: tuple[int, int] = (2, 4)
    stack_spread: float = 0.018
    dead_count_range: tuple[int, int] = (0, 4)
    smoke_count_range: tuple[int, int] = (0, 4)
    smoke_radius_range: tuple[float, float] = (0.045, 0.085)
    smoke_opacity_range: tuple[float, float] = (0.55, 0.88)
    cone_length_range: tuple[float, float] = (0.065, 0.145)
    cone_half_fov_deg_range: tuple[float, float] = (22.0, 42.0)
    cone_opacity_range: tuple[float, float] = (0.14, 0.30)
    gamma_range: tuple[float, float] = (0.82, 1.22)
    brightness_range: tuple[float, float] = (-18.0, 18.0)
    contrast_range: tuple[float, float] = (0.85, 1.18)
    saturation_range: tuple[float, float] = (0.75, 1.28)
    gaussian_noise_std_range: tuple[float, float] = (0.0, 4.5)
    jpeg_quality_range: tuple[int, int] = (45, 95)
    resolutions: tuple[str, ...] = ("720p", "1080p", "1440p")
    rotations: tuple[int, ...] = field(default_factory=lambda: ROTATIONS)


def generate_procedural_minimap(size: int = 512, seed: int = 0) -> tuple[np.ndarray, np.ndarray]:
    rng = np.random.default_rng(seed)
    rgb = np.full((size, size, 3), (20, 26, 33), dtype=np.uint8)
    s = float(size)

    def rect_pts(x0: float, y0: float, x1: float, y1: float) -> np.ndarray:
        return np.array([[int(x0 * s), int(y0 * s)], [int(x1 * s), int(y0 * s)], [int(x1 * s), int(y1 * s)], [int(x0 * s), int(y1 * s)]], dtype=np.int32)

    jitter = float(rng.uniform(-0.02, 0.02))
    mask_u8 = np.zeros((size, size), dtype=np.uint8)
    for poly in [
        rect_pts(0.30, 0.08, 0.70, 0.22), rect_pts(0.28, 0.78, 0.72, 0.92),
        rect_pts(0.10, 0.26 + jitter, 0.34, 0.56 + jitter), rect_pts(0.66, 0.26 - jitter, 0.90, 0.56 - jitter),
        rect_pts(0.42, 0.34, 0.58, 0.66), rect_pts(0.16, 0.54, 0.32, 0.80), rect_pts(0.68, 0.54, 0.84, 0.80),
        rect_pts(0.18, 0.14, 0.36, 0.28), rect_pts(0.64, 0.14, 0.82, 0.28), rect_pts(0.32, 0.42, 0.68, 0.54),
        rect_pts(0.44, 0.20, 0.56, 0.38), rect_pts(0.44, 0.62, 0.56, 0.80),
    ]:
        cv2.fillPoly(mask_u8, [poly], 255)
    rgb[mask_u8 > 0] = (56, 66, 76)
    contours, _ = cv2.findContours(mask_u8, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    cv2.drawContours(rgb, contours, -1, (146, 158, 170), thickness=max(1, int(size * 0.004)), lineType=cv2.LINE_AA)
    return rgb, np.clip(mask_u8.astype(np.float32) / 255.0, 0.0, 1.0)


def _sample_walkable_uv(rng: np.random.Generator, map_alpha: np.ndarray, margin: float = 0.06) -> tuple[float, float]:
    h, w = map_alpha.shape
    for _ in range(200):
        u, v = float(rng.uniform(margin, 1.0 - margin)), float(rng.uniform(margin, 1.0 - margin))
        if map_alpha[min(h - 1, max(0, int(v * h))), min(w - 1, max(0, int(u * w)))] > 0.5:
            return u, v
    ys, xs = np.where(map_alpha > 0.5)
    idx = int(rng.integers(0, len(xs)))
    return float((xs[idx] + 0.5) / w), float((ys[idx] + 0.5) / h)


def _clamp_uv(u: float, v: float, margin: float = 0.04) -> tuple[float, float]:
    return float(np.clip(u, margin, 1.0 - margin)), float(np.clip(v, margin, 1.0 - margin))


def _draw_view_cone(canvas: np.ndarray, p: PlayerLabel, length_norm: float, half_fov_rad: float, opacity: float) -> None:
    h, w = canvas.shape[:2]
    cx, cy, r = p.u * w, p.v * h, length_norm * min(h, w)
    pts = [(int(round(cx)), int(round(cy)))]
    for ang in np.linspace(p.view_angle_rad - half_fov_rad, p.view_angle_rad + half_fov_rad, 12):
        pts.append((int(round(cx + math.cos(float(ang)) * r)), int(round(cy + math.sin(float(ang)) * r))))
    color = SPECTATED_WHITE_RGB if p.ring_type == "spectated_white" else (ATK_RING_RGB if p.team == "atk" else DEF_RING_RGB)
    ov = canvas.copy()
    cv2.fillConvexPoly(ov, np.array(pts, dtype=np.int32), color, lineType=cv2.LINE_AA)
    cv2.addWeighted(ov, opacity, canvas, 1.0 - opacity, 0.0, dst=canvas)


def _draw_spike(canvas: np.ndarray, s: SpikeLabel) -> None:
    h, w = canvas.shape[:2]
    cx, cy, r = int(round(s.u * w)), int(round(s.v * h)), max(4, int(round(min(h, w) * 0.015)))
    color = SPIKE_PLANTED_RGB if s.planted else SPIKE_CARRIED_RGB
    if s.planted:
        cv2.circle(canvas, (cx, cy), int(r * 1.9), color, 1, cv2.LINE_AA)
    d = np.array([[cx, cy - r], [cx + r, cy], [cx, cy + r], [cx - r, cy]], dtype=np.int32)
    cv2.fillConvexPoly(canvas, d, color, lineType=cv2.LINE_AA)


def _draw_death_x(canvas: np.ndarray, m: DeathMarker) -> None:
    h, w = canvas.shape[:2]
    cx, cy, half = int(round(m.u * w)), int(round(m.v * h)), max(4, int(round(min(h, w) * 0.013)))
    color = ATK_RING_RGB if m.team == "atk" else DEF_RING_RGB
    for p1, p2 in [((cx - half, cy - half), (cx + half, cy + half)), ((cx - half, cy + half), (cx + half, cy - half))]:
        cv2.line(canvas, p1, p2, (12, 12, 12), 3, cv2.LINE_AA)
        cv2.line(canvas, p1, p2, color, 1, cv2.LINE_AA)


def _draw_smoke_disc(canvas: np.ndarray, s: SmokeDisc) -> None:
    h, w = canvas.shape[:2]
    cx, cy, r = s.u * w, s.v * h, max(4.0, s.radius * min(h, w))
    x0, x1 = max(0, int(math.floor(cx - r - 2))), min(w, int(math.ceil(cx + r + 2)))
    y0, y1 = max(0, int(math.floor(cy - r - 2))), min(h, int(math.ceil(cy + r + 2)))
    if x1 <= x0 or y1 <= y0:
        return
    yy, xx = np.ogrid[y0:y1, x0:x1]
    dist = np.sqrt((xx - cx) ** 2 + (yy - cy) ** 2)
    alpha = (np.clip((r - dist) / max(1.0, r * 0.22), 0.0, 1.0) * s.opacity * (dist <= r))[..., None].astype(np.float32)
    sc = np.array(SMOKE_COLORS_RGB[s.team], dtype=np.float32)
    canvas[y0:y1, x0:x1] = np.clip(canvas[y0:y1, x0:x1].astype(np.float32) * (1.0 - alpha) + sc * alpha, 0, 255).astype(np.uint8)


def _draw_player_icon(canvas: np.ndarray, p: PlayerLabel) -> None:
    h, w = canvas.shape[:2]
    cx, cy = int(round(p.u * w)), int(round(p.v * h))
    outer_r = max(6, int(round(min(h, w) * 0.022)))
    inner_r = max(4, outer_r - max(2, outer_r // 4))
    badge = AGENT_BADGE_COLORS_RGB.get(p.agent, (180, 180, 180))
    ring = SPECTATED_WHITE_RGB if p.ring_type == "spectated_white" else (ATK_RING_RGB if p.team == "atk" else DEF_RING_RGB)
    cv2.circle(canvas, (cx, cy), outer_r, (18, 22, 26), -1, cv2.LINE_AA)
    cv2.circle(canvas, (cx, cy), inner_r, badge, -1, cv2.LINE_AA)
    cv2.circle(canvas, (cx, cy), outer_r, ring, max(2, int(outer_r * 0.25)), cv2.LINE_AA)
    tx, ty = int(round(cx + math.cos(p.view_angle_rad) * (outer_r + 2))), int(round(cy + math.sin(p.view_angle_rad) * (outer_r + 2)))
    cv2.circle(canvas, (tx, ty), max(1, outer_r // 4), ring, -1, cv2.LINE_AA)


def _apply_jitter_and_compression(rgb: np.ndarray, rng: np.random.Generator, cfg: RandomizationConfig, crop_px: int) -> np.ndarray:
    h, w = rgb.shape[:2]
    out = rgb
    if cfg.enable_photometric_jitter:
        f = np.clip(out.astype(np.float32) * float(rng.uniform(*cfg.contrast_range)) + float(rng.uniform(*cfg.brightness_range)), 0, 255)
        f = np.power(f / 255.0, 1.0 / max(float(rng.uniform(*cfg.gamma_range)), 1e-3)) * 255.0
        hsv = cv2.cvtColor(np.clip(f, 0, 255).astype(np.uint8), cv2.COLOR_RGB2HSV).astype(np.float32)
        hsv[..., 1] = np.clip(hsv[..., 1] * float(rng.uniform(*cfg.saturation_range)), 0, 255)
        out = cv2.cvtColor(hsv.astype(np.uint8), cv2.COLOR_HSV2RGB)
    if cfg.enable_resolution_scaling and crop_px != w:
        out = cv2.resize(out, (crop_px, crop_px), interpolation=cv2.INTER_AREA if crop_px < w else cv2.INTER_LINEAR)
    if cfg.enable_compression_noise:
        std = float(rng.uniform(*cfg.gaussian_noise_std_range))
        if std > 0:
            out = np.clip(out.astype(np.float32) + rng.normal(0, std, out.shape).astype(np.float32), 0, 255).astype(np.uint8)
        ok, enc = cv2.imencode(".jpg", cv2.cvtColor(out, cv2.COLOR_RGB2BGR), [int(cv2.IMWRITE_JPEG_QUALITY), int(rng.integers(*cfg.jpeg_quality_range))])
        if ok:
            dec = cv2.imdecode(enc, cv2.IMREAD_COLOR)
            if dec is not None:
                out = cv2.cvtColor(dec, cv2.COLOR_BGR2RGB)
    if out.shape[:2] != (h, w):
        out = cv2.resize(out, (w, h), interpolation=cv2.INTER_LINEAR)
    return out


class ObserverMinimapRenderer:
    def __init__(
        self,
        canvas_size: int = 512,
        *,
        map_name: str = "procedural_ascent_like",
        background_rgba: np.ndarray | None = None,
        atk_agents: tuple[str, ...] = DEFAULT_ATK_AGENTS,
        def_agents: tuple[str, ...] = DEFAULT_DEF_AGENTS,
        config: RandomizationConfig | None = None,
        base_seed: int = 42,
    ) -> None:
        self.canvas_size = canvas_size
        self.map_name = map_name
        self.atk_agents = atk_agents
        self.def_agents = def_agents
        self.config = config or RandomizationConfig()
        self.base_seed = base_seed
        if background_rgba is not None:
            resized = cv2.resize(background_rgba, (canvas_size, canvas_size), interpolation=cv2.INTER_AREA)
            self._base_bg_rgb = resized[..., :3].astype(np.uint8)
            self._base_map_alpha = resized[..., 3].astype(np.float32) / 255.0
        else:
            self._base_bg_rgb, self._base_map_alpha = generate_procedural_minimap(canvas_size, base_seed)

    def render(self, seed: int | None = None, *, rotation_deg: int | None = None, resolution_name: str | None = None, force_stack: bool = False) -> RenderedFrame:
        actual_seed = self.base_seed if seed is None else int(seed)
        rng = np.random.default_rng(actual_seed)
        cfg = self.config
        rot_deg = int(rng.choice(cfg.rotations)) if (rotation_deg is None and cfg.enable_rotation) else (rotation_deg or 0)
        res_name = str(rng.choice(cfg.resolutions)) if (resolution_name is None and cfg.enable_resolution_scaling) else (resolution_name or "1080p")
        sim_crop_px = SIMULATED_MINIMAP_SIZES[res_name]

        roster: list[tuple[str, Team]] = [(a, "atk") for a in self.atk_agents] + [(a, "def") for a in self.def_agents]
        dead_indices: set[int] = set()
        if cfg.enable_death_xs:
            n_dead = min(8, int(rng.integers(cfg.dead_count_range[0], cfg.dead_count_range[1] + 1)))
            if n_dead > 0:
                dead_indices = set(int(i) for i in rng.choice(10, size=n_dead, replace=False))
        alive_indices = [i for i in range(10) if i not in dead_indices]
        spectated_idx = int(rng.choice(alive_indices)) if (alive_indices and float(rng.random()) < cfg.spectated_white_prob) else None

        positions = [_sample_walkable_uv(rng, self._base_map_alpha) for _ in range(10)]
        if len(alive_indices) >= 2 and (force_stack or float(rng.random()) < cfg.stack_prob):
            k = min(len(alive_indices), int(rng.integers(cfg.stack_size_range[0], cfg.stack_size_range[1] + 1)))
            members = [int(i) for i in rng.choice(alive_indices, size=k, replace=False)]
            au, av = positions[members[0]]
            for mi in members[1:]:
                du, dv = rng.normal(0.0, cfg.stack_spread, size=2)
                positions[mi] = _clamp_uv(au + float(du), av + float(dv))

        players_u: list[PlayerLabel] = []
        deaths_u: list[DeathMarker] = []
        for slot, (agent, team) in enumerate(roster):
            u, v = positions[slot]
            ang = float(rng.uniform(-math.pi, math.pi))
            alive = slot not in dead_indices
            ring: RingType = "spectated_white" if (slot == spectated_idx and alive) else team
            players_u.append(PlayerLabel(slot, agent, team, u, v, ang, ring, alive))
            if not alive:
                deaths_u.append(DeathMarker(u, v, team, agent))

        spike_u: SpikeLabel | None = None
        if cfg.enable_spike:
            alive_atk = [p for p in players_u if p.team == "atk" and p.alive]
            if alive_atk and float(rng.random()) < 0.6:
                c = alive_atk[int(rng.integers(0, len(alive_atk)))]
                spike_u = SpikeLabel(c.u, c.v, False)
            else:
                su, sv = _sample_walkable_uv(rng, self._base_map_alpha)
                spike_u = SpikeLabel(su, sv, True)

        smokes_u: list[SmokeDisc] = []
        if cfg.enable_smokes:
            for _ in range(int(rng.integers(cfg.smoke_count_range[0], cfg.smoke_count_range[1] + 1))):
                su, sv = _sample_walkable_uv(rng, self._base_map_alpha)
                smokes_u.append(SmokeDisc(su, sv, float(rng.uniform(*cfg.smoke_radius_range)), str(rng.choice(("atk", "def", "neutral"))), float(rng.uniform(*cfg.smoke_opacity_range))))  # type: ignore[arg-type]

        canvas = self._base_bg_rgb.copy()
        if cfg.enable_view_cones:
            for p in players_u:
                if p.alive:
                    _draw_view_cone(canvas, p, float(rng.uniform(*cfg.cone_length_range)), math.radians(float(rng.uniform(*cfg.cone_half_fov_deg_range))), float(rng.uniform(*cfg.cone_opacity_range)))
        for d in deaths_u:
            _draw_death_x(canvas, d)
        for s in smokes_u:
            _draw_smoke_disc(canvas, s)
        if spike_u is not None:
            _draw_spike(canvas, spike_u)
        for p in sorted([p for p in players_u if p.alive], key=lambda x: 1 if x.ring_type == "spectated_white" else 0):
            _draw_player_icon(canvas, p)

        k_rot = (rot_deg // 90) % 4
        rgb_rot = np.ascontiguousarray(np.rot90(canvas, k=k_rot))
        bg_rot = np.ascontiguousarray(np.rot90(self._base_bg_rgb, k=k_rot))
        alpha_rot = np.ascontiguousarray(np.rot90(self._base_map_alpha, k=k_rot))
        rgb_rot = _apply_jitter_and_compression(rgb_rot, rng, cfg, sim_crop_px)

        players_r = [PlayerLabel(p.slot, p.agent, p.team, *rotate_uv_ccw(p.u, p.v, rot_deg), rotate_angle_ccw(p.view_angle_rad, rot_deg), p.ring_type, p.alive) for p in players_u]
        deaths_r = [DeathMarker(*rotate_uv_ccw(d.u, d.v, rot_deg), d.team, d.agent) for d in deaths_u]
        smokes_r = [SmokeDisc(*rotate_uv_ccw(s.u, s.v, rot_deg), s.radius, s.team, s.opacity) for s in smokes_u]
        spike_r = SpikeLabel(*rotate_uv_ccw(spike_u.u, spike_u.v, rot_deg), spike_u.planted) if spike_u is not None else None

        label = MinimapLabel(actual_seed, self.map_name, self.canvas_size, res_name, RESOLUTIONS[res_name], sim_crop_px, rot_deg, players_r, spike_r, smokes_r, deaths_r)
        return RenderedFrame(rgb=rgb_rot, background_rgb=bg_rot, map_alpha=alpha_rot, label=label)
