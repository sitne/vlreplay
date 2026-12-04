package nativeui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
)

func TestOpenWebUIServesEmbeddedViewer(t *testing.T) {
	tmp := t.TempDir()
	a := New(config.Paths{
		DataDir:        tmp,
		LocalAssetsDir: tmp,
	})
	defer a.webBridge.close()

	var opened string
	a.openPath = func(target string) error {
		opened = target
		return nil
	}
	a.openWebUI()
	if !strings.HasPrefix(opened, "http://127.0.0.1:") {
		t.Fatalf("expected localhost URL, got %q", opened)
	}
	resp, err := http.Get(opened)
	if err != nil {
		t.Fatalf("GET %s: %v", opened, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}
