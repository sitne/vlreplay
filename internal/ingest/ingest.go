package ingest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/procutil"
	"github.com/sitne/vlreplay/internal/vrf"
)

const MaxVRFUploadBytes = 256 * 1024 * 1024 // 256 MB

var (
	vlrMatchPathRe = regexp.MustCompile(`^/\d+(/.*)?$`)
	nonSafeStemRe  = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	progressLineRe = regexp.MustCompile(`\[\s*[a-zA-Z0-9_-]+\s+(\d{1,3})%\]\s*(.*)$`)
	bundleReadyRe  = regexp.MustCompile(`Bundle ready:\s*(.+)$`)
	errInvalidVLR  = errors.New("invalid VLR.gg match URL")
)

// validateVLRURL checks that raw is a VLR.gg match page URL (host exactly vlr.gg or
// www.vlr.gg, numeric match ID path) and returns the normalized absolute URL to forward
// to v2t. Scheme-less input such as "vlr.gg/12345" gets an https:// prefix for paste UX.
func validateVLRURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errInvalidVLR
	}
	normalized := trimmed
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errInvalidVLR
	}
	if u.Scheme == "" {
		normalized = "https://" + trimmed
		u, err = url.Parse(normalized)
		if err != nil {
			return "", errInvalidVLR
		}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "http", "https":
	default:
		return "", errInvalidVLR
	}
	if u.User != nil {
		return "", errInvalidVLR
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "vlr.gg" && host != "www.vlr.gg" {
		return "", errInvalidVLR
	}
	if !vlrMatchPathRe.MatchString(u.Path) {
		return "", errInvalidVLR
	}
	return u.String(), nil
}

// VLRPlayerInfo describes a player entry extracted from a VLR.gg match page.
type VLRPlayerInfo struct {
	Name  string `json:"name"`
	Team  string `json:"team"`
	Agent string `json:"agent"`
}

// VLRMapInfo describes one map from a VLR.gg match page.
type VLRMapInfo struct {
	MapIndex  int             `json:"map_index"`
	MapSlug   string          `json:"map_slug"`
	MapName   string          `json:"map_name"`
	ScoreA    int             `json:"score_a"`
	ScoreB    int             `json:"score_b"`
	VodURLs   []string        `json:"vod_urls"`
	Supported bool            `json:"supported"`
	Players   []VLRPlayerInfo `json:"players"`
}

// VLRInspectResult is the match inspection payload the web API returns. Its
// shape matches v2t's POST /api/vlr/inspect output, which this app used to
// proxy, so existing clients keep working.
type VLRInspectResult struct {
	MatchID   string       `json:"match_id"`
	URL       string       `json:"url"`
	Event     string       `json:"event"`
	Series    string       `json:"series"`
	TeamA     string       `json:"team_a"`
	TeamB     string       `json:"team_b"`
	ScoreA    *int         `json:"score_a"`
	ScoreB    *int         `json:"score_b"`
	AllVodURL []string     `json:"all_vod_urls"`
	Maps      []VLRMapInfo `json:"maps"`
}

// LocalVRFItem describes a discovered local .vrf replay file without exposing host filesystem paths.
type LocalVRFItem struct {
	VRFKey     string `json:"vrfKey"`
	ReplayID   string `json:"replayId"`
	Filename   string `json:"filename"`
	Source     string `json:"source"` // "demos" | "vlrr" | "upload"
	SizeBytes  int64  `json:"sizeBytes"`
	ModifiedMs int64  `json:"modifiedMs"`
	Cached     bool   `json:"cached"`
}

// IngestJob represents an active or finished VOD extraction, local VOD
// analysis or VRF parsing job.
type IngestJob struct {
	JobID      string   `json:"jobId"`
	Kind       string   `json:"kind"`   // "vrf" | "vod"
	Status     string   `json:"status"` // "queued" | "running" | "completed" | "failed"
	Progress   float64  `json:"progress"`
	Message    string   `json:"message"`
	Error      string   `json:"error,omitempty"`
	ReplayID   string   `json:"replayId,omitempty"`
	Title      string   `json:"title,omitempty"`
	Rounds     int      `json:"rounds,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
	UpdatedAt  string   `json:"updatedAt"`
	createdSeq int64
}

type vrfParseFunc func(vrfPath string, onProgress func(progress float64, msg string)) (replayID string, err error)

// Manager coordinates VLR.gg inspection, local VOD analysis, and .vrf parsing.
type Manager struct {
	paths      config.Paths
	vlrClient  *http.Client
	vlrBaseURL string
	vrfRunner  vrfParseFunc

	mu         sync.Mutex
	vrfSem     chan struct{} // bounds concurrent .vrf parses (2..4 workers)
	inflight   map[string]*vrfFlight
	jobs       map[string]*IngestJob
	vrfPathMap map[string]string // vrfKey -> validated local file path
	seq        int64
	// VOD analysis jobs run through internal/vodpipeline. vodRunner is the
	// injection seam the tests replace; vodCancels holds the per-job cancel
	// funcs and vodActive maps a request identity to the active job so a double
	// submit cannot start a second analysis (or a second writer of one bundle).
	vodRunner   vodPipelineFunc
	vodCancels  map[string]context.CancelFunc
	vodActive   map[string]string
	onJobChange func()
}

func (m *Manager) SetOnJobChange(fn func()) {
	m.mu.Lock()
	m.onJobChange = fn
	m.mu.Unlock()
}

func (m *Manager) notifyJobChange() {
	m.mu.Lock()
	fn := m.onJobChange
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// vrfFlight serialises concurrent parses of the same replay ID: two jobs for the
// same .vrf must not share one cache/export staging directory.
type vrfFlight struct {
	mu sync.Mutex
}

// NewManager creates an ingest Manager configured from resolved Paths.
func NewManager(paths config.Paths) *Manager {
	m := &Manager{
		paths:      paths,
		vlrClient:  &http.Client{Timeout: vlrFetchTimeout},
		vlrBaseURL: vlrDefaultOrigin,
		jobs:       map[string]*IngestJob{},
		vrfPathMap: map[string]string{},
		vrfSem:     make(chan struct{}, defaultVRFConcurrency()),
		inflight:   map[string]*vrfFlight{},
	}
	m.vrfRunner = m.defaultRunVRF
	return m
}

// vrfFlightFor returns the per-replay-ID serialiser, creating it if needed.
func (m *Manager) vrfFlightFor(replayID string) *vrfFlight {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.inflight[replayID]
	if f == nil {
		f = &vrfFlight{}
		m.inflight[replayID] = f
	}
	return f
}

// VRFConcurrency reports the configured parse concurrency bound (used by tests
// and diagnostics).
func (m *Manager) VRFConcurrency() int { return cap(m.vrfSem) }

// ComputeVRFReplayID reproduces vlrr's deterministic replay ID for a .vrf file:
// safe_stem + "-" + sha256(uint64_le(size) + head_64KiB + tail_64KiB)[:8].
func ComputeVRFReplayID(vrfPath string) (string, int64, int64, error) {
	info, err := os.Stat(vrfPath)
	if err != nil {
		return "", 0, 0, err
	}
	if info.IsDir() {
		return "", 0, 0, errors.New("path is a directory")
	}
	f, err := os.Open(vrfPath)
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()

	h := sha256.New()
	var sizeBuf [8]byte
	binary.LittleEndian.PutUint64(sizeBuf[:], uint64(info.Size()))
	h.Write(sizeBuf[:])

	const chunkSize = 65536
	head := make([]byte, chunkSize)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", 0, 0, err
	}
	h.Write(head[:n])

	if info.Size() > chunkSize {
		if _, err := f.Seek(max(0, info.Size()-chunkSize), io.SeekStart); err != nil {
			return "", 0, 0, err
		}
		tail := make([]byte, chunkSize)
		nt, err := io.ReadFull(f, tail)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return "", 0, 0, err
		}
		h.Write(tail[:nt])
	}

	base := filepath.Base(vrfPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	safe := nonSafeStemRe.ReplaceAllString(stem, "_")
	if len(safe) > 40 {
		safe = safe[:40]
	}
	if safe == "" {
		safe = "replay"
	}
	sum := hex.EncodeToString(h.Sum(nil))[:8]
	return safe + "-" + sum, info.Size(), info.ModTime().UnixMilli(), nil
}

// isVRFCached reports whether a cached .vrf bundle can be served without
// reparsing. It asks vrf.BundleUsable, the same predicate the pipeline uses, so
// the ingest job and the parser cannot disagree about a cached bundle (this used
// to accept a bundle the parser refused, reporting "completed" for a replay that
// could never open).
func (m *Manager) isVRFCached(replayID string) bool {
	if replayID == "" {
		return false
	}
	var candidates []string
	if m.paths.DataDir != "" {
		candidates = append(candidates, filepath.Join(m.paths.DataDir, "replays", replayID, "bundle"))
	}
	if m.paths.VLRRReplaysDir != "" {
		candidates = append(candidates, filepath.Join(m.paths.VLRRReplaysDir, replayID, "bundle"))
	}
	for _, bundleDir := range candidates {
		if vrf.BundleUsable(bundleDir) {
			return true
		}
	}
	return false
}

func stableVRFKey(absPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(absPath))))
	return hex.EncodeToString(sum[:8])
}

// fractionProgress clamps a 0..1 progress value, as the local .vrf pipeline and
// the native callers report it.
func fractionProgress(p float64, status string) float64 {
	if status == "completed" {
		return 1
	}
	if !(p > 0) { // also catches NaN
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

func normalizeStatus(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "ready", "completed", "done", "succeeded":
		return "completed"
	case "error", "failed":
		return "failed"
	case "running", "processing", "downloading", "tracking":
		return "running"
	default:
		return "queued"
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ListLocalVRFs discovers .vrf files in VALORANT\Saved\Demos, vlrr workspace, and v2t-go uploads.
func (m *Manager) ListLocalVRFs() ([]LocalVRFItem, error) {
	type rootSpec struct {
		dir    string
		source string
	}
	var roots []rootSpec
	if m.paths.VLRRRootDir != "" {
		roots = append(roots, rootSpec{dir: m.paths.VLRRRootDir, source: "vlrr"})
	}
	if m.paths.DataDir != "" {
		roots = append(roots, rootSpec{dir: filepath.Join(m.paths.DataDir, "uploads"), source: "upload"})
	}
	if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
		roots = append(roots, rootSpec{dir: filepath.Join(localApp, "VALORANT", "Saved", "Demos"), source: "demos"})
	}

	seenPaths := map[string]struct{}{}
	newPathMap := map[string]string{}
	var out []LocalVRFItem

	for _, r := range roots {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.EqualFold(filepath.Ext(ent.Name()), ".vrf") {
				continue
			}
			full := filepath.Join(r.dir, ent.Name())
			abs, err := filepath.Abs(full)
			if err != nil {
				continue
			}
			low := strings.ToLower(abs)
			if _, dup := seenPaths[low]; dup {
				continue
			}
			seenPaths[low] = struct{}{}

			rid, sizeBytes, modMs, err := ComputeVRFReplayID(abs)
			if err != nil {
				continue
			}
			key := stableVRFKey(abs)
			newPathMap[key] = abs
			out = append(out, LocalVRFItem{
				VRFKey:     key,
				ReplayID:   rid,
				Filename:   ent.Name(),
				Source:     r.source,
				SizeBytes:  sizeBytes,
				ModifiedMs: modMs,
				Cached:     m.isVRFCached(rid),
			})
		}
	}

	m.mu.Lock()
	for k, v := range newPathMap {
		m.vrfPathMap[k] = v
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedMs != out[j].ModifiedMs {
			return out[i].ModifiedMs > out[j].ModifiedMs
		}
		return out[i].Filename < out[j].Filename
	})
	return out, nil
}

// StartLocalVRFJob parses a previously discovered .vrf referenced by vrfKey.
func (m *Manager) StartLocalVRFJob(vrfKey string) (*IngestJob, error) {
	key := strings.TrimSpace(vrfKey)
	m.mu.Lock()
	vrfPath := m.vrfPathMap[key]
	m.mu.Unlock()
	if vrfPath == "" {
		if _, err := m.ListLocalVRFs(); err == nil {
			m.mu.Lock()
			vrfPath = m.vrfPathMap[key]
			m.mu.Unlock()
		}
	}
	if vrfPath == "" {
		return nil, errors.New("指定された .vrf ファイルが見つかりません")
	}
	return m.enqueueVRFParse(vrfPath)
}

func (m *Manager) StartVRFFileJob(localPath string) (*IngestJob, error) {
	p := strings.TrimSpace(localPath)
	if p == "" {
		return nil, errors.New(".vrf ファイルのパスが空です")
	}
	if !strings.EqualFold(filepath.Ext(p), ".vrf") {
		return nil, errors.New(".vrf ファイルのみ取り込めます")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("ディレクトリは取り込めません")
	}
	if info.Size() > MaxVRFUploadBytes {
		return nil, errors.New("256MB 上限を超えています")
	}
	return m.enqueueVRFParse(abs)
}

// UploadAndParseVRF stores an uploaded .vrf stream into DataDir/uploads and starts parsing it.
func (m *Manager) UploadAndParseVRF(filename string, r io.Reader) (*IngestJob, error) {
	base := filepath.Base(strings.TrimSpace(filename))
	if !strings.EqualFold(filepath.Ext(base), ".vrf") {
		return nil, errors.New(".vrf ファイルのみアップロードできます")
	}
	if m.paths.DataDir == "" {
		return nil, errors.New("データ保存先が構成されていません")
	}
	uploadDir := filepath.Join(m.paths.DataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return nil, err
	}

	stem := nonSafeStemRe.ReplaceAllString(strings.TrimSuffix(base, filepath.Ext(base)), "_")
	if len(stem) > 48 {
		stem = stem[:48]
	}
	if stem == "" {
		stem = "replay"
	}
	target := filepath.Join(uploadDir, fmt.Sprintf("%s_%d.vrf", stem, time.Now().UnixMilli()))
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	written, err := io.Copy(f, io.LimitReader(r, MaxVRFUploadBytes+1))
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(target)
		return nil, err
	}
	if closeErr != nil {
		_ = os.Remove(target)
		return nil, closeErr
	}
	if written == 0 {
		_ = os.Remove(target)
		return nil, errors.New("空の .vrf ファイルです")
	}
	if written > MaxVRFUploadBytes {
		_ = os.Remove(target)
		return nil, errors.New(".vrf ファイルが 256MB 上限を超えています")
	}
	return m.enqueueVRFParse(target)
}

func (m *Manager) enqueueVRFParse(vrfPath string) (*IngestJob, error) {
	rid, _, _, err := ComputeVRFReplayID(vrfPath)
	if err != nil {
		return nil, err
	}
	filename := filepath.Base(vrfPath)

	m.mu.Lock()
	m.seq++
	seq := m.seq
	jobID := fmt.Sprintf("vrf_%d_%s", seq, stableVRFKey(vrfPath)[:6])
	if m.isVRFCached(rid) {
		job := &IngestJob{
			JobID:      jobID,
			Kind:       "vrf",
			Status:     "completed",
			Progress:   1.0,
			Message:    "キャッシュから読み込み完了",
			ReplayID:   rid,
			Title:      filename,
			UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
			createdSeq: seq,
		}
		m.jobs[jobID] = job
		snapshot := cloneJob(job)
		m.mu.Unlock()
		m.notifyJobChange()
		return snapshot, nil
	}
	job := &IngestJob{
		JobID:      jobID,
		Kind:       "vrf",
		Status:     "queued",
		Progress:   0.04,
		Message:    ".vrf 解析キューに登録しました...",
		ReplayID:   rid,
		Title:      filename,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
		createdSeq: seq,
	}
	m.jobs[jobID] = job
	snapshot := cloneJob(job)
	m.mu.Unlock()
	m.notifyJobChange()

	go func() {
		m.acquireVRFSlot()
		defer m.releaseVRFSlot()

		// Serialise same-replay work: a second job for the same .vrf waits for
		// the first instead of racing it on the shared cache directory.
		flight := m.vrfFlightFor(rid)
		flight.mu.Lock()
		defer flight.mu.Unlock()

		m.updateJob(jobID, "running", 0.08, ".vrf 解析を開始しています...", "", "")
		parsedID, err := m.vrfRunner(vrfPath, func(prog float64, msg string) {
			m.updateJob(jobID, "running", prog, msg, "", "")
		})
		if err != nil {
			m.updateJob(jobID, "failed", 0, ".vrf の解析に失敗しました", err.Error(), "")
			return
		}
		finalID := firstNonEmpty(parsedID, rid)
		m.updateJob(jobID, "completed", 1.0, "解析完了", "", finalID)
	}()

	return snapshot, nil
}

func (m *Manager) updateJob(jobID, status string, progress float64, message, errText, replayID string) {
	m.mu.Lock()
	cur, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return
	}
	cur.Status = status
	cur.Progress = fractionProgress(progress, status)
	if message != "" {
		cur.Message = message
	}
	if errText != "" {
		cur.Error = errText
	}
	if replayID != "" {
		cur.ReplayID = replayID
	}
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
	m.notifyJobChange()
}

func (m *Manager) defaultRunVRF(vrfPath string, onProgress func(progress float64, msg string)) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	// Prefer the built-in Pure Go + vrfkit pipeline (zero Python / uv required).
	if vrf.FindVRFKit(m.paths) != "" || runtime.GOOS == "windows" {
		meta, _ := assets.NewStore(m.paths).GetMetadata()
		return vrf.ParseVRF(ctx, m.paths, vrfPath, meta, onProgress)
	}

	var cmd *exec.Cmd
	rootValid := false
	if m.paths.VLRRRootDir != "" {
		if info, err := os.Stat(m.paths.VLRRRootDir); err == nil && info.IsDir() {
			rootValid = true
		}
	}

	if rootValid {
		vlrrExe := filepath.Join(m.paths.VLRRRootDir, ".venv", "Scripts", "vlrr.exe")
		if st, err := os.Stat(vlrrExe); err == nil && !st.IsDir() {
			cmd = exec.CommandContext(ctx, vlrrExe, "parse", vrfPath)
		} else if _, err := exec.LookPath("uv"); err == nil {
			cmd = exec.CommandContext(ctx, "uv", "run", "--project", m.paths.VLRRRootDir, "vlrr", "parse", vrfPath)
		}
		if cmd != nil {
			cmd.Dir = m.paths.VLRRRootDir
		}
	}
	if cmd == nil {
		if globalVLRR, err := exec.LookPath("vlrr"); err == nil {
			cmd = exec.CommandContext(ctx, globalVLRR, "parse", vrfPath)
		}
	}
	if cmd == nil {
		return "", errors.New("vrfkit バイナリが見つかりません（環境変数 VRFKIT_BIN にパスを指定するか、実行ファイルと同じフォルダに vrfkit を配置してください）")
	}
	// The app is a GUI process: never flash a console window for the parser.
	procutil.HideWindow(cmd)

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return "", fmt.Errorf("vlrr 実行の起動に失敗しました: %w", err)
	}

	var parsedID string
	var tailLines []string
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			tailLines = append(tailLines, line)
			if len(tailLines) > 12 {
				tailLines = tailLines[len(tailLines)-12:]
			}
			if pm := progressLineRe.FindStringSubmatch(line); len(pm) == 3 {
				if pct, convErr := strconv.Atoi(pm[1]); convErr == nil {
					onProgress(float64(pct)/100.0, strings.TrimSpace(pm[2]))
				}
			}
			if bm := bundleReadyRe.FindStringSubmatch(line); len(bm) == 2 {
				bundleDir := strings.TrimSpace(bm[1])
				parsedID = filepath.Base(filepath.Dir(bundleDir))
			}
		}
		if err := sc.Err(); err != nil {
			tailLines = append(tailLines, "scanner error: "+err.Error())
			_, _ = io.Copy(io.Discard, pr)
		}
	}()

	waitErr := cmd.Wait()
	_ = pw.Close()
	<-scanDone
	_ = pr.Close()

	if waitErr != nil {
		detail := strings.Join(tailLines, " | ")
		if detail != "" {
			return "", fmt.Errorf("%v: %s", waitErr, detail)
		}
		return "", waitErr
	}
	return parsedID, nil
}

// GetJob returns the latest snapshot of an ingest job (polling v2t for active remote jobs).
func (m *Manager) GetJob(jobID string) (*IngestJob, error) {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return nil, errors.New("ジョブが見つかりません")
	}
	snapshot := cloneJob(job)
	m.mu.Unlock()
	return snapshot, nil
}

// ListJobs returns the ingest jobs newest first.
//
// It returns every job the manager holds, not a display-sized window: the
// desktop's poll compares each job's status with the previous poll to notice a
// completion, and a job that fell out of a truncated list was never observed
// finishing (no library refresh, no success or failure toast).
func (m *Manager) ListJobs() []IngestJob {
	m.mu.Lock()
	out := make([]IngestJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, *cloneJob(j))
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		return m.jobSeq(out[i].JobID) > m.jobSeq(out[j].JobID)
	})
	return out
}

func (m *Manager) jobSeq(jobID string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[jobID]; ok {
		return j.createdSeq
	}
	return 0
}

func cloneJob(j *IngestJob) *IngestJob {
	cp := *j
	if j.Warnings != nil {
		cp.Warnings = append([]string(nil), j.Warnings...)
	}
	return &cp
}

// CleanupStaleUploads removes uploaded .vrf staging files older than maxAge
// from <DataDir>/uploads so disk usage never grows unboundedly.
func (m *Manager) CleanupStaleUploads(maxAge time.Duration) int {
	if m == nil || m.paths.DataDir == "" || maxAge <= 0 {
		return 0
	}
	dir := filepath.Join(m.paths.DataDir, "uploads")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if os.Remove(filepath.Join(dir, ent.Name())) == nil {
				removed++
			}
		}
	}
	return removed
}

func defaultVRFConcurrency() int {
	n := runtime.NumCPU() / 2
	if n < 2 {
		return 2
	}
	if n > 4 {
		return 4
	}
	return n
}

func (m *Manager) acquireVRFSlot() {
	if m.vrfSem != nil {
		m.vrfSem <- struct{}{}
	}
}

func (m *Manager) releaseVRFSlot() {
	if m.vrfSem != nil {
		<-m.vrfSem
	}
}
