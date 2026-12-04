package nativeui

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// fileIOState tracks foreground-visible file access (such as reading a large
// .vrf or JSON file from a NAS / SMB network share) so the UI never appears
// frozen during network handshake or byte streaming.
type fileIOState struct {
	active     bool
	filename   string
	stage      string // "accessing", "reading", "importing"
	readBytes  int64
	totalBytes int64 // -1 if unknown
	index      int   // 1-based index in a multi-file batch
	totalFiles int
}

const fileIOReadChunkBytes = 256 * 1024

// readFileWithProgress opens and streams path in chunks, emitting stage and
// byte progress callbacks so network/NAS latency is immediately visible in UI.
func readFileWithProgress(path string, maxBytes int64, limitMsg string, onProgress func(stage string, readBytes, totalBytes int64)) ([]byte, error) {
	emit := func(stage string, readBytes, totalBytes int64) {
		if onProgress != nil {
			onProgress(stage, readBytes, totalBytes)
		}
	}
	name := filepath.Base(path)
	emit("accessing", 0, -1)

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	defer f.Close()

	total := int64(-1)
	if info, statErr := f.Stat(); statErr == nil {
		total = info.Size()
		if maxBytes > 0 && total > maxBytes {
			return nil, fmt.Errorf("%s: %s", name, limitMsg)
		}
	}

	emit("reading", 0, total)
	var buf bytes.Buffer
	if total > 0 && (maxBytes <= 0 || total <= maxBytes) {
		buf.Grow(int(total))
	}
	chunk := make([]byte, fileIOReadChunkBytes)
	var readTotal int64
	lastEmit := time.Now()
	for {
		n, rerr := f.Read(chunk)
		if n > 0 {
			readTotal += int64(n)
			if maxBytes > 0 && readTotal > maxBytes {
				return nil, fmt.Errorf("%s: %s", name, limitMsg)
			}
			_, _ = buf.Write(chunk[:n])
			now := time.Now()
			if now.Sub(lastEmit) >= 80*time.Millisecond || (total > 0 && readTotal >= total) {
				lastEmit = now
				emit("reading", readTotal, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("%s: %v", name, rerr)
		}
	}
	emit("reading", readTotal, total)
	return buf.Bytes(), nil
}

// setFileIOProgress safely updates the visible file-access progress banner from
// a background goroutine.
func (a *App) setFileIOProgress(filename, stage string, readBytes, totalBytes int64, index, totalFiles int) {
	a.deferToUI(func() {
		a.fileIO = fileIOState{
			active:     true,
			filename:   filename,
			stage:      stage,
			readBytes:  readBytes,
			totalBytes: totalBytes,
			index:      index,
			totalFiles: totalFiles,
		}
	})
}

func fileIOStatusText(st fileIOState) string {
	prefix := ""
	if st.totalFiles > 1 && st.index > 0 {
		prefix = fmt.Sprintf("[%d/%d] ", st.index, st.totalFiles)
	}
	name := strings.TrimSpace(st.filename)
	if name == "" {
		name = "ファイル"
	}
	switch st.stage {
	case "accessing":
		return fmt.Sprintf("%sファイルにアクセス中… (%s)", prefix, name)
	case "reading":
		if st.totalBytes > 0 {
			pct := float64(st.readBytes) * 100 / float64(st.totalBytes)
			if pct > 100 {
				pct = 100
			}
			return fmt.Sprintf("%sファイルを読み込み中 (%s) — %.1f / %.1f MB (%.0f%%)",
				prefix, name, float64(st.readBytes)/(1024*1024), float64(st.totalBytes)/(1024*1024), pct)
		}
		if st.readBytes > 0 {
			return fmt.Sprintf("%sファイルを読み込み中 (%s) — %.1f MB",
				prefix, name, float64(st.readBytes)/(1024*1024))
		}
		return fmt.Sprintf("%sファイルを読み込み中… (%s)", prefix, name)
	case "importing":
		return fmt.Sprintf("%s取り込みを登録中… (%s)", prefix, name)
	default:
		return fmt.Sprintf("%s処理中… (%s)", prefix, name)
	}
}

// fileIOBanner renders a live file-access / NAS transfer progress banner while
// files are being opened, streamed over the network, or queued for import.
func (a *App) fileIOBanner(c *ui.Context) {
	if !a.fileIO.active {
		return
	}
	t := a.theme
	st := a.fileIO
	msg := fileIOStatusText(st)
	frac := float32(-1)
	if st.stage == "reading" && st.totalBytes > 0 {
		f := float64(st.readBytes) / float64(st.totalBytes)
		if f < 0 {
			f = 0
		}
		if f > 1 {
			f = 1
		}
		frac = float32(f)
	} else if st.stage == "importing" {
		frac = 1
	}
	ui.Column(c).FillWidth().Padding(spaceS, spaceM).Gap(spaceXS).
		Background(t.Surface).Border(1, t.Accent.Alpha(0.5)).Radius(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).Label(msg)
			ui.Text(c, msg).FontSize(fontSizeSmall).Bold().TextColor(t.Text).Grow(1)
		})
		ui.Box(c).FillWidth().Height(6).Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, t.Border, 3)
			if frac >= 0 {
				w := r.W * frac
				if w > 0 {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, t.Accent, 3)
				}
				return
			}
			pt.AnimationFrame()
			phase := math.Mod(float64(pt.Now().UnixMilli())/1200.0, 1.0)
			barW := r.W * 0.28
			x := r.X + float32(phase)*(r.W+barW) - barW
			pt.Clip(r, 3, func() {
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: barW, H: r.H}, t.Accent, 3)
			})
		})
	})
}
