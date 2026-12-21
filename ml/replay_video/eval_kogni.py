#!/usr/bin/env python3
"""Evaluate a v2t replay (+timing) against kogni.pro VOD LAB public match data.

This is the evaluation oracle for the VOD -> 2D replay improvement loop.  It
compares EVENT data only (round boundaries / winner / kills / plant / defuse);
kogni's public data has no player coordinates, so 2D tracking is evaluated
separately by ``eval_tracker_yolo.py``.

What is compared for each requested round
-----------------------------------------
* round metadata: winner, winType, attacking team (v2t team letters A/B are
  matched to kogni team keys through the roster of the attacking side),
* kills: killer/victim identity (roster id -> name, with aliases such as
  ``spikeziN`` -> ``spike``), weapon, and timestamps,
* plant: time, planter, site, source,
* defuse: time, source (kogni has no defuser name),
* coverage: v2t kill recall / precision / F1 against the kogni oracle, kogni's
  own read/official coverage, and kogni confidence/endSource metadata.

Timestamp alignment (important)
-------------------------------
kogni timestamps are absolute seconds on kogni's reference VOD; v2t timestamps
are ``roundT0Sec + t/1000`` on v2t's VOD.  The two timelines can differ by an
arbitrary constant (different VOD cut / co-stream), so:

    offset_sec         = median(kogni_t - v2t_abs_t) over matched kills
    residual_sec       = (v2t_abs_t + offset_sec) - kogni_t

Positive residual means v2t's event is *later* than kogni's (same sign as the
aligned boundary diffs below and as the existing kogni-comparison.md memo).
The raw
``offset_sec`` is only a timeline/source constant and is reported for
reference; residuals and the aligned boundary diffs are the meaningful
accuracy numbers.  The v2t "start anchor" used for boundary comparison is
``buyEndSec`` (freeze-time end = combat start), NOT ``roundT0Sec``; comparing
different definitions of "round start" was the source of the earlier bogus
"v2t is 1-2 s late" conclusion.

Usage
-----
Single replay + oracle (one or more rounds)::

    python ml/replay_video/eval_kogni.py \
        --replay <v2t-repo>/outputs/.../match.json \
        --timing <v2t-repo>/outputs/.../match.timing.json \
        --kogni output/test-vod-hNUe/kogni/kogni-match-vlr-734311.json \
        --map Split --rounds 3 \
        --out output/test-vod-hNUe/custom_eval.json \
        --markdown output/test-vod-hNUe/custom_eval.md

Batch (suite JSON, see ``ml/replay_video/eval_suites/kogni_baseline.json``)::

    python ml/replay_video/eval_kogni.py \
        --suite ml/replay_video/eval_suites/kogni_baseline.json \
        --out output/test-vod-hNUe/v2t_eval_baseline.json \
        --markdown output/test-vod-hNUe/v2t_eval_baseline.md

Exit codes: 0 = all requested rounds evaluated (check the JSON for metric
mismatches; mismatches are data, not tool errors), 1 = at least one round
could not be evaluated (missing file/round etc.), 2 = bad CLI input.

Stdlib only; works with the system Python 3.10+.
"""
from __future__ import annotations

import argparse
import json
import math
import os
import re
import statistics
import sys
import unicodedata
from datetime import datetime, timezone, timedelta
from pathlib import Path

SCHEMA = "v2t-kogni-eval/1"
SUITE_SCHEMA = "v2t-kogni-eval-suite/1"
HERE = Path(__file__).resolve().parent
REPO_ROOT = HERE.parents[1]
JST = timezone(timedelta(hours=9))

# v2t roster name -> kogni/player name.  Case differences (JAWGEMO/jawgemo,
# Blowz/blowz, ...) are already handled by norm_key(); only real handle
# differences need an explicit entry.  More can be added per run with
# --alias v2t=kogni or "aliases": {...} in a suite case.
DEFAULT_ALIASES = {
    "spikeziN": "spike",   # Split: v2t roster reads the handle as "spikeziN"; kogni uses "spike"
}

# kogni winType <-> v2t winType.  Both sides are normalised to a small
# canonical vocabulary before comparison.
WIN_TYPE_ALIASES = {
    # defuse
    "defuse": "defuse",
    "bombdefused": "defuse",
    "defused": "defuse",
    # elimination
    "elimination": "elimination",
    "opponenteliminated": "elimination",
    "eliminated": "elimination",
    # spike detonation
    "spike": "detonation",
    "bombexploded": "detonation",
    "bombdetonated": "detonation",
    "exploded": "detonation",
    "detonated": "detonation",
    # time ran out
    "time": "time",
    "timeexpired": "time",
    "timeout": "time",
    "timeranout": "time",
}

# Canonical dataclass-free "not detected" tokens for kills whose kogni killer
# is null (spike deaths, suicides, unattributed abilities).
SPECIAL_PREFIX = "@"


class EvalError(RuntimeError):
    """A round/input cannot be evaluated (as opposed to a metric mismatch)."""


# ---------------------------------------------------------------------------
# small helpers
# ---------------------------------------------------------------------------
def load_json(path: Path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8-sig"))
    except FileNotFoundError as exc:
        raise EvalError(f"file not found: {path}") from exc
    except json.JSONDecodeError as exc:
        raise EvalError(f"invalid JSON in {path}: {exc}") from exc


def norm_key(value) -> str:
    """Case/unicode/whitespace-insensitive key for player, weapon, team names."""
    if value is None:
        return ""
    s = unicodedata.normalize("NFKC", str(value)).strip().casefold()
    return re.sub(r"\s+", " ", s)


def norm_weapon(value):
    if value is None:
        return None
    s = norm_key(value)
    return s or None


def norm_site(value):
    if value is None:
        return None
    s = str(value).strip().upper()
    return s or None


def norm_win_type(value):
    if value is None:
        return None
    return WIN_TYPE_ALIASES.get(norm_key(value), norm_key(value))


def r(value, ndigits: int = 4):
    """Round floats for stable JSON/Markdown output; keep None/ints."""
    if value is None or isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        if not math.isfinite(float(value)):
            return None
        out = round(float(value), ndigits)
        return 0.0 if out == 0 else out
    return value


def pct(value) -> str:
    return "n/a" if value is None else f"{100.0 * value:.1f}%"


def f3(value) -> str:
    return "n/a" if value is None else f"{value:.3f}"


def fmt_s(value, digits: int = 3, signed: bool = False) -> str:
    if value is None:
        return "n/a"
    return f"{value:+.{digits}f}" if signed else f"{value:.{digits}f}"


def resolve_path(raw: str, base: Path) -> Path:
    """Resolve a CLI/suite path: env vars, ~, absolute, base-dir relative, cwd."""
    raw = str(raw)
    if "V2T_REPO" not in os.environ:
        os.environ["V2T_REPO"] = str((REPO_ROOT.parent / "v2t").resolve())
    if "V2T_GO_REPO" not in os.environ:
        os.environ["V2T_GO_REPO"] = str(REPO_ROOT.resolve())
    expanded = os.path.expanduser(os.path.expandvars(raw))
    p = Path(expanded)
    if p.is_absolute():
        return p.resolve()
    for cand in (base / p, Path.cwd() / p):
        if cand.exists():
            return cand.resolve()
    return (base / p).resolve()


def nearest_rank(sorted_values: list[float], q: float):
    if not sorted_values:
        return None
    idx = min(len(sorted_values) - 1, max(0, int(math.ceil(q * len(sorted_values))) - 1))
    return sorted_values[idx]


def sample_stdev(values: list[float]):
    if len(values) < 2:
        return None
    return statistics.stdev(values)


# ---------------------------------------------------------------------------
# names / aliases
# ---------------------------------------------------------------------------
class NameMap:
    def __init__(self, v2t_roster: dict, kogni_players: list[dict], extra_aliases: dict | None = None):
        self.aliases = {norm_key(k): norm_key(v) for k, v in DEFAULT_ALIASES.items()}
        for k, v in (extra_aliases or {}).items():
            self.aliases[norm_key(k)] = norm_key(v)
        self.v2t_raw = {str(aid): (info or {}).get("name") for aid, info in (v2t_roster or {}).items()}
        self.v2t_team = {str(aid): (info or {}).get("team") for aid, info in (v2t_roster or {}).items()}
        self.kogni_raw = [p.get("name") for p in (kogni_players or [])]
        self.kogni_keys = {norm_key(n) for n in self.kogni_raw if n is not None}
        self.v2t_key = {aid: self.aliases.get(norm_key(raw), norm_key(raw)) for aid, raw in self.v2t_raw.items()}
        mapped = set(self.v2t_key.values())
        self.unmapped_v2t = sorted({self.v2t_raw[aid] for aid, key in self.v2t_key.items() if key not in self.kogni_keys})
        self.kogni_only = sorted({raw for raw in self.kogni_raw if raw is not None and norm_key(raw) not in mapped})

    def key_external(self, raw) -> str:
        """Canonical key for a player name that did not come through the roster."""
        k = norm_key(raw)
        return self.aliases.get(k, k)

    def canon_for_actor(self, actor_id):
        if actor_id is None:
            return None
        return self.v2t_key.get(str(actor_id), norm_key(actor_id))

    def name_for_actor(self, actor_id):
        if actor_id is None:
            return None
        return self.v2t_raw.get(str(actor_id), str(actor_id))


# ---------------------------------------------------------------------------
# round selection
# ---------------------------------------------------------------------------
def parse_rounds(spec, available: list[int]) -> list[int]:
    """Parse '3', '1,3', '1-5', ['1','3-4'] or 'all' into a sorted unique list."""
    available_set = set(int(x) for x in available)
    if spec is None:
        spec = "all"
    if isinstance(spec, (list, tuple)):
        tokens = [str(x).strip() for x in spec if str(x).strip()]
    else:
        tokens = [t.strip() for t in str(spec).split(",") if t.strip()]
    if not tokens:
        tokens = ["all"]
    if any(t.lower() == "all" for t in tokens):
        return sorted(available_set)
    out: list[int] = []
    for tok in tokens:
        m = re.fullmatch(r"(\d+)\s*-\s*(\d+)", tok)
        if m:
            a, b = int(m.group(1)), int(m.group(2))
            if a > b:
                raise EvalError(f"bad round range {tok!r} (start > end)")
            nums = list(range(a, b + 1))
        elif re.fullmatch(r"\d+", tok):
            nums = [int(tok)]
        else:
            raise EvalError(f"bad round spec token {tok!r}")
        for n in nums:
            if n not in available_set:
                raise EvalError(f"round {n} not available (available: {sorted(available_set)})")
            if n not in out:
                out.append(n)
    return out


# ---------------------------------------------------------------------------
# kill matching
# ---------------------------------------------------------------------------
def _kogni_kill(k: dict) -> dict:
    raw_killer = k.get("killer")
    if raw_killer is None or norm_key(raw_killer) == "":
        special = norm_key(k.get("special")) or "unknown"
        killer_key = SPECIAL_PREFIX + special
        killer_display = None
    else:
        killer_key = norm_key(raw_killer)
        killer_display = raw_killer
    victim_key = norm_key(k.get("victim"))
    return {
        "t": float(k.get("t")),
        "killer": killer_display,
        "killer_key": killer_key,
        "victim": k.get("victim"),
        "victim_key": victim_key,
        "weapon": k.get("weapon"),
        "special": k.get("special"),
        "headshot": k.get("headshot"),
        "first_blood": k.get("firstBlood"),
        "trade": k.get("trade"),
        "run_it_back": bool(k.get("runItBack")),
        "team_kill": bool(k.get("teamKill")),
        "wallbang": bool(k.get("wallbang")),
    }


def _v2t_kill(e: dict, names: NameMap, round_t0: float) -> dict:
    actor = e.get("actorId")
    target = e.get("targetId")
    killer_key = names.canon_for_actor(actor) if actor is not None else SPECIAL_PREFIX + "unknown"
    return {
        "t_ms": int(e.get("t", 0)),
        "abs_t": round_t0 + float(e.get("t", 0)) / 1000.0,
        "killer_key": killer_key,
        "killer": names.name_for_actor(actor) if actor is not None else None,
        "actor_id": None if actor is None else str(actor),
        "victim_key": names.canon_for_actor(target) if target is not None else None,
        "victim": names.name_for_actor(target) if target is not None else None,
        "target_id": None if target is None else str(target),
        "weapon": e.get("weapon"),
    }


def _weapons_equal(kw, vw) -> bool:
    return norm_weapon(kw) == norm_weapon(vw)


def _assign_groups(kogni_items, v2t_items, key_fn):
    """Greedy one-to-one assignment among items sharing the same key.

    Pair candidates by time difference, preferring the candidate closest to the
    median time difference of the group so that a constant timeline offset
    cancels out.  Returns (pairs, remaining_k, remaining_v).
    """
    if not kogni_items or not v2t_items:
        return [], list(kogni_items), list(v2t_items)
    diffs = [k["t"] - v["abs_t"] for k in kogni_items for v in v2t_items]
    med = statistics.median(diffs)
    candidates = []
    for ki, k in enumerate(kogni_items):
        for vi, v in enumerate(v2t_items):
            candidates.append((abs((k["t"] - v["abs_t"]) - med), ki, vi))
    candidates.sort(key=lambda x: (x[0], x[1], x[2]))
    used_k, used_v, pairs = set(), set(), []
    for _, ki, vi in candidates:
        if ki in used_k or vi in used_v:
            continue
        used_k.add(ki)
        used_v.add(vi)
        pairs.append((kogni_items[ki], v2t_items[vi]))
    return pairs, [k for i, k in enumerate(kogni_items) if i not in used_k], [v for i, v in enumerate(v2t_items) if i not in used_v]


def _match_entry(k: dict, v: dict, method: str, names: NameMap) -> dict:
    raw_delta = k["t"] - v["abs_t"]
    weapon_equal = _weapons_equal(k["weapon"], v["weapon"])
    return {
        "match_method": method,               # "pair" or "victim_time" (kogni killer is null)
        "kogni_t": r(k["t"]),
        "v2t_abs_t": r(v["abs_t"]),
        "v2t_t_ms": v["t_ms"],
        "raw_delta_sec": r(raw_delta),
        "residual_sec": None,                 # filled after offset is known
        "kogni_killer": k["killer"],
        "v2t_killer": v["killer"],
        "v2t_killer_actor_id": v["actor_id"],
        "kogni_victim": k["victim"],
        "v2t_victim": v["victim"],
        "v2t_victim_actor_id": v["target_id"],
        "killer_match": True if method == "pair" else None,   # None = kogni killer unknown
        "victim_match": norm_key(k["victim"]) == norm_key(v["victim"]),
        "kogni_weapon": k["weapon"],
        "v2t_weapon": v["weapon"],
        "weapon_match": weapon_equal,
        "kogni_special": k["special"],
        "kogni_headshot": k["headshot"],
        "_raw_delta": raw_delta,              # popped before serialisation
    }


def _missing_entry(k: dict) -> dict:
    return {
        "kogni_t": r(k["t"]),
        "killer": k["killer"],
        "victim": k["victim"],
        "weapon": k["weapon"],
        "special": k["special"],
        "killer_key": k["killer_key"],
    }


def _extra_entry(v: dict) -> dict:
    return {
        "v2t_abs_t": r(v["abs_t"]),
        "v2t_t_ms": v["t_ms"],
        "killer": v["killer"],
        "victim": v["victim"],
        "weapon": v["weapon"],
        "actor_id": v["actor_id"],
        "target_id": v["target_id"],
    }


def residual_stats(residuals: list[float], tol_sec: float) -> dict:
    n = len(residuals)
    if n == 0:
        return {
            "n": 0, "mean_sec": None, "mean_abs_sec": None, "median_sec": None,
            "median_abs_sec": None, "p90_abs_sec": None, "max_abs_sec": None,
            "stdev_sec": None, "within_tol": 0, "within_tol_rate": None,
            "tol_sec": tol_sec,
        }
    absvals = sorted(abs(x) for x in residuals)
    return {
        "n": n,
        "mean_sec": r(statistics.mean(residuals)),
        "mean_abs_sec": r(statistics.mean(absvals)),
        "median_sec": r(statistics.median(residuals)),
        "median_abs_sec": r(statistics.median(absvals)),
        "p90_abs_sec": r(nearest_rank(absvals, 0.90)),
        "max_abs_sec": r(absvals[-1]),
        "stdev_sec": r(sample_stdev(residuals)),
        "within_tol": sum(1 for a in absvals if a <= tol_sec + 1e-9),
        "within_tol_rate": r(sum(1 for a in absvals if a <= tol_sec + 1e-9) / n),
        "tol_sec": tol_sec,
    }


def eval_kills(replay_round: dict, kogni_round: dict, kogni_kills: list[dict],
               names: NameMap, round_t0: float, tol_sec: float, kill_scope: str = "counted") -> dict:
    all_k = [_kogni_kill(k) for k in kogni_kills]

    def _is_counted(k: dict) -> bool:
        # kogni's coverage.read excludes post-round/run-it-back kills, team
        # kills and kills without a player killer (spike explosion, suicide,
        # unattributed ability).  For the three baseline rounds every kill is
        # counted, so counted == all there.
        return not k["run_it_back"] and not k["team_kill"] and k["killer"] is not None

    k_items = list(all_k) if kill_scope == "all" else [k for k in all_k if _is_counted(k)]
    kept_ids = {id(k) for k in k_items}
    excluded = [k for k in all_k if id(k) not in kept_ids]
    v_items = [_v2t_kill(e, names, round_t0) for e in replay_round.get("events", []) if e.get("type") == "kill"]

    matched: list[dict] = []
    remaining_k = list(k_items)
    remaining_v = list(v_items)

    # pass 1: exact (killer, victim) pairs
    by_key_k: dict[tuple, list] = {}
    by_key_v: dict[tuple, list] = {}
    for k in remaining_k:
        by_key_k.setdefault((k["killer_key"], k["victim_key"]), []).append(k)
    for v in remaining_v:
        by_key_v.setdefault((v["killer_key"], v["victim_key"]), []).append(v)
    used_k_ids, used_v_ids = set(), set()
    for key in sorted(set(by_key_k) & set(by_key_v)):
        pairs, _, _ = _assign_groups(by_key_k[key], by_key_v[key], None)
        for k, v in pairs:
            matched.append(_match_entry(k, v, "pair", names))
            used_k_ids.add(id(k))
            used_v_ids.add(id(v))
    remaining_k = [k for k in remaining_k if id(k) not in used_k_ids]
    remaining_v = [v for v in remaining_v if id(v) not in used_v_ids]

    # pass 2: kogni killer is null (spike death / suicide / unattributed) ->
    # match on victim + time only, so a correct death is not double-penalised
    # just because the oracle does not know who caused it.
    null_k = [k for k in remaining_k if k["killer"] is None]
    other_k = [k for k in remaining_k if k["killer"] is not None]
    by_victim_k: dict[str, list] = {}
    by_victim_v: dict[str, list] = {}
    for k in null_k:
        by_victim_k.setdefault(k["victim_key"], []).append(k)
    for v in remaining_v:
        if v["victim_key"] is not None:
            by_victim_v.setdefault(v["victim_key"], []).append(v)
    used_k_ids, used_v_ids = set(), set()
    for vk in sorted(set(by_victim_k) & set(by_victim_v)):
        pairs, _, _ = _assign_groups(by_victim_k[vk], by_victim_v[vk], None)
        for k, v in pairs:
            matched.append(_match_entry(k, v, "victim_time", names))
            used_k_ids.add(id(k))
            used_v_ids.add(id(v))
    remaining_k = other_k + [k for k in null_k if id(k) not in used_k_ids]
    remaining_v = [v for v in remaining_v if id(v) not in used_v_ids]

    # global kill-time alignment: median of raw deltas over all matched kills
    raw_deltas = [m.pop("_raw_delta") for m in matched]
    offset = statistics.median(raw_deltas) if raw_deltas else None
    for m in matched:
        m["residual_sec"] = r((m["v2t_abs_t"] + offset) - m["kogni_t"]) if offset is not None else None
    matched.sort(key=lambda m: (m["kogni_t"], m["v2t_t_ms"], str(m["kogni_killer"] or "")))

    residuals = [((m["v2t_abs_t"] + offset) - m["kogni_t"]) for m in matched] if offset is not None else []
    for m in matched:
        m["raw_delta_sec"] = r(m["raw_delta_sec"])
    stats = residual_stats(residuals, tol_sec)

    missing = sorted((_missing_entry(k) for k in remaining_k), key=lambda m: m["kogni_t"])
    extra = sorted((_extra_entry(v) for v in remaining_v), key=lambda m: m["v2t_abs_t"])

    nk, nv, nm = len(k_items), len(v_items), len(matched)
    pair_matches = sum(1 for m in matched if m["match_method"] == "pair")
    unknown_killer_matches = sum(1 for m in matched if m["match_method"] == "victim_time")
    weapon_compared = [m for m in matched if m["kogni_weapon"] is not None]
    weapon_match = sum(1 for m in matched if m["weapon_match"])
    weapon_mismatch_entries = [m for m in weapon_compared if not m["weapon_match"]]
    exact_match = sum(1 for m in matched if m["weapon_match"])
    recall = (nm / nk) if nk else None
    precision = (nm / nv) if nv else None
    f1 = (2 * precision * recall / (precision + recall)) if (precision is not None and recall is not None and (precision + recall) > 0) else None

    return {
        "summary": {
            "kogni_count": nk,
            "kogni_in_list": len(all_k),
            "kogni_excluded_noncounted": len(excluded),
            "oracle_kill_scope": kill_scope,
            "oracle_flags": {
                "run_it_back": sum(1 for k in all_k if k["run_it_back"]),
                "team_kill": sum(1 for k in all_k if k["team_kill"]),
                "null_killer": sum(1 for k in all_k if k["killer"] is None),
            },
            "v2t_count": nv,
            "matched": nm,
            "missing": len(missing),
            "extra": len(extra),
            "pair_matches": pair_matches,
            "unknown_killer_matches": unknown_killer_matches,
            "killer_victim_match": nm,       # every matched entry has matching victim; killer verified for pair matches
            "killer_victim_verified": pair_matches,
            "weapon_compared": len(weapon_compared),
            "weapon_match": weapon_match,
            "weapon_mismatch": len(weapon_mismatch_entries),
            "weapon_accuracy": r(weapon_match / len(weapon_compared)) if weapon_compared else None,
            "exact_match": exact_match,      # matched AND weapon equal (or both null)
            "exact_accuracy": r(exact_match / nm) if nm else None,
            "recall": r(recall),
            "precision": r(precision),
            "f1": r(f1),
            "coverage": r(recall),           # alias of recall vs the kogni oracle
            "offset_sec": r(offset),
            "offset_definition": "median(kogni_t - v2t_abs_t) over matched kills",
            "residual": stats,
        },
        "matched": matched,
        "missing": missing,
        "extra": extra,
    }


# ---------------------------------------------------------------------------
# plant / defuse
# ---------------------------------------------------------------------------
def _field_status(kogni_value, v2t_value) -> str:
    """Status for a required metadata field (planter / site)."""
    if kogni_value is None and v2t_value is None:
        return "not_applicable"
    if kogni_value is None:
        return "unexpected"
    if v2t_value is None:
        return "not_implemented"
    return "match" if norm_key(kogni_value) == norm_key(v2t_value) else "mismatch"


def _source_status(kogni_value, v2t_value) -> str:
    """Status for ``source``.  It is diagnostic only: a difference is ``diff``.

    kogni and v2t use different observation vocabularies (e.g. kogni
    ``seen``/``display`` vs v2t ``inferred`` for a defuse derived from round
    end); a differing label is not a detection error and must not turn an
    otherwise matching plant/defuse into ``mismatch``.  ``diff`` is still
    reported in checks, notes and warnings.
    """
    status = _field_status(kogni_value, v2t_value)
    return "diff" if status == "mismatch" else status


def _source_diagnostic_note(kind: str, source_status: str, kogni_source, v2t_source) -> str | None:
    if source_status == "diff":
        return (
            "source differs (diagnostic only; not counted as mismatch): "
            f"kogni={kogni_source!r}, v2t={v2t_source!r}"
        )
    if source_status == "unexpected":
        return (
            f"v2t {kind} reports source={v2t_source!r} while kogni has none (diagnostic only)"
        )
    return None


def _v2t_event_time(e: dict, round_t0: float) -> dict:
    t_ms = int(e.get("t", 0))
    return {"t_ms": t_ms, "abs_t": r(round_t0 + t_ms / 1000.0), "raw_t_ms": t_ms}


def _extract_site_source(e: dict):
    site = e.get("site")
    if site is None:
        site = e.get("plantSite") or e.get("spikeSite")
    source = e.get("source")
    if source is None:
        source = e.get("eventSource") or e.get("detectionSource") or e.get("plantSource") or e.get("defuseSource")
    return norm_site(site), source


def _extract_planter(e: dict, names: NameMap):
    """Return (display_name, canonical_key, actor_id, raw_field_used)."""
    actor_id = e.get("actorId")
    if actor_id is None:
        actor_id = e.get("planterId") or e.get("playerId")
    for field in ("planter", "player", "planterName"):
        raw = e.get(field)
        if raw not in (None, ""):
            if isinstance(raw, dict):
                raw = raw.get("name")
            return raw, names.key_external(raw), None if actor_id is None else str(actor_id), field
    if actor_id is not None:
        aid = str(actor_id)
        return names.name_for_actor(aid), names.canon_for_actor(aid), aid, "actorId"
    return None, None, None, None


def _time_check(kogni_t, v2t_abs_t, offset, tol_sec, raw_delta=None) -> dict:
    if raw_delta is None:
        raw_delta = None if (kogni_t is None or v2t_abs_t is None) else kogni_t - v2t_abs_t
    # aligned residual = (v2t_abs + offset) - kogni  (positive = v2t later)
    aligned = None if (raw_delta is None or offset is None) else offset - raw_delta
    if raw_delta is None:
        status = "not_applicable"
    elif offset is None:
        status = "unaligned"
    else:
        status = "match" if abs(aligned) <= tol_sec + 1e-9 else "mismatch"
    return {
        "raw_diff_sec": r(raw_delta),
        "aligned_residual_sec": r(aligned),
        "tol_sec": tol_sec,
        "ok": None if status in ("not_applicable", "unaligned") else status == "match",
        "status": status,
    }


def eval_plant(replay_round: dict, kogni_round: dict, names: NameMap,
               round_t0: float, offset, tol_sec: float) -> dict:
    kp = kogni_round.get("plant")
    events = [e for e in replay_round.get("events", []) if e.get("type") == "plant"]
    vplants = []
    for e in events:
        tm = _v2t_event_time(e, round_t0)
        planter, planter_key, actor_id, raw_field = _extract_planter(e, names)
        site, source = _extract_site_source(e)
        vplants.append({
            "t_ms": tm["t_ms"], "abs_t": tm["abs_t"],
            "planter": planter, "planter_key": planter_key, "planter_actor_id": actor_id,
            "planter_field": raw_field, "site": site, "source": source,
        })
    kogni_view = None
    if kp:
        kogni_view = {
            "t": r(kp.get("t")),
            "player": kp.get("player"),
            "player_key": norm_key(kp.get("player")),
            "site": norm_site(kp.get("site")),
            "source": kp.get("source"),
        }

    if not vplants:
        if kogni_view is None:
            return {
                "status": "both_absent", "kogni": None, "v2t": None,
                "v2t_event_count": 0,
                "checks": {"presence": {"kogni": False, "v2t": False, "ok": True},
                           "time": _time_check(None, None, offset, tol_sec),
                           "planter": {"kogni": None, "v2t": None, "status": "not_applicable"},
                           "site": {"kogni": None, "v2t": None, "status": "not_applicable"},
                           "source": {"kogni": None, "v2t": None, "status": "not_applicable"}},
                "notes": ["neither side reports a plant"],
            }
        return {
            "status": "not_implemented", "kogni": kogni_view, "v2t": None,
            "v2t_event_count": 0,
            "checks": {"presence": {"kogni": True, "v2t": False, "ok": False},
                       "time": _time_check(kp.get("t"), None, offset, tol_sec),
                       "planter": {"kogni": kp.get("player"), "v2t": None, "status": "v2t_missing"},
                       "site": {"kogni": norm_site(kp.get("site")), "v2t": None, "status": "v2t_missing"},
                       "source": {"kogni": kp.get("source"), "v2t": None, "status": "v2t_missing"}},
            "notes": ["kogni reports a plant but v2t emits no plant event"],
        }

    # multiple plant events are unexpected; evaluate the one nearest to kogni
    primary = vplants[0]
    if kp and all(p["abs_t"] is not None for p in vplants):
        primary = min(vplants, key=lambda p: abs(p["abs_t"] - float(kp["t"])))
    primary_planter_key = primary.get("planter_key")
    for p in vplants:
        p.pop("planter_key", None)

    if kogni_view is None:
        return {
            "status": "extra", "kogni": None, "v2t": primary,
            "v2t_event_count": len(vplants),
            "checks": {"presence": {"kogni": False, "v2t": True, "ok": False},
                       "time": _time_check(None, primary["abs_t"], offset, tol_sec),
                       "planter": {"kogni": None, "v2t": primary["planter"], "status": "unexpected"},
                       "site": {"kogni": None, "v2t": primary["site"], "status": "unexpected"},
                       "source": {"kogni": None, "v2t": primary["source"], "status": "unexpected"}},
            "notes": ["v2t reports a plant that kogni does not"],
        }

    tcheck = _time_check(float(kp["t"]), primary["abs_t"], offset, tol_sec)
    kp_player_key = norm_key(kp.get("player")) if kp.get("player") is not None else None
    if kp_player_key is None and primary_planter_key is None:
        planter_status = "not_applicable"
    elif kp_player_key is None:
        planter_status = "unexpected"
    elif primary_planter_key is None:
        planter_status = "not_implemented"
    else:
        planter_status = "match" if kp_player_key == primary_planter_key else "mismatch"
    site_status = _field_status(norm_site(kp.get("site")), primary["site"])
    source_status = _source_status(kp.get("source"), primary["source"])
    # Required for overall status: presence + time + planter + site.
    # source is diagnostic only (see _source_status).
    required = {"time": tcheck["status"], "planter": planter_status, "site": site_status}
    if "mismatch" in required.values():
        overall = "mismatch"
    elif tcheck["status"] == "match" and planter_status in ("match", "not_applicable") and site_status in ("match", "not_applicable"):
        overall = "match"
    else:
        overall = "partial"

    notes = []
    if planter_status == "not_implemented":
        notes.append("v2t plant has no planter (actorId is null / field absent): planter attribution is not implemented")
    if site_status == "not_implemented":
        notes.append("v2t plant has no site field: site attribution is not implemented")
    if source_status == "not_implemented":
        notes.append("v2t plant has no source field")
    else:
        src_note = _source_diagnostic_note("plant", source_status, kp.get("source"), primary["source"])
        if src_note:
            notes.append(src_note)
    if len(vplants) > 1:
        notes.append(f"multiple v2t plant events ({len(vplants)}); evaluated the one nearest kogni")

    return {
        "status": overall,
        "kogni": kogni_view,
        "v2t": primary,
        "v2t_event_count": len(vplants),
        "checks": {
            "presence": {"kogni": True, "v2t": True, "ok": True},
            "time": tcheck,
            "planter": {"kogni": kp.get("player"), "v2t": primary["planter"], "status": planter_status},
            "site": {"kogni": norm_site(kp.get("site")), "v2t": primary["site"], "status": site_status},
            "source": {"kogni": kp.get("source"), "v2t": primary["source"], "status": source_status},
        },
        "notes": notes,
    }


def eval_defuse(replay_round: dict, kogni_round: dict, names: NameMap,
                round_t0: float, offset, end_sec, tol_sec: float) -> dict:
    kd = kogni_round.get("defuse")
    events = [e for e in replay_round.get("events", []) if e.get("type") == "defuse"]
    vdefs = []
    for e in events:
        tm = _v2t_event_time(e, round_t0)
        _, source = _extract_site_source(e)
        actor_id = e.get("actorId")
        vdefs.append({
            "t_ms": tm["t_ms"], "abs_t": tm["abs_t"],
            "actor_id": None if actor_id is None else str(actor_id),
            "actor": names.name_for_actor(actor_id) if actor_id is not None else None,
            "source": source,
        })

    kogni_view = None
    if kd:
        kogni_view = {"t": r(kd.get("t")), "source": kd.get("source")}

    # v2t's round end is not a defuse event, but when winType is a defuse the
    # end time is the best available reference.  Record it explicitly as a
    # reference only; it is never counted as an emitted defuse event.
    implied = None
    if kd and end_sec is not None:
        tcheck = _time_check(float(kd["t"]), end_sec, offset, tol_sec)
        implied = {
            "v2t_end_sec": r(end_sec),
            "aligned_residual_sec": tcheck["aligned_residual_sec"],
            "within_tol": tcheck["ok"],
            "note": "reference only: v2t round end time, not a defuse event",
        }

    if not vdefs:
        if kogni_view is None:
            return {
                "status": "both_absent", "kogni": None, "v2t": None,
                "v2t_event_count": 0,
                "checks": {"presence": {"kogni": False, "v2t": False, "ok": True},
                           "time": _time_check(None, None, offset, tol_sec),
                           "source": {"kogni": None, "v2t": None, "status": "not_applicable"}},
                "v2t_end_reference": implied,
                "notes": ["neither side reports a defuse"],
            }
        return {
            "status": "not_implemented", "kogni": kogni_view, "v2t": None,
            "v2t_event_count": 0,
            "checks": {"presence": {"kogni": True, "v2t": False, "ok": False},
                       "time": _time_check(kd.get("t"), None, offset, tol_sec),
                       "source": {"kogni": kd.get("source"), "v2t": None, "status": "v2t_missing"}},
            "v2t_end_reference": implied,
            "notes": [
                "v2t emits no defuse event (only winType=bombDefused + round end); defuse is not implemented",
                "v2t_end_reference shows the end time alignment but is NOT counted as a defuse event",
            ],
        }

    primary = vdefs[0]
    if kd:
        primary = min(vdefs, key=lambda d: abs(d["abs_t"] - float(kd["t"])))
    if kogni_view is None:
        return {
            "status": "extra", "kogni": None, "v2t": primary,
            "v2t_event_count": len(vdefs),
            "checks": {"presence": {"kogni": False, "v2t": True, "ok": False},
                       "time": _time_check(None, primary["abs_t"], offset, tol_sec),
                       "source": {"kogni": None, "v2t": primary["source"], "status": "unexpected"}},
            "v2t_end_reference": None,
            "notes": ["v2t reports a defuse that kogni does not"],
        }

    tcheck = _time_check(float(kd["t"]), primary["abs_t"], offset, tol_sec)
    source_status = _source_status(kd.get("source"), primary["source"])
    # Required for overall status: presence + time.  source is diagnostic only.
    if tcheck["status"] == "mismatch":
        overall = "mismatch"
    elif tcheck["status"] == "match":
        overall = "match"
    else:
        overall = "partial"
    notes = []
    if source_status == "not_implemented":
        notes.append("v2t defuse has no source field (diagnostic only; does not affect overall status)")
    else:
        src_note = _source_diagnostic_note("defuse", source_status, kd.get("source"), primary["source"])
        if src_note:
            notes.append(src_note)
    if len(vdefs) > 1:
        notes.append(f"multiple v2t defuse events ({len(vdefs)}); evaluated the one nearest kogni")
    return {
        "status": overall,
        "kogni": kogni_view,
        "v2t": primary,
        "v2t_event_count": len(vdefs),
        "checks": {
            "presence": {"kogni": True, "v2t": True, "ok": True},
            "time": tcheck,
            "source": {"kogni": kd.get("source"), "v2t": primary["source"], "status": source_status},
        },
        # An explicit defuse event exists: its own time check is authoritative;
        # no end-time fallback reference is reported (that is only for rounds
        # where v2t emits no defuse event, e.g. the baseline).
        "v2t_end_reference": None,
        "notes": notes,
    }


# ---------------------------------------------------------------------------
# round metadata + boundaries
# ---------------------------------------------------------------------------
def _team_keys(kogni_map: dict) -> list[str]:
    keys = list(dict.fromkeys(p.get("team") for p in kogni_map.get("players", []) if p.get("team")))
    if len(keys) < 2:
        keys = list(dict.fromkeys(list((kogni_map.get("score") or {}).keys()) + keys))
    return keys


def eval_round_meta(replay_round: dict, kogni_round: dict, kogni_map: dict, names: NameMap) -> dict:
    teams = _team_keys(kogni_map)
    k_att = kogni_round.get("attackers")
    k_def = next((t for t in teams if t != k_att), None)
    v_att_letter = replay_round.get("attackerTeam")
    v_winner_letter = replay_round.get("winner")

    k_roster = {norm_key(p.get("name")) for p in kogni_map.get("players", []) if p.get("team") == k_att}
    v_att_ids = [aid for aid, tm in names.v2t_team.items() if tm == v_att_letter]
    v_att_names_raw = [names.v2t_raw[aid] for aid in v_att_ids]
    v_att_keys = {names.v2t_key[aid] for aid in v_att_ids}
    roster_common = sorted(v_att_keys & k_roster)
    roster_only_v2t = sorted(v_att_keys - k_roster)
    roster_only_kogni = sorted(k_roster - v_att_keys)
    attacker_roster_ok = bool(v_att_ids) and not roster_only_v2t and not roster_only_kogni and v_att_keys == k_roster

    if v_winner_letter is None or v_att_letter is None:
        v_winner_role = None
    elif v_winner_letter == v_att_letter:
        v_winner_role = "attack"
    else:
        v_winner_role = "defense"
    k_winner_role = "attack" if kogni_round.get("winner") == k_att else "defense"
    v_winner_team_key = k_att if v_winner_role == "attack" else (k_def if v_winner_role == "defense" else None)

    winner_role_match = (v_winner_role == k_winner_role) if v_winner_role is not None else False
    winner_team_match = (v_winner_team_key == kogni_round.get("winner"))
    winner_match = winner_role_match and winner_team_match and attacker_roster_ok

    v_win_raw = replay_round.get("winType")
    k_win_raw = kogni_round.get("winType")
    v_win = norm_win_type(v_win_raw)
    k_win = norm_win_type(k_win_raw)
    win_type_match = (v_win is not None and v_win == k_win)

    return {
        "match": {
            "winner": winner_match,
            "winner_role": winner_role_match,
            "winner_team": winner_team_match,
            "win_type": win_type_match,
            "attacker_team": attacker_roster_ok,
            "round_ok": bool(winner_match and win_type_match and attacker_roster_ok),
        },
        "kogni": {
            "winner_team": kogni_round.get("winner"),
            "winner_role": k_winner_role,
            "attackers": k_att,
            "defender": k_def,
            "win_type": k_win_raw,
            "win_type_normalized": k_win,
        },
        "v2t": {
            "winner_letter": v_winner_letter,
            "winner_role": v_winner_role,
            "winner_team_key": v_winner_team_key,
            "attacker_letter": v_att_letter,
            "attacker_team_key": k_att if attacker_roster_ok else None,
            "defender_team_key": k_def,
            "win_type": v_win_raw,
            "win_type_normalized": v_win,
        },
        "attacker_roster": {
            "kogni": sorted(k_roster),
            "v2t": sorted(v_att_keys),
            "v2t_raw": sorted(v_att_names_raw),
            "common": roster_common,
            "only_kogni": roster_only_kogni,
            "only_v2t": roster_only_v2t,
            "ok": attacker_roster_ok,
        },
    }


def eval_boundaries(replay_round: dict, timing_round: dict, kogni_round: dict,
                    offset, kogni_round_meta: dict) -> dict:
    round_t0 = float(timing_round.get("roundT0Sec", 0.0))
    freeze_replay = replay_round.get("freezetimeEndT")
    freeze_timing = timing_round.get("freezetimeEndMs")
    freeze_ms = int(freeze_replay if freeze_replay is not None else (freeze_timing if freeze_timing is not None else 28600))
    buy_end_from_events = round_t0 + freeze_ms / 1000.0
    buy_end_timing = timing_round.get("buyEndSec")
    buy_end = float(buy_end_timing) if buy_end_timing is not None else buy_end_from_events
    duration_ms = replay_round.get("durationMs")
    duration_ms = int(duration_ms) if duration_ms is not None else int(round((float(timing_round.get("endSec", 0.0)) - round_t0) * 1000))
    end_from_duration = round_t0 + duration_ms / 1000.0
    end_timing = timing_round.get("endSec")
    end = float(end_timing) if end_timing is not None else end_from_duration

    k_combat = float(kogni_round.get("combatStart"))
    k_end = float(kogni_round.get("end"))
    k_duration = k_end - k_combat

    anchor_raw = buy_end - k_combat
    anchor_aligned = (buy_end + offset - k_combat) if offset is not None else None
    end_raw = end - k_end
    end_aligned = (end + offset - k_end) if offset is not None else None
    duration_diff = (end - buy_end) - k_duration

    return {
        "kill_offset_sec": r(offset),
        "v2t": {
            "round_t0_sec": r(round_t0),
            "freezetime_end_t_ms": freeze_ms,
            "buy_end_sec": r(buy_end),
            "end_sec": r(end),
            "start_sec": r(timing_round.get("startSec")),
            "plant_sec_timing": r(timing_round.get("plantSec")),
            "duration_ms": duration_ms,
            "duration_sec": r(end - buy_end),
            "buy_end_from_events_sec": r(buy_end_from_events),
            "end_from_duration_sec": r(end_from_duration),
            "timing_consistency": {
                "buy_end_sec": r(buy_end - buy_end_from_events),
                "end_sec": r(end - end_from_duration),
                "ok": abs(buy_end - buy_end_from_events) <= 0.002 and abs(end - end_from_duration) <= 0.002,
            },
        },
        "kogni": {
            "buy_start": r(kogni_round.get("buyStart")),
            "combat_start": r(k_combat),
            "end": r(k_end),
            "duration_sec": r(k_duration),
            "end_source": kogni_round.get("endSource"),
            "confidence": kogni_round.get("confidence"),
            "spike": kogni_round.get("spike"),
        },
        "anchor_diff": {
            "raw_sec": r(anchor_raw),
            "aligned_sec": r(anchor_aligned),
            "definition": "(v2t.buyEndSec + kill_offset_sec) - kogni.combatStart",
            "status": None if anchor_aligned is None else ("match" if abs(anchor_aligned) <= 1.0 + 1e-9 else "mismatch"),
        },
        "round_end_diff": {
            "raw_sec": r(end_raw),
            "aligned_sec": r(end_aligned),
            "definition": "(v2t.endSec + kill_offset_sec) - kogni.end",
            "status": None if end_aligned is None else ("match" if abs(end_aligned) <= 1.0 + 1e-9 else "mismatch"),
        },
        "duration_diff_sec": r(duration_diff),
        "duration_diff_definition": "(v2t.endSec - v2t.buyEndSec) - (kogni.end - kogni.combatStart)",
    }


# ---------------------------------------------------------------------------
# one round
# ---------------------------------------------------------------------------
def evaluate_round(replay_data: dict, timing: dict, kogni_data: dict, kogni_map: dict,
                   kogni_round: dict, timing_round: dict, round_num: int,
                   names: NameMap, opts: dict, kogni_path: Path) -> dict:
    replay_round = next((x for x in replay_data.get("rounds", []) if int(x.get("roundNum", -1)) == int(round_num)), None)
    if replay_round is None:
        raise EvalError(f"v2t replay has no roundNum={round_num}")
    if timing_round is None:
        raise EvalError(f"timing has no round key {round_num!r}")

    round_t0 = float(timing_round.get("roundT0Sec", 0.0))
    tol = float(opts["time_tol"])
    k_kills = [k for k in kogni_map.get("kills", []) if int(k.get("round", -1)) == int(round_num)]
    if "round" not in (kogni_map.get("kills") or [{}])[0] and kogni_map.get("kills"):
        # Defensive: a different oracle shape could key kills differently; do
        # not silently return an empty GT set.
        raise EvalError("kogni kills have no 'round' field; cannot select round kills")

    kills = eval_kills(replay_round, kogni_round, k_kills, names, round_t0, tol, opts.get("kill_scope", "counted"))
    offset = kills["summary"]["offset_sec"]
    round_meta = eval_round_meta(replay_round, kogni_round, kogni_map, names)
    boundaries = eval_boundaries(replay_round, timing_round, kogni_round, offset, kogni_round)
    plant = eval_plant(replay_round, kogni_round, names, round_t0, offset, tol)
    defuse = eval_defuse(replay_round, kogni_round, names, round_t0, offset, boundaries["v2t"]["end_sec"], tol)

    warnings = []
    for kind, section in (("plant", plant), ("defuse", defuse)):
        src = (section.get("checks") or {}).get("source") or {}
        if src.get("status") in ("diff", "unexpected"):
            warnings.append(
                f"{kind} source differs (diagnostic only; does not affect overall status): "
                f"kogni={src.get('kogni')!r}, v2t={src.get('v2t')!r}"
            )
    if names.unmapped_v2t:
        warnings.append("v2t roster names not found in kogni players (add --alias v2t=kogni if these are aliases): " + ", ".join(names.unmapped_v2t))
    if names.kogni_only:
        warnings.append("kogni player names not found in v2t roster: " + ", ".join(names.kogni_only))
    if not round_meta["attacker_roster"]["ok"]:
        warnings.append("attacking-team roster does not match kogni attackers; check team mapping / aliases")
    if not boundaries["v2t"]["timing_consistency"]["ok"]:
        warnings.append("v2t timing fields are inconsistent with roundT0 + freezetimeEndT / durationMs")
    if boundaries["anchor_diff"]["status"] == "mismatch":
        warnings.append("aligned start-anchor diff exceeds 1.0s")

    return {
        "label": opts.get("label_prefix", "") + f"{kogni_map.get('name', '?')} R{round_num}",
        "map": kogni_map.get("name"),
        "round": int(round_num),
        "round_meta": round_meta,
        "boundaries": boundaries,
        "kills": kills,
        "plant": plant,
        "defuse": defuse,
        "oracle": {
            "kogni": str(kogni_path),
            "match_key": kogni_data.get("key"),
            "vlr_match_id": kogni_data.get("vlrMatchId"),
            "map_name": kogni_map.get("name"),
            "map_coverage": kogni_map.get("coverage"),
            "map_rounds_total": len(kogni_map.get("rounds", [])),
            "round_confidence": kogni_round.get("confidence"),
            "end_source": kogni_round.get("endSource"),
            "spike": kogni_round.get("spike"),
            "round_clean": k_kills is not None,
        },
        "warnings": warnings,
    }


# ---------------------------------------------------------------------------
# case / suite evaluation
# ---------------------------------------------------------------------------
def _select_kogni_map(kogni_data: dict, wanted: str | None, replay_map: str | None) -> dict:
    maps = kogni_data.get("maps") or []
    if not maps:
        raise EvalError("kogni match JSON has no maps")
    candidates = [wanted, replay_map, kogni_data.get("key")]
    for cand in candidates:
        if not cand:
            continue
        c = norm_key(cand)
        for m in maps:
            if norm_key(m.get("name")) == c or norm_key(m.get("publicId")) == c:
                return m
    if len(maps) == 1:
        return maps[0]
    raise EvalError(
        "cannot determine kogni map from replay map %r; pass --map. Available kogni maps: %s"
        % (replay_map, ", ".join(str(m.get("name")) for m in maps))
    )


def evaluate_case(raw_case: dict, base_dir: Path, common_opts: dict) -> dict:
    label = raw_case.get("label") or raw_case.get("name") or "case"
    errors: list[str] = []
    case = {
        "label": label,
        "map": None,
        "inputs": {},
        "roster": {},
        "kogni_map": {},
        "rounds": [],
        "errors": errors,
    }
    try:
        replay_path = resolve_path(raw_case["replay"], base_dir)
        timing_path = resolve_path(raw_case["timing"], base_dir)
        kogni_path = resolve_path(raw_case["kogni"], base_dir)
        case["inputs"] = {"replay": str(replay_path), "timing": str(timing_path), "kogni": str(kogni_path)}
        replay_doc = load_json(replay_path)
        replay_data = replay_doc.get("replayData", replay_doc)
        timing = load_json(timing_path)
        kogni_data = load_json(kogni_path)
    except (KeyError, EvalError) as exc:
        errors.append(f"input error: {exc}")
        return case

    try:
        kogni_map = _select_kogni_map(kogni_data, raw_case.get("map") or common_opts.get("map"), replay_data.get("map") or timing.get("map"))
        case["map"] = kogni_map.get("name")
        kogni_rounds = {int(r["n"]): r for r in kogni_map.get("rounds", [])}
        replay_rounds = {int(r["roundNum"]): r for r in replay_data.get("rounds", [])}
        timing_rounds = {str(k): v for k, v in (timing.get("rounds") or {}).items()}
        avail = sorted(set(kogni_rounds) | set(replay_rounds))
        requested = parse_rounds(raw_case.get("rounds", common_opts.get("rounds")), avail)
    except (KeyError, TypeError, ValueError, EvalError) as exc:
        errors.append(f"round selection error: {exc}")
        return case

    aliases = dict(raw_case.get("aliases") or {})
    for pair in common_opts.get("aliases", []) or []:
        if "=" not in pair:
            errors.append(f"bad --alias {pair!r}; expected v2t=kogni")
            continue
        k, v = pair.split("=", 1)
        aliases[k.strip()] = v.strip()
    names = NameMap(replay_data.get("roster", {}), kogni_map.get("players", []), aliases)
    case["roster"] = {
        "aliases": {k: v for k, v in names.aliases.items() if k != v},
        "v2t_players": sorted(v for v in names.v2t_raw.values() if v is not None),
        "kogni_players": [n for n in names.kogni_raw if n is not None],
        "unmapped_v2t": names.unmapped_v2t,
        "kogni_only": names.kogni_only,
        "v2t_rounds": sorted(replay_rounds),
        "kogni_rounds": sorted(kogni_rounds),
    }
    case["kogni_map"] = {
        "name": kogni_map.get("name"),
        "n": kogni_map.get("n"),
        "score": kogni_map.get("score"),
        "winner": kogni_map.get("winner"),
        "first_attackers": kogni_map.get("firstAttackers"),
        "coverage": kogni_map.get("coverage"),
        "missing_rounds": kogni_map.get("missingRounds"),
        "unshown_rounds": kogni_map.get("unshownRounds"),
        "vod": kogni_map.get("vod"),
        "generated_from": kogni_data.get("key"),
    }
    if names.unmapped_v2t:
        errors.append("unmapped v2t roster names: " + ", ".join(names.unmapped_v2t))

    opts = {
        "time_tol": float(raw_case.get("time_tol", common_opts.get("time_tol", 1.0))),
        "label_prefix": raw_case.get("label_prefix", ""),
        "kill_scope": raw_case.get("kill_scope", common_opts.get("kill_scope", "counted")),
    }
    for rn in requested:
        if rn not in replay_rounds:
            errors.append(f"round {rn}: missing from v2t replay")
            continue
        if rn not in kogni_rounds:
            errors.append(f"round {rn}: missing from kogni map {kogni_map.get('name')}")
            continue
        tr = timing_rounds.get(str(rn))
        if tr is None:
            errors.append(f"round {rn}: missing from timing JSON")
            continue
        try:
            res = evaluate_round(replay_data, timing, kogni_data, kogni_map, kogni_rounds[rn], tr, rn, names, opts, kogni_path)
            case["rounds"].append(res)
        except Exception as exc:  # keep going in a suite; report the failing round
            errors.append(f"round {rn}: evaluation failed: {type(exc).__name__}: {exc}")

    if not case["rounds"] and not errors:
        errors.append("no rounds were evaluated")
    return case


def _counter(items) -> dict:
    out: dict = {}
    for it in items:
        out[it] = out.get(it, 0) + 1
    return dict(sorted(out.items()))


def _stat_block(values: list[float]) -> dict:
    vals = [v for v in values if v is not None]
    if not vals:
        return {"n": 0, "mean_sec": None, "mean_abs_sec": None, "max_abs_sec": None}
    absvals = [abs(v) for v in vals]
    return {
        "n": len(vals),
        "mean_sec": r(statistics.mean(vals)),
        "mean_abs_sec": r(statistics.mean(absvals)),
        "max_abs_sec": r(max(absvals)),
    }


def aggregate_cases(cases: list[dict]) -> dict:
    rounds = [(c, rn) for c in cases for rn in c.get("rounds", [])]
    results = [rn for _, rn in rounds]
    errors = [f"{c['label']}: {e}" for c in cases for e in c.get("errors", [])]

    # round metadata
    meta = {
        "total": len(results),
        "winner_match": sum(1 for r in results if r["round_meta"]["match"]["winner"]),
        "win_type_match": sum(1 for r in results if r["round_meta"]["match"]["win_type"]),
        "attacker_team_match": sum(1 for r in results if r["round_meta"]["match"]["attacker_team"]),
        "round_ok": sum(1 for r in results if r["round_meta"]["match"]["round_ok"]),
    }

    # kills (micro across rounds)
    matched_entries = [m for r in results for m in r["kills"]["matched"]]
    k_tot = sum(r["kills"]["summary"]["kogni_count"] for r in results)
    k_in_list = sum(r["kills"]["summary"].get("kogni_in_list", r["kills"]["summary"]["kogni_count"]) for r in results)
    k_excluded = sum(r["kills"]["summary"].get("kogni_excluded_noncounted", 0) for r in results)
    v_tot = sum(r["kills"]["summary"]["v2t_count"] for r in results)
    n_matched = sum(r["kills"]["summary"]["matched"] for r in results)
    n_missing = sum(r["kills"]["summary"]["missing"] for r in results)
    n_extra = sum(r["kills"]["summary"]["extra"] for r in results)
    weapon_compared = sum(r["kills"]["summary"]["weapon_compared"] for r in results)
    weapon_match = sum(r["kills"]["summary"]["weapon_match"] for r in results)
    weapon_mismatch = sum(r["kills"]["summary"]["weapon_mismatch"] for r in results)
    exact_match = sum(r["kills"]["summary"]["exact_match"] for r in results)
    pair_matches = sum(r["kills"]["summary"]["pair_matches"] for r in results)
    unknown_killer_matches = sum(r["kills"]["summary"]["unknown_killer_matches"] for r in results)
    recall = (n_matched / k_tot) if k_tot else None
    precision = (n_matched / v_tot) if v_tot else None
    f1 = (2 * precision * recall / (precision + recall)) if (precision is not None and recall is not None and (precision + recall) > 0) else None
    tol = 1.0
    for c in cases:
        for rn in c.get("rounds", []):
            tol = rn["kills"]["summary"]["residual"].get("tol_sec", tol)
            break
        break
    residuals = [m["residual_sec"] for m in matched_entries if m["residual_sec"] is not None]

    offsets = [{"label": f"{c['label']} / {rn['label']}", "round": rn["round"], "offset_sec": rn["boundaries"]["kill_offset_sec"]}
               for c, rn in rounds]
    anchors = [rn["boundaries"]["anchor_diff"]["aligned_sec"] for rn in results]
    ends = [rn["boundaries"]["round_end_diff"]["aligned_sec"] for rn in results]
    durations = [rn["boundaries"]["duration_diff_sec"] for rn in results]

    # plant / defuse
    plant_results = [rn["plant"] for rn in results]
    defuse_results = [rn["defuse"] for rn in results]

    # kogni coverage, deduped per (kogni file, map)
    cov_maps = []
    seen_cov = set()
    for c in cases:
        cov = (c.get("kogni_map") or {}).get("coverage") or {}
        key = (c["inputs"].get("kogni"), c.get("map"))
        if key in seen_cov:
            continue
        seen_cov.add(key)
        cov_maps.append({
            "kogni": c["inputs"].get("kogni"),
            "map": c.get("map"),
            "match_key": (c.get("kogni_map") or {}).get("generated_from"),
            "rounds": cov.get("rounds"),
            "kills": cov.get("kills"),
        })
    cov_rounds_read = sum(((m["rounds"] or {}).get("read") or 0) for m in cov_maps)
    cov_rounds_official = sum(((m["rounds"] or {}).get("official") or 0) for m in cov_maps)
    cov_kills_read = sum(((m["kills"] or {}).get("read") or 0) for m in cov_maps)
    cov_kills_official = sum(((m["kills"] or {}).get("official") or 0) for m in cov_maps)

    return {
        "rounds_evaluated": len(results),
        "errors": errors,
        "round_meta": meta,
        "kills": {
            "kogni_total": k_tot,
            "kogni_in_list": k_in_list,
            "kogni_excluded_noncounted": k_excluded,
            "oracle_kill_scope": (results[0]["kills"]["summary"].get("oracle_kill_scope") if results else None),
            "v2t_total": v_tot,
            "matched": n_matched,
            "missing": n_missing,
            "extra": n_extra,
            "pair_matches": pair_matches,
            "unknown_killer_matches": unknown_killer_matches,
            "killer_victim_match": n_matched,
            "killer_victim_verified": pair_matches,
            "weapon_compared": weapon_compared,
            "weapon_match": weapon_match,
            "weapon_mismatch": weapon_mismatch,
            "weapon_accuracy": r(weapon_match / weapon_compared) if weapon_compared else None,
            "exact_match": exact_match,
            "exact_accuracy": r(exact_match / n_matched) if n_matched else None,
            "recall": r(recall),
            "precision": r(precision),
            "f1": r(f1),
            "coverage": r(recall),
            "residual": residual_stats(residuals, tol),
        },
        "boundaries": {
            "kill_offsets_sec": offsets,
            "offsets_note": "per-round timeline/source constants; not an accuracy metric",
            "anchor_diff": _stat_block(anchors),
            "round_end_diff": _stat_block(ends),
            "duration_diff": _stat_block(durations),
            "definitions": {
                "anchor_diff": "(v2t.buyEndSec + offset) - kogni.combatStart",
                "round_end_diff": "(v2t.endSec + offset) - kogni.end",
                "duration_diff": "(v2t.endSec - v2t.buyEndSec) - (kogni.end - kogni.combatStart)",
            },
        },
        "plant": {
            "kogni_present": sum(1 for p in plant_results if p["kogni"] is not None),
            "v2t_present": sum(1 for p in plant_results if p["v2t"] is not None),
            "both_present": sum(1 for p in plant_results if p["kogni"] is not None and p["v2t"] is not None),
            "status_counts": _counter(p["status"] for p in plant_results),
            "time_ok": sum(1 for p in plant_results if p["checks"]["time"]["status"] == "match"),
            "time_mismatch": sum(1 for p in plant_results if p["checks"]["time"]["status"] == "mismatch"),
            "time_unaligned": sum(1 for p in plant_results if p["checks"]["time"]["status"] == "unaligned"),
            "planter_status_counts": _counter(p["checks"]["planter"]["status"] for p in plant_results),
            "site_status_counts": _counter(p["checks"]["site"]["status"] for p in plant_results),
            "source_status_counts": _counter(p["checks"]["source"]["status"] for p in plant_results),
        },
        "defuse": {
            "kogni_present": sum(1 for d in defuse_results if d["kogni"] is not None),
            "v2t_present": sum(1 for d in defuse_results if d["v2t"] is not None),
            "both_present": sum(1 for d in defuse_results if d["kogni"] is not None and d["v2t"] is not None),
            "status_counts": _counter(d["status"] for d in defuse_results),
            "time_ok": sum(1 for d in defuse_results if d["checks"]["time"]["status"] == "match"),
            "time_mismatch": sum(1 for d in defuse_results if d["checks"]["time"]["status"] == "mismatch"),
            "source_status_counts": _counter(d["checks"]["source"]["status"] for d in defuse_results),
            "end_reference_within_tol": sum(1 for d in defuse_results if (d.get("v2t_end_reference") or {}).get("within_tol")),
            "end_reference_n": sum(1 for d in defuse_results if (d.get("v2t_end_reference") or {}).get("aligned_residual_sec") is not None),
            "end_reference_note": "endSec fallback reference is reported only when v2t emits no defuse event (baseline); 0 after defuse events exist",
        },
        "kogni_coverage": {
            "maps": cov_maps,
            "rounds_read": cov_rounds_read,
            "rounds_official": cov_rounds_official,
            "rounds_read_over_official": r(cov_rounds_read / cov_rounds_official) if cov_rounds_official else None,
            "kills_read": cov_kills_read,
            "kills_official": cov_kills_official,
            "kills_read_over_official": r(cov_kills_read / cov_kills_official) if cov_kills_official else None,
            "note": "kogni oracle's own coverage vs official VLR stats; not v2t accuracy",
        },
    }


# ---------------------------------------------------------------------------
# Markdown
# ---------------------------------------------------------------------------
def _yes(flag) -> str:
    return "OK" if flag else "NG"


def _check_label(check) -> str:
    """Compact status text for a check dict (presence has 'ok', others 'status')."""
    if not isinstance(check, dict):
        return str(check)
    if "status" in check:
        return str(check["status"])
    if "ok" in check:
        return "match" if check["ok"] else "mismatch"
    return "n/a"


def _md_kill_table(matched: list[dict]) -> list[str]:
    lines = [
        "| kogni t (s) | v2t abs t (s) | v2t t (ms) | residual (s; + = v2t later) | killer -> victim | kogni weapon | v2t weapon | weapon |",
        "|---:|---:|---:|---:|---|---|---|---|",
    ]
    for m in matched:
        killer = m["kogni_killer"] if m["kogni_killer"] is not None else f"({m['kogni_special'] or 'null'})"
        vk = m["v2t_killer"] if m["v2t_killer"] is not None else "(none)"
        flag = "OK" if m["weapon_match"] else "NG"
        if m["match_method"] == "victim_time":
            flag += " (victim+time; oracle killer null)"
        lines.append(
            f"| {m['kogni_t']:.3f} | {m['v2t_abs_t']:.3f} | {m['v2t_t_ms']} | {fmt_s(m['residual_sec'], 3, signed=True)} | "
            f"{killer} -> {m['kogni_victim']} (v2t: {vk} -> {m['v2t_victim']}) | {m['kogni_weapon']} | {m['v2t_weapon']} | {flag} |"
        )
    return lines


def render_markdown(doc: dict) -> str:
    agg = doc["aggregate"]
    lines: list[str] = []
    lines.append("# v2t vs kogni.pro oracle — evaluation summary")
    lines.append("")
    lines.append(f"- generated_at: `{doc['generated_at']}`")
    lines.append(f"- schema: `{doc['schema']}`")
    lines.append(f"- suite: `{doc.get('suite', '')}`")
    lines.append(f"- time tolerance: ±{doc['parameters']['time_tol']} s (event after kill-time median alignment)")
    lines.append(f"- rounds evaluated: **{agg['rounds_evaluated']}**, tool/input errors: **{len(agg['errors'])}**")
    lines.append("")
    lines.append("## Overall")
    lines.append("")
    k = agg["kills"]
    res = k["residual"]
    b = agg["boundaries"]
    lines.append("| metric | value |")
    lines.append("|---|---|")
    lines.append(f"| kills: matched / kogni GT | **{k['matched']} / {k['kogni_total']}** (v2t emits {k['v2t_total']}; oracle kill scope `{k.get('oracle_kill_scope')}`) |")
    if k.get("kogni_excluded_noncounted"):
        lines.append(f"| oracle kills excluded by scope | {k['kogni_excluded_noncounted']} (kogni list had {k['kogni_in_list']}; runItBack/teamKill/null-killer are not in coverage.read) |")
    lines.append(f"| kills: missing / extra | {k['missing']} / {k['extra']} |")
    lines.append(f"| kill recall / precision / F1 | {f3(k['recall'])} / {f3(k['precision'])} / {f3(k['f1'])} |")
    lines.append(f"| killer+victim matched | {k['killer_victim_match']} / {k['matched']} (strict pair matches {k['pair_matches']}; oracle-unknown-killer victim+time {k['unknown_killer_matches']}) |")
    lines.append(f"| weapon accuracy (compared) | {k['weapon_match']} / {k['weapon_compared']} = {pct(k['weapon_accuracy'])} (mismatch {k['weapon_mismatch']}) |")
    lines.append(f"| exact (pair + weapon) | {k['exact_match']} / {k['matched']} = {pct(k['exact_accuracy'])} |")
    if res["n"]:
        lines.append(f"| kill-time residual (aligned v2t − kogni) | n={res['n']}, mean {res['mean_sec']:+.3f}s, mean abs {res['mean_abs_sec']:.3f}s, median abs {res['median_abs_sec']:.3f}s, p90 abs {res['p90_abs_sec']:.3f}s, max abs {res['max_abs_sec']:.3f}s |")
        lines.append(f"| residual within ±{res['tol_sec']}s | {res['within_tol']} / {res['n']} = {pct(res['within_tol_rate'])} |")
    else:
        lines.append("| kill-time residual | n/a (no matched kills) |")
    ad = b["anchor_diff"]
    ed = b["round_end_diff"]
    dd = b["duration_diff"]
    if ad["n"]:
        lines.append(f"| start-anchor diff (aligned) | mean {ad['mean_sec']:+.3f}s, mean abs {ad['mean_abs_sec']:.3f}s, max abs {ad['max_abs_sec']:.3f}s |")
        lines.append(f"| round-end diff (aligned) | mean {ed['mean_sec']:+.3f}s, mean abs {ed['mean_abs_sec']:.3f}s, max abs {ed['max_abs_sec']:.3f}s |")
        lines.append(f"| round duration diff | mean {dd['mean_sec']:+.3f}s, max abs {dd['max_abs_sec']:.3f}s |")
    rm = agg["round_meta"]
    lines.append(f"| round metadata | winner {rm['winner_match']}/{rm['total']}, winType {rm['win_type_match']}/{rm['total']}, attacker {rm['attacker_team_match']}/{rm['total']}, all OK {rm['round_ok']}/{rm['total']} |")
    p = agg["plant"]
    lines.append(f"| plant status | {p['status_counts']} — time OK {p['time_ok']}, mismatch {p['time_mismatch']}; planter {p['planter_status_counts']}; site {p['site_status_counts']}; source (diagnostic) {p['source_status_counts']} |")
    d = agg["defuse"]
    lines.append(f"| defuse status | {d['status_counts']} — time OK {d['time_ok']}, mismatch {d['time_mismatch']}; source (diagnostic) {d['source_status_counts']} |")
    cov = agg["kogni_coverage"]
    lines.append(f"| kogni oracle coverage (map-level, deduped) | rounds read/official {cov['rounds_read']}/{cov['rounds_official']}, kills read/official {cov['kills_read']}/{cov['kills_official']} |")
    lines.append("")
    lines.append("> Residual = (v2t_abs_t + offset) − kogni_t, offset = median(kogni_t − v2t_abs_t) over matched kills. "
                 "Positive = v2t later than kogni (same sign as the aligned boundary diffs). The raw offset is a VOD/timeline constant (see per-round JSON). "
                 "`anchor` compares v2t `buyEndSec` to kogni `combatStart`; `round_end` compares v2t `endSec` to kogni `end`. "
                 "Both include the kill-time offset, so they are on kogni's timeline.")
    lines.append("")
    lines.append("### Per-round overview")
    lines.append("")
    lines.append("| case | round | v2t / GT kills | matched | miss | extra | R | P | F1 | weapon | residual mean / max abs | anchor Δ | end Δ | winner | winType | attacker | plant | defuse |")
    lines.append("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|---:|---:|---|---|---|---|---|")
    for c in doc["cases"]:
        for rn in c.get("rounds", []):
            s = rn["kills"]["summary"]
            rr = s["residual"]
            bd = rn["boundaries"]
            mt = rn["round_meta"]["match"]
            res_txt = "n/a" if not rr["n"] else f"{rr['mean_sec']:+.2f} / {rr['max_abs_sec']:.2f}s"
            lines.append(
                f"| {c['label']} | {rn['round']} | {s['v2t_count']} / {s['kogni_count']} | {s['matched']} | {s['missing']} | {s['extra']} | "
                f"{f3(s['recall'])} | {f3(s['precision'])} | {f3(s['f1'])} | {s['weapon_match']}/{s['weapon_compared']} | {res_txt} | "
                f"{fmt_s(bd['anchor_diff']['aligned_sec'], 2, signed=True)} | {fmt_s(bd['round_end_diff']['aligned_sec'], 2, signed=True)} | "
                f"{_yes(mt['winner'])} | {_yes(mt['win_type'])} | {_yes(mt['attacker_team'])} | {rn['plant']['status']} | {rn['defuse']['status']} |"
            )
    lines.append("")
    lines.append("## Per-round details")
    lines.append("")
    for c in doc["cases"]:
        lines.append(f"### {c['label']}")
        lines.append("")
        _inp = c.get("inputs") or {}
        lines.append(f"- map: `{c.get('map')}`; kogni: `{_inp.get('kogni')}`; replay: `{_inp.get('replay')}`; timing: `{_inp.get('timing')}`")
        rinfo = c.get("roster") or {}
        if rinfo.get("aliases"):
            lines.append("- player aliases: " + ", ".join(f"`{k}` -> `{v}`" for k, v in rinfo["aliases"].items()))
        if rinfo.get("unmapped_v2t") or rinfo.get("kogni_only"):
            lines.append(f"- roster warnings: unmapped v2t={rinfo.get('unmapped_v2t')}; kogni-only={rinfo.get('kogni_only')}")
        for e in c.get("errors", []):
            lines.append(f"- **ERROR**: {e}")
        lines.append("")
        for rn in c.get("rounds", []):
            s = rn["kills"]["summary"]
            bd = rn["boundaries"]
            rm = rn["round_meta"]
            lines.append(f"#### {rn['label']}")
            lines.append("")
            lines.append(f"- round metadata: winner **{_yes(rm['match']['winner'])}** (v2t `{rm['v2t']['winner_letter']}` = {rm['v2t']['winner_team_key']} / {rm['v2t']['winner_role']}; kogni `{rm['kogni']['winner_team']}` / {rm['kogni']['winner_role']}), "
                         f"winType **{_yes(rm['match']['win_type'])}** (v2t `{rm['v2t']['win_type']}` -> `{rm['v2t']['win_type_normalized']}`; kogni `{rm['kogni']['win_type']}` -> `{rm['kogni']['win_type_normalized']}`), "
                         f"attackers **{_yes(rm['match']['attacker_team'])}** (v2t `{rm['v2t']['attacker_letter']}` -> {rm['v2t']['attacker_team_key']}; kogni `{rm['kogni']['attackers']}`)")
            lines.append(f"- round OK: **{_yes(rm['match']['round_ok'])}**; attacker roster common: {len(rm['attacker_roster']['common'])} (only v2t {rm['attacker_roster']['only_v2t']}; only kogni {rm['attacker_roster']['only_kogni']})")
            lines.append("")
            lines.append("| boundary item | v2t | kogni | aligned diff |")
            lines.append("|---|---:|---:|---:|")
            lines.append(f"| start anchor (v2t buyEndSec vs kogni combatStart) | {bd['v2t']['buy_end_sec']:.3f} | {bd['kogni']['combat_start']:.3f} | {fmt_s(bd['anchor_diff']['aligned_sec'], 3, signed=True)} |")
            lines.append(f"| round end (v2t endSec vs kogni end) | {bd['v2t']['end_sec']:.3f} | {bd['kogni']['end']:.3f} | {fmt_s(bd['round_end_diff']['aligned_sec'], 3, signed=True)} |")
            lines.append(f"| round duration (end − start anchor) | {bd['v2t']['duration_sec']:.3f} | {bd['kogni']['duration_sec']:.3f} | {fmt_s(bd['duration_diff_sec'], 3, signed=True)} |")
            lines.append(f"| roundT0Sec / buyStart | {bd['v2t']['round_t0_sec']:.3f} | {fmt_s(bd['kogni']['buy_start'], 3)} | n/a (definition differs) |")
            lines.append("")
            lines.append(f"- kill-time offset (raw timeline constant): **{fmt_s(s['offset_sec'], 3, signed=True)} s**; kogni endSource `{bd['kogni']['end_source']}`, confidence `{bd['kogni']['confidence']}`, kogni spike `{bd['kogni']['spike']}`")
            lines.append(f"- v2t timing consistency: buyEnd vs roundT0+freezetime = {bd['v2t']['timing_consistency']['buy_end_sec']:+.3f}s, end vs roundT0+durationMs = {bd['v2t']['timing_consistency']['end_sec']:+.3f}s")
            lines.append("")
            extra_scope = ""
            if s.get("kogni_excluded_noncounted"):
                extra_scope = f" (oracle list {s['kogni_in_list']}, {s['kogni_excluded_noncounted']} non-counted excluded)"
            lines.append(f"**Kills:** v2t {s['v2t_count']} / kogni {s['kogni_count']}{extra_scope}; matched **{s['matched']}**, missing **{s['missing']}**, extra **{s['extra']}**; "
                         f"recall {f3(s['recall'])}, precision {f3(s['precision'])}, F1 {f3(s['f1'])}; "
                         f"weapon {s['weapon_match']}/{s['weapon_compared']} ({pct(s['weapon_accuracy'])}), exact {s['exact_match']}/{s['matched']}.")
            rr = s["residual"]
            if rr["n"]:
                lines.append(f"Residual (aligned v2t − kogni): mean {rr['mean_sec']:+.3f}s, mean abs {rr['mean_abs_sec']:.3f}s, median abs {rr['median_abs_sec']:.3f}s, "
                             f"p90 abs {rr['p90_abs_sec']:.3f}s, max abs {rr['max_abs_sec']:.3f}s, within ±{rr['tol_sec']}s {rr['within_tol']}/{rr['n']}.")
            lines.append("")
            if rn["kills"]["matched"]:
                lines.extend(_md_kill_table(rn["kills"]["matched"]))
                lines.append("")
            if rn["kills"]["missing"]:
                lines.append("Missing (kogni kill not in v2t):")
                for m in rn["kills"]["missing"]:
                    lines.append(f"- t={m['kogni_t']:.3f}s {m['killer']} -> {m['victim']} ({m['weapon']}{', special=' + str(m['special']) if m['special'] else ''})")
                lines.append("")
            if rn["kills"]["extra"]:
                lines.append("Extra (v2t kill not in kogni):")
                for m in rn["kills"]["extra"]:
                    lines.append(f"- abs t={m['v2t_abs_t']:.3f}s (t={m['v2t_t_ms']}ms) {m['killer']} -> {m['victim']} ({m['weapon']})")
                lines.append("")
            pl = rn["plant"]
            lines.append(f"**Plant** — status `{pl['status']}`: kogni `{pl['kogni']}`; v2t `{pl['v2t']}`; checks: " +
                         ", ".join(f"{name}={_check_label(pl['checks'][name])}" for name in ("presence", "time", "planter", "site", "source")) + ".")
            if pl["checks"]["time"].get("aligned_residual_sec") is not None:
                lines.append(f"  - plant time residual (aligned v2t − kogni): {pl['checks']['time']['aligned_residual_sec']:+.3f}s (raw {fmt_s(pl['checks']['time']['raw_diff_sec'], 3, signed=True)}s)")
            for note in pl.get("notes", []):
                lines.append(f"  - {note}")
            lines.append("")
            df = rn["defuse"]
            lines.append(f"**Defuse** — status `{df['status']}`: kogni `{df['kogni']}`; v2t `{df['v2t']}`; checks: " +
                         ", ".join(f"{name}={_check_label(df['checks'][name])}" for name in ("presence", "time", "source")) + ".")
            if df.get("v2t_end_reference"):
                ref = df["v2t_end_reference"]
                lines.append(f"  - v2t end-time reference: endSec {ref['v2t_end_sec']:.3f}s, aligned residual {fmt_s(ref['aligned_residual_sec'], 3, signed=True)}s, within ±{doc['parameters']['time_tol']}s: {ref['within_tol']} (reference only, not a defuse event)")
            for note in df.get("notes", []):
                lines.append(f"  - {note}")
            lines.append("")
            for w in rn.get("warnings", []):
                lines.append(f"- WARNING: {w}")
            if rn.get("warnings"):
                lines.append("")
    if agg["errors"]:
        lines.append("## Errors")
        lines.append("")
        for e in agg["errors"]:
            lines.append(f"- {e}")
        lines.append("")
    lines.append("## Definitions / notes")
    lines.append("")
    lines.append("- **GT is kogni.pro VOD LAB public data** (`coverage` read/official in JSON). kogni is strong on events but not perfect (e.g. inferred plant/defuse); treat residual/mismatch as signals to inspect, not automatic v2t bugs.")
    lines.append("- **Coverage**: kill recall = matched / kogni kills; precision = matched / v2t kills; F1 harmonic mean; `coverage` is an alias of recall. Missing = kogni-only; extra = v2t-only.")
    lines.append("- **Oracle kill scope**: default `counted` drops kogni kill entries flagged `runItBack`, `teamKill`, or without a player killer; their count then matches kogni's map-level `coverage.kills.read` in the three matches (155→149, 120→119, 176→173), so v2t is not penalised for post-round/team/spike deaths. Baseline rounds contain none of these, so counted == all there. Use `--kill-scope all` to evaluate every entry in `kills`.")
    lines.append("- **Timing**: raw offset = median(kogni − v2t_abs) over matched kills. Residual = (v2t_abs + offset) − kogni; positive = v2t later than kogni (same sign as aligned boundary diffs). The offset itself is a VOD/source timeline constant and is NOT a latency metric.")
    lines.append("- **Start anchor** is v2t `buyEndSec` (= roundT0 + freezetime end) vs kogni `combatStart`, not v2t `roundT0Sec` vs kogni combatStart. Raw boundary diffs include the whole timeline offset; only aligned diffs are meaningful.")
    lines.append("- **Plant/defuse not implemented in v2t (baseline)**: plant events carry `actorId: null` / no site / no source -> field status `not_implemented`; v2t emits no defuse event -> status `not_implemented`. No defuse event is counted; the end-time reference is informational only.")
    lines.append("- **Source is diagnostic (after-fix replays)**: plant overall status requires presence + time + planter + site; defuse overall status requires presence + time. A source label difference is `checks.source.status=\"diff\"` plus notes/warnings and never turns an otherwise matching event into `mismatch` (kogni `seen`/`display` and v2t `inferred` are measurement-method labels).")
    lines.append("- **2D coordinates** are not part of kogni public data; use `ml/replay_video/eval_tracker_yolo.py` for tracker vs YOLO pseudo-GT.")
    lines.append("")
    return "\n".join(lines)


# ---------------------------------------------------------------------------
# main
# ---------------------------------------------------------------------------
def build_arg_parser() -> argparse.ArgumentParser:
    ap = argparse.ArgumentParser(
        description="Evaluate v2t replay events against kogni.pro oracle data (rounds, kills, plant/defuse, timing).",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=__doc__.split("Usage\n-----", 1)[-1] if "Usage\n-----" in __doc__ else "",
    )
    src = ap.add_argument_group("single-case inputs (or use --suite)")
    src.add_argument("--replay", help="v2t replay JSON (replayData wrapper or bare)")
    src.add_argument("--timing", help="v2t timing JSON sidecar")
    src.add_argument("--kogni", help="kogni match JSON (e.g. kogni-match-vlr-734311.json)")
    src.add_argument("--map", help="kogni map name (Split/Lotus/Sunset/Pearl/...); default: from replay map")
    src.add_argument("--rounds", help="rounds to evaluate: '3', '1,3', '1-5' or 'all' (default all)")
    src.add_argument("--label", help="label for this case")
    src.add_argument("--alias", action="append", metavar="V2T=KOGNI", help="extra player alias, repeatable (e.g. 'spikeziN=spike')")
    batch = ap.add_argument_group("batch inputs")
    batch.add_argument("--suite", help="suite JSON: {cases:[{label,replay,timing,kogni,map,rounds,aliases,time_tol}]}")
    out = ap.add_argument_group("output")
    out.add_argument("--out", help="write JSON result here")
    out.add_argument("--markdown", "--md", dest="markdown", help="write Markdown summary here")
    out.add_argument("--time-tol", type=float, default=1.0, help="tolerance in seconds for aligned residuals / anchor / plant / defuse time checks (default 1.0)")
    out.add_argument("--kill-scope", choices=["counted", "all"], default="counted",
                     help="oracle kill scope: 'counted' (default) excludes kogni runItBack/teamKill/null-killer entries so GT matches kogni coverage.read; 'all' uses every entry in kogni map.kills")
    out.add_argument("--quiet", action="store_true", help="do not print the console summary")
    return ap


def main(argv: list[str] | None = None) -> int:
    ap = build_arg_parser()
    args = ap.parse_args(argv)

    if not args.suite and not (args.replay and args.timing and args.kogni):
        ap.error("either --suite, or all of --replay --timing --kogni are required")
    if args.suite and (args.replay or args.timing or args.kogni or args.rounds):
        ap.error("--suite cannot be combined with --replay/--timing/--kogni/--rounds")

    suite_path = None
    if args.suite:
        suite_path = Path(args.suite).resolve()
        try:
            suite = load_json(suite_path)
        except EvalError as exc:
            print(f"error: {exc}", file=sys.stderr)
            return 2
        if not isinstance(suite, dict) or not isinstance(suite.get("cases"), list):
            print("error: suite JSON must be an object with a 'cases' list", file=sys.stderr)
            return 2
        base_dir = suite_path.parent
        raw_cases = suite["cases"]
        default_tol = float(suite.get("time_tol", args.time_tol))
        default_kill_scope = suite.get("kill_scope", args.kill_scope)
    else:
        base_dir = Path.cwd()
        raw_cases = [{
            "label": args.label or "single",
            "replay": args.replay,
            "timing": args.timing,
            "kogni": args.kogni,
            "map": args.map,
            "rounds": args.rounds if args.rounds is not None else "all",
            "aliases": {},
        }]
        default_tol = float(args.time_tol)
        default_kill_scope = args.kill_scope

    common_opts = {
        "time_tol": default_tol,
        "aliases": args.alias or [],
        "map": args.map,
        "rounds": args.rounds,
        "kill_scope": default_kill_scope,
    }
    cases = []
    for raw in raw_cases:
        if not isinstance(raw, dict):
            cases.append({"label": str(raw), "inputs": {}, "rounds": [], "errors": ["case is not an object"]})
            continue
        if not raw.get("label"):
            raw = dict(raw, label=raw.get("name") or Path(str(raw.get("replay", "case"))).stem)
        # suite-level default aliases/tolerance merged with per-case overrides
        merged_aliases = dict(suite.get("aliases", {}) if args.suite else {})
        merged_aliases.update(raw.get("aliases") or {})
        raw = dict(raw, aliases=merged_aliases)
        cases.append(evaluate_case(raw, base_dir, common_opts))

    agg = aggregate_cases(cases)
    doc = {
        "schema": SCHEMA,
        "generated_at": datetime.now(JST).isoformat(timespec="seconds"),
        "suite": str(suite_path) if suite_path else None,
        "parameters": {
            "time_tol": common_opts["time_tol"],
            "kill_scope": common_opts["kill_scope"],
            "source_policy": "diagnostic: overall plant requires presence+time+planter+site; overall defuse requires presence+time; source differences are checks.source.status='diff' plus notes/warnings and never turn an otherwise matching event into mismatch",
            "kill_offset_definition": "median(kogni_t - v2t_abs_t) over matched kills (per round)",
            "residual_definition": "(v2t_abs_t + offset_sec) - kogni_t; positive = v2t later than kogni",
            "anchor_definition": "(v2t.buyEndSec + offset_sec) - kogni.combatStart",
            "round_end_definition": "(v2t.endSec + offset_sec) - kogni.end",
            "v2t_abs_time": "roundT0Sec + event.t/1000",
            "aliases": {k: v for k, v in DEFAULT_ALIASES.items()},
        },
        "cases": cases,
        "aggregate": agg,
    }

    md = render_markdown(doc)
    if args.out:
        out_path = Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(json.dumps(doc, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if args.markdown:
        md_path = Path(args.markdown)
        md_path.parent.mkdir(parents=True, exist_ok=True)
        md_path.write_text(md + "\n", encoding="utf-8")

    if not args.quiet:
        k = agg["kills"]
        res = k["residual"]
        ad = agg["boundaries"]["anchor_diff"]
        ed = agg["boundaries"]["round_end_diff"]
        print(f"v2t vs kogni oracle: {agg['rounds_evaluated']} round(s), errors {len(agg['errors'])}")
        for c in cases:
            for rn in c.get("rounds", []):
                s = rn["kills"]["summary"]
                rr = s["residual"]
                bd = rn["boundaries"]
                print(
                    f"  {c['label']} R{rn['round']}: kills {s['matched']}/{s['kogni_count']} "
                    f"(v2t {s['v2t_count']}, miss {s['missing']}, extra {s['extra']}), "
                    f"R {f3(s['recall'])} P {f3(s['precision'])} F1 {f3(s['f1'])} (JSON holds null when undefined), weapon {s['weapon_match']}/{s['weapon_compared']}, "
                    f"offset {fmt_s(s['offset_sec'], 3, signed=True)}s, "
                    f"residual mean {fmt_s(rr['mean_sec'], 3, signed=True)} maxabs {fmt_s(rr['max_abs_sec'], 3)}s, "
                    f"anchor {fmt_s(bd['anchor_diff']['aligned_sec'], 3, signed=True)}s end {fmt_s(bd['round_end_diff']['aligned_sec'], 3, signed=True)}s, "
                    f"plant {rn['plant']['status']}, defuse {rn['defuse']['status']}, roundOK {rn['round_meta']['match']['round_ok']}"
                )
            for e in c.get("errors", []):
                print(f"  ! {c['label']}: {e}")
        if agg["rounds_evaluated"]:
            print(
                f"TOTAL: kills {k['matched']}/{k['kogni_total']} (missing {k['missing']}, extra {k['extra']}), "
                f"R {f3(k['recall'])} P {f3(k['precision'])} F1 {f3(k['f1'])} (JSON holds null when undefined), weapon {k['weapon_match']}/{k['weapon_compared']} "
                f"({pct(k['weapon_accuracy'])}), exact {k['exact_match']}/{k['matched']}, "
                f"residual mean {fmt_s(res['mean_sec'], 3, signed=True)}s meanabs {fmt_s(res['mean_abs_sec'], 3)}s maxabs {fmt_s(res['max_abs_sec'], 3)}s, "
                f"anchor mean {fmt_s(ad['mean_sec'], 3, signed=True)}s end mean {fmt_s(ed['mean_sec'], 3, signed=True)}s"
            )
        if args.out:
            print(f"wrote {args.out}")
        if args.markdown:
            print(f"wrote {args.markdown}")
    return 1 if agg["errors"] else 0


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        try:
            sys.stdout.reconfigure(encoding="utf-8", errors="replace")
            sys.stderr.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass
    raise SystemExit(main())
