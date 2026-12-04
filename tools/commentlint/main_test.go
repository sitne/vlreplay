package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func testBaselinePath(root string) string {
	return filepath.Join(root, "tools", "commentlint", "baseline.json")
}

func runTestTool(t *testing.T, root string, args ...string) (code int, output string) {
	t.Helper()
	var out, errOut strings.Builder
	full := append([]string{"-root", root, "-baseline", testBaselinePath(root)}, args...)
	code = runCLI(full, &out, &errOut)
	return code, out.String() + errOut.String()
}

func mustWriteBaseline(t *testing.T, root string, b baseline) {
	t.Helper()
	if err := writeBaseline(testBaselinePath(root), b); err != nil {
		t.Fatalf("write baseline: %v", err)
	}
}

func TestScanFlagsForbiddenComments(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n"+
		"\n"+
		"// Repository path: C:\\Users\\<user>\\work\\vlreplay\n"+
		"// Contact: alice@example.com\n"+
		"// Previously this helper used to be inlined.\n"+
		"// Fixes F-45 and DRAW-3.\n"+
		"// TODO: remove this fallback.\n"+
		"// TODO(alice): keep this one visible.\n"+
		"// TODO: tracked at https://example.com/issues/12\n"+
		"// This comment is fine.\n"+
		"/*\n"+
		"Old behavior was previously different.\n"+
		"*/\n"+
		"func Run() {}\n"+
		"\n"+
		"const auditID = \"F-45\" // code, not a comment\n")

	stats, err := scanTree(root)
	if err != nil {
		t.Fatalf("scanTree: %v", err)
	}
	st, ok := stats["internal/app.go"]
	if !ok {
		t.Fatalf("internal/app.go missing from scan: %v", stats)
	}
	if want := 12; st.commentLines != want {
		t.Errorf("commentLines = %d, want %d", st.commentLines, want)
	}

	got := map[string][]int{}
	for _, v := range st.violations {
		got[v.rule] = append(got[v.rule], v.line)
	}
	want := map[string][]int{
		"local-path": {3},
		"email":      {4},
		"narrative":  {5, 12},
		"audit-id":   {6},
		"todo":       {7},
	}
	for rule, wantLines := range want {
		gotLines := got[rule]
		if len(gotLines) != len(wantLines) {
			t.Errorf("%s lines = %v, want %v", rule, gotLines, wantLines)
			continue
		}
		for i := range wantLines {
			if gotLines[i] != wantLines[i] {
				t.Errorf("%s line[%d] = %d, want %d", rule, i, gotLines[i], wantLines[i])
			}
		}
	}
	if len(st.violations) != 6 {
		t.Errorf("violations = %d (%+v), want 6", len(st.violations), st.violations)
	}
	for _, v := range st.violations {
		if v.line == 16 {
			t.Errorf("code string on line 16 was treated as a comment: %+v", v)
		}
	}
}

func TestTodoOwnerAndURLAllowlist(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n"+
		"\n"+
		"// TODO(bob): owner recorded on the same line.\n"+
		"// TODO: issue link is https://example.com/issues/7\n"+
		"// FIXME(carol): block form.\n"+
		"/* TODO: block link https://example.com/issues/8 */\n"+
		"// TODO: nobody owns this.\n"+
		"// XXX: no owner either.\n")

	stats, err := scanTree(root)
	if err != nil {
		t.Fatalf("scanTree: %v", err)
	}
	st := stats["internal/app.go"]
	var todoLines []int
	for _, v := range st.violations {
		if v.rule == "todo" {
			todoLines = append(todoLines, v.line)
		}
	}
	want := []int{7, 8}
	if len(todoLines) != len(want) {
		t.Fatalf("todo lines = %v, want %v", todoLines, want)
	}
	for i := range want {
		if todoLines[i] != want[i] {
			t.Errorf("todo line[%d] = %d, want %d", i, todoLines[i], want[i])
		}
	}
}

func TestBudgetRatchet(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\n// First.\n// Second.\nfunc Run() {}\n")

	mustWriteBaseline(t, root, baseline{
		CommentLines: map[string]int{"internal/app.go": 1},
		Violations:   map[string]map[string]int{},
	})
	code, output := runTestTool(t, root)
	if code != 1 {
		t.Fatalf("over-budget check = %d, want 1; output:\n%s", code, output)
	}
	if !strings.Contains(output, "exceed the budget of 1") {
		t.Errorf("output does not describe the overrun:\n%s", output)
	}

	mustWriteBaseline(t, root, baseline{
		CommentLines: map[string]int{"internal/app.go": 2},
		Violations:   map[string]map[string]int{},
	})
	code, output = runTestTool(t, root)
	if code != 0 {
		t.Fatalf("at-budget check = %d, want 0; output:\n%s", code, output)
	}

	mustWriteBaseline(t, root, baseline{
		CommentLines: map[string]int{"internal/app.go": 5},
		Violations:   map[string]map[string]int{},
	})
	code, output = runTestTool(t, root, "-v")
	if code != 0 {
		t.Fatalf("under-budget check = %d, want 0; output:\n%s", code, output)
	}
	if !strings.Contains(output, "ratchet it down") {
		t.Errorf("verbose output does not suggest ratcheting:\n%s", output)
	}

	mustWriteBaseline(t, root, newBaseline())
	code, output = runTestTool(t, root)
	if code != 1 {
		t.Fatalf("untracked-file check = %d, want 1; output:\n%s", code, output)
	}
	if !strings.Contains(output, "not in the baseline") {
		t.Errorf("output does not mention the missing baseline entry:\n%s", output)
	}
}

func TestUpdateWritesBaselineAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\n// TODO: remove this.\n// Plain prose.\nfunc Run() {}\n")

	code, output := runTestTool(t, root, "-update")
	if code != 0 {
		t.Fatalf("-update = %d, want 0; output:\n%s", code, output)
	}
	path := testBaselinePath(root)
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	var b baseline
	if err := json.Unmarshal(first, &b); err != nil {
		t.Fatalf("baseline is not valid JSON: %v", err)
	}
	if got, want := b.CommentLines["internal/app.go"], 2; got != want {
		t.Errorf("comment budget = %d, want %d", got, want)
	}
	if got, want := b.Violations["internal/app.go"]["todo"], 1; got != want {
		t.Errorf("todo violations = %d, want %d", got, want)
	}

	if code, output = runTestTool(t, root, "-update"); code != 0 {
		t.Fatalf("second -update = %d, want 0; output:\n%s", code, output)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read baseline again: %v", err)
	}
	if string(first) != string(second) {
		t.Errorf("-update is not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	if code, output = runTestTool(t, root); code != 0 {
		t.Fatalf("check after -update = %d, want 0; output:\n%s", code, output)
	}
}

func TestTestFilesAreExcluded(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\nfunc Run() {}\n")
	writeTestFile(t, root, "internal/app_test.go", "package app\n\n// TODO: test slop must not be counted.\n// Previously this test used F-45.\n")

	stats, err := scanTree(root)
	if err != nil {
		t.Fatalf("scanTree: %v", err)
	}
	if _, ok := stats["internal/app_test.go"]; ok {
		t.Fatalf("test file was scanned: %v", stats)
	}
	if len(stats) != 1 {
		t.Fatalf("scanned %d files, want 1: %v", len(stats), stats)
	}

	code, output := runTestTool(t, root, "-update")
	if code != 0 {
		t.Fatalf("-update = %d, want 0; output:\n%s", code, output)
	}
	var b baseline
	data, err := os.ReadFile(testBaselinePath(root))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatalf("parse baseline: %v", err)
	}
	if _, ok := b.CommentLines["internal/app_test.go"]; ok {
		t.Errorf("test file leaked into the baseline: %v", b.CommentLines)
	}
	if _, ok := b.Violations["internal/app_test.go"]; ok {
		t.Errorf("test violations leaked into the baseline: %v", b.Violations)
	}
}

func TestNewFileWithBannedCommentsFails(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\n// TODO: ownerless.\nfunc Run() {}\n")

	mustWriteBaseline(t, root, newBaseline())
	code, output := runTestTool(t, root)
	if code != 1 {
		t.Fatalf("check = %d, want 1; output:\n%s", code, output)
	}
	if !strings.Contains(output, "todo comment(s), baseline allows 0") {
		t.Errorf("output does not report the new todo violation:\n%s", output)
	}
}

func TestSelectFilesLimitsTheCheck(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/clean.go", "package internal\n\n// Fine.\nfunc Clean() {}\n")
	writeTestFile(t, root, "internal/sloppy.go", "package internal\n\n// TODO: ownerless.\nfunc Sloppy() {}\n")
	mustWriteBaseline(t, root, baseline{
		CommentLines: map[string]int{
			"internal/clean.go":  1,
			"internal/sloppy.go": 0,
		},
		Violations: map[string]map[string]int{},
	})

	code, output := runTestTool(t, root, filepath.Join(root, "internal", "clean.go"))
	if code != 0 {
		t.Fatalf("selected check = %d, want 0; output:\n%s", code, output)
	}
	if code, output = runTestTool(t, root); code != 1 {
		t.Fatalf("full check = %d, want 1; output:\n%s", code, output)
	}
}

func TestCompareBaselines(t *testing.T) {
	base := baseline{
		CommentLines: map[string]int{"internal/app.go": 10},
		Violations: map[string]map[string]int{
			"internal/app.go": {"audit-id": 2},
		},
	}

	tests := []struct {
		name      string
		candidate baseline
		wantFail  string
	}{
		{
			name: "budget unchanged",
			candidate: baseline{
				CommentLines: map[string]int{"internal/app.go": 10},
				Violations:   map[string]map[string]int{"internal/app.go": {"audit-id": 2}},
			},
		},
		{
			name: "budget shrinks",
			candidate: baseline{
				CommentLines: map[string]int{"internal/app.go": 8},
				Violations:   map[string]map[string]int{"internal/app.go": {"audit-id": 1}},
			},
		},
		{
			name: "budget grows",
			candidate: baseline{
				CommentLines: map[string]int{"internal/app.go": 11},
				Violations:   map[string]map[string]int{"internal/app.go": {"audit-id": 2}},
			},
			wantFail: "grew from 10 to 11",
		},
		{
			name: "violation grows",
			candidate: baseline{
				CommentLines: map[string]int{"internal/app.go": 10},
				Violations:   map[string]map[string]int{"internal/app.go": {"audit-id": 3}},
			},
			wantFail: "audit-id baseline grew from 2 to 3",
		},
		{
			name: "new clean file",
			candidate: baseline{
				CommentLines: map[string]int{
					"internal/app.go":  10,
					"internal/new.go":  7,
					"internal/more.go": 0,
				},
				Violations: map[string]map[string]int{"internal/app.go": {"audit-id": 2}},
			},
		},
		{
			name: "new file with banned comments",
			candidate: baseline{
				CommentLines: map[string]int{
					"internal/app.go": 10,
					"internal/new.go": 7,
				},
				Violations: map[string]map[string]int{
					"internal/app.go": {"audit-id": 2},
					"internal/new.go": {"audit-id": 1},
				},
			},
			wantFail: "new file introduces 1 banned comment(s)",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failures := compareBaselines(test.candidate, base)
			if test.wantFail == "" {
				if len(failures) != 0 {
					t.Fatalf("unexpected failures: %v", failures)
				}
				return
			}
			if len(failures) == 0 {
				t.Fatalf("want a failure containing %q, got none", test.wantFail)
			}
			joined := strings.Join(failures, "\n")
			if !strings.Contains(joined, test.wantFail) {
				t.Fatalf("failures = %q, want substring %q", joined, test.wantFail)
			}
		})
	}
}

func TestMissingBaselineIsAnOperationalError(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\nfunc Run() {}\n")
	code, output := runTestTool(t, root)
	if code != 2 {
		t.Fatalf("check without baseline = %d, want 2; output:\n%s", code, output)
	}
	if !strings.Contains(output, "baseline not found") {
		t.Errorf("output does not explain the missing baseline:\n%s", output)
	}
}

func TestUpdateRejectsFileArguments(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "internal/app.go", "package app\n\nfunc Run() {}\n")
	code, output := runTestTool(t, root, "-update", filepath.Join(root, "internal", "app.go"))
	if code != 2 {
		t.Fatalf("-update with file args = %d, want 2; output:\n%s", code, output)
	}
}
