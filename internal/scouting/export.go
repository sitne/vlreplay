package scouting

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Export limits. They exist because scouting_export is reachable from a model:
// without them a report could read an unbounded file or fill the disk.
const (
	// MaxExportMarkdownBytes bounds the report Markdown itself.
	MaxExportMarkdownBytes = 4 << 20
	// MaxExportImageBytes bounds one referenced image (default 16 MiB).
	MaxExportImageBytes = 16 << 20
	// MaxExportTotalImageBytes bounds all referenced images together.
	MaxExportTotalImageBytes = 64 << 20
	// Fixed output names. They are the only files an export ever writes.
	exportStandaloneName = "report_standalone.md"
	exportNotionZipName  = "report_notion.zip"
	// maxExportOutDirSegments bounds a relative outDir path.
	maxExportOutDirSegments = 3
)

// ExportOptions configures ExportBundleWithOptions. Root is required: image
// reads and output writes are confined to it.
type ExportOptions struct {
	Markdown string
	// Root is the allowed directory. Images and output must resolve inside it.
	Root string
	// BaseDir is the directory relative image references resolve from. It must
	// resolve inside Root; empty means Root.
	BaseDir string
	// OutDir is a relative directory under Root. Empty creates a unique
	// per-request directory under Root.
	OutDir string
	// Overwrite allows replacing report_standalone.md / report_notion.zip in
	// OutDir. The MCP tool leaves it false.
	Overwrite bool
	// MaxImageBytes and MaxTotalImageBytes override the defaults (tests, or a
	// stricter caller). Zero means the package default.
	MaxImageBytes      int64
	MaxTotalImageBytes int64
}

// ExportResult reports the written files and the images that were embedded.
type ExportResult struct {
	StandaloneMarkdown string   `json:"standaloneMarkdown"`
	NotionZip          string   `json:"notionZip"`
	OutDir             string   `json:"outDir"`
	EmbeddedImages     int      `json:"embeddedImages"`
	ImageFiles         []string `json:"imageFiles,omitempty"`
}

// exportImage is one validated local image.
type exportImage struct {
	ref     string
	target  string
	zipName string
	mime    string
	raw     []byte
}

// ExportBundle exports a Markdown report into:
//   - report_standalone.md (local images embedded as Base64 data URIs)
//   - report_notion.zip (report.md + referenced images packaged for Notion)
//
// It is the CLI-compatible entry point. Image reads and output writes are
// confined to baseDir: absolute/`..` image references, non-image extensions,
// missing files, symlink escapes and output outside baseDir are errors, not
// silent fallbacks. Relative outDir resolves against baseDir.
func ExportBundle(markdown, baseDir, outDir string) (standalonePath, notionZipPath string, err error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", "", fmt.Errorf("export: a base directory is required so image reads and output can be confined")
	}
	res, err := ExportBundleWithOptions(ExportOptions{
		Markdown:  markdown,
		Root:      baseDir,
		OutDir:    outDir,
		Overwrite: true,
	})
	if err != nil {
		return "", "", err
	}
	return res.StandaloneMarkdown, res.NotionZip, nil
}

// ExportBundleWithOptions is the confined export used by the MCP server.
func ExportBundleWithOptions(opts ExportOptions) (*ExportResult, error) {
	if len(opts.Markdown) > MaxExportMarkdownBytes {
		return nil, fmt.Errorf("export: markdown is %d bytes (maximum %d)", len(opts.Markdown), MaxExportMarkdownBytes)
	}
	if strings.TrimSpace(opts.Root) == "" {
		return nil, fmt.Errorf("export: a root directory is required")
	}
	maxImage := opts.MaxImageBytes
	if maxImage <= 0 {
		maxImage = MaxExportImageBytes
	}
	maxTotal := opts.MaxTotalImageBytes
	if maxTotal <= 0 {
		maxTotal = MaxExportTotalImageBytes
	}

	root, err := ensureRoot(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	baseDir, err := resolveBaseDir(root, opts.BaseDir)
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	outDir, err := resolveOutDir(root, opts.OutDir)
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}

	// Validate and read every local image before writing anything: a bad
	// reference fails the whole export instead of leaving a broken report.
	byRef := make(map[string]*exportImage)
	byTarget := make(map[string]*exportImage)
	order := make([]*exportImage, 0)
	var total int64
	zipNames := make(map[string]bool)
	for _, ref := range collectLocalImageRefs(opts.Markdown) {
		if _, done := byRef[ref]; done {
			continue
		}
		target, err := resolveLocalImage(baseDir, root, ref)
		if err != nil {
			return nil, fmt.Errorf("export: image %q: %w", ref, err)
		}
		if existing, ok := byTarget[target]; ok {
			byRef[ref] = existing
			continue
		}
		info, err := os.Stat(target)
		if err != nil {
			return nil, fmt.Errorf("export: image %q: %w", ref, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("export: image %q is not a regular file", ref)
		}
		if info.Size() > maxImage {
			return nil, fmt.Errorf("export: image %q is %d bytes (maximum %d per image)", ref, info.Size(), maxImage)
		}
		raw, err := os.ReadFile(target)
		if err != nil {
			return nil, fmt.Errorf("export: image %q: %w", ref, err)
		}
		if int64(len(raw)) > maxImage {
			return nil, fmt.Errorf("export: image %q is %d bytes (maximum %d per image)", ref, len(raw), maxImage)
		}
		total += int64(len(raw))
		if total > maxTotal {
			return nil, fmt.Errorf("export: images total more than %d bytes", maxTotal)
		}
		mime, ok := allowedImageExt[strings.ToLower(filepath.Ext(target))]
		if !ok {
			return nil, fmt.Errorf("export: image %q has an unsupported extension", ref)
		}
		img := &exportImage{
			ref:    ref,
			target: target,
			mime:   mime,
			raw:    raw,
		}
		img.zipName = uniqueZipName(root, baseDir, target, zipNames)
		byRef[ref] = img
		byTarget[target] = img
		order = append(order, img)
	}

	standalone := replaceImageRefs(opts.Markdown, func(ref, alt string) (string, bool) {
		img := byRef[ref]
		if img == nil {
			return "", false
		}
		return fmt.Sprintf("![%s](data:%s;base64,%s)", alt, img.mime, base64.StdEncoding.EncodeToString(img.raw)), true
	})
	notionMD := replaceImageRefs(opts.Markdown, func(ref, alt string) (string, bool) {
		img := byRef[ref]
		if img == nil {
			return "", false
		}
		return fmt.Sprintf("![%s](%s)", alt, img.zipName), true
	})

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	if w, werr := zw.Create("report.md"); werr == nil {
		if _, werr := w.Write([]byte(notionMD)); werr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("export: write notion report: %w", werr)
		}
	} else {
		_ = zw.Close()
		return nil, fmt.Errorf("export: create notion report: %w", werr)
	}
	for _, img := range order {
		w, werr := zw.Create(img.zipName)
		if werr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("export: create zip entry %q: %w", img.zipName, werr)
		}
		if _, werr := w.Write(img.raw); werr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("export: write zip entry %q: %w", img.zipName, werr)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("export: finalize notion zip: %w", err)
	}

	standalonePath := filepath.Join(outDir, exportStandaloneName)
	notionZipPath := filepath.Join(outDir, exportNotionZipName)
	if !opts.Overwrite {
		for _, path := range []string{standalonePath, notionZipPath} {
			if _, err := os.Stat(path); err == nil {
				return nil, fmt.Errorf("export: refusing to overwrite %q (choose another outDir)", path)
			}
		}
	}
	if err := os.WriteFile(standalonePath, []byte(standalone), 0o644); err != nil {
		return nil, fmt.Errorf("export: write standalone markdown: %w", err)
	}
	if err := os.WriteFile(notionZipPath, zipBuf.Bytes(), 0o644); err != nil {
		return nil, fmt.Errorf("export: write notion zip: %w", err)
	}
	res := &ExportResult{
		StandaloneMarkdown: standalonePath,
		NotionZip:          notionZipPath,
		OutDir:             outDir,
		EmbeddedImages:     len(order),
	}
	for _, img := range order {
		res.ImageFiles = append(res.ImageFiles, img.zipName)
	}
	return res, nil
}

// collectLocalImageRefs returns the local (non-http/data) image references in
// Markdown order, including duplicates (deduplicated by the caller).
func collectLocalImageRefs(markdown string) []string {
	refs := make([]string, 0)
	for _, m := range mdImgRe.FindAllStringSubmatch(markdown, -1) {
		ref := strings.TrimSpace(m[2])
		if isRemoteOrDataRef(ref) {
			continue
		}
		refs = append(refs, ref)
	}
	return refs
}

// replaceImageRefs rewrites every Markdown image, replacing local references
// that the callback resolves and leaving remote/data references untouched.
func replaceImageRefs(markdown string, replace func(ref, alt string) (string, bool)) string {
	return mdImgRe.ReplaceAllStringFunc(markdown, func(match string) string {
		parts := mdImgRe.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		alt, ref := parts[1], strings.TrimSpace(parts[2])
		if isRemoteOrDataRef(ref) {
			return match
		}
		if out, ok := replace(ref, alt); ok {
			return out
		}
		return match
	})
}

// ensureRoot creates the export root if needed and returns its canonical path.
func ensureRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("create root %q: %w", abs, err)
	}
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve root symlinks: %w", err)
	}
	return eval, nil
}

// canonicalRoot returns the canonical path of an existing root without
// creating it.
func canonicalRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("allowed root %q does not exist", root)
	}
	return eval, nil
}

// resolveBaseDir resolves opts.BaseDir inside root.
func resolveBaseDir(root, baseDir string) (string, error) {
	if strings.TrimSpace(baseDir) == "" {
		return root, nil
	}
	// A relative baseDir is interpreted relative to the root, not the process
	// working directory, so the caller cannot escape it by omitting a drive.
	join := filepath.FromSlash(baseDir)
	if !filepath.IsAbs(join) || filepath.VolumeName(join) == "" {
		join = filepath.Join(root, join)
	}
	abs, err := filepath.Abs(join)
	if err != nil {
		return "", fmt.Errorf("resolve baseDir: %w", err)
	}
	// Evaluate symlinks before the containment check so Windows short (8.3)
	// paths and junctions compare against the canonical root.
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("baseDir %q does not exist", baseDir)
	}
	if err := containWithin(root, eval); err != nil {
		return "", fmt.Errorf("baseDir: %w", err)
	}
	return eval, nil
}

// resolveOutDir resolves opts.OutDir inside root. An empty OutDir creates a
// unique directory under root.
func resolveOutDir(root, outDir string) (string, error) {
	outDir = strings.TrimSpace(outDir)
	if outDir == "" {
		dir, err := os.MkdirTemp(root, "export-")
		if err != nil {
			return "", fmt.Errorf("create output directory: %w", err)
		}
		eval, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", fmt.Errorf("resolve output directory: %w", err)
		}
		if err := containWithin(root, eval); err != nil {
			return "", err
		}
		return eval, nil
	}
	if filepath.IsAbs(outDir) || filepath.VolumeName(outDir) != "" {
		abs, err := filepath.Abs(outDir)
		if err != nil {
			return "", fmt.Errorf("resolve outDir: %w", err)
		}
		if err := containWithin(root, abs); err != nil {
			return "", fmt.Errorf("outDir: %w", err)
		}
		if err := os.MkdirAll(abs, 0o700); err != nil {
			return "", fmt.Errorf("create output directory: %w", err)
		}
		eval, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", fmt.Errorf("resolve output directory: %w", err)
		}
		if err := containWithin(root, eval); err != nil {
			return "", err
		}
		return eval, nil
	}
	segments := strings.Split(strings.ReplaceAll(outDir, "\\", "/"), "/")
	if len(segments) == 0 || len(segments) > maxExportOutDirSegments {
		return "", fmt.Errorf("outDir must be 1-%d path segments", maxExportOutDirSegments)
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("outDir %q contains an empty or traversing segment", outDir)
		}
	}
	dir := filepath.Join(append([]string{root}, segments...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create output directory: %w", err)
	}
	eval, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve output directory: %w", err)
	}
	if err := containWithin(root, eval); err != nil {
		return "", err
	}
	return eval, nil
}

// resolveImageRef validates a report image reference against root and returns
// the canonical target path. It is used by lint to check that an image exists.
func resolveImageRef(root, ref string) (string, error) {
	if msg := unsafeImageRef(ref); msg != "" {
		return "", fmt.Errorf("%s", msg)
	}
	rootEval, err := canonicalRoot(root)
	if err != nil {
		return "", err
	}
	return resolveLocalImage(rootEval, rootEval, ref)
}

// resolveLocalImage resolves ref against baseDir, confines it to root, rejects
// symlink escapes and non-regular files, and returns the evaluated path.
func resolveLocalImage(baseDir, root, ref string) (string, error) {
	if msg := unsafeImageRef(ref); msg != "" {
		return "", fmt.Errorf("%s", msg)
	}
	target := filepath.FromSlash(ref)
	if !filepath.IsAbs(ref) {
		target = filepath.Join(baseDir, target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if err := containWithin(root, abs); err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("image not found: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		eval, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", fmt.Errorf("resolve image symlink: %w", err)
		}
		if err := containWithin(root, eval); err != nil {
			return "", fmt.Errorf("image %q resolves outside the allowed root", ref)
		}
		abs = eval
		info, err = os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("image not found: %w", err)
		}
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("image %q is not a regular file", ref)
	}
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve image path: %w", err)
	}
	if err := containWithin(root, eval); err != nil {
		return "", fmt.Errorf("image %q resolves outside the allowed root", ref)
	}
	return eval, nil
}

// containWithin reports an error when target is not root or below it.
func containWithin(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return fmt.Errorf("path %q is not comparable with root %q", target, root)
	}
	if rel == "." {
		return nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("path %q escapes the allowed root %q", target, root)
	}
	return nil
}

// uniqueZipName builds a collision-free "images/..." zip entry name for target.
func uniqueZipName(root, baseDir, target string, used map[string]bool) string {
	rel, err := filepath.Rel(baseDir, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		rel, err = filepath.Rel(root, target)
	}
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		rel = filepath.Base(target)
	}
	segments := strings.Split(filepath.ToSlash(rel), "/")
	for i, seg := range segments {
		segments[i] = sanitizeZipSegment(seg)
	}
	prefix := "images/"
	if len(segments) > 0 && segments[0] == "images" {
		prefix = ""
	}
	name := prefix + strings.Join(segments, "/")
	if !used[strings.ToLower(name)] {
		used[strings.ToLower(name)] = true
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d%s", stem, n, ext)
		if !used[strings.ToLower(candidate)] {
			used[strings.ToLower(candidate)] = true
			return candidate
		}
	}
}

// sanitizeZipSegment keeps a zip path segment to a safe charset.
func sanitizeZipSegment(seg string) string {
	var b strings.Builder
	for _, r := range seg {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return "image"
	}
	return out
}
