package web

// Tests for the VOD analysis ingest routes: the JSON contract of
// POST /api/ingest/vod/jobs, its 400/500 answers, and
// POST /api/ingest/vod/jobs/{id}/cancel's 400/404/409/200 answers.
//
// The manager under test is the real internal/ingest one, so a queued job goes
// through the same bookkeeping the app uses. Its pipeline goroutine is never
// reached in a meaningful way: the test Paths carry no asset catalogue, so
// vodpipeline.Run fails at its metadata check immediately instead of touching
// the network or installing tools.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

type vodTestEnv struct {
	mux   http.Handler
	svc   *service.ReplayService
	ing   *ingest.Manager
	paths config.Paths
}

// newVODTestEnv builds the web mux over a real ingest manager rooted in a temp
// data directory.
func newVODTestEnv(t *testing.T) vodTestEnv {
	t.Helper()
	tmp := t.TempDir()
	paths := config.Paths{
		DataDir:        filepath.Join(tmp, "data"),
		V2TLibraryDir:  filepath.Join(tmp, "v2t"),
		VLRRReplaysDir: filepath.Join(tmp, "vlrr"),
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	lib := library.NewStore(paths)
	exports := videoexport.NewManager(filepath.Join(paths.DataDir, "exports"))
	t.Cleanup(exports.Shutdown)
	ing := ingest.NewManager(paths)
	svc := service.NewReplayService(paths, lib, nil, session.NewStore(paths.DataDir),
		ing, exports, "web", "test", nil, nil)
	return vodTestEnv{
		mux:   NewMux(svc, lib, nil, ing, exports, ""),
		svc:   svc,
		ing:   ing,
		paths: paths,
	}
}

// postVODJob posts body to the VOD job route.
func postVODJob(t *testing.T, env vodTestEnv, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/vod/jobs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)
	return rr
}

// postVODCancel posts to the cancel route for id.
func postVODCancel(t *testing.T, env vodTestEnv, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost,
		"/api/ingest/vod/jobs/"+id+"/cancel", nil)
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)
	return rr
}

// decodeJob decodes an IngestJob response, failing on a non-200 status.
func decodeJob(t *testing.T, rr *httptest.ResponseRecorder) ingest.IngestJob {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	var job ingest.IngestJob
	if err := json.Unmarshal(rr.Body.Bytes(), &job); err != nil {
		t.Fatalf("body is not an ingest job: %v (%q)", err, rr.Body.String())
	}
	return job
}

// TestVODJobRouteStartsJob checks the success path: the StartVODJobRequest JSON
// is queued as a local VOD analysis, the response is the job the manager holds,
// and a title the client gave is kept.
func TestVODJobRouteStartsJob(t *testing.T) {
	env := newVODTestEnv(t)
	body := `{"vodUrl":"https://www.youtube.com/watch?v=abc123","startSec":90,` +
		`"endSec":300,"fps":2,"mapName":"ascent","title":"決勝 Lotus"}`
	rr := postVODJob(t, env, body)
	job := decodeJob(t, rr)

	if job.Kind != ingest.KindVOD {
		t.Errorf("kind = %q, want %q", job.Kind, ingest.KindVOD)
	}
	if !strings.HasPrefix(job.JobID, "vod_") {
		t.Errorf("jobId = %q, want the manager's vod_ prefix", job.JobID)
	}
	if job.Title != "決勝 Lotus" {
		t.Errorf("title = %q, want the request's title", job.Title)
	}
	if job.ReplayID == "" {
		t.Error("the job carries no replayId; the client cannot open the result")
	}
	if job.UpdatedAt == "" {
		t.Error("the job carries no updatedAt")
	}

	// The manager really holds the job, so GET /api/ingest/jobs lists it.
	jobs, err := env.svc.ListIngestJobs()
	if err != nil {
		t.Fatalf("ListIngestJobs: %v", err)
	}
	if len(jobs) != 1 || jobs[0].JobID != job.JobID {
		t.Fatalf("ingest jobs = %+v, want the one just started", jobs)
	}
}

// TestVODJobRouteAcceptsVLROster pins the roster field of the JSON contract:
// an API client that inspected the match page can post the map's players (the
// key StartVODJobRequest.Players uses) and the job still starts. The roster is
// what the pipeline's detector needs; a request without it is accepted here but
// fails later with vodanalyze.ErrNoAgents, exactly as the job classifies it.
func TestVODJobRouteAcceptsVLROster(t *testing.T) {
	env := newVODTestEnv(t)
	body := `{"vodUrl":"https://www.youtube.com/watch?v=abc123","startSec":90,` +
		`"endSec":300,"fps":2,"mapName":"ascent",` +
		`"players":[{"name":"a1","team":"A","agent":"jett"},{"name":"b1","team":"B","agent":"sova"}]}`
	job := decodeJob(t, postVODJob(t, env, body))
	if job.Kind != ingest.KindVOD {
		t.Errorf("kind = %q, want %q", job.Kind, ingest.KindVOD)
	}
}

// TestVODJobRouteDerivesTitle checks the manager's default title reaches the
// client: an empty title becomes "<map> <start>–<end>".
func TestVODJobRouteDerivesTitle(t *testing.T) {
	env := newVODTestEnv(t)
	rr := postVODJob(t, env, `{"vodUrl":"https://youtu.be/abc12345678",`+
		`"startSec":90,"endSec":300,"mapName":"ascent"}`)
	job := decodeJob(t, rr)
	if want := "ascent 1:30–5:00"; job.Title != want {
		t.Errorf("title = %q, want %q", job.Title, want)
	}
}

// TestVODJobRouteAcceptsDefaultFPS pins fps's zero value: leaving it out means
// the pipeline default, not a bad request.
func TestVODJobRouteAcceptsDefaultFPS(t *testing.T) {
	env := newVODTestEnv(t)
	rr := postVODJob(t, env, `{"vodUrl":"https://youtu.be/abc12345678",`+
		`"startSec":0,"endSec":60,"mapName":"lotus"}`)
	if job := decodeJob(t, rr); job.Kind != ingest.KindVOD {
		t.Errorf("kind = %q, want %q", job.Kind, ingest.KindVOD)
	}
}

// TestVODJobRouteRejectsBadRequests checks every client-side failure answers
// 400 with {"error": ...} and queues nothing.
func TestVODJobRouteRejectsBadRequests(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"not json", `{"vodUrl":`, "invalid VOD job JSON"},
		{"missing URL", `{"startSec":0,"endSec":60,"mapName":"ascent"}`, "vodUrl is required"},
		{"blank URL", `{"vodUrl":"  ","startSec":0,"endSec":60,"mapName":"ascent"}`, "vodUrl is required"},
		{"missing range", `{"vodUrl":"https://youtu.be/abc12345678","mapName":"ascent"}`, "endSec > startSec"},
		{"inverted range", `{"vodUrl":"https://youtu.be/abc12345678","startSec":300,"endSec":90,"mapName":"ascent"}`, "endSec > startSec"},
		{"empty range", `{"vodUrl":"https://youtu.be/abc12345678","startSec":90,"endSec":90,"mapName":"ascent"}`, "endSec > startSec"},
		{"negative start", `{"vodUrl":"https://youtu.be/abc12345678","startSec":-1,"endSec":90,"mapName":"ascent"}`, "endSec > startSec"},
		{"fps too high", `{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60,"fps":9,"mapName":"ascent"}`, "fps must be between 1 and 5"},
		{"fps too low", `{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60,"fps":0.5,"mapName":"ascent"}`, "fps must be between 1 and 5"},
		{"missing map", `{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60}`, "mapName is required"},
		{"blank map", `{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60,"mapName":" "}`, "mapName is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newVODTestEnv(t)
			rr := postVODJob(t, env, tc.body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rr.Code, rr.Body.String())
			}
			var errBody struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &errBody); err != nil {
				t.Fatalf("error body is not JSON: %v (%q)", err, rr.Body.String())
			}
			if !strings.Contains(errBody.Error, tc.want) {
				t.Errorf("error = %q, want it to contain %q", errBody.Error, tc.want)
			}
			jobs, err := env.svc.ListIngestJobs()
			if err != nil {
				t.Fatalf("ListIngestJobs: %v", err)
			}
			if len(jobs) != 0 {
				t.Errorf("a rejected request queued %d jobs: %+v", len(jobs), jobs)
			}
		})
	}
}

// TestVODJobCancelRouteCancelsTheJob checks a started analysis can be cancelled
// through the route and the response is the job's current state.
func TestVODJobCancelRouteCancelsTheJob(t *testing.T) {
	env := newVODTestEnv(t)
	started := decodeJob(t, postVODJob(t, env,
		`{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60,"mapName":"ascent"}`))

	rr := postVODCancel(t, env, started.JobID)
	job := decodeJob(t, rr)
	if job.JobID != started.JobID {
		t.Errorf("jobId = %q, want %q", job.JobID, started.JobID)
	}
	if job.Kind != ingest.KindVOD {
		t.Errorf("kind = %q, want %q", job.Kind, ingest.KindVOD)
	}
}

// TestVODJobCancelRouteErrors checks the cancel route's 400/404/409 answers.
func TestVODJobCancelRouteErrors(t *testing.T) {
	env := newVODTestEnv(t)

	// 400: an id the job store would never hold.
	if rr := postVODCancel(t, env, "bad%20id"); rr.Code != http.StatusBadRequest {
		t.Errorf("invalid id: status = %d, want 400: %s", rr.Code, rr.Body.String())
	}

	// 404: a well-formed id nobody knows.
	rr := postVODCancel(t, env, "vod_99_doesnotexist")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("unknown id: status = %d, want 404: %s", rr.Code, rr.Body.String())
	}
	if !json.Valid(rr.Body.Bytes()) || !strings.Contains(rr.Body.String(), "error") {
		t.Errorf("404 body = %q, want a JSON error", rr.Body.String())
	}

	// 409: cancelling another kind of ingest job through the VOD route.
	vrfJob, err := env.ing.UploadAndParseVRF("match.vrf",
		strings.NewReader("pretend this is a VALORANT replay"))
	if err != nil {
		t.Fatalf("UploadAndParseVRF: %v", err)
	}
	rr = postVODCancel(t, env, vrfJob.JobID)
	if rr.Code != http.StatusConflict {
		t.Fatalf("vrf job: status = %d, want 409: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "not a VOD analysis") {
		t.Errorf("409 body = %q, want the conflict reason", rr.Body.String())
	}
}

// TestVODJobRouteRejectsCrossOriginMutations keeps the shared mutation guard in
// front of the new route: a foreign Origin is refused before anything is queued.
func TestVODJobRouteRejectsCrossOriginMutations(t *testing.T) {
	env := newVODTestEnv(t)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/vod/jobs",
		strings.NewReader(`{"vodUrl":"https://youtu.be/abc12345678","startSec":0,"endSec":60,"mapName":"ascent"}`))
	req.Header.Set("Origin", "http://evil.example")
	rr := httptest.NewRecorder()
	env.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rr.Code, rr.Body.String())
	}
	if jobs, _ := env.svc.ListIngestJobs(); len(jobs) != 0 {
		t.Errorf("a cross-origin request queued %d jobs", len(jobs))
	}
}
