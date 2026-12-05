// Package videoexport encodes browser-rendered JPEG frames into an H.264 MP4 by
// piping them into ffmpeg (image2pipe / mjpeg demuxer), mirroring the reference
// Python backend (`backend/video_export.py`).
//
// The flow is a single-session state machine: Start spawns ffmpeg, WriteFrames
// streams raw concatenated JPEG bytes to its stdin, and Finish closes stdin,
// waits for the encoder, and atomically publishes `<id>.mp4`. Only one export
// may run at a time; a second Start is rejected with 409.
package videoexport

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sitne/vlreplay/internal/procutil"
)

// Wire limits and validation values, matching the reference implementation.
const (
	// MaxBatchBytes caps one frames batch body (16 MB).
	MaxBatchBytes = 16 * 1024 * 1024
	// MaxDurationFrames caps the total frames of one export (40 minutes at 30 fps).
	MaxDurationFrames = 30 * 60 * 40
	// MaxBatchFrames caps one frames batch (the HTTP X-Frame-Count range).
	MaxBatchFrames = 600
	// SessionIdleTTL is how long an untouched session survives before the reaper kills it.
	SessionIdleTTL = 180 * time.Second
	// FinishedTTL is how long a finished MP4 stays on disk.
	FinishedTTL = 6 * time.Hour
	// finishTimeout bounds the ffmpeg wait in Finish.
	finishTimeout = 180 * time.Second
	// maxNameRunes is the filename stem cap (86) before ".mp4".
	maxNameRunes = 86
)

// Allowed export sizes (width x height).
var allowedSizes = [][2]int{
	{1080, 1080},
	{1280, 720},
	{1920, 1080},
}

// Allowed frame rates.
var allowedFPS = []int{24, 30}

// qualityPresets maps a public preset name to its x264 CRF value.
var qualityPresets = map[string]int{
	"discord":  24,
	"balanced": 21,
	"high":     18,
}

// QualityNames lists the quality presets in the reference order.
var qualityNames = []string{"discord", "balanced", "high"}

var exportIDRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

var (
	mp4SuffixRe  = regexp.MustCompile(`(?i)\.mp4$`)
	unsafeNameRe = regexp.MustCompile(`[\x00-\x1f\x7f<>:"/\\|?*]`)
)

// Error is a classified export failure. Status is an HTTP status code so the
// web layer can map it straight onto a response, and Message is the client
// facing text.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func statusError(status int, format string, args ...any) *Error {
	return &Error{Status: status, Message: fmt.Sprintf(format, args...)}
}

// StatusOf returns the HTTP status carried by err, or 500 when err is not a
// classified *Error.
func StatusOf(err error) int {
	var ee *Error
	if errors.As(err, &ee) && ee.Status != 0 {
		return ee.Status
	}
	return 500
}

// Size is one selectable output resolution.
type Size struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Capabilities describes what this machine can encode.
type Capabilities struct {
	Available     bool     `json:"available"`
	FFmpegPath    string   `json:"ffmpegPath,omitempty"`
	Sizes         []Size   `json:"sizes"`
	FPS           []int    `json:"fps"`
	Qualities     []string `json:"qualities"`
	MaxBatchBytes int      `json:"maxBatchBytes"`
}

// StartResult is returned by Start.
type StartResult struct {
	ExportID     string `json:"exportId"`
	DownloadName string `json:"downloadName"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	FPS          int    `json:"fps"`
}

// FrameResult is returned by WriteFrames.
type FrameResult struct {
	ExportID      string `json:"exportId"`
	FramesWritten int    `json:"framesWritten"`
}

// FinishResult is returned by Finish.
type FinishResult struct {
	ExportID     string `json:"exportId"`
	DownloadName string `json:"downloadName"`
	SizeBytes    int64  `json:"sizeBytes"`
	Frames       int    `json:"frames"`
	DownloadURL  string `json:"downloadUrl"`
}

// session is one live ffmpeg pipe. mu serializes frame writes, finish, and kill;
// lastActivity is atomic so the reaper can read it without that lock.
type session struct {
	id           string
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stderrFile   *os.File
	stdinClosed  bool
	stderrClosed bool
	partPath     string
	finalPath    string
	stderrPath   string
	downloadName string
	width        int
	height       int
	fps          int
	frames       int
	lastActivity atomic.Int64 // UnixNano

	// wmu serialises the frame stream. A write blocks until ffmpeg reads it, so
	// it must not be the same lock as mu: Cancel, the idle reaper and Shutdown
	// take mu to stop the session, and holding it across the write wedged the
	// whole export API when the encoder stalled.
	wmu sync.Mutex

	mu      sync.Mutex
	done    chan struct{}
	exitErr error

	// finishing marks a session whose Finish is already waiting for the
	// encoder. A second Finish on the same id must not race it: both used to
	// close stdin and stat the part file, and the loser then read a nil error
	// as a failure.
	finishing bool
}

// Manager owns the export directory and the (at most one) live ffmpeg session.
// Its zero value is not usable; call NewManager.
type Manager struct {
	dir      string
	toolsDir string

	mu            sync.Mutex
	sessions      map[string]*session
	finishedNames map[string]string
}

// NewManager creates a manager writing exports under exportsDir, creating the
// directory when needed. Call CleanupStale once at startup.
func NewManager(exportsDir string) *Manager {
	return &Manager{
		dir:           exportsDir,
		sessions:      map[string]*session{},
		finishedNames: map[string]string{},
	}
}

// Dir returns the directory finished MP4 files are written to.
func (m *Manager) Dir() string { return m.dir }

// FindFFmpeg locates ffmpeg on PATH, or returns "" when it is not installed.
// It is exported so every pipeline that shells out to ffmpeg (the VOD frame
// extractor, for one) resolves the same binary this manager encodes with.
func FindFFmpeg() string {
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

func FindFFmpegIn(dirs ...string) string {
	if p := FindFFmpeg(); p != "" {
		return p
	}
	bin := "ffmpeg"
	if runtime.GOOS == "windows" {
		bin = "ffmpeg.exe"
	}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, bin)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func (m *Manager) SetToolsDir(dir string) {
	m.mu.Lock()
	m.toolsDir = strings.TrimSpace(dir)
	m.mu.Unlock()
}

func (m *Manager) findFFmpeg() string {
	m.mu.Lock()
	toolsDir := m.toolsDir
	m.mu.Unlock()
	var dirs []string
	if toolsDir != "" {
		dirs = append(dirs, toolsDir)
	}
	if strings.TrimSpace(m.dir) != "" {
		dirs = append(dirs, filepath.Join(filepath.Dir(m.dir), "tools"))
	}
	return FindFFmpegIn(dirs...)
}

// Capabilities reports whether ffmpeg is available plus the accepted sizes,
// frame rates, quality presets, and batch limit.
func (m *Manager) Capabilities() Capabilities {
	path := m.findFFmpeg()
	sizes := make([]Size, 0, len(allowedSizes))
	for _, s := range allowedSizes {
		sizes = append(sizes, Size{Width: s[0], Height: s[1]})
	}
	return Capabilities{
		Available:     path != "",
		FFmpegPath:    path,
		Sizes:         sizes,
		FPS:           append([]int(nil), allowedFPS...),
		Qualities:     append([]string(nil), qualityNames...),
		MaxBatchBytes: MaxBatchBytes,
	}
}

// sanitizeName mirrors the reference `_sanitize_name`: strip a trailing .mp4,
// replace control and Windows-unsafe characters with "_", trim " ._", cap the
// stem at 86 characters, and fall back to "replay".
func sanitizeName(hint string) string {
	base := strings.TrimSpace(hint)
	base = mp4SuffixRe.ReplaceAllString(base, "")
	base = unsafeNameRe.ReplaceAllString(base, "_")
	base = strings.Trim(base, " ._")
	if utf8.RuneCountInString(base) > maxNameRunes {
		runes := []rune(base)
		base = string(runes[:maxNameRunes])
	}
	if base == "" {
		base = "replay"
	}
	return base + ".mp4"
}

// newExportID returns 16 lowercase hex characters, like the reference uuid4().hex[:16].
func newExportID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func (m *Manager) partPath(id string) string   { return filepath.Join(m.dir, id+".part.mp4") }
func (m *Manager) finalPath(id string) string  { return filepath.Join(m.dir, id+".mp4") }
func (m *Manager) stderrPath(id string) string { return filepath.Join(m.dir, id+".stderr.log") }

// validateID rejects anything that is not one of our generated 16-hex ids.
func validateID(id string) error {
	if !exportIDRe.MatchString(id) {
		return statusError(400, "invalid export id")
	}
	return nil
}

// look returns the live session for id (400 bad id, 404 unknown).
func (m *Manager) look(id string) (*session, error) {
	if err := validateID(id); err != nil {
		return nil, err
	}
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return nil, statusError(404, "export session not found")
	}
	return s, nil
}

// remove drops id from the live session map (safe when already absent).
func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

// Start validates the request, spawns ffmpeg, and returns the new export id.
// A second concurrent session is rejected with 409.
func (m *Manager) Start(width, height, fps int, quality, filenameHint string) (*StartResult, error) {
	validSize := false
	for _, s := range allowedSizes {
		if s[0] == width && s[1] == height {
			validSize = true
			break
		}
	}
	if !validSize {
		return nil, statusError(400, "unsupported resolution")
	}
	validFPS := false
	for _, f := range allowedFPS {
		if f == fps {
			validFPS = true
			break
		}
	}
	if !validFPS {
		return nil, statusError(400, "unsupported fps")
	}
	crf, ok := qualityPresets[quality]
	if !ok {
		return nil, statusError(400, "unsupported quality preset")
	}
	ffmpegBin := m.findFFmpeg()
	if ffmpegBin == "" {
		return nil, statusError(503, "ffmpeg was not found on PATH")
	}

	m.reapIdle()
	m.mu.Lock()
	if len(m.sessions) > 0 {
		m.mu.Unlock()
		return nil, statusError(409, "another export is already in progress")
	}
	id, err := newExportID()
	if err != nil {
		m.mu.Unlock()
		return nil, statusError(500, "failed to allocate export id: %v", err)
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		m.mu.Unlock()
		return nil, statusError(500, "failed to create export directory: %v", err)
	}
	stderrPath := filepath.Join(m.dir, id+".stderr.log")
	stderrFile, err := os.OpenFile(stderrPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		m.mu.Unlock()
		return nil, statusError(500, "failed to open ffmpeg log: %v", err)
	}

	part := filepath.Join(m.dir, id+".part.mp4")
	args := []string{
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"-framerate", fmt.Sprintf("%d", fps),
		"-i", "pipe:0",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=lanczos:in_range=full:out_range=tv,format=yuv420p", width, height),
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", fmt.Sprintf("%d", crf),
		"-pix_fmt", "yuv420p",
		"-color_range", "tv",
		"-movflags", "+faststart",
		"-f", "mp4",
		part,
	}
	cmd := exec.Command(ffmpegBin, args...)
	procutil.HideWindow(cmd)
	cmd.Stderr = stderrFile
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = stderrFile.Close()
		_ = os.Remove(stderrPath)
		m.mu.Unlock()
		return nil, statusError(500, "failed to open ffmpeg stdin: %v", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stderrFile.Close()
		_ = os.Remove(stderrPath)
		m.mu.Unlock()
		return nil, statusError(500, "failed to start ffmpeg: %v", err)
	}

	s := &session{
		id:           id,
		cmd:          cmd,
		stdin:        stdin,
		stderrFile:   stderrFile,
		partPath:     part,
		finalPath:    filepath.Join(m.dir, id+".mp4"),
		stderrPath:   stderrPath,
		downloadName: sanitizeName(filenameHint),
		width:        width,
		height:       height,
		fps:          fps,
		done:         make(chan struct{}),
	}
	s.touch()
	m.sessions[id] = s
	m.mu.Unlock()

	go func() {
		s.exitErr = cmd.Wait()
		close(s.done)
	}()

	return &StartResult{
		ExportID:     id,
		DownloadName: s.downloadName,
		Width:        width,
		Height:       height,
		FPS:          fps,
	}, nil
}

func (s *session) touch() { s.lastActivity.Store(time.Now().UnixNano()) }

func (s *session) idleFor(now time.Time) time.Duration {
	last := s.lastActivity.Load()
	if last == 0 {
		return 0
	}
	return now.Sub(time.Unix(0, last))
}

// exited reports whether ffmpeg has already terminated.
func (s *session) exited() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// closeStdin closes the ffmpeg stdin pipe once.
func (s *session) closeStdin() {
	if s.stdinClosed {
		return
	}
	s.stdinClosed = true
	_ = s.stdin.Close()
}

// closeStderr closes our handle on the ffmpeg log file once.
func (s *session) closeStderr() {
	if s.stderrClosed {
		return
	}
	s.stderrClosed = true
	_ = s.stderrFile.Close()
}

// stderrTail returns the last 600 characters of the ffmpeg log, if any.
func (s *session) stderrTail() string {
	raw, err := os.ReadFile(s.stderrPath)
	if err != nil || len(raw) == 0 {
		return ""
	}
	return tailRunes(string(raw), 600)
}

func tailRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}

// stop terminates ffmpeg and removes the in-progress artifacts. The caller must
// hold s.mu.
func (s *session) stop() {
	s.closeStdin()
	if !s.exited() {
		select {
		case <-s.done:
		case <-time.After(time.Second):
			if s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
			select {
			case <-s.done:
			case <-time.After(3 * time.Second):
			}
		}
	}
	s.closeStderr()
	_ = os.Remove(s.partPath)
	_ = os.Remove(s.stderrPath)
}

// reapIdleLocked kills sessions idle for longer than SessionIdleTTL. The caller
// must hold m.mu; the sessions are removed from the map here and killed after
// m.mu is released by the caller, because killing takes the per-session lock.
func (m *Manager) reapIdleLocked(now time.Time) []*session {
	var victims []*session
	for id, s := range m.sessions {
		if s.idleFor(now) > SessionIdleTTL {
			delete(m.sessions, id)
			victims = append(victims, s)
		}
	}
	return victims
}

// reapIdle runs the idle reaper and kills what it collected without holding the
// manager lock (killing takes the per-session lock).
func (m *Manager) reapIdle() {
	m.mu.Lock()
	victims := m.reapIdleLocked(time.Now())
	m.mu.Unlock()
	for _, s := range victims {
		s.mu.Lock()
		s.stop()
		s.mu.Unlock()
	}
}

// WriteFrames appends raw concatenated JPEG bytes for frameCount frames.
func (m *Manager) WriteFrames(id string, payload []byte, frameCount int) (*FrameResult, error) {
	m.reapIdle()
	s, err := m.look(id)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, statusError(400, "empty frame payload")
	}
	if len(payload) > MaxBatchBytes {
		return nil, statusError(413, "frame batch is too large")
	}
	if frameCount < 1 || frameCount > MaxBatchFrames {
		return nil, statusError(400, "frame count must be between 1 and %d", MaxBatchFrames)
	}

	// The stream write blocks until ffmpeg consumes the batch, so it holds only
	// the write lock: s.mu stays free for Cancel, the reaper and Shutdown, which
	// is how they unblock a stalled encoder (closing stdin fails the write).
	s.wmu.Lock()
	defer s.wmu.Unlock()

	s.mu.Lock()
	if s.frames+frameCount > MaxDurationFrames {
		s.mu.Unlock()
		return nil, statusError(413, "video is too long")
	}
	if s.exited() {
		s.mu.Unlock()
		return nil, statusError(500, "ffmpeg stopped: %s", s.stderrTail())
	}
	written := s.frames
	s.mu.Unlock()

	// stdout.StdinPipe is unbuffered, so one Write both sends and flushes the batch.
	if _, err := s.stdin.Write(payload); err != nil {
		return nil, statusError(500, "failed to write frames to ffmpeg: %s", orErr(s.stderrTail(), err))
	}

	s.mu.Lock()
	s.frames = written + frameCount
	s.touch()
	frames := s.frames
	s.mu.Unlock()
	return &FrameResult{ExportID: id, FramesWritten: frames}, nil
}

// orErr returns tail when the stderr tail is non-empty, else the error text.
func orErr(tail string, err error) string {
	if tail != "" {
		return tail
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// Finish closes ffmpeg's stdin, waits for the encoder, and publishes the MP4.
func (m *Manager) Finish(id string) (*FinishResult, error) {
	if err := validateID(id); err != nil {
		return nil, err
	}
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return nil, statusError(404, "export session not found")
	}
	// Keep the reaper from collecting a session that is being finished.
	s.touch()

	s.mu.Lock()
	if s.finishing {
		// Two Finishes on one id used to run side by side: the loser found the
		// part file already renamed, read a nil wait error, and reported it as
		// a failure (which dereferenced that nil). One publisher per session.
		s.mu.Unlock()
		return nil, statusError(409, "export is already being finished")
	}
	s.finishing = true
	s.closeStdin()
	dynTimeout := finishTimeout
	if est := time.Duration(s.frames/100)*time.Second + 60*time.Second; est > dynTimeout {
		dynTimeout = est
	}
	s.mu.Unlock()

	var waitErr error
	timedOut := false
	select {
	case <-s.done:
		waitErr = s.exitErr
	case <-time.After(dynTimeout):
		timedOut = true
		waitErr = errors.New("timed out waiting for ffmpeg")
	}

	s.mu.Lock()
	tail := s.stderrTail()
	s.closeStderr()

	var size int64
	if info, err := os.Stat(s.partPath); err == nil && !info.IsDir() {
		size = info.Size()
	}

	if timedOut || waitErr != nil || size == 0 {
		s.stop()
		s.mu.Unlock()
		m.remove(id)
		return nil, statusError(500, "encoding failed: %s", orErr(tail, waitErr))
	}

	if err := os.Rename(s.partPath, s.finalPath); err != nil {
		s.mu.Unlock()
		m.remove(id)
		return nil, statusError(500, "failed to publish export: %v", err)
	}
	_ = os.Remove(s.stderrPath)
	frames := s.frames
	s.mu.Unlock()

	m.remove(id)
	m.mu.Lock()
	m.finishedNames[id] = s.downloadName
	m.mu.Unlock()

	return &FinishResult{
		ExportID:     id,
		DownloadName: s.downloadName,
		SizeBytes:    size,
		Frames:       frames,
		DownloadURL:  "/api/export/video/" + id + "/download",
	}, nil
}

// Cancel aborts an in-progress export and removes its partial files. Unknown
// ids are a no-op (the reference returns 200 for them too).
func (m *Manager) Cancel(id string) error {
	if err := validateID(id); err != nil {
		return err
	}
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.stop()
	s.mu.Unlock()
	return nil
}

// DownloadPath resolves a finished MP4 for serving. It rejects ids that are not
// ours and paths that escape the export directory.
func (m *Manager) DownloadPath(id string) (path string, name string, err error) {
	if err := validateID(id); err != nil {
		return "", "", err
	}
	absDir, err := filepath.Abs(m.dir)
	if err != nil {
		return "", "", statusError(500, "failed to resolve export directory: %v", err)
	}
	absPath, err := filepath.Abs(filepath.Join(absDir, id+".mp4"))
	if err != nil {
		return "", "", statusError(500, "failed to resolve export path: %v", err)
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", statusError(400, "invalid export id")
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return "", "", statusError(404, "export file not found")
	}
	m.mu.Lock()
	name = m.finishedNames[id]
	m.mu.Unlock()
	if name == "" {
		name = "replay-" + id + ".mp4"
	}
	return absPath, name, nil
}

// Shutdown kills every live session and removes its partial files.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	clear(m.sessions)
	m.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		s.stop()
		s.mu.Unlock()
	}
}

// CleanupStale removes leftovers from a previous run: every `*.part.mp4` and
// `*.stderr.log`, plus finished `*.mp4` files older than FinishedTTL.
func (m *Manager) CleanupStale() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return
	}
	now := time.Now()
	live := make(map[string]bool, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		full := filepath.Join(m.dir, name)
		switch {
		case strings.HasSuffix(name, ".part.mp4") || strings.HasSuffix(name, ".stderr.log"):
			_ = os.Remove(full)
		case strings.HasSuffix(name, ".mp4"):
			info, err := ent.Info()
			if err != nil {
				continue
			}
			if now.Sub(info.ModTime()) > FinishedTTL {
				_ = os.Remove(full)
				continue
			}
			live[strings.TrimSuffix(name, ".mp4")] = true
		}
	}
	m.mu.Lock()
	for id := range m.finishedNames {
		if !live[id] {
			delete(m.finishedNames, id)
		}
	}
	m.mu.Unlock()
}
