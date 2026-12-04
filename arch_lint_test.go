package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestArchitecturePackageBoundaries enforces strict layering: headless core
// packages must never import nativeui or mygo, keeping core logic pure, fast
// to test, and suitable for mutation testing.
func TestArchitecturePackageBoundaries(t *testing.T) {
	headlessDirs := []string{
		"internal/assets",
		"internal/ingest",
		"internal/library",
		"internal/mcp",
		"internal/replay",
		"internal/scouting",
		"internal/updater",
		"internal/vrf",
	}
	forbidden := []string{
		"github.com/sitne/vlreplay/internal/nativeui",
		"github.com/egoist/mygo",
	}
	fset := token.NewFileSet()
	for _, dir := range headlessDirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				t.Errorf("parse %s: %v", path, parseErr)
				return nil
			}
			for _, imp := range f.Imports {
				val := strings.Trim(imp.Path.Value, `"`)
				for _, bad := range forbidden {
					if val == bad || strings.HasPrefix(val, bad+"/") {
						t.Errorf("%s imports forbidden UI package %q; keep core logic decoupled from nativeui/mygo", path, val)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Errorf("walk %s: %v", dir, err)
		}
	}
}

// TestArchitectureNoSleepInNativeUI bans bare time.Sleep calls in production
// nativeui code so background work or animations never stall the UI thread.
func TestArchitectureNoSleepInNativeUI(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir("internal/nativeui", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Errorf("parse %s: %v", path, parseErr)
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if ok && id.Name == "time" && sel.Sel.Name == "Sleep" {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d calls time.Sleep in production UI code; use ui.Painter.After / AnimationFrame or background goroutines instead", pos.Filename, pos.Line)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/nativeui: %v", err)
	}
}

// TestArchitectureMapFrameClippedAndPivotTracksPan enforces the two map
// rendering invariants that prevent minimap drift and overflow onto toolbars.
func TestArchitectureMapFrameClippedAndPivotTracksPan(t *testing.T) {
	drawBytes, err := os.ReadFile("internal/nativeui/draw.go")
	if err != nil {
		t.Fatalf("read draw.go: %v", err)
	}
	drawSrc := string(drawBytes)
	idx := strings.Index(drawSrc, "func (a *App) drawMapFrame(")
	if idx < 0 {
		t.Fatal("drawMapFrame not found in internal/nativeui/draw.go")
	}
	fnSnippet := drawSrc[idx:]
	if end := strings.Index(fnSnippet[1:], "\nfunc "); end > 0 {
		fnSnippet = fnSnippet[:end+1]
	}
	if !strings.Contains(fnSnippet, "pt.Clip(r,") {
		t.Error("drawMapFrame must clip rendering to canvas bounds via pt.Clip(r, ...) so zoomed/panned maps never bleed over headers or toolbars")
	}

	mvBytes, err := os.ReadFile("internal/viewer/viewport.go")
	if err != nil {
		t.Fatalf("read internal/viewer/viewport.go: %v", err)
	}
	mvSrc := string(mvBytes)
	if !strings.Contains(mvSrc, "CenterX: originX + size/2") || !strings.Contains(mvSrc, "CenterY: originY + size/2") {
		t.Error("viewer.NewViewport must compute CenterX/CenterY from originX+size/2 and originY+size/2 so rotated minimaps pivot around the panned map square")
	}
}

// TestArchitectureUpdaterReleaseSigningContract ensures CI release signing and
// the updater's unsigned-installer policy cannot silently contradict each other.
func TestArchitectureUpdaterReleaseSigningContract(t *testing.T) {
	wfBytes, err := os.ReadFile(".github/workflows/release.yml")
	if err != nil {
		t.Fatalf("read .github/workflows/release.yml: %v", err)
	}
	wf := strings.ToLower(string(wfBytes))
	ciSignsInstaller := strings.Contains(wf, "signtool") || strings.Contains(wf, "codesign") || strings.Contains(wf, "azure/trusted-signing")

	upBytes, err := os.ReadFile("internal/updater/updater.go")
	if err != nil {
		t.Fatalf("read internal/updater/updater.go: %v", err)
	}
	upSrc := string(upBytes)

	if !ciSignsInstaller && !strings.Contains(upSrc, "ErrUnsignedInstaller") {
		t.Error(".github/workflows/release.yml builds an unsigned Windows installer, but internal/updater/updater.go does not allow SHA-256 verified ErrUnsignedInstaller; in-app updates would 100% fail on real releases")
	}
}

// TestArchitectureSharedCoreIsGUIIndependent enforces that the shared Pure Go
// core packages (internal/theme, internal/tactical, internal/viewer) never
// import MyGo or syscall/js so Native UI, Web/WASM, and strat boards stay
// decoupled from any single GUI frontend.
func TestArchitectureSharedCoreIsGUIIndependent(t *testing.T) {
	for _, dir := range []string{"internal/theme", "internal/tactical", "internal/viewer"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			b, err := os.ReadFile(dir + "/" + e.Name())
			if err != nil {
				t.Fatalf("read %s/%s: %v", dir, e.Name(), err)
			}
			s := string(b)
			if strings.Contains(s, `"github.com/egoist/mygo`) {
				t.Errorf("%s/%s imports MyGo; shared core packages must remain GUI-independent", dir, e.Name())
			}
			if strings.Contains(s, `"syscall/js"`) {
				t.Errorf("%s/%s imports syscall/js; shared core packages must remain GUI-independent", dir, e.Name())
			}
		}
	}
}
