package scouting

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintAcceptsOrdinaryJapanese(t *testing.T) {
	analysis := Analyze(testBundle())
	report := strings.Join([]string{
		"# OZE スカウティングレポート",
		"",
		"## 全体",
		"- R1 は会議で実践。来場者は拠点 B へ。機材と番号を確認する。",
		"- 体制は良好。来週も同じ形で練習する。",
		"- 拠点の位置と点の取り方を共有。機を逃さない。",
		"",
		"## DEF",
		"### ● A セットアップ (R1, R2 · 2W-0L)",
		"",
		"Haunt で A メインを確認する。",
		"",
	}, "\n")
	issues := LintReport(report, analysis)
	if len(issues) != 0 {
		t.Fatalf("ordinary Japanese report must lint clean, got %+v", issues)
	}
}

func TestLintFlagsSimplifiedChineseWithoutJapaneseFalsePositives(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		wantBad string
	}{
		{"common simplified", "我们在这边用烟雾闪光胜了", "们"},
		{"valorant terms", "敌方用狙击枪架线，战术后撤", "敌"},
		{"sequence", "然后他们转点", "然后"},
		{"japanese kanji allowed", "会議で来場者の点を確認し、機材と番号を揃える", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := LintReport(tt.line, nil)
			var leaks []LintIssue
			for _, issue := range issues {
				if issue.Code == CodeChineseLeak {
					leaks = append(leaks, issue)
				}
			}
			if tt.wantBad == "" {
				if len(leaks) != 0 {
					t.Fatalf("Japanese text must not be flagged: %+v", leaks)
				}
				return
			}
			if len(leaks) != 1 {
				t.Fatalf("want one CHINESE_LEAK issue, got %+v", issues)
			}
			if !strings.Contains(leaks[0].Message, tt.wantBad) {
				t.Errorf("issue message %q does not name %q", leaks[0].Message, tt.wantBad)
			}
		})
	}
}

func TestLintRules(t *testing.T) {
	analysis := Analyze(testBundle())
	report := strings.Join([]string{
		"# Report",
		"## `DEF` section",
		"R1 は良いが、たぶん R99 は存在しない。",
		"R2 も問題ない。",
	}, "\n")
	issues := LintReport(report, analysis)
	codes := make(map[string]int)
	for _, issue := range issues {
		codes[issue.Code]++
	}
	if codes[CodeBannedPhrase] != 1 {
		t.Errorf("banned phrase count = %d, want 1: %+v", codes[CodeBannedPhrase], issues)
	}
	if codes[CodeHeadingBacktick] != 1 {
		t.Errorf("heading backtick count = %d, want 1: %+v", codes[CodeHeadingBacktick], issues)
	}
	if codes[CodeRoundOutOfRange] != 1 {
		t.Errorf("round out of range count = %d, want 1: %+v", codes[CodeRoundOutOfRange], issues)
	}
	for _, issue := range issues {
		if issue.Code == CodeRoundOutOfRange && !strings.Contains(issue.Message, "R99") {
			t.Errorf("round issue does not name R99: %+v", issue)
		}
	}
}

func TestLintImageRules(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "img", "a.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := LintOptions{Root: root}

	if issues := LintReportWithOptions("![ok](img/a.png)\n", opts); len(issues) != 0 {
		t.Fatalf("valid image must lint clean: %+v", issues)
	}
	cases := []struct {
		name     string
		markdown string
		code     string
	}{
		{"missing", "![x](img/missing.png)\n", CodeImageMissing},
		{"absolute", "![x](" + filepath.ToSlash(filepath.Join(root, "img", "a.png")) + ")\n", CodeImagePath},
		{"windows absolute", `![x](C:\Windows\win.ini)` + "\n", CodeImagePath},
		{"traversal", "![x](../secret.png)\n", CodeImagePath},
		{"non-image", "![x](notes.txt)\n", CodeImagePath},
		{"duplicate", "![a](img/a.png)\n\n![b](img/a.png)\n", CodeImageDuplicate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues := LintReportWithOptions(tc.markdown, opts)
			for _, issue := range issues {
				if issue.Code == tc.code {
					return
				}
			}
			t.Fatalf("want %s, got %+v", tc.code, issues)
		})
	}

	if issues := LintReportWithOptions("no images here\n", LintOptions{RequireImage: true}); len(issues) != 1 || issues[0].Code != CodeImageNone {
		t.Fatalf("RequireImage: got %+v", issues)
	}
}

func TestLintAgentFactCheckTargetsOpponentCounterCalls(t *testing.T) {
	analysis := Analyze(testBundle()) // Fade, Omen, Viper, Cypher
	opts := LintOptions{
		Analysis:    analysis,
		KnownAgents: []string{"Jett", "Fade", "Omen", "Viper", "Cypher", "KAY/O"},
	}
	if issues := LintReportWithOptions("Fade の Haunt が強い。\n", opts); len(issues) != 0 {
		t.Fatalf("agent in the replay must pass: %+v", issues)
	}
	issues := LintReportWithOptions("Jett が Op を持つ。\n", opts)
	if len(issues) != 1 || issues[0].Code != CodeAgentNotInReplay {
		t.Fatalf("want AGENT_NOT_IN_REPLAY for Jett, got %+v", issues)
	}
	// Counter-call lines legitimately mention agents that are not in the replay.
	if issues := LintReportWithOptions("**★ Jett にはスモークを合わせる**\n", opts); len(issues) != 0 {
		t.Fatalf("counter-call line must be exempt: %+v", issues)
	}
	// Names shorter than four characters are not matched: they would produce
	// false positives inside ordinary text.
	if issues := LintReportWithOptions("Sage はここにいない\n", LintOptions{Analysis: analysis, KnownAgents: []string{"Sage"}}); len(issues) != 1 {
		t.Fatalf("Sage (4 chars, not in the replay) should be flagged, got %+v", issues)
	}
	if issues := LintReportWithOptions("Xyz はここにいない\n", LintOptions{Analysis: analysis, KnownAgents: []string{"Xyz"}}); len(issues) != 0 {
		t.Fatalf("a three-character name must be ignored to avoid false positives, got %+v", issues)
	}
}
