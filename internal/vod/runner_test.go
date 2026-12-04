package vod

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizedChildEnvDropsBrokenPathAndSetsUTF8(t *testing.T) {
	goodDir := t.TempDir()
	badDir := filepath.Join(goodDir, "untrusted-mount")
	fileEntry := filepath.Join(goodDir, "not-a-dir")
	if err := os.WriteFile(fileEntry, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	pathVal := strings.Join([]string{goodDir, badDir, fileEntry, ""}, string(os.PathListSeparator))
	base := []string{
		"FOO=bar",
		"Path=" + pathVal,
		"PYTHONUTF8=0",
	}

	got := sanitizedChildEnvWithStat(base, func(p string) (os.FileInfo, error) {
		if p == badDir {
			return nil, errors.New("untrusted mount point")
		}
		return os.Stat(p)
	})

	vals := map[string]string{}
	for _, e := range got {
		k, v, _ := strings.Cut(e, "=")
		vals[k] = v
	}
	if vals["Path"] != goodDir {
		t.Fatalf("Path = %q, want %q", vals["Path"], goodDir)
	}
	if vals["PYTHONUTF8"] != "1" {
		t.Fatalf("PYTHONUTF8 = %q, want 1", vals["PYTHONUTF8"])
	}
	if vals["PYTHONIOENCODING"] != "utf-8" {
		t.Fatalf("PYTHONIOENCODING = %q, want utf-8", vals["PYTHONIOENCODING"])
	}
	if vals["FOO"] != "bar" {
		t.Fatalf("FOO = %q, want bar", vals["FOO"])
	}
}
