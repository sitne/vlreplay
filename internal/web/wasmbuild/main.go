// Command wasmbuild rebuilds the embedded Go WASM viewer and refreshes the
// wasm_exec.js that goes with the installed Go toolchain.
//
// It is invoked by `go generate ./internal/web` from that package directory, so
// relative paths below are relative to internal/web. Keeping the build in Go
// (rather than a shell one-liner) makes generation work on Windows as well as
// Linux and macOS.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func main() {
	// internal/web -> repository root.
	root, err := filepath.Abs("../..")
	if err != nil {
		fatal(err)
	}
	out, err := filepath.Abs("static/vlreplay.wasm")
	if err != nil {
		fatal(err)
	}
	// -buildid= empties the linker build ID. Its action-id prefix is derived
	// from the host toolchain's own binaries, so a Windows build and a Linux
	// build of the same source would otherwise differ even when the code is
	// identical. With it empty the blob is reproducible across hosts, which is
	// what CI's freshness check (`go generate ./internal/web` followed by
	// `git diff --exit-code`) compares. The embedded catalog JSON is kept LF by
	// .gitattributes for the same reason: on Windows a CRLF worktree would
	// otherwise embed different bytes than a Linux checkout.
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", out, "./cmd/wasm")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fatal(fmt.Errorf("build wasm: %w", err))
	}

	// wasm_exec.js is versioned with the Go toolchain; copy the matching file
	// instead of relying on a stale checked-in copy.
	src := filepath.Join(runtime.GOROOT(), "lib", "wasm", "wasm_exec.js")
	if _, err := os.Stat(src); err != nil {
		// Older Go releases used misc/wasm/wasm_exec.js.
		src = filepath.Join(runtime.GOROOT(), "misc", "wasm", "wasm_exec.js")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		fatal(fmt.Errorf("read wasm_exec.js: %w", err))
	}
	if err := os.WriteFile(filepath.Join("static", "wasm_exec.js"), data, 0o644); err != nil {
		fatal(fmt.Errorf("write wasm_exec.js: %w", err))
	}
	fmt.Printf("wasmbuild: %s and static/wasm_exec.js updated\n", out)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "wasmbuild:", err)
	os.Exit(1)
}
