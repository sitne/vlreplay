package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

type importTestEnv struct {
	mux         http.Handler
	svc         *service.ReplayService
	paths       config.Paths
	dataDir     string
	importedDir string
	exportsDir  string
	exports     *videoexport.Manager
}

func newImportTestEnv(t *testing.T) importTestEnv {
	t.Helper()
	tmp := t.TempDir()
	paths := config.Paths{
		DataDir:        filepath.Join(tmp, "data"),
		V2TLibraryDir:  filepath.Join(tmp, "v2t"),
		VLRRReplaysDir: filepath.Join(tmp, "vlrr"),
	}
	lib := library.NewStore(paths)
	exports := videoexport.NewManager(filepath.Join(paths.DataDir, "exports"))
	exports.CleanupStale()
	t.Cleanup(exports.Shutdown)
	svc := service.NewReplayService(paths, lib, nil, session.NewStore(paths.DataDir), nil, exports, "web", "test", nil, nil)
	return importTestEnv{
		mux:         NewMux(svc, lib, nil, nil, exports, ""),
		svc:         svc,
		paths:       paths,
		dataDir:     paths.DataDir,
		importedDir: filepath.Join(paths.DataDir, "imported"),
		exportsDir:  filepath.Join(paths.DataDir, "exports"),
		exports:     exports,
	}
}

func postJSONImport(t *testing.T, env importTestEnv, body []byte, filename string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/replays/import", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if filename != "" {
		req.Header.Set("X-Filename", filename)
	}
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)
	return rr
}

func decodeImportSummary(t *testing.T, rr *httptest.ResponseRecorder) library.ReplaySummary {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var sum library.ReplaySummary
	if err := json.Unmarshal(rr.Body.Bytes(), &sum); err != nil {
		t.Fatalf("failed to decode import response: %v (%s)", err, rr.Body.String())
	}
	if sum.ID == "" {
		t.Fatal("expected non-empty replay id in import response")
	}
	return sum
}

func assertImportedFile(t *testing.T, env importTestEnv, sum library.ReplaySummary, want []byte) {
	t.Helper()
	sum256 := sha256.Sum256(want)
	wantSuffix := hex.EncodeToString(sum256[:4])
	if !strings.HasSuffix(sum.ID, wantSuffix) {
		t.Fatalf("replay id %q does not match sha256 suffix %q of the expected payload", sum.ID, wantSuffix)
	}
	onDisk, err := os.ReadFile(filepath.Join(env.importedDir, sum.ID+".json"))
	if err != nil {
		t.Fatalf("expected imported replay at %s: %v", sum.ID+".json", err)
	}
	if !bytes.Equal(onDisk, want) {
		t.Fatalf("imported file content mismatch:\n got: %.300s\nwant: %.300s", onDisk, want)
	}
}

func TestImportRawReplayWithTopLevelDataKeyKeepsWholeBody(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "non-replay data subtree",
			body: `{"data":{"junk":true},"replayData":{"map":"lotus","rounds":[{"roundNum":1,"winner":"A","durationMs":90000}]}}`,
		},
		{
			name: "data subtree that itself looks like a replay",
			body: `{"data":{"replayData":{"map":"ascent"}},"replayData":{"map":"lotus","rounds":[{"roundNum":1,"winner":"B","durationMs":60000}]}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newImportTestEnv(t)
			rr := postJSONImport(t, env, []byte(tc.body), "match.v1-abcd1234.json")
			sum := decodeImportSummary(t, rr)
			if sum.Source != library.SourceImported || sum.RoundCount != 1 {
				t.Fatalf("unexpected summary for raw replay body: %+v", sum)
			}
			assertImportedFile(t, env, sum, []byte(tc.body))
		})
	}
}

func TestImportRawVLRRWithTopLevelDataKeyKeepsWholeBody(t *testing.T) {
	env := newImportTestEnv(t)
	body := `{"data":{"junk":true},"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000,"rounds":[{"index":0,"roundNumber":0,"scoreDefenderStart":1,"scoreAttackerStart":0}]}`
	rr := postJSONImport(t, env, []byte(body), "match.v1.vrf.json")
	sum := decodeImportSummary(t, rr)
	if sum.Source != library.SourceImported || sum.RoundCount != 1 {
		t.Fatalf("unexpected vlrr summary: %+v", sum)
	}
	assertImportedFile(t, env, sum, []byte(body))
}

func TestImportEnvelopeDataImportsSubtree(t *testing.T) {
	env := newImportTestEnv(t)
	dataJSON := `{"replayData":{"map":"ascent","rounds":[{"roundNum":1,"winner":"B","durationMs":2000}]}}`
	body := `{"filename":"x.json","data":` + dataJSON + `}`

	rr := postJSONImport(t, env, []byte(body), "")
	sum := decodeImportSummary(t, rr)
	if sum.Source != library.SourceImported || sum.RoundCount != 1 {
		t.Fatalf("unexpected envelope summary: %+v", sum)
	}
	assertImportedFile(t, env, sum, []byte(dataJSON))
}

func TestImportEnvelopeContentBase64(t *testing.T) {
	env := newImportTestEnv(t)
	rawReplay := []byte(`{"replayData":{"map":"haven","rounds":[{"roundNum":1,"winner":"A","durationMs":1000}]}}`)
	body, err := json.Marshal(map[string]string{
		"filename":      "b64.json",
		"contentBase64": base64.StdEncoding.EncodeToString(rawReplay),
	})
	if err != nil {
		t.Fatal(err)
	}

	rr := postJSONImport(t, env, body, "")
	sum := decodeImportSummary(t, rr)
	if sum.RoundCount != 1 {
		t.Fatalf("unexpected base64 envelope summary: %+v", sum)
	}
	assertImportedFile(t, env, sum, rawReplay)
}

func TestImportMultipartStillWorks(t *testing.T) {
	env := newImportTestEnv(t)
	rawReplay := []byte(`{"replayData":{"map":"split","rounds":[{"roundNum":1,"winner":"A","durationMs":5000}]}}`)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "upload.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(rawReplay); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/replays/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)

	sum := decodeImportSummary(t, rr)
	if sum.RoundCount != 1 {
		t.Fatalf("unexpected multipart summary: %+v", sum)
	}
	assertImportedFile(t, env, sum, rawReplay)
}

// ---- Pack B: titles, delete, and video export routes ----

func doJSON(t *testing.T, env importTestEnv, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)
	return rr
}

func TestReplayTitlePutAndListReflectCustomTitle(t *testing.T) {
	env := newImportTestEnv(t)
	rawReplay := []byte(`{"replayData":{"map":"split","rounds":[{"roundNum":1,"winner":"A","durationMs":5000}]}}`)
	sum := decodeImportSummary(t, postJSONImport(t, env, rawReplay, "title.json"))

	rr := doJSON(t, env, http.MethodPut, "/api/replays/"+sum.ID+"/title", `{"title":"  Split   Setup  "}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var titleRes struct {
		ReplayID    string `json:"replayId"`
		CustomTitle string `json:"customTitle"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &titleRes); err != nil {
		t.Fatalf("bad title response: %v", err)
	}
	if titleRes.ReplayID != sum.ID || titleRes.CustomTitle != "Split Setup" {
		t.Fatalf("unexpected title response: %+v", titleRes)
	}

	var items []library.ReplaySummary
	if err := json.Unmarshal(doJSON(t, env, http.MethodGet, "/api/replays", "").Body.Bytes(), &items); err != nil {
		t.Fatalf("bad replays response: %v", err)
	}
	if len(items) != 1 || items[0].CustomTitle != "Split Setup" {
		t.Fatalf("expected customTitle in the list payload, got %+v", items)
	}

	// An empty title clears the override.
	rr = doJSON(t, env, http.MethodPut, "/api/replays/"+sum.ID+"/title", `{"title":""}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing title, got %d", rr.Code)
	}
	var cleared []library.ReplaySummary
	if err := json.Unmarshal(doJSON(t, env, http.MethodGet, "/api/replays", "").Body.Bytes(), &cleared); err != nil {
		t.Fatalf("bad replays response: %v", err)
	}
	if len(cleared) != 1 || cleared[0].CustomTitle != "" {
		t.Fatalf("expected no customTitle after clear, got %+v", cleared)
	}

	// A body whose title is not a string is rejected.
	if rr := doJSON(t, env, http.MethodPut, "/api/replays/"+sum.ID+"/title", `{"title":42}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a non-string title, got %d", rr.Code)
	}
	// Unsafe ids never reach the store.
	if rr := doJSON(t, env, http.MethodPut, "/api/replays/CON.txt/title", `{"title":"x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a reserved id, got %d", rr.Code)
	}
}

func TestDeleteReplayRouteRemovesImportedReplay(t *testing.T) {
	env := newImportTestEnv(t)
	rawReplay := []byte(`{"replayData":{"map":"haven","rounds":[{"roundNum":1,"winner":"B","durationMs":1000}]}}`)
	sum := decodeImportSummary(t, postJSONImport(t, env, rawReplay, "delete-me.json"))
	importedFile := filepath.Join(env.importedDir, sum.ID+".json")
	if _, err := os.Stat(importedFile); err != nil {
		t.Fatalf("expected imported file before delete: %v", err)
	}

	rr := doJSON(t, env, http.MethodDelete, "/api/replays/"+sum.ID, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var res struct {
		ReplayID string   `json:"replayId"`
		Deleted  []string `json:"deleted"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("bad delete response: %v", err)
	}
	if res.ReplayID != sum.ID {
		t.Fatalf("unexpected replayId: %q", res.ReplayID)
	}
	if len(res.Deleted) == 0 || !slices.Contains(res.Deleted, "imported/"+sum.ID+".json") {
		t.Fatalf("expected the imported artifact in deleted, got %v", res.Deleted)
	}
	if _, err := os.Stat(importedFile); !os.IsNotExist(err) {
		t.Fatalf("expected imported file to be gone, stat err=%v", err)
	}

	// Deleting it again reports 404.
	if rr := doJSON(t, env, http.MethodDelete, "/api/replays/"+sum.ID, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on the second delete, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodDelete, "/api/replays/CON.txt", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a reserved id, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodDelete, "/api/replays/bad..id", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a dotted traversal id, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodDelete, "/api/replays/%2e%2e", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an escaped traversal id, got %d", rr.Code)
	}
}

func TestVideoExportCapabilitiesRoute(t *testing.T) {
	env := newImportTestEnv(t)
	rr := doJSON(t, env, http.MethodGet, "/api/export/video/capabilities", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var caps struct {
		Available     bool   `json:"available"`
		FFmpegPath    string `json:"ffmpegPath"`
		Sizes         []struct{ Width, Height int }
		FPS           []int    `json:"fps"`
		Qualities     []string `json:"qualities"`
		MaxBatchBytes int      `json:"maxBatchBytes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &caps); err != nil {
		t.Fatalf("bad capabilities response: %v", err)
	}
	if !caps.Available {
		t.Skip("ffmpeg is not installed; capabilities would report available=false")
	}
	if caps.FFmpegPath == "" || len(caps.Sizes) != 3 || len(caps.FPS) != 2 || len(caps.Qualities) != 3 {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	if caps.MaxBatchBytes != 16*1024*1024 {
		t.Fatalf("unexpected maxBatchBytes: %d", caps.MaxBatchBytes)
	}
}

func solidJPEGFrame(t *testing.T, width, height int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestVideoExportOverHTTPProducesMP4(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not on PATH")
	}
	env := newImportTestEnv(t)

	rr := doJSON(t, env, http.MethodPost, "/api/export/video/start",
		`{"width":1280,"height":720,"fps":30,"quality":"discord","filename":"HTTP Replay"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("start failed: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var start struct {
		ExportID     string `json:"exportId"`
		DownloadName string `json:"downloadName"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		FPS          int    `json:"fps"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &start); err != nil {
		t.Fatalf("bad start response: %v", err)
	}
	if len(start.ExportID) != 16 || start.DownloadName != "HTTP Replay.mp4" || start.Width != 1280 || start.FPS != 30 {
		t.Fatalf("unexpected start response: %+v", start)
	}

	frames := bytes.Join([][]byte{
		solidJPEGFrame(t, 1280, 720, color.RGBA{10, 20, 30, 255}),
		solidJPEGFrame(t, 1280, 720, color.RGBA{200, 100, 50, 255}),
	}, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/export/video/"+start.ExportID+"/frames", bytes.NewReader(frames))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Frame-Count", "2")
	frameRR := httptest.NewRecorder()
	env.mux.ServeHTTP(frameRR, req)
	if frameRR.Code != http.StatusOK {
		t.Fatalf("frames failed: %d %s", frameRR.Code, strings.TrimSpace(frameRR.Body.String()))
	}
	var frameRes struct {
		ExportID      string `json:"exportId"`
		FramesWritten int    `json:"framesWritten"`
	}
	if err := json.Unmarshal(frameRR.Body.Bytes(), &frameRes); err != nil {
		t.Fatalf("bad frames response: %v", err)
	}
	if frameRes.FramesWritten != 2 {
		t.Fatalf("expected 2 frames written, got %d", frameRes.FramesWritten)
	}

	// Bad X-Frame-Count values are rejected before touching ffmpeg.
	badReq := httptest.NewRequest(http.MethodPost, "/api/export/video/"+start.ExportID+"/frames", strings.NewReader("x"))
	badReq.Header.Set("X-Frame-Count", "0")
	badRR := httptest.NewRecorder()
	env.mux.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for X-Frame-Count: 0, got %d", badRR.Code)
	}

	rr = doJSON(t, env, http.MethodPost, "/api/export/video/"+start.ExportID+"/finish", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("finish failed: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var finished struct {
		ExportID     string `json:"exportId"`
		DownloadName string `json:"downloadName"`
		SizeBytes    int64  `json:"sizeBytes"`
		Frames       int    `json:"frames"`
		DownloadURL  string `json:"downloadUrl"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &finished); err != nil {
		t.Fatalf("bad finish response: %v", err)
	}
	if finished.SizeBytes <= 1000 || finished.Frames != 2 {
		t.Fatalf("unexpected finish response: %+v", finished)
	}
	if want := "/api/export/video/" + start.ExportID + "/download"; finished.DownloadURL != want {
		t.Fatalf("unexpected downloadUrl: %q", finished.DownloadURL)
	}

	dlRR := httptest.NewRecorder()
	env.mux.ServeHTTP(dlRR, httptest.NewRequest(http.MethodGet, finished.DownloadURL, nil))
	if dlRR.Code != http.StatusOK {
		t.Fatalf("download failed: %d", dlRR.Code)
	}
	if ct := dlRR.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("unexpected content type: %q", ct)
	}
	if cd := dlRR.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") || !strings.Contains(cd, "HTTP Replay.mp4") {
		t.Fatalf("unexpected content disposition: %q", cd)
	}
	body := dlRR.Body.Bytes()
	if len(body) <= 1000 || !bytes.Equal(body[4:8], []byte("ftyp")) {
		t.Fatalf("download is not a valid MP4 (len=%d)", len(body))
	}
	if finished.SizeBytes != int64(len(body)) {
		t.Fatalf("sizeBytes %d does not match served size %d", finished.SizeBytes, len(body))
	}

	// Unknown ids map to 404 on every export route.
	if rr := doJSON(t, env, http.MethodPost, "/api/export/video/0123456789abcdef/finish", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown finish id, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodGet, "/api/export/video/0123456789abcdef/download", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown download id, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodDelete, "/api/export/video/0123456789abcdef", ""); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for cancelling an unknown export, got %d", rr.Code)
	}
}

func TestVideoExportCancelRoute(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not on PATH")
	}
	env := newImportTestEnv(t)
	rr := doJSON(t, env, http.MethodPost, "/api/export/video/start", `{"width":1280,"height":720,"fps":24,"quality":"high"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("start failed: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
	var start struct {
		ExportID     string `json:"exportId"`
		DownloadName string `json:"downloadName"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &start); err != nil {
		t.Fatalf("bad start response: %v", err)
	}
	if start.DownloadName != "replay.mp4" {
		t.Fatalf("expected the fallback download name, got %q", start.DownloadName)
	}
	// A second concurrent start is rejected with 409.
	if rr := doJSON(t, env, http.MethodPost, "/api/export/video/start", `{"width":1280,"height":720,"fps":24,"quality":"high"}`); rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a concurrent export, got %d", rr.Code)
	}
	if rr := doJSON(t, env, http.MethodDelete, "/api/export/video/"+start.ExportID, ""); rr.Code != http.StatusOK {
		t.Fatalf("cancel failed: %d", rr.Code)
	}
	if _, err := os.Stat(filepath.Join(env.exportsDir, start.ExportID+".part.mp4")); !os.IsNotExist(err) {
		t.Fatalf("cancel must remove the part file, stat err=%v", err)
	}
	// The slot is free again.
	rr = doJSON(t, env, http.MethodPost, "/api/export/video/start", `{"width":1280,"height":720,"fps":24,"quality":"high"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("start after cancel failed: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
}
