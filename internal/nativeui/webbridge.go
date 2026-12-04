package nativeui

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/web"
)

// webBridge lazily starts an in-process HTTP server serving the embedded
// Astral Drift Go WASM web viewer on localhost so desktop users can open the
// browser UI (or copy a team-sharing URL) in one click without CLI flags.
type webBridge struct {
	mu      sync.Mutex
	srv     *http.Server
	baseURL string
}

func (b *webBridge) ensureStarted(a *App) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.baseURL != "" {
		return b.baseURL, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("ローカル Web サーバーを起動できません: %w", err)
	}
	libStore := library.NewStore(a.paths)
	ingestMgr := ingest.NewManager(a.paths)
	mux := web.NewMux(a.svc, libStore, a.assets, ingestMgr, a.exports, "")
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	b.srv = srv
	b.baseURL = "http://" + ln.Addr().String()
	go func() {
		_ = srv.Serve(ln)
	}()
	return b.baseURL, nil
}

func (b *webBridge) close() {
	b.mu.Lock()
	srv := b.srv
	b.srv = nil
	b.baseURL = ""
	b.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// openWebUI starts the embedded Astral Drift Web UI server (if not running yet)
// and opens it in the user's default browser, deep-linking to the currently
// open replay and playback timestamp when available.
func (a *App) openWebUI() {
	base, err := a.webBridge.ensureStarted(a)
	if err != nil {
		a.notifyError("Web UI を起動できませんでした", err.Error())
		return
	}
	target := base + "/"
	if a.rep != nil && a.rep.id != "" {
		q := url.Values{}
		q.Set("replay", a.rep.id)
		if a.rep.tMs > 0 {
			q.Set("t", fmt.Sprintf("%d", int64(a.rep.tMs)))
		}
		target = base + "/?" + q.Encode()
	}
	if err := openExternalURL(a, target); err != nil {
		a.notifyWarning("ブラウザを開けませんでした", target)
		return
	}
	a.notifyInfo("Web UI をブラウザで開きました", target)
}

func openExternalURL(a *App, target string) error {
	if a.openPath != nil {
		return a.openPath(target)
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	case "darwin":
		return exec.Command("open", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}
