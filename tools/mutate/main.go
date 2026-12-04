// Command mutate runs lightweight Go AST mutation testing against pure unit
// tests to measure test assertion quality (inspired by @mizchi/mutator).
//
// Usage:
//
//	go run ./tools/mutate --pkg ./internal/updater
//	go run ./tools/mutate --pkg ./internal/nativeui --file internal/nativeui/mapview.go --run TestMapViewport
//	go run ./tools/mutate --since origin/main
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type mutant struct {
	file    string
	line    int
	origOp  string
	newOp   string
	mutated []byte
}

var opReplacements = map[token.Token][]token.Token{
	token.LSS:  {token.LEQ, token.GTR},
	token.LEQ:  {token.LSS, token.GEQ},
	token.GTR:  {token.GEQ, token.LSS},
	token.GEQ:  {token.GTR, token.LEQ},
	token.EQL:  {token.NEQ},
	token.NEQ:  {token.EQL},
	token.LAND: {token.LOR},
	token.LOR:  {token.LAND},
	token.ADD:  {token.SUB},
	token.SUB:  {token.ADD},
}

func main() {
	pkgFlag := flag.String("pkg", "", "Go package to test (e.g. ./internal/updater)")
	fileFlag := flag.String("file", "", "Optional single Go file to mutate")
	sinceFlag := flag.String("since", "", "Git ref for diff-based mutation (e.g. HEAD or origin/main)")
	runFlag := flag.String("run", "", "Optional go test -run regex to narrow tests")
	maxFlag := flag.Int("max", 60, "Maximum mutants to evaluate per run")
	timeoutFlag := flag.Duration("timeout", 25*time.Second, "Per-mutant go test timeout")
	minScoreFlag := flag.Float64("min-score", 0, "Fail with exit code 1 if mutation score is below this percentage")
	flag.Parse()

	files, changedLines, err := resolveTargets(*pkgFlag, *fileFlag, *sinceFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mutate: %v\n", err)
		os.Exit(2)
	}
	if len(files) == 0 {
		fmt.Println("mutate: no target Go files found (nothing to mutate)")
		return
	}

	var mutants []mutant
	for _, f := range files {
		ms, err := collectMutants(f, changedLines[f])
		if err != nil {
			fmt.Fprintf(os.Stderr, "mutate: collect %s: %v\n", f, err)
			continue
		}
		mutants = append(mutants, ms...)
	}
	if len(mutants) == 0 {
		fmt.Println("mutate: 0 mutants generated")
		return
	}
	if *maxFlag > 0 && len(mutants) > *maxFlag {
		mutants = mutants[:*maxFlag]
	}

	// Group mutants by package dir so baseline runs once per package.
	byPkg := map[string][]mutant{}
	for _, m := range mutants {
		pkg := "./" + filepath.ToSlash(filepath.Dir(m.file))
		if *pkgFlag != "" {
			pkg = *pkgFlag
		}
		byPkg[pkg] = append(byPkg[pkg], m)
	}
	pkgs := make([]string, 0, len(byPkg))
	for p := range byPkg {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)

	var killed, survived, timeouts int
	var survivors []mutant

	for _, pkg := range pkgs {
		fmt.Printf("mutate: baseline %s ...\n", pkg)
		if ok, out := runGoTest(pkg, *runFlag, *timeoutFlag); !ok {
			fmt.Fprintf(os.Stderr, "mutate: baseline failed for %s:\n%s\n", pkg, out)
			os.Exit(1)
		}

		for _, m := range byPkg[pkg] {
			orig, err := os.ReadFile(m.file)
			if err != nil {
				fmt.Fprintf(os.Stderr, "mutate: read %s: %v\n", m.file, err)
				continue
			}
			if err := os.WriteFile(m.file, m.mutated, 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "mutate: write %s: %v\n", m.file, err)
				continue
			}
			passed, timedOut := runMutant(pkg, *runFlag, *timeoutFlag)
			_ = os.WriteFile(m.file, orig, 0o644)

			switch {
			case timedOut:
				timeouts++
				killed++ // infinite loop caused by mutation counts as detected
			case !passed:
				killed++
			default:
				survived++
				survivors = append(survivors, m)
			}
		}
	}

	total := killed + survived
	score := 100.0
	if total > 0 {
		score = float64(killed) * 100.0 / float64(total)
	}
	fmt.Printf("\n=== Mutation Summary ===\n")
	fmt.Printf("Total: %d | Killed: %d (timeouts: %d) | Survived: %d | Score: %.1f%%\n",
		total, killed, timeouts, survived, score)
	if len(survivors) > 0 {
		fmt.Printf("\nSurvived mutants (weak assertions or equivalent mutants):\n")
		for _, s := range survivors {
			fmt.Printf("  - %s:%d  %s -> %s\n", s.file, s.line, s.origOp, s.newOp)
		}
	}
	if *minScoreFlag > 0 && score < *minScoreFlag {
		fmt.Fprintf(os.Stderr, "mutate: score %.1f%% is below --min-score %.1f%%\n", score, *minScoreFlag)
		os.Exit(1)
	}
}

func resolveTargets(pkg, file, since string) ([]string, map[string]map[int]bool, error) {
	changedLines := map[string]map[int]bool{}
	if file != "" {
		clean := filepath.Clean(file)
		return []string{clean}, changedLines, nil
	}
	if since != "" {
		cmd := exec.Command("git", "diff", "-U0", since, "--", "*.go")
		out, err := cmd.Output()
		if err != nil {
			return nil, nil, fmt.Errorf("git diff %s: %w", since, err)
		}
		parseDiffLines(string(out), changedLines)
		var files []string
		for f := range changedLines {
			if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(f, "tools/") || !matchesCurrentOS(f) {
				continue
			}
			if _, err := os.Stat(f); err == nil {
				files = append(files, f)
			}
		}
		sort.Strings(files)
		return files, changedLines, nil
	}
	if pkg == "" {
		return nil, nil, errors.New("specify --pkg, --file, or --since")
	}
	dir := strings.TrimPrefix(pkg, "./")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") || !matchesCurrentOS(e.Name()) {
			continue
		}
		files = append(files, filepath.Join(dir, e.Name()))
	}
	sort.Strings(files)
	return files, changedLines, nil
}

func parseDiffLines(diff string, out map[string]map[int]bool) {
	var curFile string
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			curFile = filepath.Clean(strings.TrimPrefix(line, "+++ b/"))
			continue
		}
		if curFile == "" || !strings.HasPrefix(line, "@@ ") {
			continue
		}
		// Format: @@ -a,b +c,d @@
		plusIdx := strings.Index(line, "+")
		if plusIdx < 0 {
			continue
		}
		rest := line[plusIdx+1:]
		if sp := strings.IndexByte(rest, ' '); sp > 0 {
			rest = rest[:sp]
		}
		start, count := 0, 1
		if comma := strings.IndexByte(rest, ','); comma >= 0 {
			start, _ = strconv.Atoi(rest[:comma])
			count, _ = strconv.Atoi(rest[comma+1:])
		} else {
			start, _ = strconv.Atoi(rest)
		}
		if count <= 0 {
			continue
		}
		if out[curFile] == nil {
			out[curFile] = map[int]bool{}
		}
		for ln := start; ln < start+count; ln++ {
			out[curFile][ln] = true
		}
	}
}

func collectMutants(path string, lineFilter map[int]bool) ([]mutant, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	fileAST, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var nodes []*ast.BinaryExpr
	ast.Inspect(fileAST, func(n ast.Node) bool {
		be, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		if _, supported := opReplacements[be.Op]; !supported {
			return true
		}
		ln := fset.Position(be.OpPos).Line
		if len(lineFilter) > 0 && !lineFilter[ln] {
			return true
		}
		nodes = append(nodes, be)
		return true
	})

	var out []mutant
	for _, be := range nodes {
		origOp := be.Op
		ln := fset.Position(be.OpPos).Line
		for _, rep := range opReplacements[origOp] {
			be.Op = rep
			var buf bytes.Buffer
			if err := printer.Fprint(&buf, fset, fileAST); err == nil {
				out = append(out, mutant{
					file:    path,
					line:    ln,
					origOp:  origOp.String(),
					newOp:   rep.String(),
					mutated: append([]byte(nil), buf.Bytes()...),
				})
			}
			be.Op = origOp
		}
	}
	return out, nil
}

func runGoTest(pkg, runExpr string, timeout time.Duration) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	args := []string{"test", "-count=1"}
	if runExpr != "" {
		args = append(args, "-run", runExpr)
	}
	args = append(args, pkg)
	cmd := exec.CommandContext(ctx, "go", args...)
	out, err := cmd.CombinedOutput()
	return err == nil, string(out)
}

func runMutant(pkg, runExpr string, timeout time.Duration) (passed bool, timedOut bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	args := []string{"test", "-count=1", "-failfast"}
	if runExpr != "" {
		args = append(args, "-run", runExpr)
	}
	args = append(args, pkg)
	cmd := exec.CommandContext(ctx, "go", args...)
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false, true
	}
	return err == nil, false
}

func matchesCurrentOS(name string) bool {
	for _, osName := range []string{"windows", "linux", "darwin"} {
		if strings.HasSuffix(name, "_"+osName+".go") && runtime.GOOS != osName {
			return false
		}
	}
	return true
}
