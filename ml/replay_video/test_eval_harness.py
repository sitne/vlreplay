#!/usr/bin/env python3
"""Unit tests for the evaluation harness (stdlib unittest; synthetic fixtures).

Run:  python ml/replay_video/test_eval_harness.py
  or: python -m unittest discover -s ml/replay_video -p "test_*.py"
"""
from __future__ import annotations

import math
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import eval_kogni as ek  # noqa: E402
import eval_tracker_yolo as et  # noqa: E402


ROSTER = {
    "1": {"name": "spikeziN", "team": "A"},
    "2": {"name": "JAWGEMO", "team": "B"},
    "3": {"name": "Sato", "team": "A"},
    "4": {"name": "leaf", "team": "B"},
}
PLAYERS = [
    {"name": "spike", "team": "A"},
    {"name": "jawgemo", "team": "B"},
    {"name": "Sato", "team": "A"},
    {"name": "leaf", "team": "B"},
]


def names():
    return ek.NameMap(ROSTER, PLAYERS)


def kill(t, killer, victim, weapon, **flags):
    d = {"t": t, "killer": killer, "victim": victim, "weapon": weapon}
    d.update(flags)
    return d


def vkill(t_ms, actor, target, weapon):
    return {"t": t_ms, "type": "kill", "actorId": actor, "targetId": target, "weapon": weapon}


class NameAndTypeTests(unittest.TestCase):
    def test_aliases_and_case(self):
        n = names()
        self.assertEqual(n.v2t_key["1"], "spike")       # spikeziN -> spike
        self.assertEqual(n.v2t_key["2"], "jawgemo")     # case-insensitive
        self.assertEqual(n.v2t_key["3"], "sato")
        self.assertEqual(n.unmapped_v2t, [])
        self.assertEqual(n.kogni_only, [])

    def test_extra_alias(self):
        n = ek.NameMap({"9": {"name": "somePlayer", "team": "A"}}, [{"name": "otherName", "team": "A"}], {"somePlayer": "otherName"})
        self.assertEqual(n.unmapped_v2t, [])
        self.assertEqual(n.kogni_only, [])

    def test_win_type_aliases(self):
        pairs = [
            ("defuse", "bombDefused", "defuse"),
            ("elimination", "opponentEliminated", "elimination"),
            ("spike", "bombExploded", "detonation"),
            ("spike", "bombDetonated", "detonation"),
            ("time", "timeExpired", "time"),
        ]
        for kogni_raw, v2t_raw, expected in pairs:
            self.assertEqual(ek.norm_win_type(kogni_raw), expected)
            self.assertEqual(ek.norm_win_type(v2t_raw), expected)

    def test_parse_rounds(self):
        self.assertEqual(ek.parse_rounds("3", [1, 2, 3]), [3])
        self.assertEqual(ek.parse_rounds("1,3", [1, 2, 3]), [1, 3])
        self.assertEqual(ek.parse_rounds("2-4", [1, 2, 3, 4, 5]), [2, 3, 4])
        self.assertEqual(ek.parse_rounds("all", [3, 1, 2]), [1, 2, 3])
        self.assertEqual(ek.parse_rounds([6], [6]), [6])
        with self.assertRaises(ek.EvalError):
            ek.parse_rounds("9", [1, 2])


class KillMatchingTests(unittest.TestCase):
    def setUp(self):
        self.kogni_all = [
            kill(610.0, "jawgemo", "spike", "phantom"),              # A: normal
            kill(620.0, "spike", "leaf", "hunters-fury", special="ability"),  # B: ult weapon
            kill(630.0, None, "Sato", None, special="spike"),        # C: null killer (spike death)
            kill(640.0, "jawgemo", "Sato", "phantom", runItBack=True),  # D: post-round
            kill(650.0, "spike", "jawgemo", "phantom", teamKill=True),  # E: team kill
        ]
        self.v2t_all = [
            vkill(10000, "2", "1", "phantom"),   # abs 110 -> A
            vkill(19500, "1", "4", "phantom"),   # abs 119.5 -> B (weapon mismatch)
            vkill(30000, "4", "3", "phantom"),   # abs 130 -> C via victim+time
            vkill(50000, "1", "3", "phantom"),   # abs 150 -> extra
        ]
        self.n = names()

    def test_counted_scope_default(self):
        r = ek.eval_kills({"events": self.v2t_all}, {}, self.kogni_all, self.n, round_t0=100.0, tol_sec=1.0)
        s = r["summary"]
        self.assertEqual(s["kogni_count"], 2)               # only A,B counted
        self.assertEqual(s["kogni_in_list"], 5)
        self.assertEqual(s["kogni_excluded_noncounted"], 3)  # null-killer, runItBack, teamKill
        self.assertEqual(s["oracle_flags"], {"run_it_back": 1, "team_kill": 1, "null_killer": 1})
        self.assertEqual((s["v2t_count"], s["matched"], s["missing"], s["extra"]), (4, 2, 0, 2))
        self.assertEqual((s["weapon_compared"], s["weapon_match"], s["weapon_mismatch"]), (2, 1, 1))
        self.assertAlmostEqual(s["recall"], 1.0)
        self.assertAlmostEqual(s["precision"], 0.5)
        self.assertAlmostEqual(s["offset_sec"], 500.25)
        self.assertAlmostEqual(s["residual"]["mean_sec"], 0.0, places=4)
        self.assertAlmostEqual(s["residual"]["max_abs_sec"], 0.25, places=4)
        self.assertEqual(len(r["missing"]), 0)
        self.assertEqual(len(r["extra"]), 2)
        # sign: A v2t abs 110, offset 500.25 -> aligned 610.25 vs kogni 610 => +0.25 (v2t later)
        a = next(m for m in r["matched"] if m["kogni_t"] == 610.0)
        self.assertAlmostEqual(a["residual_sec"], 0.25, places=4)
        b = next(m for m in r["matched"] if m["kogni_t"] == 620.0)
        self.assertAlmostEqual(b["residual_sec"], -0.25, places=4)
        self.assertFalse(b["weapon_match"])

    def test_all_scope_null_killer_fallback(self):
        r = ek.eval_kills({"events": self.v2t_all}, {}, self.kogni_all, self.n, round_t0=100.0, tol_sec=1.0, kill_scope="all")
        s = r["summary"]
        self.assertEqual((s["kogni_count"], s["matched"], s["missing"], s["extra"]), (5, 3, 2, 1))
        self.assertEqual((s["pair_matches"], s["unknown_killer_matches"]), (2, 1))
        c = next(m for m in r["matched"] if m["kogni_t"] == 630.0)
        self.assertEqual(c["match_method"], "victim_time")
        self.assertIsNone(c["killer_match"])
        self.assertEqual({m["victim"] for m in r["missing"]}, {"Sato", "jawgemo"})
        # offset over matched A,B,C raw deltas 500, 500.5, 500 => median 500
        self.assertAlmostEqual(s["offset_sec"], 500.0)
        self.assertAlmostEqual(c["residual_sec"], 0.0, places=4)


class PlantDefuseTests(unittest.TestCase):
    def setUp(self):
        self.n = ek.NameMap({"1": {"name": "trent", "team": "A"}, "2": {"name": "other", "team": "B"}},
                            [{"name": "trent", "team": "A"}, {"name": "other", "team": "B"}])

    def test_plant_full_fields_match(self):
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "inferred"}}
        rr = {"events": [{"type": "plant", "t": 90000, "actorId": "1", "site": "A", "source": "inferred"}]}
        out = ek.eval_plant(rr, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["time"]["status"], "match")
        self.assertAlmostEqual(out["checks"]["time"]["aligned_residual_sec"], 0.1, places=4)  # 190.3 - 190.2
        self.assertEqual(out["checks"]["planter"]["status"], "match")
        self.assertEqual(out["checks"]["site"]["status"], "match")
        self.assertEqual(out["checks"]["source"]["status"], "match")

    def test_plant_source_diff_is_diagnostic(self):
        # kogni observed via "seen", v2t label may say "inferred" (method label):
        # source difference must not make an otherwise matching plant a mismatch.
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "seen"}}
        rr = {"events": [{"type": "plant", "t": 90000, "actorId": "1", "site": "A", "source": "inferred"}]}
        out = ek.eval_plant(rr, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["time"]["status"], "match")
        self.assertEqual(out["checks"]["planter"]["status"], "match")
        self.assertEqual(out["checks"]["site"]["status"], "match")
        self.assertEqual(out["checks"]["source"]["status"], "diff")
        self.assertTrue(any("diagnostic" in n and "source differs" in n for n in out["notes"]))

    def test_plant_planter_mismatch_still_mismatch_with_source_diff(self):
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "seen"}}
        rr = {"events": [{"type": "plant", "t": 90000, "actorId": "2", "site": "A", "source": "inferred"}]}
        out = ek.eval_plant(rr, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["checks"]["planter"]["status"], "mismatch")
        self.assertEqual(out["checks"]["source"]["status"], "diff")
        self.assertEqual(out["status"], "mismatch")

    def test_plant_missing_source_still_match_when_fields_match(self):
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "seen"}}
        rr = {"events": [{"type": "plant", "t": 90000, "actorId": "1", "site": "A"}]}
        out = ek.eval_plant(rr, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["source"]["status"], "not_implemented")
        self.assertTrue(any("v2t plant has no source field" in n for n in out["notes"]))

    def test_plant_unimplemented_baseline_shape(self):
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "inferred"}}
        rr = {"events": [{"type": "plant", "t": 90000, "actorId": None, "pos": None}]}
        out = ek.eval_plant(rr, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["status"], "partial")
        self.assertEqual(out["checks"]["time"]["status"], "match")
        self.assertEqual(out["checks"]["planter"]["status"], "not_implemented")
        self.assertEqual(out["checks"]["site"]["status"], "not_implemented")
        self.assertEqual(out["checks"]["source"]["status"], "not_implemented")
        self.assertTrue(any("not implemented" in n for n in out["notes"]))

    def test_plant_no_event(self):
        kogni_round = {"plant": {"t": 190.2, "site": "A", "player": "trent", "source": "inferred"}}
        out = ek.eval_plant({"events": []}, kogni_round, self.n, round_t0=100.0, offset=0.3, tol_sec=1.0)
        self.assertEqual(out["status"], "not_implemented")
        self.assertIsNone(out["v2t"])

    def test_defuse_missing_is_not_implemented(self):
        kogni_round = {"defuse": {"t": 752.117, "source": "inferred"}}
        out = ek.eval_defuse({"events": []}, kogni_round, self.n, round_t0=176.9, offset=444.0, end_sec=308.0, tol_sec=1.0)
        self.assertEqual(out["status"], "not_implemented")
        self.assertIsNone(out["v2t"])
        self.assertTrue(out["v2t_end_reference"]["within_tol"])
        self.assertAlmostEqual(out["v2t_end_reference"]["aligned_residual_sec"], -0.117, places=4)

    def test_defuse_event_match(self):
        kogni_round = {"defuse": {"t": 752.117, "source": "inferred"}}
        rr = {"events": [{"type": "defuse", "t": 131100, "actorId": "1", "source": "inferred"}]}
        out = ek.eval_defuse(rr, kogni_round, self.n, round_t0=176.9, offset=444.0, end_sec=308.0, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["time"]["status"], "match")
        self.assertEqual(out["checks"]["source"]["status"], "match")
        self.assertEqual(out["checks"]["presence"]["ok"], True)

    def test_defuse_source_diff_is_diagnostic_sunset_plantfix_values(self):
        # Real after-fix Sunset R6 values: kogni defuse seen vs v2t end-derived
        # inferred; residual -0.1755s (within tol) -> overall match, source diff.
        kogni_round = {"defuse": {"t": 15373.433, "source": "seen"}}
        rr = {"events": [{"type": "defuse", "t": 133850, "actorId": None, "source": "inferred"}]}
        out = ek.eval_defuse(rr, kogni_round, self.n, round_t0=579.15, offset=14660.2575, end_sec=713.0, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["time"]["status"], "match")
        self.assertAlmostEqual(out["checks"]["time"]["aligned_residual_sec"], -0.1755, places=4)
        self.assertEqual(out["checks"]["source"]["status"], "diff")
        self.assertTrue(any("source differs" in n and "diagnostic" in n for n in out["notes"]))
        # an explicit defuse event exists -> no end-time fallback reference
        self.assertIsNone(out["v2t_end_reference"])

    def test_defuse_time_mismatch_still_mismatch_with_source_diff(self):
        kogni_round = {"defuse": {"t": 713.433, "source": "seen"}}
        rr = {"events": [{"type": "defuse", "t": 135850, "source": "inferred"}]}  # abs 715.0 -> +1.567s
        out = ek.eval_defuse(rr, kogni_round, self.n, round_t0=579.15, offset=0.0, end_sec=713.0, tol_sec=1.0)
        self.assertEqual(out["checks"]["time"]["status"], "mismatch")
        self.assertEqual(out["checks"]["source"]["status"], "diff")
        self.assertEqual(out["status"], "mismatch")

    def test_defuse_missing_source_still_match_when_time_matches(self):
        kogni_round = {"defuse": {"t": 752.117, "source": "inferred"}}
        rr = {"events": [{"type": "defuse", "t": 131100, "actorId": None}]}
        out = ek.eval_defuse(rr, kogni_round, self.n, round_t0=176.9, offset=444.0, end_sec=308.0, tol_sec=1.0)
        self.assertEqual(out["status"], "match")
        self.assertEqual(out["checks"]["source"]["status"], "not_implemented")
        self.assertTrue(any("diagnostic" in n for n in out["notes"]))

    def test_defuse_both_absent(self):
        out = ek.eval_defuse({"events": []}, {"defuse": None}, self.n, round_t0=100.0, offset=0.0, end_sec=150.0, tol_sec=1.0)
        self.assertEqual(out["status"], "both_absent")

    def test_source_status_helper(self):
        self.assertEqual(ek._source_status("seen", "inferred"), "diff")
        self.assertEqual(ek._field_status("seen", "inferred"), "mismatch")  # required fields stay strict
        self.assertEqual(ek._source_status("seen", "seen"), "match")
        self.assertEqual(ek._source_status(None, None), "not_applicable")
        self.assertEqual(ek._source_status("seen", None), "not_implemented")
        self.assertEqual(ek._source_status(None, "inferred"), "unexpected")


class RoundMetaTests(unittest.TestCase):
    def test_roles_and_rosters(self):
        roster = {
            "1": {"name": "Sato", "team": "A"}, "3": {"name": "kiNgg", "team": "A"},
            "4": {"name": "leaf", "team": "B"}, "5": {"name": "trent", "team": "B"},
        }
        players = [{"name": "Sato", "team": "LEV"}, {"name": "kiNgg", "team": "LEV"},
                   {"name": "leaf", "team": "G2"}, {"name": "trent", "team": "G2"}]
        n = ek.NameMap(roster, players)
        kogni_map = {"players": players}
        kr = {"winner": "LEV", "winType": "defuse", "attackers": "G2"}
        rr = {"winner": "A", "winType": "bombDefused", "attackerTeam": "B"}
        meta = ek.eval_round_meta(rr, kr, kogni_map, n)
        self.assertTrue(meta["match"]["winner"])
        self.assertTrue(meta["match"]["win_type"])
        self.assertTrue(meta["match"]["attacker_team"])
        self.assertTrue(meta["match"]["round_ok"])
        self.assertEqual(meta["v2t"]["winner_team_key"], "LEV")
        self.assertEqual(meta["kogni"]["winner_role"], "defense")
        # wrong winType: v2t bombExploded vs kogni elimination on a planted-spike elimination finish
        kr2 = {"winner": "NRG", "winType": "elimination", "attackers": "NRG"}
        rr2 = {"winner": "A", "winType": "bombExploded", "attackerTeam": "A"}
        p2 = [{"name": "a", "team": "NRG"}, {"name": "b", "team": "C9"}]
        n2 = ek.NameMap({"1": {"name": "a", "team": "A"}, "2": {"name": "b", "team": "B"}}, p2)
        m2 = ek.eval_round_meta(rr2, kr2, {"players": p2}, n2)
        self.assertFalse(m2["match"]["win_type"])
        self.assertFalse(m2["match"]["round_ok"])


class TimeCheckTests(unittest.TestCase):
    def test_residual_sign(self):
        # kogni 100.0; v2t abs 99.5 + offset 0.6 = 100.1 -> v2t later => +0.1
        t = ek._time_check(100.0, 99.5, 0.6, 1.0)
        self.assertAlmostEqual(t["aligned_residual_sec"], 0.1, places=4)
        self.assertEqual(t["status"], "match")
        t2 = ek._time_check(100.0, 98.0, 0.6, 1.0)
        self.assertEqual(t2["status"], "mismatch")


class TrackerMathTests(unittest.TestCase):
    def test_rotation(self):
        self.assertEqual(et.rotate_norm_cw(0.2, 0.3, 1), (0.7, 0.2))
        self.assertEqual(et.rotate_norm_cw(0.2, 0.3, 2), (0.8, 0.7))
        self.assertEqual(et.rotate_norm_cw(0.2, 0.3, 3), (0.3, 0.8))
        self.assertEqual(et.rotate_norm_cw(0.2, 0.3, 4), (0.2, 0.3))

    def test_map_projector_sunset(self):
        meta = {"xMultiplier": 7.8e-05, "yMultiplier": -7.8e-05, "xScalarToAdd": 0.5, "yScalarToAdd": 0.515625}
        tf = {"x0": 41, "y0": 41, "size": 415, "rot_k": 0}
        p = et.MapProjector(meta, tf, 38, 38)
        # world (0,0) -> norm (0.5, 0.515625) -> frame (248.5, 254.984375) -> crop (210.5, 216.984375)
        x, y = p.world_to_crop(0.0, 0.0)
        self.assertAlmostEqual(x, 210.5, places=6)
        self.assertAlmostEqual(y, 216.984375, places=6)

    def test_positions_at_interpolation_and_bounds(self):
        snaps = {
            0: {"a": (0.0, 0.0), "b": (0.0, 0.0)},
            100: {"a": (10.0, 0.0), "b": (0.0, 10.0), "c": (5.0, 5.0)},
        }
        times = [0, 100]
        out = et.positions_at(snaps, times, 50.0)
        self.assertAlmostEqual(out["a"][0], 5.0)
        self.assertAlmostEqual(out["b"][1], 5.0)
        self.assertNotIn("c", out)   # actor missing at one endpoint is excluded (legacy semantics)
        # beyond the last snapshot: clamp to last, no extrapolation
        out2 = et.positions_at(snaps, times, 250.0)
        self.assertEqual(out2["a"], (10.0, 0.0))
        # before the first snapshot: clamp to first
        out3 = et.positions_at(snaps, times, -50.0)
        self.assertEqual(out3["a"], (0.0, 0.0))

    def test_prf(self):
        p, r_, f1 = et._prf(2, 1, 0)
        self.assertAlmostEqual(p, 2 / 3)
        self.assertAlmostEqual(r_, 1.0)
        self.assertAlmostEqual(f1, 0.8)
        self.assertEqual(et._prf(0, 0, 0), (0.0, 0.0, 0.0))

    def test_frame_times(self):
        self.assertEqual(et.parse_frame_times("612, 613,614"), [612.0, 613.0, 614.0])


if __name__ == "__main__":
    unittest.main(verbosity=2)
