package vodanalyze

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestClusterUtilities_SmokeClustering(t *testing.T) {
	// Unsorted smoke observations spanning 9s (within 4s..25s, 3000ms step <= 3500ms gap)
	// with varying confidences, plus a second distant smoke to verify spatial separation.
	obs := []UtilityObs{
		{TMs: 8000, U: 0.30, V: 0.40, RadiusUV: 0.04, Kind: "smoke", Slug: "dark_cover", Team: "atk", AgentHint: "omen", Conf: 0.8},
		{TMs: 5000, U: 0.31, V: 0.41, RadiusUV: 0.042, Kind: "smoke", Slug: "dark_cover", Team: "atk", AgentHint: "omen", Conf: 0.4},
		{TMs: 11000, U: 0.305, V: 0.395, RadiusUV: 0.038, Kind: "smoke", Slug: "dark_cover", Team: "atk", AgentHint: "omen", Conf: 0.8},
		{TMs: 14000, U: 0.30, V: 0.40, RadiusUV: 0.04, Kind: "smoke", Slug: "dark_cover", Team: "def", AgentHint: "omen", Conf: 0.2},
		// Separate smoke far away (6s duration, 3000ms step <= 3500ms gap)
		{TMs: 6000, U: 0.75, V: 0.20, RadiusUV: 0.045, Kind: "smoke", Slug: "sky_smoke", Team: "def", AgentHint: "brimstone", Conf: 0.9},
		{TMs: 9000, U: 0.755, V: 0.205, RadiusUV: 0.045, Kind: "smoke", Slug: "sky_smoke", Team: "def", AgentHint: "brimstone", Conf: 0.9},
		{TMs: 12000, U: 0.75, V: 0.20, RadiusUV: 0.045, Kind: "smoke", Slug: "sky_smoke", Team: "def", AgentHint: "brimstone", Conf: 0.9},
	}

	got := ClusterUtilities(obs)
	if len(got) != 2 {
		t.Fatalf("expected 2 smoke clusters, got %d: %+v", len(got), got)
	}

	s1 := got[0]
	if s1.StartMs != 5000 || s1.EndMs != 14000 {
		t.Errorf("smoke 1 times = [%d, %d], want [5000, 14000]", s1.StartMs, s1.EndMs)
	}
	if s1.ObsCount != 4 {
		t.Errorf("smoke 1 obsCount = %d, want 4", s1.ObsCount)
	}
	if s1.Kind != "smoke" || s1.Slug != "dark_cover" || s1.Team != "atk" || s1.AgentHint != "omen" {
		t.Errorf("smoke 1 metadata mismatch: %+v", s1)
	}
	wantU := (0.30*0.8 + 0.31*0.4 + 0.305*0.8 + 0.30*0.2) / 2.2
	wantV := (0.40*0.8 + 0.41*0.4 + 0.395*0.8 + 0.40*0.2) / 2.2
	wantConf := (0.8 + 0.4 + 0.8 + 0.2) / 4.0
	if !almostEqual(s1.U, wantU, 1e-6) || !almostEqual(s1.V, wantV, 1e-6) {
		t.Errorf("smoke 1 UV = (%.6f, %.6f), want (%.6f, %.6f)", s1.U, s1.V, wantU, wantV)
	}
	if !almostEqual(s1.MeanConf, wantConf, 1e-6) {
		t.Errorf("smoke 1 MeanConf = %.6f, want %.6f", s1.MeanConf, wantConf)
	}

	s2 := got[1]
	if s2.StartMs != 6000 || s2.EndMs != 12000 || s2.Slug != "sky_smoke" || s2.Team != "def" {
		t.Errorf("smoke 2 mismatch: %+v", s2)
	}
}

func TestClusterUtilities_WallEndpointAveraging(t *testing.T) {
	// Wall observations with alternating/flipped endpoint order across frames.
	obs := []UtilityObs{
		{TMs: 1000, U: 0.20, V: 0.30, EndU: 0.50, EndV: 0.60, Kind: "wall", Slug: "toxic_screen", Team: "atk", AgentHint: "viper", Conf: 0.8},
		// Flipped endpoints on frame 2
		{TMs: 3000, U: 0.52, V: 0.62, EndU: 0.22, EndV: 0.32, Kind: "wall", Slug: "toxic_screen", Team: "atk", AgentHint: "viper", Conf: 0.8},
		{TMs: 5000, U: 0.21, V: 0.31, EndU: 0.51, EndV: 0.61, Kind: "wall", Slug: "toxic_screen", Team: "atk", AgentHint: "viper", Conf: 0.8},
		// Flipped endpoints on frame 4
		{TMs: 7000, U: 0.49, V: 0.59, EndU: 0.19, EndV: 0.29, Kind: "wall", Slug: "toxic_screen", Team: "atk", AgentHint: "viper", Conf: 0.8},
	}

	got := ClusterUtilities(obs)
	if len(got) != 1 {
		t.Fatalf("expected 1 wall cluster, got %d: %+v", len(got), got)
	}
	w := got[0]
	if w.StartMs != 1000 || w.EndMs != 7000 || w.ObsCount != 4 {
		t.Errorf("wall timing/count mismatch: %+v", w)
	}
	wantU := (0.20 + 0.22 + 0.21 + 0.19) / 4.0
	wantV := (0.30 + 0.32 + 0.31 + 0.29) / 4.0
	wantEndU := (0.50 + 0.52 + 0.51 + 0.49) / 4.0
	wantEndV := (0.60 + 0.62 + 0.61 + 0.59) / 4.0
	if !almostEqual(w.U, wantU, 1e-6) || !almostEqual(w.V, wantV, 1e-6) {
		t.Errorf("wall start endpoint = (%.6f, %.6f), want (%.6f, %.6f)", w.U, w.V, wantU, wantV)
	}
	if !almostEqual(w.EndU, wantEndU, 1e-6) || !almostEqual(w.EndV, wantEndV, 1e-6) {
		t.Errorf("wall end endpoint = (%.6f, %.6f), want (%.6f, %.6f)", w.EndU, w.EndV, wantEndU, wantEndV)
	}
}

func TestClusterUtilities_MovingDroneTracking(t *testing.T) {
	// Moving owl drone traveling 0.42 UV across 8 frames (0.06 UV/step <= 0.12 UV radius).
	var obs []UtilityObs
	for i := 0; i < 8; i++ {
		obs = append(obs, UtilityObs{
			TMs:       int64(1000 + i*700),
			U:         0.15 + float64(i)*0.06,
			V:         0.50 + float64(i)*0.01,
			Kind:      "possessable",
			Slug:      "owl_drone",
			Team:      "atk",
			AgentHint: "sova",
			Conf:      0.85,
		})
	}
	// Single-frame high-conf scan should be kept; single-frame low-conf scan & single-frame smoke should be dropped.
	obs = append(obs,
		UtilityObs{TMs: 20000, U: 0.60, V: 0.60, Kind: "scan", Slug: "recon_bolt", Team: "def", AgentHint: "sova", Conf: 0.72},
		UtilityObs{TMs: 22000, U: 0.40, V: 0.40, Kind: "scan", Slug: "recon_bolt", Team: "def", AgentHint: "sova", Conf: 0.50},
		UtilityObs{TMs: 25000, U: 0.80, V: 0.80, Kind: "smoke", Slug: "dark_cover", Team: "atk", AgentHint: "omen", Conf: 0.95},
	)

	got := ClusterUtilities(obs)
	if len(got) != 2 {
		t.Fatalf("expected 2 clusters (moving drone + high-conf single-frame scan), got %d: %+v", len(got), got)
	}

	drone := got[0]
	if drone.Kind != "possessable" || drone.ObsCount != 8 || drone.StartMs != 1000 || drone.EndMs != 5900 {
		t.Errorf("moving drone cluster mismatch: %+v", drone)
	}
	scan := got[1]
	if scan.Kind != "scan" || scan.ObsCount != 1 || scan.StartMs != 20000 {
		t.Errorf("high-conf single-frame scan mismatch: %+v", scan)
	}
}

func TestClusterUtilities_StaticUIFalsePositiveRejection(t *testing.T) {
	var obs []UtilityObs

	// 1. Static UI artifact misdetected as smoke for 35s (> 25s max), even with a 2s flicker gap.
	for tMs := int64(0); tMs <= 35000; tMs += 1000 {
		if tMs == 17000 || tMs == 18000 {
			continue // brief flicker within 3500ms merge gap
		}
		obs = append(obs, UtilityObs{
			TMs:  tMs,
			U:    0.10,
			V:    0.10,
			Kind: "smoke",
			Slug: "ui_artifact",
			Conf: 0.90,
		})
	}

	// 2. Too-short smoke (2s < 4s min) should be rejected.
	obs = append(obs,
		UtilityObs{TMs: 40000, U: 0.40, V: 0.40, Kind: "smoke", Conf: 0.9},
		UtilityObs{TMs: 41000, U: 0.40, V: 0.40, Kind: "smoke", Conf: 0.9},
		UtilityObs{TMs: 42000, U: 0.40, V: 0.40, Kind: "smoke", Conf: 0.9},
	)

	// 3. Static UI artifact misdetected as deployable for 120s (> 110s max) should be rejected.
	for tMs := int64(0); tMs <= 120000; tMs += 3000 {
		obs = append(obs, UtilityObs{
			TMs:  tMs,
			U:    0.90,
			V:    0.90,
			Kind: "deployable",
			Slug: "ui_box",
			Conf: 0.85,
		})
	}

	// 4. Valid 60s deployable (within 2s..110s) should be kept.
	for tMs := int64(10000); tMs <= 70000; tMs += 3000 {
		obs = append(obs, UtilityObs{
			TMs:       tMs,
			U:         0.55,
			V:         0.35,
			Kind:      "deployable",
			Slug:      "turret",
			Team:      "def",
			AgentHint: "killjoy",
			Conf:      0.88,
		})
	}

	got := ClusterUtilities(obs)
	if len(got) != 1 {
		t.Fatalf("expected only 1 valid deployable cluster, got %d: %+v", len(got), got)
	}
	if got[0].Kind != "deployable" || got[0].Slug != "turret" || got[0].StartMs != 10000 || got[0].EndMs != 70000 {
		t.Errorf("unexpected surviving cluster: %+v", got[0])
	}
}

func TestClusterUtilities_FragmentMerging(t *testing.T) {
	// Smoke A: two fragments separated by 2500ms (<= 3500ms merge gap) -> should merge into 1 cluster [1000, 14500].
	// Smoke B: two smokes separated by 5000ms (> 3500ms merge gap) -> should remain 2 separate clusters.
	obs := []UtilityObs{
		// Smoke A fragment 1
		{TMs: 1000, U: 0.25, V: 0.25, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},
		{TMs: 3000, U: 0.255, V: 0.25, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},
		{TMs: 6000, U: 0.25, V: 0.255, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},
		// 2500ms gap
		// Smoke A fragment 2
		{TMs: 8500, U: 0.26, V: 0.25, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},
		{TMs: 11500, U: 0.255, V: 0.255, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},
		{TMs: 14500, U: 0.25, V: 0.25, Kind: "smoke", Slug: "dark_cover", Team: "atk", Conf: 0.8},

		// Smoke B1: [20000, 26000]
		{TMs: 20000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
		{TMs: 23000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
		{TMs: 26000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
		// 5000ms gap (> 3500ms)
		// Smoke B2: [31000, 37000]
		{TMs: 31000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
		{TMs: 34000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
		{TMs: 37000, U: 0.70, V: 0.70, Kind: "smoke", Slug: "nebula", Team: "def", Conf: 0.8},
	}

	got := ClusterUtilities(obs)
	if len(got) != 3 {
		t.Fatalf("expected 3 smoke clusters (1 merged + 2 separated), got %d: %+v", len(got), got)
	}
	if got[0].StartMs != 1000 || got[0].EndMs != 14500 || got[0].ObsCount != 6 {
		t.Errorf("merged smoke A mismatch: %+v", got[0])
	}
	if got[1].StartMs != 20000 || got[1].EndMs != 26000 || got[1].ObsCount != 3 {
		t.Errorf("separated smoke B1 mismatch: %+v", got[1])
	}
	if got[2].StartMs != 31000 || got[2].EndMs != 37000 || got[2].ObsCount != 3 {
		t.Errorf("separated smoke B2 mismatch: %+v", got[2])
	}
}

func TestClusterUtilities_EmptyInput(t *testing.T) {
	if got := ClusterUtilities(nil); got != nil {
		t.Errorf("expected nil for nil input, got %+v", got)
	}
	if got := ClusterUtilities([]UtilityObs{}); got != nil {
		t.Errorf("expected nil for empty input, got %+v", got)
	}
}
