package web

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
	"github.com/sitne/vlreplay/internal/videoexport"
)

const maxImportBytes = 64 * 1024 * 1024 // 64 MB

func init() {
	_ = mime.AddExtensionType(".js", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".mjs", "application/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".css", "text/css; charset=utf-8")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
	_ = mime.AddExtensionType(".png", "image/png")
	_ = mime.AddExtensionType(".webp", "image/webp")
	_ = mime.AddExtensionType(".bin", "application/octet-stream")
	_ = mime.AddExtensionType(".wasm", "application/wasm")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// Marshal before writing the status: encoding after WriteHeader used to fail
	// silently, leaving a 200 with an empty body that the client then waited on.
	payload, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("{\"error\":\"failed to encode the response\"}\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(payload, '\n'))
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeExportErr maps a classified videoexport failure onto its HTTP status,
// falling back to 500 for unexpected errors.
func writeExportErr(w http.ResponseWriter, err error) {
	var exportErr *videoexport.Error
	if errors.As(err, &exportErr) && exportErr.Status != 0 {
		writeErr(w, exportErr.Status, exportErr.Message)
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

// attachmentDisposition builds an RFC 6266/2231 Content-Disposition header,
// encoding non-ASCII download names for the client.
func attachmentDisposition(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return `attachment; filename="replay.mp4"`
}

func isLoopbackHost(hostport string) bool {
	h := hostport
	if parsed, _, err := net.SplitHostPort(hostport); err == nil {
		h = parsed
	}
	h = strings.Trim(strings.ToLower(strings.TrimSpace(h)), "[]")
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func allowSameOriginMutation(w http.ResponseWriter, r *http.Request) bool {
	remoteIP, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(remoteIP); ip != nil && ip.IsLoopback() {
		if r.Host != "" && !isLoopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, "invalid host header")
			return false
		}
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
		writeErr(w, http.StatusForbidden, "cross-origin mutation denied")
		return false
	}
	return true
}

func safeImportFilename(raw string) string {
	if decoded, err := url.QueryUnescape(raw); err == nil {
		raw = decoded
	}
	base := filepath.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "replay.json"
	}
	return base
}

// importEnvelope is the decoded {filename, contentBase64|data} import descriptor.
type importEnvelope struct {
	filename      string
	contentBase64 string
	data          json.RawMessage
}

// parseImportEnvelope reports whether raw is unmistakably an import envelope.
// The body must carry a non-empty top-level "filename" plus either a non-empty
// "contentBase64" string or a "data" value. Raw replay documents are POSTed with
// an X-Filename header by the transport, and are detected by their top-level
// "replayData"/"rounds" markers so a replay that happens to contain a top-level
// "data" key is never mistaken for an envelope.
func parseImportEnvelope(raw []byte) (importEnvelope, bool) {
	var fields struct {
		Filename      *string          `json:"filename"`
		ContentBase64 *string          `json:"contentBase64"`
		Data          *json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return importEnvelope{}, false
	}
	if fields.Filename == nil || strings.TrimSpace(*fields.Filename) == "" {
		return importEnvelope{}, false
	}
	if (fields.ContentBase64 == nil || *fields.ContentBase64 == "") && fields.Data == nil {
		return importEnvelope{}, false
	}
	var replayProbe struct {
		ReplayData *json.RawMessage `json:"replayData"`
		Rounds     *json.RawMessage `json:"rounds"`
	}
	if err := json.Unmarshal(raw, &replayProbe); err == nil &&
		(replayProbe.ReplayData != nil || replayProbe.Rounds != nil) {
		return importEnvelope{}, false
	}
	env := importEnvelope{filename: *fields.Filename}
	if fields.ContentBase64 != nil {
		env.contentBase64 = *fields.ContentBase64
	}
	if fields.Data != nil {
		env.data = *fields.Data
	}
	return env, true
}

// validateVODJobRequest mirrors the checks ingest.Manager.StartVODJob makes
// before it queues anything, so the HTTP layer can answer 400 for a request the
// manager would reject instead of reporting its refusal as a server error. FPS
// is bounded here as well: the pipeline silently clamps it to [1, 5], and a
// route that accepts 30 and runs 5 would be lying about what it did. Zero keeps
// meaning "the pipeline default", as ingest.StartVODJobRequest documents.
func validateVODJobRequest(req ingest.StartVODJobRequest) string {
	switch {
	case strings.TrimSpace(req.VODURL) == "":
		return "vodUrl is required"
	case req.StartSec < 0 || req.EndSec <= req.StartSec:
		return "startSec and endSec must describe a range where endSec > startSec >= 0"
	case req.FPS != 0 && (req.FPS < 1 || req.FPS > 5):
		return "fps must be between 1 and 5"
	case strings.TrimSpace(req.MapName) == "":
		return "mapName is required"
	}
	return ""
}

func serveLocalFile(w http.ResponseWriter, r *http.Request, fullPath string, cacheHeader string) {
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if cacheHeader != "" {
		w.Header().Set("Cache-Control", cacheHeader)
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(fullPath))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeFile(w, r, fullPath)
}

// NewAssetsHandler serves /assets/... safely from the local asset caches.
func NewAssetsHandler(as *assets.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/assets/")
		rel = strings.TrimLeft(rel, "/")
		fullPath, err := as.ResolveImagePath(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		serveLocalFile(w, r, fullPath, "public, max-age=86400")
	})
}

// NewReplaysHandler serves /replays/<id>/<rel> (e.g. .bin movement & slides).
func NewReplaysHandler(lib *library.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/replays/")
		p = strings.TrimLeft(p, "/")
		parts := strings.SplitN(p, "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		fullPath, err := lib.ResolveReplayAsset(parts[0], parts[1])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		serveLocalFile(w, r, fullPath, "public, max-age=3600")
	})
}

// NewMux returns an http.Handler exposing the unified API, assets, replay files, ingest routes, and optional static SPA distDir.
// ve is the shared MP4 export manager (nil disables the video export routes).
func NewMux(svc *service.ReplayService, lib *library.Store, as *assets.Store, ing *ingest.Manager, ve *videoexport.Manager, distDir string) http.Handler {
	mux := http.NewServeMux()
	assetsHandler := NewAssetsHandler(as)
	replaysHandler := NewReplaysHandler(lib)

	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimLeft(strings.TrimPrefix(r.URL.Path, "/assets/"), "/")
		if !strings.HasPrefix(rel, "bundled/") && !strings.HasPrefix(rel, "local/") && !strings.HasPrefix(rel, "vlrr/") && !strings.HasPrefix(rel, "v2t/") && distDir != "" {
			clean := filepath.Clean(rel)
			if clean != "." && !strings.HasPrefix(clean, "..") {
				candidate := filepath.Join(distDir, "assets", clean)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					serveLocalFile(w, r, candidate, "public, max-age=3600")
					return
				}
			}
		}
		assetsHandler.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/assets/image/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimLeft(strings.TrimPrefix(r.URL.Path, "/api/assets/image/"), "/")
		r2 := r.Clone(r.Context())
		u2 := *r.URL
		u2.Path = "/assets/vlrr/" + rel
		r2.URL = &u2
		assetsHandler.ServeHTTP(w, r2)
	})
	mux.Handle("/replays/", replaysHandler)

	// GET /api/runtime used to answer here. It existed for the retired WebView
	// frontend, which needed the MyGo asset/replay protocol bases
	// (v2tasset://, v2treplay://); no current client reads it (the WASM viewer
	// and the native app resolve assets through /assets and /replays), so the
	// route and its dead protocol URLs are gone.

	mux.HandleFunc("GET /api/replays", func(w http.ResponseWriter, r *http.Request) {
		items, err := svc.ListReplays()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if items == nil {
			items = []library.ReplaySummary{}
		}
		writeJSON(w, http.StatusOK, items)
	})

	mux.HandleFunc("GET /api/replays/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := library.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		loaded, err := svc.LoadReplay(id)
		if err != nil {
			status := http.StatusNotFound
			if strings.Contains(err.Error(), "invalid") {
				status = http.StatusBadRequest
			}
			writeErr(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, loaded)
	})

	mux.HandleFunc("PUT /api/replays/{id}/title", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		id := r.PathValue("id")
		if err := library.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var payload struct {
			Title *string `json:"title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, "title payload is too large")
				return
			}
			writeErr(w, http.StatusBadRequest, "invalid JSON request")
			return
		}
		title := ""
		if payload.Title != nil {
			title = *payload.Title
		}
		res, err := svc.SetReplayTitle(id, title)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("DELETE /api/replays/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		id := r.PathValue("id")
		if err := library.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		res, err := svc.DeleteReplay(id)
		if err != nil {
			if errors.Is(err, service.ErrReplayNotFound) {
				writeErr(w, http.StatusNotFound, err.Error())
				return
			}
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /api/export/video/capabilities", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.GetVideoExportCapabilities())
	})

	mux.HandleFunc("POST /api/export/video/start", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var req service.VideoExportStartRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, "request is too large")
				return
			}
			writeErr(w, http.StatusBadRequest, "invalid JSON request")
			return
		}
		res, err := svc.StartVideoExport(req)
		if err != nil {
			writeExportErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("POST /api/export/video/{id}/frames", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		if ve == nil {
			writeErr(w, http.StatusServiceUnavailable, "video export is not available")
			return
		}
		count, err := strconv.Atoi(strings.TrimSpace(r.Header.Get("X-Frame-Count")))
		if err != nil || count < 1 || count > videoexport.MaxBatchFrames {
			writeErr(w, http.StatusBadRequest, "X-Frame-Count must be between 1 and 600")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, videoexport.MaxBatchBytes+1024*1024)
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, "frame batch is too large")
				return
			}
			writeErr(w, http.StatusBadRequest, "failed to read request body")
			return
		}
		res, err := ve.WriteFrames(r.PathValue("id"), payload, count)
		if err != nil {
			writeExportErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("POST /api/export/video/{id}/finish", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		res, err := svc.FinishVideoExport(r.PathValue("id"))
		if err != nil {
			writeExportErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("DELETE /api/export/video/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		if err := svc.CancelVideoExport(r.PathValue("id")); err != nil {
			writeExportErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/export/video/{id}/download", func(w http.ResponseWriter, r *http.Request) {
		if ve == nil {
			writeErr(w, http.StatusServiceUnavailable, "video export is not available")
			return
		}
		path, name, err := ve.DownloadPath(r.PathValue("id"))
		if err != nil {
			writeExportErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Disposition", attachmentDisposition(name))
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})

	mux.HandleFunc("POST /api/replays/import", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes)
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if strings.EqualFold(mediaType, "multipart/form-data") {
			if err := r.ParseMultipartForm(4 * 1024 * 1024); err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					writeErr(w, http.StatusRequestEntityTooLarge, "replay payload exceeds 64MB limit")
					return
				}
				writeErr(w, http.StatusBadRequest, "failed to parse upload")
				return
			}
			f, hdr, err := r.FormFile("file")
			if err != nil {
				writeErr(w, http.StatusBadRequest, "missing 'file' field")
				return
			}
			defer f.Close()
			raw, err := io.ReadAll(io.LimitReader(f, maxImportBytes+1))
			if err != nil {
				writeErr(w, http.StatusBadRequest, "failed to read file")
				return
			}
			if len(raw) > maxImportBytes {
				writeErr(w, http.StatusRequestEntityTooLarge, "replay payload exceeds 64MB limit")
				return
			}
			sum, err := svc.ImportReplayText(safeImportFilename(hdr.Filename), string(raw))
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, sum)
			return
		}

		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, "replay payload exceeds 64MB limit")
				return
			}
			writeErr(w, http.StatusBadRequest, "failed to read request body")
			return
		}
		if env, ok := parseImportEnvelope(rawBody); ok {
			name := safeImportFilename(env.filename)
			if env.contentBase64 != "" {
				sum, err := svc.ImportReplay(name, env.contentBase64)
				if err != nil {
					writeErr(w, http.StatusBadRequest, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, sum)
				return
			}
			sum, err := svc.ImportReplayText(name, string(env.data))
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, sum)
			return
		}

		// Allow direct raw replay JSON POST with X-Filename header.
		name := safeImportFilename(r.Header.Get("X-Filename"))
		sum, err := svc.ImportReplayText(name, string(rawBody))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, sum)
	})

	mux.HandleFunc("GET /api/assets/metadata", func(w http.ResponseWriter, r *http.Request) {
		meta, err := svc.GetAssetsMetadata()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, meta)
	})

	boards := tactical.NewBoardStore(svc.DataDir())

	mux.HandleFunc("GET /api/stratboards", func(w http.ResponseWriter, r *http.Request) {
		list, err := boards.List()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if list == nil {
			list = []tactical.StratBoardSummary{}
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("POST /api/stratboards", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
		var req struct {
			Title   string `json:"title"`
			MapKey  string `json:"mapKey"`
			MapName string `json:"mapName"`
			Side    string `json:"side"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid strat board JSON")
			return
		}
		board := tactical.NewStratBoard(req.Title, req.MapKey, req.MapName, req.Side)
		if err := boards.Save(board); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, board)
	})

	mux.HandleFunc("GET /api/stratboards/{id}", func(w http.ResponseWriter, r *http.Request) {
		board, err := boards.Load(r.PathValue("id"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeErr(w, http.StatusNotFound, "strat board not found")
				return
			}
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, board)
	})

	mux.HandleFunc("PUT /api/stratboards/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		id := r.PathValue("id")
		r.Body = http.MaxBytesReader(w, r.Body, 8*1024*1024)
		var board tactical.StratBoard
		if err := json.NewDecoder(r.Body).Decode(&board); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid strat board JSON")
			return
		}
		board.ID = id
		if err := boards.Save(&board); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, board)
	})

	mux.HandleFunc("DELETE /api/stratboards/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		if err := boards.Delete(r.PathValue("id")); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := session.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		data, err := svc.GetSession(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, data)
	})

	mux.HandleFunc("PUT /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		id := r.PathValue("id")
		if err := session.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8*1024*1024)
		var payload session.SessionData
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, "session payload exceeds 8MB limit")
				return
			}
			writeErr(w, http.StatusBadRequest, "invalid session JSON")
			return
		}
		saved, err := svc.SaveSession(id, payload)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, saved)
	})

	mux.HandleFunc("POST /api/ingest/rib", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON request")
			return
		}
		sum, err := svc.ImportRIBURL(r.Context(), req.URL)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, sum)
	})

	mux.HandleFunc("POST /api/ingest/vlr/inspect", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
		var reqBody struct {
			VlrURL string `json:"vlrUrl"`
			Legacy string `json:"vlr_url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON request")
			return
		}
		u := strings.TrimSpace(reqBody.VlrURL)
		if u == "" {
			u = strings.TrimSpace(reqBody.Legacy)
		}
		res, err := svc.InspectVLR(u)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /api/ingest/vrfs", func(w http.ResponseWriter, r *http.Request) {
		items, err := svc.ListLocalVRFs()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if items == nil {
			items = []ingest.LocalVRFItem{}
		}
		writeJSON(w, http.StatusOK, items)
	})

	mux.HandleFunc("POST /api/ingest/vod/jobs", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var reqBody ingest.StartVODJobRequest
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid VOD job JSON")
			return
		}
		if msg := validateVODJobRequest(reqBody); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
		job, err := svc.StartVODJob(reqBody)
		if err != nil {
			// The request is already known to be well formed, so what is left
			// is the machine's side: no writable data directory, no asset
			// catalogue, and so on.
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	mux.HandleFunc("POST /api/ingest/vod/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		id := r.PathValue("id")
		if err := session.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		job, err := svc.GetIngestJob(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		if job.Kind != ingest.KindVOD {
			// Cancelling a .vrf parse or a v2t extraction through the VOD route
			// would be a different operation: report the conflict, not a silent
			// success.
			writeErr(w, http.StatusConflict, "the job is not a VOD analysis")
			return
		}
		if err := svc.CancelVODJob(id); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Return the job as it is now: a running job is still finishing its
		// context check, so the client polls ListIngestJobs like the other
		// ingest routes. A finished job is a no-op and comes back unchanged.
		if current, getErr := svc.GetIngestJob(id); getErr == nil {
			job = current
		}
		writeJSON(w, http.StatusOK, job)
	})

	mux.HandleFunc("POST /api/ingest/vrf/open", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
		var reqBody struct {
			VRFKey string `json:"vrfKey"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON request")
			return
		}
		job, err := svc.StartLocalVRF(reqBody.VRFKey)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	mux.HandleFunc("POST /api/ingest/vrf/upload", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		if ing == nil {
			writeErr(w, http.StatusServiceUnavailable, "ingest manager unavailable")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, ingest.MaxVRFUploadBytes+1024*1024)
		if err := r.ParseMultipartForm(4 * 1024 * 1024); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeErr(w, http.StatusRequestEntityTooLarge, ".vrf file exceeds 256MB limit")
				return
			}
			writeErr(w, http.StatusBadRequest, "failed to parse .vrf upload")
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "missing 'file' field")
			return
		}
		defer f.Close()
		job, err := ing.UploadAndParseVRF(safeImportFilename(hdr.Filename), f)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	mux.HandleFunc("POST /api/assets/sync", func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOriginMutation(w, r) {
			return
		}
		if as == nil {
			writeErr(w, http.StatusServiceUnavailable, "asset store unavailable")
			return
		}
		updated, err := as.SyncFromValorantAPI(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
	})

	mux.HandleFunc("GET /api/ingest/jobs", func(w http.ResponseWriter, r *http.Request) {
		jobs, err := svc.ListIngestJobs()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if jobs == nil {
			jobs = []ingest.IngestJob{}
		}
		writeJSON(w, http.StatusOK, jobs)
	})

	mux.HandleFunc("GET /api/ingest/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := session.ValidateID(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		job, err := svc.GetIngestJob(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	distServed := false
	if distDir != "" {
		if info, err := os.Stat(distDir); err == nil && info.IsDir() {
			distServed = true
			fileSrv := http.FileServer(http.Dir(distDir))
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeErr(w, http.StatusNotFound, "API endpoint not found")
					return
				}
				reqPath := filepath.Clean(strings.TrimLeft(r.URL.Path, "/"))
				if reqPath != "." && !strings.HasPrefix(reqPath, ".."+string(filepath.Separator)) && reqPath != ".." {
					target := filepath.Join(distDir, reqPath)
					if st, err := os.Stat(target); err == nil && !st.IsDir() {
						fileSrv.ServeHTTP(w, r)
						return
					}
				}
				// SPA fallback for client routes (/ or /matches/xyz).
				indexPath := filepath.Join(distDir, "index.html")
				if _, err := os.Stat(indexPath); errors.Is(err, os.ErrNotExist) {
					http.NotFound(w, r)
					return
				}
				http.ServeFile(w, r, indexPath)
			})
		}
	}

	if !distServed {
		embSrv := newEmbeddedStaticHandler(embeddedStaticFS())
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeErr(w, http.StatusNotFound, "API endpoint not found")
				return
			}
			embSrv.ServeHTTP(w, r)
		})
	}

	return hostGuard(mux)
}

// hostGuard rejects spoofed Host headers from loopback clients for every route,
// not only mutations: a DNS-rebinding page must not be able to read replay
// lists, sessions or ingest metadata either. A server deliberately bound to a
// LAN address keeps working for genuine remote clients; mutations are still
// Origin-checked by allowSameOriginMutation.
func hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteIP, _, _ := net.SplitHostPort(r.RemoteAddr)
		if ip := net.ParseIP(remoteIP); ip != nil && ip.IsLoopback() && r.Host != "" && !isLoopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, "invalid host header")
			return
		}
		next.ServeHTTP(w, r)
	})
}
