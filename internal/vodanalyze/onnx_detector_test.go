package vodanalyze

import (
	"context"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
)

func writeONNXDiscoveryFiles(t *testing.T, dir string) (string, string) {
	t.Helper()
	models := filepath.Join(dir, "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatalf("mkdir models: %v", err)
	}
	model := filepath.Join(models, "valorant-minimap.onnx")
	classes := filepath.Join(models, "classes.json")
	if err := os.WriteFile(model, []byte("onnx"), 0o644); err != nil {
		t.Fatalf("write model: %v", err)
	}
	schema := `[{"id":0,"displayName":"Jett","developerName":"Jett","slug":"jett"},{"id":1,"displayName":"Spike","developerName":"Spike","slug":"spike"}]`
	if err := os.WriteFile(classes, []byte(schema), 0o644); err != nil {
		t.Fatalf("write classes: %v", err)
	}
	return model, classes
}

func clearONNXEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("VLREPLAY_MINIMAP_ONNX", "")
	t.Setenv("VLREPLAY_ONNXRUNTIME_DLL", "")
	t.Setenv("VLREPLAY_DATA_DIR", "")
	t.Setenv("V2T_GO_DATA_DIR", "")
}

func TestPrepareResolvesONNXModelFromDataDir(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	model, classes := writeONNXDiscoveryFiles(t, dir)
	opts := defaultDetectorOptions(&sliceSource{}, nil)
	opts.DataDir = dir
	cfg, err := prepare(opts)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !cfg.onnxReady {
		t.Fatal("prepare did not discover the ONNX model")
	}
	if cfg.onnxModel != model || cfg.onnxClasses != classes {
		t.Errorf("ONNX paths = (%q,%q), want (%q,%q)", cfg.onnxModel, cfg.onnxClasses, model, classes)
	}
}

func TestPreparePrefersONNXEnvOverride(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	envModel, envClasses := writeONNXDiscoveryFiles(t, t.TempDir())
	t.Setenv("VLREPLAY_MINIMAP_ONNX", envModel)
	opts := defaultDetectorOptions(&sliceSource{}, nil)
	opts.DataDir = dir
	cfg, err := prepare(opts)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !cfg.onnxReady {
		t.Fatal("prepare did not discover the env ONNX model")
	}
	if cfg.onnxModel != envModel || cfg.onnxClasses != envClasses {
		t.Errorf("ONNX paths = (%q,%q), want (%q,%q)", cfg.onnxModel, cfg.onnxClasses, envModel, envClasses)
	}
}

func TestPrepareSkipsONNXResolutionForInjectedDetector(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	writeONNXDiscoveryFiles(t, dir)
	opts := defaultDetectorOptions(&sliceSource{}, nil)
	opts.DataDir = dir
	opts.Detector = &sequenceDetector{}
	opts.Transform = minimap.Transform{X0: 10, Y0: 10, Size: 400, Score: 0.8}
	cfg, err := prepare(opts)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if cfg.onnxReady || cfg.onnxModel != "" || cfg.onnxClasses != "" {
		t.Errorf("injected detector still resolved ONNX paths: %q %q %v", cfg.onnxModel, cfg.onnxClasses, cfg.onnxReady)
	}
}

func TestNewDetectorFallsBackToClassicalWithoutRuntime(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	model, classes := writeONNXDiscoveryFiles(t, dir)
	cfg := &config{
		dataDir:     dir,
		onnxModel:   model,
		onnxClasses: classes,
		onnxReady:   true,
		agentIcons:  map[string]image.Image{"jett": testAgentIcon(0)},
		attack:      []string{"jett"},
	}
	detector, onnx, err := cfg.newDetector(context.Background(), minimap.Transform{Size: 400})
	if err != nil {
		t.Fatalf("newDetector: %v", err)
	}
	if onnx != nil {
		t.Fatalf("newDetector built ONNX without a runtime: %T", onnx)
	}
	if _, ok := detector.(*minimap.ClassicalDetector); !ok {
		t.Fatalf("detector = %T, want *minimap.ClassicalDetector", detector)
	}
}

func TestNewDetectorFallsBackOnUnreadableRuntime(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	model, classes := writeONNXDiscoveryFiles(t, dir)
	runtimeDir := filepath.Join(dir, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "onnxruntime.dll"), []byte("not the pinned dll"), 0o644); err != nil {
		t.Fatalf("write runtime: %v", err)
	}
	cfg := &config{
		dataDir:     dir,
		onnxModel:   model,
		onnxClasses: classes,
		onnxReady:   true,
		agentIcons:  map[string]image.Image{"jett": testAgentIcon(0)},
		attack:      []string{"jett"},
	}
	detector, onnx, err := cfg.newDetector(context.Background(), minimap.Transform{Size: 400})
	if err != nil {
		t.Fatalf("newDetector: %v", err)
	}
	if onnx != nil {
		t.Fatalf("newDetector accepted a file that is not the pinned DLL: %T", onnx)
	}
	if _, ok := detector.(*minimap.ClassicalDetector); !ok {
		t.Fatalf("detector = %T, want *minimap.ClassicalDetector", detector)
	}
}

// TestDetectorBackendNamesTheRunningDetector pins the diagnostic label the
// analysis records: the ONNX model and the classical fallback are named, while
// an opaque injected detector stays unclassified.
func TestDetectorBackendNamesTheRunningDetector(t *testing.T) {
	if got := detectorBackendName(nil); got != "" {
		t.Errorf("nil detector backend = %q, want empty", got)
	}
	if got := detectorBackendName(&minimap.ONNXDetector{}); got != "onnx" {
		t.Errorf("ONNX detector backend = %q, want onnx", got)
	}
	if got := detectorBackendName(&minimap.ClassicalDetector{}); got != "classical" {
		t.Errorf("classical detector backend = %q, want classical", got)
	}
	if got := detectorBackendName(&sequenceDetector{}); got != "" {
		t.Errorf("injected detector backend = %q, want empty", got)
	}
}

// TestFillDetectorTelemetryRecordsTheMeanDetections pins the per-frame mean:
// the reported value is detections/frames, and an unclassified detector or an
// empty frame set leaves the JSON contract untouched.
func TestFixedSlotRostersDeriveTheFirstHalfSides(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	union := uniqueAgents(append(append([]string{}, attack...), defense...))
	cases := []struct {
		name     string
		attack   []string
		defense  []string
		teamA    []string
		teamB    []string
		side     string
		wantAtk  []string
		wantDef  []string
		wantNone bool
	}{
		{
			name: "vlr union lists with a first half defence", attack: union, defense: union,
			teamA: attack, teamB: defense, side: "defender",
			wantAtk: defense, wantDef: attack,
		},
		{
			name: "vlr union lists with a first half attack", attack: union, defense: union,
			teamA: attack, teamB: defense, side: "attacker",
			wantAtk: attack, wantDef: defense,
		},
		{
			name: "explicit five per side", attack: attack, defense: defense,
			wantAtk: attack, wantDef: defense,
		},
		{
			name: "ten plus ten with no team split", attack: union, defense: union,
			wantNone: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotAtk, gotDef := fixedSlotRosters(tc.attack, tc.defense, tc.teamA, tc.teamB, tc.side)
			if tc.wantNone {
				if len(gotAtk) != 0 || len(gotDef) != 0 {
					t.Fatalf("rosters = (%v, %v), want no fixed slots", gotAtk, gotDef)
				}
				return
			}
			if strings.Join(gotAtk, ",") != strings.Join(tc.wantAtk, ",") {
				t.Errorf("attack = %v, want %v", gotAtk, tc.wantAtk)
			}
			if strings.Join(gotDef, ",") != strings.Join(tc.wantDef, ",") {
				t.Errorf("defense = %v, want %v", gotDef, tc.wantDef)
			}
		})
	}
}

func TestAnalyzeUsesTenFixedSlotsForAVLRRosterAcrossHalftime(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	union := uniqueAgents(append(append([]string{}, attack...), defense...))
	frames := make([]SourceFrame, 4)
	detections := make([][]minimap.Candidate, 4)
	for i := range frames {
		frames[i] = SourceFrame{TMs: testTMs(i, 2), Image: testFrame(8, 8)}
		cands := fixedSlotCandidates(i, attack, defense, nil)
		if i >= 2 {
			for j := range cands {
				if cands[j].Role == minimap.RoleAttack {
					cands[j].Role = minimap.RoleDefense
				} else {
					cands[j].Role = minimap.RoleAttack
				}
			}
		}
		detections[i] = cands
	}
	opts := testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	)
	opts.AttackAgents = union
	opts.DefenseAgents = union
	opts.TeamAAgents = attack
	opts.TeamBAgents = defense
	opts.TeamAFirstHalfSide = "atk"
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !analysis.FixedSlots {
		t.Fatal("Analyze did not activate the fixed ten-slot tracker")
	}
	if analysis.RosterStats != nil {
		t.Fatalf("RosterStats = %+v, want none for ten fixed slots", *analysis.RosterStats)
	}
	wantIDs := make(map[string]bool, 10)
	for i := range attack {
		wantIDs[fixedSlotID("atk", i)] = true
		wantIDs[fixedSlotID("def", i)] = true
	}
	agentOf := make(map[string]string, 10)
	for fi, frame := range analysis.Frames {
		if len(frame.Agents) != 10 {
			t.Fatalf("frame %d agents = %d, want the ten fixed slots", fi, len(frame.Agents))
		}
		perRoleAgent := make(map[string]bool, 10)
		seenID := make(map[string]bool, 10)
		for _, agent := range frame.Agents {
			if !wantIDs[agent.ID] {
				t.Fatalf("frame %d emitted non-slot ID %q", fi, agent.ID)
			}
			if seenID[agent.ID] {
				t.Fatalf("frame %d emitted duplicate slot ID %q", fi, agent.ID)
			}
			seenID[agent.ID] = true
			key := agent.Role + "\x00" + agent.Agent
			if perRoleAgent[key] {
				t.Fatalf("frame %d duplicated agent %q for role %q", fi, agent.Agent, agent.Role)
			}
			perRoleAgent[key] = true
			if prior, ok := agentOf[agent.ID]; ok && prior != agent.Agent {
				t.Fatalf("frame %d slot %q changed agent from %q to %q", fi, agent.ID, prior, agent.Agent)
			}
			agentOf[agent.ID] = agent.Agent
		}
	}
	if len(agentOf) != 10 {
		t.Fatalf("unique slot IDs over the window = %d, want 10", len(agentOf))
	}

	anonymous := testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	)
	anonymous.AttackAgents = union
	anonymous.DefenseAgents = union
	anonymous.DeferRosterTrim = true
	raw, err := Analyze(context.Background(), anonymous)
	if err != nil {
		t.Fatalf("Analyze without team sides: %v", err)
	}
	if raw.FixedSlots {
		t.Fatal("ten plus ten agents without a per-team split activated fixed slots")
	}
}

func TestFillDetectorTelemetryRecordsTheMeanDetections(t *testing.T) {
	onnx := &Analysis{}
	fillDetectorTelemetry(onnx, "onnx", 7, 2)
	if onnx.DetectorBackend != "onnx" {
		t.Errorf("backend = %q, want onnx", onnx.DetectorBackend)
	}
	if onnx.MeanDetectionsPerFrame != 3.5 {
		t.Errorf("mean detections = %v, want 3.5", onnx.MeanDetectionsPerFrame)
	}

	classical := &Analysis{}
	fillDetectorTelemetry(classical, "classical", 3, 3)
	if classical.DetectorBackend != "classical" || classical.MeanDetectionsPerFrame != 1 {
		t.Errorf("classical telemetry = %q/%v, want classical/1",
			classical.DetectorBackend, classical.MeanDetectionsPerFrame)
	}

	unknown := &Analysis{}
	fillDetectorTelemetry(unknown, "", 9, 3)
	if unknown.DetectorBackend != "" || unknown.MeanDetectionsPerFrame != 0 {
		t.Errorf("unclassified telemetry = %q/%v, want empty/0",
			unknown.DetectorBackend, unknown.MeanDetectionsPerFrame)
	}

	empty := &Analysis{}
	fillDetectorTelemetry(empty, "onnx", 9, 0)
	if empty.DetectorBackend != "" || empty.MeanDetectionsPerFrame != 0 {
		t.Errorf("empty-frame telemetry = %q/%v, want empty/0",
			empty.DetectorBackend, empty.MeanDetectionsPerFrame)
	}
}

// TestAnalyzeRecordsTheClassicalBackend pins the wiring end to end: the default
// detector path records "classical" and the mean is serialized as diagnostics,
// while an injected opaque detector keeps the analysis JSON backward compatible.
func TestAnalyzeRecordsTheClassicalBackend(t *testing.T) {
	clearONNXEnvironment(t)
	opts := defaultDetectorOptions(
		&sliceSource{frames: []SourceFrame{
			{TMs: 0, Image: testFrame(600, 600)},
			{TMs: 500, Image: testFrame(600, 600)},
		}},
		func(image.Image) (minimap.Transform, error) {
			return minimap.Transform{X0: 20, Y0: 20, Size: 400, Score: 0.8}, nil
		},
	)
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if analysis.DetectorBackend != "classical" {
		t.Fatalf("DetectorBackend = %q, want classical", analysis.DetectorBackend)
	}
	if math.IsNaN(analysis.MeanDetectionsPerFrame) || analysis.MeanDetectionsPerFrame < 0 {
		t.Fatalf("MeanDetectionsPerFrame = %v, want a non-negative mean", analysis.MeanDetectionsPerFrame)
	}

	injected, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}},
		&sequenceDetector{frames: [][]minimap.Candidate{detectOne("jett", minimap.RoleAttack, 100, 100)}},
	))
	if err != nil {
		t.Fatalf("Analyze injected: %v", err)
	}
	if injected.DetectorBackend != "" || injected.MeanDetectionsPerFrame != 0 {
		t.Errorf("injected telemetry = %q/%v, want empty/0",
			injected.DetectorBackend, injected.MeanDetectionsPerFrame)
	}
	data, err := json.Marshal(injected)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(data), "detectorBackend") || strings.Contains(string(data), "meanDetectionsPerFrame") {
		t.Fatalf("injected analysis JSON carries detector telemetry: %s", data)
	}
}

func TestONNXRuntimePathPrefersEnvOverride(t *testing.T) {
	clearONNXEnvironment(t)
	dir := t.TempDir()
	dll := filepath.Join(dir, "custom-onnxruntime.dll")
	if err := os.WriteFile(dll, []byte("dll"), 0o644); err != nil {
		t.Fatalf("write dll: %v", err)
	}
	t.Setenv("VLREPLAY_ONNXRUNTIME_DLL", dll)
	got, ok := onnxRuntimePath(context.Background(), "")
	if !ok || got != dll {
		t.Errorf("onnxRuntimePath = (%q,%v), want (%q,true)", got, ok, dll)
	}
	t.Setenv("VLREPLAY_ONNXRUNTIME_DLL", filepath.Join(dir, "missing.dll"))
	if _, ok := onnxRuntimePath(context.Background(), dir); ok {
		t.Error("onnxRuntimePath accepted a missing env DLL")
	}
	clearONNXEnvironment(t)
	if _, ok := onnxRuntimePath(context.Background(), dir); ok {
		t.Error("onnxRuntimePath found a runtime that is not installed")
	}
}
