package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/titles"
	"github.com/sitne/vlreplay/internal/videoexport"
)

const maxImportBytes = 64 * 1024 * 1024

// nonNil guarantees a JSON-encodable empty slice instead of nil. Desktop mode binds
// these methods directly via MyGo, so a nil slice would marshal as JSON null and crash
// frontend consumers that call .map/.filter.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// RuntimeInfo describes the active runtime mode and media/asset URL prefixes.
type RuntimeInfo struct {
	Mode          string `json:"mode"` // "desktop" | "web"
	OS            string `json:"os"`
	Version       string `json:"version"`
	AssetBaseURL  string `json:"assetBaseUrl"`
	ReplayBaseURL string `json:"replayBaseUrl"`
	CanOpenDialog bool   `json:"canOpenDialog"`
}

// ReplayService exposes unified replay discovery, ingest, assets metadata, and coaching session persistence.
// Its exported methods are bound directly to the frontend via MyGo and mirrored by HTTP routes in web mode.
type ReplayService struct {
	paths     config.Paths
	library   *library.Store
	assets    *assets.Store
	sessions  *session.Store
	ingest    *ingest.Manager
	titles    *titles.Store
	exports   *videoexport.Manager
	mode      string
	version   string
	openFile  func(ctx context.Context) (string, error)
	saveVideo func(partPath, downloadName string) (string, error)
}

// NewReplayService constructs a ReplayService backed by library, assets, session, and ingest stores.
// exports is the shared MP4 exporter (also used by the web routes in web mode) and
// saveVideo is the optional desktop "save a copy" dialog; both may be nil.
func NewReplayService(
	paths config.Paths,
	lib *library.Store,
	as *assets.Store,
	sess *session.Store,
	ing *ingest.Manager,
	exports *videoexport.Manager,
	mode string,
	version string,
	openFile func(ctx context.Context) (string, error),
	saveVideo func(partPath, downloadName string) (string, error),
) *ReplayService {
	return &ReplayService{
		paths:     paths,
		library:   lib,
		assets:    as,
		sessions:  sess,
		ingest:    ing,
		titles:    titles.NewStore(userDataDir(paths)),
		exports:   exports,
		mode:      mode,
		version:   version,
		openFile:  openFile,
		saveVideo: saveVideo,
	}
}

// userDataDir falls back to a temp directory when the resolved Paths carry no
// DataDir, so stores never write into the process working directory.
// DataDir returns the resolved writable user data directory for app stores.
func (s *ReplayService) DataDir() string {
	if s == nil {
		return ""
	}
	return userDataDir(s.paths)
}

func userDataDir(paths config.Paths) string {
	if dir := strings.TrimSpace(paths.DataDir); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "v2t-go")
}

// GetRuntimeInfo tells the frontend whether it runs inside MyGo Desktop or standalone Web mode.
func (s *ReplayService) GetRuntimeInfo() RuntimeInfo {
	assetBase := "/assets"
	replayBase := "/replays"
	if s.mode == "desktop" {
		if runtime.GOOS == "windows" {
			assetBase = "http://v2tasset.localhost"
			replayBase = "http://v2treplay.localhost"
		} else {
			assetBase = "v2tasset://localhost"
			replayBase = "v2treplay://localhost"
		}
	}
	return RuntimeInfo{
		Mode:          s.mode,
		OS:            runtime.GOOS,
		Version:       s.version,
		AssetBaseURL:  assetBase,
		ReplayBaseURL: replayBase,
		CanOpenDialog: s.openFile != nil,
	}
}

// ListReplays returns summaries of v2t, vlrr, and imported replays, with any
// user-assigned title overrides applied.
func (s *ReplayService) ListReplays() ([]library.ReplaySummary, error) {
	items, err := s.library.ListReplays()
	if err != nil {
		return nil, err
	}
	if overrides := s.titles.List(); len(overrides) > 0 {
		for i := range items {
			if custom := overrides[items[i].ID]; custom != "" {
				items[i].CustomTitle = custom
			}
		}
	}
	return nonNil(items), nil
}

// LoadReplay returns the replay JSON and optional analytics/timing/slides payloads.
func (s *ReplayService) LoadReplay(id string) (*library.LoadedReplay, error) {
	return s.library.LoadReplay(id)
}

// ImportReplay decodes base64-encoded JSON bytes and registers the replay in the local library.
func (s *ReplayService) ImportReplay(filename string, contentBase64 string) (library.ReplaySummary, error) {
	if base64.StdEncoding.DecodedLen(len(contentBase64)) > maxImportBytes {
		return library.ReplaySummary{}, errors.New("replay payload exceeds 64MB limit")
	}
	raw, err := base64.StdEncoding.DecodeString(contentBase64)
	if err != nil {
		return library.ReplaySummary{}, errors.New("invalid base64 payload")
	}
	if len(raw) > maxImportBytes {
		return library.ReplaySummary{}, errors.New("replay payload exceeds 64MB limit")
	}
	return s.library.ImportReplayBytes(filepath.Base(filename), raw)
}

// ImportReplayText validates and stores a raw JSON replay string in the local library.
func (s *ReplayService) ImportReplayText(filename string, rawJSON string) (library.ReplaySummary, error) {
	if len(rawJSON) > maxImportBytes {
		return library.ReplaySummary{}, errors.New("replay payload exceeds 64MB limit")
	}
	return s.library.ImportReplayBytes(filepath.Base(filename), []byte(rawJSON))
}

// OpenReplayDialog opens a native OS file picker (desktop only) and imports the selected replay JSON.
func (s *ReplayService) OpenReplayDialog(ctx context.Context) (*library.ReplaySummary, error) {
	if s.openFile == nil {
		return nil, errors.New("native file dialog is only available in desktop mode")
	}
	path, err := s.openFile(ctx)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxImportBytes {
		return nil, errors.New("selected replay file exceeds 64MB limit")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	summary, err := s.library.ImportReplayBytes(filepath.Base(path), raw)
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

// GetAssetsMetadata returns merged map, agent, ability, and weapon metadata.
func (s *ReplayService) GetAssetsMetadata() (*assets.Metadata, error) {
	return s.assets.GetMetadata()
}

// GetSession returns saved annotations, hypotheses, custom names, and tactical drawings for replayID.
func (s *ReplayService) GetSession(replayID string) (session.SessionData, error) {
	return s.sessions.Get(replayID)
}

// SaveSession atomically saves annotations, hypotheses, custom names, and tactical drawings.
func (s *ReplayService) SaveSession(replayID string, data session.SessionData) (session.SessionData, error) {
	return s.sessions.Save(replayID, data)
}

// InspectVLR inspects a VLR.gg match page in pure Go and returns maps/rosters/VOD URLs.
func (s *ReplayService) InspectVLR(vlrURL string) (*ingest.VLRInspectResult, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	return s.ingest.InspectVLR(vlrURL)
}

// StartVODJob starts a local VOD analysis job backed by internal/vodpipeline.
// The finished bundle is registered in the same library the local .vrf path
// writes to; the caller polls ListIngestJobs/GetIngestJob like the other jobs.
func (s *ReplayService) StartVODJob(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	return s.ingest.StartVODJob(req)
}

// CancelVODJob stops a running local VOD analysis and removes its partial
// bundle. Cancelling a finished job is a no-op.
func (s *ReplayService) CancelVODJob(jobID string) error {
	if s.ingest == nil {
		return errors.New("ingest manager unavailable")
	}
	return s.ingest.CancelVODJob(jobID)
}

// ListLocalVRFs discovers .vrf files on the local machine.
func (s *ReplayService) ListLocalVRFs() ([]ingest.LocalVRFItem, error) {
	if s.ingest == nil {
		return []ingest.LocalVRFItem{}, nil
	}
	items, err := s.ingest.ListLocalVRFs()
	if err != nil {
		return nil, err
	}
	return nonNil(items), nil
}

// StartLocalVRF starts parsing a discovered local .vrf file referenced by vrfKey.
func (s *ReplayService) StartLocalVRF(vrfKey string) (*ingest.IngestJob, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	return s.ingest.StartLocalVRFJob(vrfKey)
}

func (s *ReplayService) StartVRFFile(localPath string) (*ingest.IngestJob, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	return s.ingest.StartVRFFileJob(localPath)
}

func (s *ReplayService) SetOnJobChange(fn func()) {
	if s.ingest == nil {
		return
	}
	s.ingest.SetOnJobChange(fn)
}

// ImportVRF accepts a base64-encoded .vrf file payload (for desktop drag-and-drop) and queues parsing.
func (s *ReplayService) ImportVRF(filename string, contentBase64 string) (*ingest.IngestJob, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	if base64.StdEncoding.DecodedLen(len(contentBase64)) > ingest.MaxVRFUploadBytes {
		return nil, errors.New(".vrf payload exceeds 256MB limit")
	}
	raw, err := base64.StdEncoding.DecodeString(contentBase64)
	if err != nil {
		return nil, errors.New("invalid base64 payload")
	}
	return s.ingest.UploadAndParseVRF(filepath.Base(filename), bytes.NewReader(raw))
}

// GetIngestJob returns live status for a V2T or VRF ingest job.
func (s *ReplayService) GetIngestJob(jobID string) (*ingest.IngestJob, error) {
	if s.ingest == nil {
		return nil, errors.New("ingest manager unavailable")
	}
	return s.ingest.GetJob(jobID)
}

// ListIngestJobs returns active and recent ingest jobs.
func (s *ReplayService) ListIngestJobs() ([]ingest.IngestJob, error) {
	if s.ingest == nil {
		return []ingest.IngestJob{}, nil
	}
	return nonNil(s.ingest.ListJobs()), nil
}

// ImportRIBURL validates a RIB.gg URL and imports its replay-data JSON directly
// into the unified local library.
func (s *ReplayService) ImportRIBURL(ctx context.Context, rawURL string) (library.ReplaySummary, error) {
	parsed, err := ingest.ValidateRIBURL(rawURL)
	if err != nil {
		return library.ReplaySummary{}, errors.New("RIB.gg の URL 形式が正しくありません（例: https://rib.gg/api/matches/1836/replay-data?mapId=map-...）")
	}
	if parsed.Kind != ingest.RIBURLReplayData {
		return library.ReplaySummary{}, errors.New("試合ページ URL が入力されました。replay-data の URL（https://rib.gg/api/matches/<ID>/replay-data?mapId=<mapId>）を貼り付けてください")
	}
	client := &http.Client{Timeout: 20 * time.Second}
	raw, err := ingest.FetchRIBReplayData(ctx, client, parsed.NormalizedURL)
	if err != nil {
		return library.ReplaySummary{}, fmt.Errorf("RIB.GG のデータ取得に失敗しました: %w", err)
	}
	filename := fmt.Sprintf("rib_%s_%s.json", parsed.MatchID, parsed.MapID)
	return s.library.ImportReplayBytes(filename, raw)
}

func (s *ReplayService) SetVersion(v string) {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		s.version = trimmed
	}
}
