#!/usr/bin/env python3
"""Fetch and normalize Valorant spec snapshots for vlreplay v2 (internal/spec.FSStore).

Uses Python 3.11+ standard library only (zero external dependencies).
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import re
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any

DEFAULT_BASE_URL = "https://valorant.gs/api/v1/"
DEFAULT_BUILD = "13.11.00.6022148"
DEFAULT_TIMEOUT = 15.0
SCHEMA_VERSION = "1"
USER_AGENT = "vlreplay-fetch-spec/1.0 (+https://github.com/sitne/vlreplay)"

DEFAULT_RULES: dict[str, Any] = {
    "spike": {
        "plant_time_sec": 4,
        "defuse_time_sec": 7,
        "defuse_half_sec": 3.5,
        "detonate_time_sec": 45,
        "blast_radius": 2800,
        "kill_radius": 2000,
    },
    "game": {
        "round_time_sec": 100,
        "buy_time_sec": 30,
        "post_round_time_sec": 7,
        "regulation_rounds": 24,
        "max_rounds": 0,
        "overtime_round_cap": 0,
    },
}

_NON_ALNUM_RE = re.compile(r"[^a-z0-9]+")


def rfc3339_now() -> str:
    return dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def slugify(value: str) -> str:
    return _NON_ALNUM_RE.sub("-", value.strip().lower()).strip("-")


def pick(mapping: dict[str, Any], *keys: str, default: Any = None) -> Any:
    for key in keys:
        if key in mapping and mapping[key] is not None:
            return mapping[key]
    return default


def as_float(value: Any, default: float = 0.0) -> float:
    if isinstance(value, bool):
        return default
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        try:
            return float(value.strip())
        except ValueError:
            return default
    return default


def as_int(value: Any, default: int = 0) -> int:
    if isinstance(value, bool):
        return default
    if isinstance(value, int):
        return value
    if isinstance(value, float):
        return int(value)
    if isinstance(value, str):
        try:
            return int(float(value.strip()))
        except ValueError:
            return default
    return default


def as_str(value: Any, default: str = "") -> str:
    return default if value is None else str(value)


def to_vec3(loc: Any) -> list[float]:
    if isinstance(loc, (list, tuple)):
        return [
            as_float(loc[0]) if len(loc) > 0 else 0.0,
            as_float(loc[1]) if len(loc) > 1 else 0.0,
            as_float(loc[2]) if len(loc) > 2 else 0.0,
        ]
    if isinstance(loc, dict):
        return [
            as_float(pick(loc, "x", default=0.0)),
            as_float(pick(loc, "y", default=0.0)),
            as_float(pick(loc, "z", default=0.0)),
        ]
    return [0.0, 0.0, 0.0]


def unwrap_list(payload: Any, *candidate_keys: str) -> list[dict[str, Any]]:
    if isinstance(payload, list):
        return [item for item in payload if isinstance(item, dict)]
    if isinstance(payload, dict):
        for key in (*candidate_keys, "data", "items", "results"):
            nested = payload.get(key)
            if isinstance(nested, list):
                return [item for item in nested if isinstance(item, dict)]
            if isinstance(nested, dict):
                for inner_key in (*candidate_keys, "items", "results"):
                    inner = nested.get(inner_key)
                    if isinstance(inner, list):
                        return [item for item in inner if isinstance(item, dict)]
    return []


def join_url(base_url: str, endpoint: str) -> str:
    base = base_url if base_url.endswith("/") else f"{base_url}/"
    return urllib.parse.urljoin(base, endpoint.lstrip("/"))


def fetch_json(url: str, timeout: float) -> Any:
    req = urllib.request.Request(
        url,
        headers={"User-Agent": USER_AGENT, "Accept": "application/json"},
        method="GET",
    )
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8")
    return json.loads(raw)


def fetch_first_available(
    base_url: str,
    endpoints: tuple[str, ...],
    timeout: float,
    *,
    required: bool = True,
) -> tuple[str | None, Any]:
    errors: list[str] = []
    for ep in endpoints:
        url = join_url(base_url, ep)
        try:
            return url, fetch_json(url, timeout)
        except (urllib.error.HTTPError, urllib.error.URLError, TimeoutError, json.JSONDecodeError, UnicodeDecodeError) as exc:
            errors.append(f"{url}: {exc}")
    if required:
        raise RuntimeError("Failed to fetch required endpoint(s):\n  " + "\n  ".join(errors))
    return None, None


def normalize_map(raw: dict[str, Any]) -> dict[str, Any]:
    display_name = as_str(pick(raw, "display_name", "displayName", "name", default=""))
    slug = as_str(pick(raw, "slug", "id", default="")) or slugify(display_name)
    raw_t = pick(raw, "transform", "minimapTransform", "minimap_transform")
    tsrc = raw_t if isinstance(raw_t, dict) else raw
    callouts = []
    for c in pick(raw, "callouts", default=[]) or []:
        if isinstance(c, dict):
            loc = pick(c, "location", "position", "pos")
            if loc is None and ("x" in c or "y" in c):
                loc = [c.get("x", 0.0), c.get("y", 0.0), c.get("z", 0.0)]
            callouts.append({
                "region_name": as_str(pick(c, "region_name", "regionName", "name", default="")),
                "super_region_name": as_str(pick(c, "super_region_name", "superRegionName", "super_region", "super", default="")),
                "location": to_vec3(loc if loc is not None else [0, 0, 0]),
            })
    markers = []
    raw_markers = pick(raw, "markers", "sites", default=[])
    if isinstance(raw_markers, dict):
        for kind, items in raw_markers.items():
            if not isinstance(items, list):
                continue
            for m in items:
                if not isinstance(m, dict):
                    continue
                loc = pick(m, "position", "location", "pos")
                if loc is None and ("x" in m or "y" in m):
                    loc = [m.get("x", 0.0), m.get("y", 0.0), m.get("z", 0.0)]
                name = as_str(pick(m, "label", "name", "display_name", "displayName", default=""))
                site = as_str(pick(m, "site", default=""))
                if not site and kind in ("site", "siteLabel") and name:
                    for cand in ("A", "B", "C"):
                        if name.endswith(f"_{cand}") or name == cand:
                            site = cand
                            break
                markers.append({
                    "id": as_str(pick(m, "id", "uuid", "name", default="")),
                    "kind": as_str(kind),
                    "label": name,
                    "site": site,
                    "link_id": as_str(pick(m, "link_id", "linkId", default="")),
                    "target_id": as_str(pick(m, "target_id", "targetId", default="")),
                    "one_way": bool(pick(m, "one_way", "oneWay", default=False)),
                    "position": to_vec3(loc if loc is not None else [0, 0, 0]),
                    "radius": as_float(pick(m, "radius", default=0.0)),
                })
    elif isinstance(raw_markers, list):
        for m in raw_markers:
            if isinstance(m, dict):
                markers.append({
                    "id": as_str(pick(m, "id", "uuid", default="")),
                    "kind": as_str(pick(m, "kind", "type", "category", default="")),
                    "label": as_str(pick(m, "label", "name", "display_name", "displayName", default="")),
                    "site": as_str(pick(m, "site", default="")),
                    "link_id": as_str(pick(m, "link_id", "linkId", default="")),
                    "target_id": as_str(pick(m, "target_id", "targetId", default="")),
                    "one_way": bool(pick(m, "one_way", "oneWay", default=False)),
                    "position": to_vec3(pick(m, "position", "location", "pos", default=[0, 0, 0])),
                    "radius": as_float(pick(m, "radius", default=0.0)),
                })
    return {
        "slug": slugify(slug) if slug else slugify(display_name),
        "display_name": display_name or slug.title(),
        "uuid": as_str(pick(raw, "uuid", "guid", "mapId", "id", default="")),
        "asset_path": as_str(pick(raw, "asset_path", "assetPath", "mapUrl", "path", default="")),
        "coordinates": as_str(pick(raw, "coordinates", default="")),
        "minimap_path": as_str(pick(raw, "minimap_path", "minimapPath", "minimap", "displayIcon", "display_icon", default="")),
        "transform": {
            "x_multiplier": as_float(pick(tsrc, "x_multiplier", "xMultiplier", default=0.0)),
            "y_multiplier": as_float(pick(tsrc, "y_multiplier", "yMultiplier", default=0.0)),
            "x_add": as_float(pick(tsrc, "x_add", "xAdd", "xScalarToAdd", default=0.0)),
            "y_add": as_float(pick(tsrc, "y_add", "yAdd", "yScalarToAdd", default=0.0)),
        },
        "callouts": callouts,
        "markers": markers,
    }


def normalize_agent(raw: dict[str, Any]) -> dict[str, Any]:
    display_name = as_str(pick(raw, "display_name", "displayName", "name", default=""))
    slug = as_str(pick(raw, "slug", "developerName", "id", default="")) or slugify(display_name)
    raw_role = pick(raw, "role", default="")
    role = as_str(pick(raw_role, "display_name", "displayName", "name", default="")) if isinstance(raw_role, dict) else as_str(raw_role)
    abilities = []
    for a in pick(raw, "abilities", default=[]) or []:
        if not isinstance(a, dict):
            continue
        internals = a.get("internals") if isinstance(a.get("internals"), dict) else {}
        cooldown = as_float(pick(a, "cooldown_sec", "cooldownSec", "cooldown", default=0.0))
        if cooldown == 0.0:
            for v in internals.get("values") or []:
                if isinstance(v, dict) and v.get("key") == "CooldownSeconds":
                    cooldown = as_float(v.get("value"), 0.0)
                    break
        abilities.append({
            "slot": as_str(pick(a, "slot", "abilitySlot", "key", default="") or pick(internals, "slot", default="")),
            "display_name": as_str(pick(a, "display_name", "displayName", "name", default="") or pick(internals, "equippable", default="")),
            "description": as_str(pick(a, "description", "desc", default="")),
            "icon_path": as_str(pick(a, "icon_path", "iconPath", "icon", "displayIcon", "display_icon", default="")),
            "cost": as_int(pick(a, "cost", "credits", default=0) if pick(a, "cost", "credits") is not None else pick(internals, "cost", default=0)),
            "max_charges": as_int(pick(a, "max_charges", "maxCharges", "charges", default=0) if pick(a, "max_charges", "maxCharges", "charges") is not None else pick(internals, "maxCharges", default=0)),
            "cooldown_sec": cooldown,
        })
    return {
        "slug": slugify(slug) if slug else slugify(display_name),
        "display_name": display_name or slug.title(),
        "uuid": as_str(pick(raw, "uuid", "guid", "characterId", "id", default="")),
        "role": role,
        "description": as_str(pick(raw, "description", "desc", default="")),
        "icon_path": as_str(pick(raw, "icon_path", "iconPath", "icon", "displayIcon", "display_icon", default="")),
        "abilities": abilities,
    }


def build_offline_fixture(build: str) -> tuple[dict[str, Any], dict[str, Any], dict[str, Any], dict[str, Any]]:
    meta = {
        "schema_version": SCHEMA_VERSION,
        "build": build,
        "source": "offline-fixture",
        "fetched_at": rfc3339_now(),
    }
    maps = {
        "maps": [
            {
                "slug": "ascent",
                "display_name": "Ascent",
                "uuid": "7eaecc1b-4337-bbf6-6ab9-04b8f06b3319",
                "asset_path": "/Game/Maps/Ascent/Ascent",
                "coordinates": "45°26'BF\"N,12°20'Q\"E",
                "minimap_path": "maps/ascent/minimap.png",
                "transform": {"x_multiplier": 0.00007, "y_multiplier": -0.00007, "x_add": 0.813895, "y_add": 0.573242},
                "callouts": [
                    {"region_name": "Site", "super_region_name": "A", "location": [6153.585, -6626.2114, 0]},
                    {"region_name": "Site", "super_region_name": "B", "location": [-2344.065, -7548.511, 0]},
                ],
                "markers": [
                    {"id": "site_a", "kind": "site", "label": "A Site", "site": "A", "position": [6153.585, -6626.2114, 0], "radius": 900},
                ],
            },
            {
                "slug": "bind",
                "display_name": "Bind",
                "uuid": "2c9d57ec-4431-9c5e-2939-8f9ef6dd5cba",
                "asset_path": "/Game/Maps/Duality/Duality",
                "coordinates": "34°2'A\"N,6°51'Z\"W",
                "minimap_path": "maps/bind/minimap.png",
                "transform": {"x_multiplier": 0.000059, "y_multiplier": -0.000059, "x_add": 0.576941, "y_add": 0.967566},
                "callouts": [
                    {"region_name": "Lamps", "super_region_name": "A", "location": [10935, 3050, 420]},
                ],
                "markers": [
                    {"id": "tp_a_in", "kind": "teleporter", "label": "A Short TP", "site": "A", "link_id": "tp_ab", "target_id": "tp_b_out", "one_way": True, "position": [6850, 250, 200], "radius": 180},
                    {"id": "tp_b_out", "kind": "teleporter", "label": "B Long Exit", "site": "B", "link_id": "tp_ab", "one_way": True, "position": [2200, -4900, 200], "radius": 180},
                ],
            },
        ]
    }
    agents = {
        "agents": [
            {"slug": "omen", "display_name": "Omen", "uuid": "8e253930-4c05-31dd-1b6c-968525494517", "role": "Controller", "description": "A phantom of a memory.", "icon_path": "agents/omen/icon.png", "abilities": [{"slot": "E", "display_name": "Dark Cover", "description": "Cast a shadow orb.", "icon_path": "", "cost": 150, "max_charges": 2, "cooldown_sec": 30.0}]},
            {"slug": "jett", "display_name": "Jett", "uuid": "add6443a-41bd-e414-f6ad-e58d267f4e95", "role": "Duelist", "description": "Agile duelist.", "icon_path": "agents/jett/icon.png", "abilities": [{"slot": "E", "display_name": "Tailwind", "description": "Dash swiftly.", "icon_path": "", "cost": 0, "max_charges": 1, "cooldown_sec": 0.0}]},
        ]
    }
    return meta, maps, agents, json.loads(json.dumps(DEFAULT_RULES))


def write_json_atomic(path: Path, payload: dict[str, Any]) -> None:
    content = json.dumps(payload, indent=2, ensure_ascii=False) + "\n"
    fd, tmp_name = tempfile.mkstemp(dir=path.parent, prefix=f".{path.name}.", suffix=".tmp")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(content)
        os.replace(tmp_name, path)
    except Exception:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise


def write_snapshot(out_dir: Path, meta: dict[str, Any], maps: dict[str, Any], agents: dict[str, Any], rules: dict[str, Any]) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    write_json_atomic(out_dir / "meta.json", meta)
    write_json_atomic(out_dir / "maps.json", maps)
    write_json_atomic(out_dir / "agents.json", agents)
    write_json_atomic(out_dir / "rules.json", rules)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Fetch Valorant spec JSON files for vlreplay v2 internal/spec.FSStore.")
    parser.add_argument("--out", type=Path, default=None)
    parser.add_argument("--base-url", default=DEFAULT_BASE_URL)
    parser.add_argument("--build", default=DEFAULT_BUILD)
    parser.add_argument("--timeout", type=float, default=DEFAULT_TIMEOUT)
    parser.add_argument("--dry-run-fixture", type=Path, default=None)
    args = parser.parse_args(argv)

    if args.dry_run_fixture is not None:
        meta, maps, agents, rules = build_offline_fixture(args.build)
        write_snapshot(args.dry_run_fixture, meta, maps, agents, rules)
        print(f"Wrote offline-fixture snapshot to {args.dry_run_fixture} (maps={len(maps['maps'])}, agents={len(agents['agents'])}, source={meta['source']})")
        return 0

    if args.out is None:
        print("error: --out <dir> or --dry-run-fixture <dir> is required", file=sys.stderr)
        return 2

    try:
        _, raw_maps = fetch_first_available(args.base_url, ("maps", "maps/"), args.timeout, required=True)
        _, raw_agents = fetch_first_available(args.base_url, ("agents", "agents/"), args.timeout, required=True)
    except RuntimeError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    raw_norm_maps = [normalize_map(m) for m in unwrap_list(raw_maps, "maps")]
    norm_maps = [
        m for m in raw_norm_maps
        if m["transform"]["x_multiplier"] != 0.0 and m["transform"]["y_multiplier"] != 0.0
    ]
    skipped_maps = len(raw_norm_maps) - len(norm_maps)
    norm_agents = [normalize_agent(a) for a in unwrap_list(raw_agents, "agents")]
    meta = {
        "schema_version": SCHEMA_VERSION,
        "build": args.build,
        "source": args.base_url.rstrip("/"),
        "fetched_at": rfc3339_now(),
    }
    write_snapshot(args.out, meta, {"maps": norm_maps}, {"agents": norm_agents}, DEFAULT_RULES)
    print(f"Wrote live spec snapshot to {args.out} (build={args.build}, maps={len(norm_maps)}, skipped_non_tactical={skipped_maps}, agents={len(norm_agents)})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
