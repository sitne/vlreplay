package vod

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/procutil"
)

// maxLineBytes caps one scanned output line. yt-dlp and ffmpeg emit short,
// line-oriented progress; a pathological line only costs progress reports.
const maxLineBytes = 1 << 20

// runner executes one external program. It exists so the pipeline tests can
// assert the exact command lines and simulate failures without yt-dlp, ffmpeg
// or network access, none of which CI has.
type runner interface {
	Run(ctx context.Context, exe string, args []string, stdout, stderr io.Writer) error
}

// execRunner runs real child processes. The app is a GUI program, so the
// console window is hidden; CommandContext kills the child when ctx is
// cancelled or its deadline passes, which is what stops a stalled yt-dlp or
// ffmpeg instead of leaving it running for the lifetime of the app.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, exe string, args []string, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, exe, args...)
	procutil.HideWindow(cmd)
	cmd.Env = sanitizedChildEnv(os.Environ())
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// yt-dlp runs its own ffmpeg for the merge/cut; that grandchild can hold
	// our stdout pipe open after the child is gone, and without a wait delay
	// Wait would block on the pipe forever.
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	err := cmd.Wait()
	if ctxErr := ctx.Err(); ctxErr != nil {
		// exec killed the process; report why, not the platform's kill error.
		return ctxErr
	}
	return err
}

// tailBuffer keeps the last max bytes written to it. Only the tail of a child's
// output is useful in an error message.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newTailBuffer(max int) *tailBuffer { return &tailBuffer{max: max} }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

// scanLines feeds every line of r to fn until EOF, then drains r so a child
// that writes past a scanner failure can still exit.
func scanLines(r io.Reader, fn func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	sc.Split(splitCRorLF)
	for sc.Scan() {
		fn(sc.Text())
	}
	_, _ = io.Copy(io.Discard, r)
}

func splitCRorLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i, b := range data {
		if b == '\n' {
			return i + 1, data[:i], nil
		}
		if b == '\r' {
			if i+1 < len(data) && data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			return i + 1, data[:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func sanitizedChildEnv(base []string) []string {
	return sanitizedChildEnvWithStat(base, os.Stat)
}

func sanitizedChildEnvWithStat(base []string, statFn func(string) (os.FileInfo, error)) []string {
	out := make([]string, 0, len(base)+2)
	hasUTF8 := false
	hasIOEnc := false
	for _, entry := range base {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		switch {
		case strings.EqualFold(key, "PATH"):
			out = append(out, key+"="+sanitizePathList(val, statFn))
		case strings.EqualFold(key, "PYTHONUTF8"):
			out = append(out, "PYTHONUTF8=1")
			hasUTF8 = true
		case strings.EqualFold(key, "PYTHONIOENCODING"):
			out = append(out, "PYTHONIOENCODING=utf-8")
			hasIOEnc = true
		default:
			out = append(out, entry)
		}
	}
	if !hasUTF8 {
		out = append(out, "PYTHONUTF8=1")
	}
	if !hasIOEnc {
		out = append(out, "PYTHONIOENCODING=utf-8")
	}
	return out
}

func sanitizePathList(raw string, statFn func(string) (os.FileInfo, error)) string {
	parts := filepath.SplitList(raw)
	kept := make([]string, 0, len(parts))
	for _, dir := range parts {
		d := strings.TrimSpace(dir)
		if d == "" {
			continue
		}
		info, err := statFn(d)
		if err != nil || !info.IsDir() {
			continue
		}
		kept = append(kept, d)
	}
	return strings.Join(kept, string(os.PathListSeparator))
}
