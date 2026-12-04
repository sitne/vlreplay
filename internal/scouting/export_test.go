package scouting

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExportBundleConfinesReadsAndWrites(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "img", "diag.png"), []byte{0x89, 'P', 'N', 'G'})
	md := "# Test\n\n![d](img/diag.png)\n"

	res, err := ExportBundleWithOptions(ExportOptions{Markdown: md, Root: root, OutDir: "out"})
	if err != nil {
		t.Fatalf("ExportBundleWithOptions: %v", err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.StandaloneMarkdown, canonicalRoot) || !strings.HasPrefix(res.NotionZip, canonicalRoot) {
		t.Fatalf("output escaped root %q: %+v", canonicalRoot, res)
	}
	raw, err := os.ReadFile(res.StandaloneMarkdown)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "data:image/png;base64,") {
		t.Fatalf("standalone markdown missing embedded image: %s", raw)
	}
	zipRaw, err := os.ReadFile(res.NotionZip)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRaw), int64(len(zipRaw)))
	if err != nil {
		t.Fatalf("notion zip: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "images/img/diag.png") {
		t.Fatalf("notion zip entries = %v, want images/img/diag.png", names)
	}
	if res.EmbeddedImages != 1 {
		t.Errorf("embedded images = %d, want 1", res.EmbeddedImages)
	}
}

func TestExportBundleRejectsArbitraryReads(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "notes.txt"), []byte("not an image"))
	writeTestFile(t, filepath.Join(root, "img", "ok.png"), []byte("png"))
	outSide := t.TempDir()
	writeTestFile(t, filepath.Join(outSide, "secret.png"), []byte("secret"))

	outDir := filepath.Join(root, "out")
	cases := []struct {
		name string
		md   string
	}{
		{"windows win.ini regression", `![secret](C:\Windows\win.ini)` + "\n"},
		{"absolute path", "![secret](" + filepath.ToSlash(filepath.Join(root, "img", "ok.png")) + ")\n"},
		{"traversal", "![secret](../../secret.png)\n"},
		{"non-image extension", "![x](notes.txt)\n"},
		{"missing image", "![x](img/missing.png)\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExportBundleWithOptions(ExportOptions{Markdown: tc.md, Root: root, OutDir: "out"})
			if err == nil {
				t.Fatalf("expected export to fail for %s", tc.name)
			}
			if _, statErr := os.Stat(filepath.Join(outDir, exportStandaloneName)); statErr == nil {
				t.Fatalf("export wrote output despite the bad image %s", tc.name)
			}
		})
	}

	// Overwriting works only inside the root; outside-root output is refused.
	if _, err := ExportBundleWithOptions(ExportOptions{
		Markdown: "![x](" + filepath.ToSlash(filepath.Join(outSide, "secret.png")) + ")\n",
		Root:     root, OutDir: "out",
	}); err == nil {
		t.Fatal("absolute image outside root must fail")
	}
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "no images\n", Root: root, OutDir: "../escape"}); err == nil {
		t.Fatal("outDir with '..' must fail")
	}
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "no images\n", Root: root, OutDir: outSide}); err == nil {
		t.Fatal("absolute outDir outside root must fail")
	}
}

func TestExportBundleSurfacesMissingImages(t *testing.T) {
	root := t.TempDir()
	_, err := ExportBundleWithOptions(ExportOptions{Markdown: "![x](missing.png)\n", Root: root, OutDir: "out"})
	if err == nil || !strings.Contains(err.Error(), "image") {
		t.Fatalf("missing image must be surfaced, got %v", err)
	}
}

func TestExportBundleCapsImageSize(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big.png")
	writeTestFile(t, big, []byte(strings.Repeat("a", 100)))
	if _, err := ExportBundleWithOptions(ExportOptions{
		Markdown: "![x](big.png)\n", Root: root, OutDir: "out",
		MaxImageBytes: 50,
	}); err == nil {
		t.Fatal("expected the per-image size cap to fail")
	}
	writeTestFile(t, filepath.Join(root, "a.png"), []byte(strings.Repeat("a", 60)))
	writeTestFile(t, filepath.Join(root, "b.png"), []byte(strings.Repeat("b", 60)))
	if _, err := ExportBundleWithOptions(ExportOptions{
		Markdown: "![a](a.png)\n\n![b](b.png)\n", Root: root, OutDir: "out",
		MaxTotalImageBytes: 100,
	}); err == nil {
		t.Fatal("expected the total image size cap to fail")
	}
}

func TestExportBundleRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "secret.png"), []byte("secret"))
	link := filepath.Join(root, "link.png")
	if err := os.Symlink(filepath.Join(outside, "secret.png"), link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "![s](link.png)\n", Root: root, OutDir: "out"}); err == nil {
		t.Fatal("symlink escaping the root must fail")
	}
}

func TestExportBundleDuplicateBasenamesStayDistinct(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a", "x.png"), []byte("a"))
	writeTestFile(t, filepath.Join(root, "b", "x.png"), []byte("b"))
	res, err := ExportBundleWithOptions(ExportOptions{
		Markdown: "![a](a/x.png)\n\n![b](b/x.png)\n", Root: root, OutDir: "out",
	})
	if err != nil {
		t.Fatalf("ExportBundleWithOptions: %v", err)
	}
	zipRaw, err := os.ReadFile(res.NotionZip)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRaw), int64(len(zipRaw)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["images/a/x.png"] || !names["images/b/x.png"] {
		t.Fatalf("zip entries = %v, want both images under distinct paths", names)
	}
	if res.EmbeddedImages != 2 {
		t.Errorf("embedded images = %d, want 2", res.EmbeddedImages)
	}
}

func TestExportBundleRefusesOverwriteUnlessAllowed(t *testing.T) {
	root := t.TempDir()
	outDir := filepath.Join(root, "out")
	writeTestFile(t, filepath.Join(outDir, exportStandaloneName), []byte("old"))
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "no images\n", Root: root, OutDir: "out"}); err == nil {
		t.Fatal("expected overwrite refusal")
	}
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "no images\n", Root: root, OutDir: "out", Overwrite: true}); err != nil {
		t.Fatalf("Overwrite: true must succeed: %v", err)
	}
	// The CLI-compatible wrapper keeps overwrite behavior for humans.
	if _, _, err := ExportBundle("no images\n", root, "out"); err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
}

func TestExportBundleLegacyCompat(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "diag.png"), []byte{0x89, 'P', 'N', 'G'})
	mdPath, zipPath, err := ExportBundle("# Test\n\n![d](diag.png)\n", root, "out")
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	if _, err := os.Stat(mdPath); err != nil {
		t.Fatalf("standalone missing: %v", err)
	}
	if _, err := os.Stat(zipPath); err != nil {
		t.Fatalf("notion zip missing: %v", err)
	}
}

func TestExportBundleRequiresRoot(t *testing.T) {
	if _, _, err := ExportBundle("x", "", "out"); err == nil {
		t.Fatal("empty base directory must be refused")
	}
	if _, err := ExportBundleWithOptions(ExportOptions{Markdown: "x"}); err == nil {
		t.Fatal("empty root must be refused")
	}
}
