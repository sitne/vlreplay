package scouting

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Lint issue codes reported by LintReportWithOptions.
const (
	CodeChineseLeak      = "CHINESE_LEAK"
	CodeBannedPhrase     = "BANNED_PHRASE"
	CodeRoundOutOfRange  = "ROUND_OUT_OF_RANGE"
	CodeHeadingBacktick  = "HEADING_BACKTICK"
	CodeImagePath        = "IMAGE_PATH"
	CodeImageMissing     = "IMAGE_MISSING"
	CodeImageDuplicate   = "IMAGE_DUPLICATE"
	CodeImageNone        = "IMAGE_NONE"
	CodeAgentNotInReplay = "AGENT_NOT_IN_REPLAY"
)

// LintIssue describes a formatting or factual problem in a scouting report.
type LintIssue struct {
	Code    string `json:"code"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// LintOptions configures the optional checks. Analysis and KnownAgents are
// needed for the factual checks; Root is needed to verify that local image
// references stay inside the allowed directory and exist.
type LintOptions struct {
	Analysis     *Analysis
	Root         string
	KnownAgents  []string
	RequireImage bool
}

var (
	roundRefRe    = regexp.MustCompile(`\bR(\d{1,2})\b`)
	mdImgRe       = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	bannedPhrases = []string{"たぶん", "おそらく", "かもしれない", "AIとして"}

	// simplifiedOnlyChars lists simplified-Chinese-only characters that are
	// not ordinary Japanese. It deliberately excludes characters that are also
	// valid Japanese shinjitai or common Japanese kanji (会, 来, 点, 機/机,
	// 号, 体, 国, 学, 数, 万, 与, 党, 台, 区, 医, 旧, 昼, 条, 状, 制, 参, 円),
	// because flagging those made every normal Japanese report fail lint.
	simplifiedOnlyChars = "这为们个没对说时动实从给让应还过无总问种经开关进发边线图" +
		"胜败团员队术枪弹门风飞见觉级张变势场战标阵击烟雾闪卫选显敌红蓝绿墙视频压缩转运赛赢输组" +
		"织际题闭样类紧东观许认讲记论议证评价钱银铁杀归气单权卖续读听颜绘驿樱习换备灭锋补惊吓忆"

	// simplifiedOnlySequences catches simplified-Chinese function words whose
	// individual characters can be valid Japanese (e.g. 后 means "empress" in
	// Japanese, so it is not in the per-character set).
	simplifiedOnlySequences = []string{"然后", "之后", "以后", "最后", "随后"}

	// allowedImageExt maps the image extensions a report may reference to the
	// MIME type embedded on export.
	allowedImageExt = map[string]string{
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".webp": "image/webp",
	}
)

// LintReport checks a scouting report Markdown against round bounds and
// quality rules. It is the CLI-compatible entry point; it does not run the
// image or agent fact checks because it has no root or agent catalog.
func LintReport(markdown string, analysis *Analysis) []LintIssue {
	return LintReportWithOptions(markdown, LintOptions{Analysis: analysis})
}

// LintReportWithOptions lints a report. It never fails a normal Japanese
// report: the only content rules are a curated simplified-Chinese set, banned
// hedge phrases, out-of-range round references, heading backticks, unsafe or
// missing image links, duplicate images and (with an agent catalog) agents that
// did not play in the analysed replay.
func LintReportWithOptions(markdown string, opts LintOptions) []LintIssue {
	issues := make([]LintIssue, 0)
	lines := strings.Split(markdown, "\n")
	maxRound := 0
	if opts.Analysis != nil {
		maxRound = opts.Analysis.TotalRounds
	}

	replayAgents := make(map[string]bool, 10)
	if opts.Analysis != nil {
		for _, a := range opts.Analysis.AgentCatalog {
			if a.AgentName != "" {
				replayAgents[strings.ToLower(a.AgentName)] = true
			}
		}
	}
	knownAgents := sortedAgentNames(opts.KnownAgents)

	images := make([]imageRef, 0)
	inCodeFence := false

	for i, line := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCodeFence = !inCodeFence
			continue
		}
		if inCodeFence {
			continue
		}

		for _, phrase := range bannedPhrases {
			if strings.Contains(line, phrase) {
				issues = append(issues, LintIssue{
					Code:    CodeBannedPhrase,
					Line:    lineNo,
					Message: fmt.Sprintf("禁止表現 %q が含まれています", phrase),
				})
			}
		}

		if strings.HasPrefix(trimmed, "#") && strings.Contains(trimmed, "`") {
			issues = append(issues, LintIssue{
				Code:    CodeHeadingBacktick,
				Line:    lineNo,
				Message: "見出し行にバッククォート (`) を含めないでください",
			})
		}

		if badChars, badSeqs := simplifiedLeaks(line); len(badChars) > 0 || len(badSeqs) > 0 {
			var parts []string
			if len(badChars) > 0 {
				parts = append(parts, string(badChars))
			}
			parts = append(parts, badSeqs...)
			issues = append(issues, LintIssue{
				Code:    CodeChineseLeak,
				Line:    lineNo,
				Message: fmt.Sprintf("中国語簡体字が混入しています (%s) — 自然な日本語へ修正してください", strings.Join(parts, ", ")),
			})
		}

		if maxRound > 0 {
			for _, m := range roundRefRe.FindAllStringSubmatch(line, -1) {
				rNum := 0
				_, _ = fmt.Sscanf(m[1], "%d", &rNum)
				if rNum < 1 || rNum > maxRound {
					issues = append(issues, LintIssue{
						Code:    CodeRoundOutOfRange,
						Line:    lineNo,
						Message: fmt.Sprintf("存在しないラウンド番号 R%d（試合は全 %d ラウンド）", rNum, maxRound),
					})
				}
			}
		}

		for _, m := range mdImgRe.FindAllStringSubmatch(line, -1) {
			images = append(images, imageRef{line: lineNo, ref: strings.TrimSpace(m[2])})
		}

		if opts.Analysis != nil && len(knownAgents) > 0 {
			if comments := agentFactIssues(lineNo, line, knownAgents, replayAgents); len(comments) > 0 {
				issues = append(issues, comments...)
			}
		}
	}

	issues = append(issues, lintImages(images, opts)...)
	return issues
}

// simplifiedLeaks returns the unique simplified-only characters and sequences
// on one line.
func simplifiedLeaks(line string) ([]rune, []string) {
	var chars []rune
	seen := make(map[rune]bool)
	for _, r := range line {
		if !unicode.Is(unicode.Han, r) {
			continue
		}
		if !strings.ContainsRune(simplifiedOnlyChars, r) || seen[r] {
			continue
		}
		seen[r] = true
		chars = append(chars, r)
	}
	var seqs []string
	for _, seq := range simplifiedOnlySequences {
		if strings.Contains(line, seq) {
			seqs = append(seqs, seq)
		}
	}
	return chars, seqs
}

// imageRef is one Markdown image reference found while linting.
type imageRef struct {
	line int
	ref  string
}

// lintImages validates local image references: they must be relative paths
// with an allowlisted image extension, they must not escape Root (when one is
// configured), they must exist, and the same image must not be reused.
func lintImages(images []imageRef, opts LintOptions) []LintIssue {
	issues := make([]LintIssue, 0)
	if opts.RequireImage && len(images) == 0 {
		issues = append(issues, LintIssue{
			Code:    CodeImageNone,
			Message: "2D戦術図の画像リンク ![...](path) が1枚もありません",
		})
	}
	seen := make(map[string]int, len(images))
	for _, img := range images {
		ref := img.ref
		if isRemoteOrDataRef(ref) {
			continue
		}
		if msg := unsafeImageRef(ref); msg != "" {
			issues = append(issues, LintIssue{Code: CodeImagePath, Line: img.line, Message: msg})
			continue
		}
		key := strings.ToLower(filepath.ToSlash(filepath.Clean(filepath.FromSlash(ref))))
		if prev, ok := seen[key]; ok {
			issues = append(issues, LintIssue{
				Code:    CodeImageDuplicate,
				Line:    img.line,
				Message: fmt.Sprintf("同じ画像 %q が L%d と重複して使い回されています", ref, prev),
			})
		} else {
			seen[key] = img.line
		}
		if opts.Root != "" {
			if _, err := resolveImageRef(opts.Root, ref); err != nil {
				issues = append(issues, LintIssue{Code: CodeImageMissing, Line: img.line, Message: err.Error()})
				continue
			}
		}
	}
	return issues
}

// isRemoteOrDataRef reports references that are not local files.
func isRemoteOrDataRef(ref string) bool {
	lower := strings.ToLower(ref)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:")
}

// unsafeImageRef returns a message when a local image reference is absolute,
// escapes its directory, or has a non-image extension.
func unsafeImageRef(ref string) string {
	if ref == "" {
		return "画像リンクが空です"
	}
	if filepath.IsAbs(ref) || filepath.VolumeName(ref) != "" {
		return fmt.Sprintf("画像参照 %q は絶対パスです。ルート配下の相対パスにしてください", ref)
	}
	slash := strings.ReplaceAll(ref, "\\", "/")
	for _, part := range strings.Split(slash, "/") {
		if part == ".." {
			return fmt.Sprintf("画像参照 %q は '..' でディレクトリを脱出しています", ref)
		}
	}
	ext := strings.ToLower(filepath.Ext(slash))
	if _, ok := allowedImageExt[ext]; !ok {
		return fmt.Sprintf("画像参照 %q の拡張子 %q は許可されていません（.png/.jpg/.jpeg/.webp のみ）", ref, ext)
	}
	return ""
}

// sortedAgentNames returns the agent names longest first so multi-word names
// match before parts of them.
func sortedAgentNames(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		if len([]rune(name)) < 4 || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

// agentFactIssues flags agents named on a line that did not play in the
// analysed replay. Counter-call lines (starting with **★) are exempt: they
// legitimately talk about what the opponent might run.
func agentFactIssues(lineNo int, line string, knownAgents []string, replayAgents map[string]bool) []LintIssue {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "**★") || strings.HasPrefix(trimmed, "![") {
		return nil
	}
	cleaned := mdImgRe.ReplaceAllString(line, "")
	issues := make([]LintIssue, 0, 1)
	for _, agent := range knownAgents {
		if !containsWordFold(cleaned, agent) {
			continue
		}
		if replayAgents[strings.ToLower(agent)] {
			continue
		}
		issues = append(issues, LintIssue{
			Code:    CodeAgentNotInReplay,
			Line:    lineNo,
			Message: fmt.Sprintf("このリプレイに出場していないエージェント %q が記載されています", agent),
		})
	}
	return issues
}

// containsWordFold reports whether word appears in s case-insensitively with
// non-alphanumeric boundaries.
func containsWordFold(s, word string) bool {
	lowS := strings.ToLower(s)
	lowW := strings.ToLower(word)
	offset := 0
	for {
		idx := strings.Index(lowS[offset:], lowW)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(lowW)
		beforeOK := start == 0 || !isASCIIAlnum(lowS[start-1])
		afterOK := end == len(lowS) || !isASCIIAlnum(lowS[end])
		if beforeOK && afterOK {
			return true
		}
		offset = start + 1
	}
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
