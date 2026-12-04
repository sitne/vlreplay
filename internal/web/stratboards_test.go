package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sitne/vlreplay/internal/tactical"
)

func TestStratBoardsHTTPAPI(t *testing.T) {
	srv := newImportTestEnv(t).mux

	// 1. Create a board via POST /api/stratboards
	body := bytes.NewBufferString(`{"title":"Ascent A Exec","mapKey":"ascent","mapName":"Ascent","side":"attack"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/stratboards", body)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/stratboards = %d: %s", rec.Code, rec.Body.String())
	}
	var created tactical.StratBoard
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.ID == "" || created.Title != "Ascent A Exec" {
		t.Fatalf("created = %+v", created)
	}

	// 2. List boards via GET /api/stratboards
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stratboards", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/stratboards = %d", rec.Code)
	}
	var list []tactical.StratBoardSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err=%v", list, err)
	}

	// 3. Update board with a token via PUT /api/stratboards/{id}
	created.Steps[0].AddToken(tactical.BoardToken{Kind: tactical.TokenSmoke, X: 100, Y: 200})
	putRaw, _ := json.Marshal(created)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/stratboards/"+created.ID, bytes.NewReader(putRaw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/stratboards/%s = %d: %s", created.ID, rec.Code, rec.Body.String())
	}

	// 4. Read back via GET /api/stratboards/{id}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stratboards/"+created.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/stratboards/%s = %d", created.ID, rec.Code)
	}
	var loaded tactical.StratBoard
	if err := json.Unmarshal(rec.Body.Bytes(), &loaded); err != nil || len(loaded.Steps[0].Tokens) != 1 {
		t.Fatalf("loaded = %+v, err=%v", loaded, err)
	}

	// 5. Delete via DELETE /api/stratboards/{id}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/stratboards/"+created.ID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/stratboards/%s = %d", created.ID, rec.Code)
	}
}
