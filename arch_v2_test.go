package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const archV2ModulePath = "github.com/sitne/vlreplay"

type archV2Rule struct {
	dir       string
	forbidden []string
}

// ARCH-004 import DAG rules for vlreplay v2.
var archV2DAGRules = []archV2Rule{
	{
		dir: "internal/spec",
		forbidden: []string{
			"livestate",
			"rectify",
			"perceive",
			"cues",
			"solver",
			"pipeline",
			"nativeui",
			"mygo",
			"image",
		},
	},
	{
		dir: "internal/livestate",
		forbidden: []string{
			"rectify",
			"perceive",
			"cues",
			"solver",
			"pipeline",
			"nativeui",
			"mygo",
			"image",
		},
	},
	{
		dir: "internal/rectify",
		forbidden: []string{
			"livestate",
			"perceive",
			"cues",
			"solver",
			"pipeline",
			"nativeui",
			"mygo",
		},
	},
	{
		dir: "internal/perceive",
		forbidden: []string{
			"rectify",
			"cues",
			"solver",
			"pipeline",
			"nativeui",
			"mygo",
		},
	},
	{
		dir: "internal/cues",
		forbidden: []string{
			"rectify",
			"perceive",
			"solver",
			"pipeline",
			"nativeui",
			"mygo",
		},
	},
	{
		dir: "internal/solver",
		forbidden: []string{
			"image",
			"rectify",
			"perceive",
			"pipeline",
			"nativeui",
			"mygo",
		},
	},
	{
		dir: "internal/pipeline",
		forbidden: []string{
			"nativeui",
			"mygo",
		},
	},
}

func TestArchV2ImportDAG(t *testing.T) {
	strict := os.Getenv("VLREPLAY_ARCH_STRICT") == "1"
	fset := token.NewFileSet()
	var skipped []string

	for _, rule := range archV2DAGRules {
		info, err := os.Stat(rule.dir)
		if errors.Is(err, os.ErrNotExist) {
			skipped = append(skipped, rule.dir)
			continue
		}
		if err != nil {
			t.Errorf("stat %s: %v", rule.dir, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("%s exists but is not a directory", rule.dir)
			continue
		}

		files, err := collectProdGoFiles(rule.dir)
		if err != nil {
			t.Errorf("walk %s: %v", rule.dir, err)
			continue
		}

		for _, file := range files {
			parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parse imports %s: %v", file, err)
				continue
			}

			for _, imp := range parsed.Imports {
				impPath, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Errorf("unquote import %s in %s: %v", imp.Path.Value, file, err)
					continue
				}
				for _, bad := range rule.forbidden {
					if archV2ImportMatches(impPath, bad) {
						pos := fset.Position(imp.Pos())
						t.Errorf("ARCH-004 violation: %s:%d (%s) must not import %q (forbidden rule %q)",
							file, pos.Line, rule.dir, impPath, bad)
					}
				}
			}
		}
	}

	if len(skipped) > 0 {
		sort.Strings(skipped)
		if strict {
			t.Errorf("ARCH-004 strict mode: missing directories: %s", strings.Join(skipped, ", "))
		} else {
			t.Logf("ARCH-004 skipped missing directories (%d): %s", len(skipped), strings.Join(skipped, ", "))
		}
	}
}

func TestArchV2SolverForbiddenCalls(t *testing.T) {
	const solverDir = "internal/solver"

	info, err := os.Stat(solverDir)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("ARCH-004: skipping %s (does not exist yet)", solverDir)
	}
	if err != nil {
		t.Fatalf("stat %s: %v", solverDir, err)
	}
	if !info.IsDir() {
		t.Fatalf("%s exists but is not a directory", solverDir)
	}

	files, err := collectProdGoFiles(solverDir)
	if err != nil {
		t.Fatalf("walk %s: %v", solverDir, err)
	}

	fset := token.NewFileSet()
	for _, file := range files {
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Errorf("parse %s: %v", file, err)
			continue
		}

		timeAliases := make(map[string]bool)
		timeDotImported := false
		httpAliases := make(map[string]bool)
		httpDotImported := false

		for _, imp := range parsed.Imports {
			impPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Errorf("unquote import %s in %s: %v", imp.Path.Value, file, err)
				continue
			}

			localName := archV2ImportLocalName(imp, impPath)
			switch {
			case impPath == "time":
				switch localName {
				case ".":
					timeDotImported = true
				case "_":
				default:
					timeAliases[localName] = true
				}
			case impPath == "net/http" || strings.HasPrefix(impPath, "net/http/"):
				pos := fset.Position(imp.Pos())
				t.Errorf("ARCH-004 violation: %s:%d (%s) must not import %q",
					file, pos.Line, solverDir, impPath)
				switch localName {
				case ".":
					httpDotImported = true
				case "_":
				default:
					httpAliases[localName] = true
				}
			}
		}

		ast.Inspect(parsed, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				ident, ok := fn.X.(*ast.Ident)
				if !ok {
					return true
				}
				if timeAliases[ident.Name] && fn.Sel.Name == "Sleep" {
					pos := fset.Position(call.Pos())
					t.Errorf("ARCH-004 violation: %s:%d (%s) calls time.Sleep (%s.%s)",
						file, pos.Line, solverDir, ident.Name, fn.Sel.Name)
				}
				if httpAliases[ident.Name] {
					pos := fset.Position(call.Pos())
					t.Errorf("ARCH-004 violation: %s:%d (%s) calls net/http (%s.%s)",
						file, pos.Line, solverDir, ident.Name, fn.Sel.Name)
				}
			case *ast.Ident:
				if timeDotImported && fn.Name == "Sleep" {
					pos := fset.Position(call.Pos())
					t.Errorf("ARCH-004 violation: %s:%d (%s) calls dot-imported time.Sleep",
						file, pos.Line, solverDir)
				}
				if httpDotImported {
					pos := fset.Position(call.Pos())
					t.Errorf("ARCH-004 violation: %s:%d (%s) calls dot-imported net/http identifier %q",
						file, pos.Line, solverDir, fn.Name)
				}
			}
			return true
		})
	}
}

func collectProdGoFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func archV2ImportMatches(impPath, rule string) bool {
	switch rule {
	case "image":
		return impPath == "image" || strings.HasPrefix(impPath, "image/")
	case "net/http":
		return impPath == "net/http" || strings.HasPrefix(impPath, "net/http/")
	case "mygo":
		for _, seg := range strings.Split(impPath, "/") {
			if seg == "mygo" {
				return true
			}
		}
		return false
	default:
		prefix := archV2ModulePath + "/internal/" + rule
		return impPath == prefix || strings.HasPrefix(impPath, prefix+"/")
	}
}

func archV2ImportLocalName(imp *ast.ImportSpec, impPath string) string {
	if imp.Name != nil && imp.Name.Name != "" {
		return imp.Name.Name
	}
	if i := strings.LastIndex(impPath, "/"); i >= 0 {
		return impPath[i+1:]
	}
	return impPath
}
