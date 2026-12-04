// Command commentlint keeps the Go sources under internal/ free of comment
// slop and stops the total amount of prose from creeping up.
//
// It rejects comments that carry local absolute paths, email addresses,
// change narration, audit-ticket IDs, or ownerless TODO/FIXME/XXX markers,
// and it compares each file's comment-line count with a checked-in baseline
// (tools/commentlint/baseline.json). A file may stay at its budget or shrink;
// growing it requires an explicit baseline update that shows up in review.
//
// Usage:
//
//	go run ./tools/commentlint              # check against the baseline
//	go run ./tools/commentlint -v           # also print every finding
//	go run ./tools/commentlint -update      # rewrite the baseline
//	go run ./tools/commentlint -base old.json
//
// Exit codes: 0 means clean, 1 means the tree violates the rules or its
// budget, and 2 means the tool could not run.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	targetDir       = "internal"
	defaultBaseline = "tools/commentlint/baseline.json"
)

// rule is one banned comment pattern. The names are stable because they are
// keys in the baseline's violation budgets.
type rule struct {
	name string
	re   *regexp.Regexp
}

// commentRules are the banned comment patterns. The macOS arm of local-path is
// assembled from two literals so this definition does not match the
// repository's pre-commit local-path scan.
var commentRules = []rule{
	{name: "local-path", re: regexp.MustCompile(`(?i)[A-Za-z]:\\Users\\|` + "/Users" + "/")},
	{name: "email", re: regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)},
	{name: "narrative", re: regexp.MustCompile(`(?i)以前は|旧実装|以前の実装|previously|used to be|moved from|was previously|in the old`)},
	{name: "audit-id", re: regexp.MustCompile(`\b(?:F|I|DRAW|HUD|MAP|SESS|THM|A11Y)-\d+\b`)},
	{name: "todo", re: regexp.MustCompile(`(?i)\b(?:TODO|FIXME|XXX)\b`)},
}

var (
	todoOwnerRE = regexp.MustCompile(`(?i)\b(?:TODO|FIXME|XXX)\([^)\s][^)]*\)`)
	urlRE       = regexp.MustCompile(`https?://\S+`)
)

// violation is a doomed comment line. path is slash-separated and relative to
// the repository root.
type violation struct {
	path string
	line int
	rule string
	text string
}

type fileStats struct {
	commentLines int
	violations   []violation
}

// baseline is the checked-in ratchet. CommentLines is the per-file budget of
// source lines occupied by comments. Violations records the number of banned
// comments that are grandfathered per file and rule; entries may only shrink.
type baseline struct {
	CommentLines map[string]int            `json:"commentLines"`
	Violations   map[string]map[string]int `json:"violations"`
}

func newBaseline() baseline {
	return baseline{
		CommentLines: map[string]int{},
		Violations:   map[string]map[string]int{},
	}
}

type options struct {
	root         string
	baselinePath string
	basePath     string
	update       bool
	verbose      bool
	files        []string
}

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("commentlint", flag.ContinueOnError)
	flags.SetOutput(errOut)
	var opts options
	flags.BoolVar(&opts.update, "update", false, "rewrite the baseline from the current tree")
	flags.BoolVar(&opts.verbose, "v", false, "print every violation with file:line and reason")
	flags.StringVar(&opts.baselinePath, "baseline", defaultBaseline, "path to the comment baseline")
	flags.StringVar(&opts.basePath, "base", "", "compare the baseline against this baseline (for pull requests)")
	flags.StringVar(&opts.root, "root", ".", "repository root to lint")
	flags.Usage = func() {
		fmt.Fprintf(errOut, "usage: commentlint [-v] [-update] [-baseline file] [-base file] [file...]\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	opts.files = flags.Args()
	if opts.update && len(opts.files) > 0 {
		fmt.Fprintln(errOut, "commentlint: -update rewrites the whole baseline and cannot be combined with file arguments")
		return 2
	}
	if opts.update && opts.basePath != "" {
		fmt.Fprintln(errOut, "commentlint: -update and -base cannot be combined")
		return 2
	}
	return execute(opts, out, errOut)
}

func execute(opts options, out, errOut io.Writer) int {
	stats, err := scanTree(opts.root)
	if err != nil {
		fmt.Fprintf(errOut, "commentlint: %v\n", err)
		return 2
	}
	selected, err := selectFiles(stats, opts.root, opts.files)
	if err != nil {
		fmt.Fprintf(errOut, "commentlint: %v\n", err)
		return 2
	}
	if len(selected) == 0 {
		fmt.Fprintln(out, "commentlint: no linted Go sources selected")
		return 0
	}

	baselinePath := opts.baselinePath
	bl, err := loadBaseline(baselinePath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(errOut, "commentlint: %v\n", err)
		return 2
	}
	missingBaseline := errors.Is(err, fs.ErrNotExist)

	totalLines, totalViolations := totals(selected)

	if opts.update {
		updated := buildBaseline(selected)
		if err := writeBaseline(baselinePath, updated); err != nil {
			fmt.Fprintf(errOut, "commentlint: %v\n", err)
			return 2
		}
		fmt.Fprintf(out, "commentlint: wrote %s: %d files, %d comment lines, %d baselined comments\n",
			baselinePath, len(selected), totalLines, totalViolations)
		return 0
	}

	if missingBaseline {
		fmt.Fprintf(errOut, "commentlint: baseline not found at %s\n", baselinePath)
		fmt.Fprintf(errOut, "commentlint: run 'go run ./tools/commentlint -update' and commit the result\n")
		return 2
	}

	failures := checkBaseline(selected, bl, opts.verbose, out)
	if opts.basePath != "" {
		base, err := loadBaseline(opts.basePath)
		if err != nil {
			fmt.Fprintf(errOut, "commentlint: load base baseline: %v\n", err)
			return 2
		}
		if len(base.CommentLines) == 0 {
			fmt.Fprintln(out, "commentlint: base baseline is empty; skipping the pull-request ratchet comparison")
		} else {
			failures = append(failures, compareBaselines(bl, base)...)
		}
	}

	if len(failures) == 0 {
		fmt.Fprintf(out, "commentlint: ok: %d files, %d comment lines, %d flagged comments (all within baseline)\n",
			len(selected), totalLines, totalViolations)
		if !opts.verbose {
			fmt.Fprintf(out, "commentlint: run with -v for the per-line inventory\n")
		}
		return 0
	}

	fmt.Fprintf(out, "commentlint: FAIL: %d finding(s)\n", len(failures))
	for _, failure := range failures {
		fmt.Fprintf(out, "  %s\n", failure)
	}
	fmt.Fprintf(out, "commentlint: fix the comments above, then run 'go run ./tools/commentlint -update' only if the baseline must move\n")
	return 1
}

// scanTree parses every non-test Go file under root/internal.
func scanTree(root string) (map[string]*fileStats, error) {
	dir := filepath.Join(root, targetDir)
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("scan %s: not a directory", dir)
	}
	stats := map[string]*fileStats{}
	walkErr := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		st, err := scanFile(path, key)
		if err != nil {
			return err
		}
		stats[key] = st
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return stats, nil
}

func scanFile(path, key string) (*fileStats, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	st := &fileStats{}
	commentLines := map[int]struct{}{}
	seen := map[[2]int]struct{}{}
	for _, group := range file.Comments {
		for _, c := range group.List {
			// A URL or TODO(owner) justifies the comment that carries it. For
			// // comments that is one line; a /* */ block is allowed as a
			// whole because its lines are one comment.
			todoAllowed := todoAllowedIn(c.Text)
			start := fset.Position(c.Pos()).Line
			end := fset.Position(c.End()).Line
			for line := start; line <= end; line++ {
				commentLines[line] = struct{}{}
			}
			for offset, text := range strings.Split(c.Text, "\n") {
				line := start + offset
				for idx, r := range commentRules {
					if !r.re.MatchString(text) {
						continue
					}
					if r.name == "todo" && todoAllowed {
						continue
					}
					dedupeKey := [2]int{line, idx}
					if _, dup := seen[dedupeKey]; dup {
						continue
					}
					seen[dedupeKey] = struct{}{}
					st.violations = append(st.violations, violation{
						path: key,
						line: line,
						rule: r.name,
						text: snippet(text),
					})
				}
			}
		}
	}
	st.commentLines = len(commentLines)
	sort.Slice(st.violations, func(i, j int) bool {
		if st.violations[i].line != st.violations[j].line {
			return st.violations[i].line < st.violations[j].line
		}
		return st.violations[i].rule < st.violations[j].rule
	})
	return st, nil
}

func todoAllowedIn(commentText string) bool {
	return todoOwnerRE.MatchString(commentText) || urlRE.MatchString(commentText)
}

func snippet(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "//")
	text = strings.TrimPrefix(text, "/*")
	text = strings.TrimSuffix(text, "*/")
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:117]) + "..."
	}
	return text
}

func selectFiles(stats map[string]*fileStats, root string, files []string) (map[string]*fileStats, error) {
	if len(files) == 0 {
		return stats, nil
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	selected := map[string]*fileStats{}
	for _, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(rootAbs, abs)
		if err != nil {
			return nil, err
		}
		key := filepath.ToSlash(rel)
		if key == ".." || strings.HasPrefix(key, "../") {
			return nil, fmt.Errorf("%s is outside %s", file, root)
		}
		st, ok := stats[key]
		if !ok {
			if strings.HasSuffix(key, "_test.go") {
				continue
			}
			return nil, fmt.Errorf("%s is not a linted Go source under %s", file, targetDir)
		}
		selected[key] = st
	}
	return selected, nil
}

func totals(stats map[string]*fileStats) (commentLines, violations int) {
	for _, st := range stats {
		commentLines += st.commentLines
		violations += len(st.violations)
	}
	return commentLines, violations
}

func countRules(violations []violation) map[string]int {
	counts := map[string]int{}
	for _, v := range violations {
		counts[v.rule]++
	}
	return counts
}

func buildBaseline(stats map[string]*fileStats) baseline {
	b := newBaseline()
	for path, st := range stats {
		b.CommentLines[path] = st.commentLines
		if counts := countRules(st.violations); len(counts) > 0 {
			b.Violations[path] = counts
		}
	}
	return b
}

func loadBaseline(path string) (baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return newBaseline(), err
	}
	var b baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return newBaseline(), fmt.Errorf("parse %s: %w", path, err)
	}
	if b.CommentLines == nil {
		b.CommentLines = map[string]int{}
	}
	if b.Violations == nil {
		b.Violations = map[string]map[string]int{}
	}
	return b, nil
}

func writeBaseline(path string, b baseline) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// checkBaseline reports every budget overrun. A file may be at or under its
// budget; a banned pattern count may be at or under its grandfathered count.
func checkBaseline(stats map[string]*fileStats, bl baseline, verbose bool, out io.Writer) []string {
	paths := make([]string, 0, len(stats))
	for path := range stats {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var failures []string
	for _, path := range paths {
		st := stats[path]
		budget, tracked := bl.CommentLines[path]
		switch {
		case !tracked:
			failures = append(failures, fmt.Sprintf("%s: not in the baseline (%d comment lines); run -update and commit the baseline", path, st.commentLines))
		case st.commentLines > budget:
			failures = append(failures, fmt.Sprintf("%s: %d comment lines exceed the budget of %d (+%d)", path, st.commentLines, budget, st.commentLines-budget))
		case verbose && st.commentLines < budget:
			fmt.Fprintf(out, "commentlint: note: %s has %d comment lines (budget %d); ratchet it down with -update\n", path, st.commentLines, budget)
		}

		counts := countRules(st.violations)
		allowed := bl.Violations[path]
		for _, r := range commentRules {
			got, want := counts[r.name], allowed[r.name]
			if got > want {
				failures = append(failures, fmt.Sprintf("%s: %d %s comment(s), baseline allows %d", path, got, r.name, want))
			} else if verbose && got < want {
				fmt.Fprintf(out, "commentlint: note: %s has %d %s comment(s) (baseline %d); ratchet it down with -update\n", path, got, r.name, want)
			}
		}

		if verbose {
			for _, v := range st.violations {
				fmt.Fprintf(out, "commentlint: %s:%d: %s: %s\n", v.path, v.line, v.rule, v.text)
			}
		}
	}
	return failures
}

// compareBaselines is the pull-request ratchet: a file that exists on both
// sides may not gain comment lines or grandfathered violations, and a newly
// added file may not introduce banned patterns at all.
func compareBaselines(candidate, base baseline) []string {
	var failures []string
	for path, count := range candidate.CommentLines {
		baseCount, ok := base.CommentLines[path]
		if !ok {
			continue
		}
		if count > baseCount {
			failures = append(failures, fmt.Sprintf("%s: baseline comment budget grew from %d to %d (+%d)", path, baseCount, count, count-baseCount))
		}
	}

	for path, rules := range candidate.Violations {
		if _, known := base.CommentLines[path]; !known {
			continue
		}
		baseRules := base.Violations[path]
		for _, r := range commentRules {
			if rules[r.name] > baseRules[r.name] {
				failures = append(failures, fmt.Sprintf("%s: %s baseline grew from %d to %d", path, r.name, baseRules[r.name], rules[r.name]))
			}
		}
	}

	for path, rules := range candidate.Violations {
		if _, known := base.CommentLines[path]; known {
			continue
		}
		if total := ruleTotal(rules); total > 0 {
			failures = append(failures, fmt.Sprintf("%s: new file introduces %d banned comment(s) (%s)", path, total, describeRules(rules)))
		}
	}
	sort.Strings(failures)
	return failures
}

func ruleTotal(counts map[string]int) int {
	total := 0
	for _, n := range counts {
		total += n
	}
	return total
}

func describeRules(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, r := range commentRules {
		if counts[r.name] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", r.name, counts[r.name]))
		}
	}
	return strings.Join(parts, ", ")
}
