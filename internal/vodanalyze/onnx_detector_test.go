package vodanalyze

import (
	"context"
	"image"
	"os"
	"path/filepath"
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
