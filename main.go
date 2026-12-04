package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/mcp"
	"github.com/sitne/vlreplay/internal/nativeui"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/scouting"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
	"github.com/sitne/vlreplay/internal/web"
)

// versionFile is the committed VERSION file, the single source of truth for
// the application version (see docs/release.md). Embedding it means every
// build — `go build`, `go run`, `mygo build` — reports the same version as the
// release tag, with no -ldflags required.
//
//go:embed VERSION
var versionFile string

// appVersionOverride lets the release workflow inject the version it derived
// from VERSION with `-ldflags "-X main.appVersionOverride=$ver"`, which also
// proves the asserted tag version and the embedded VERSION agree. It is empty
// in every normal build.
var appVersionOverride = ""

// appVersion is the version reported by `vlreplay --version`, the `--web`
// startup log, the MCP server (once wired) and the in-app updater.
var appVersion = func() string {
	if v := strings.TrimSpace(appVersionOverride); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	return strings.TrimSpace(versionFile)
}()

// versionString is the single line printed by `vlreplay --version`.
func versionString() string {
	return "vlreplay " + appVersion
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-version":
			fmt.Println(versionString())
			return
		case "mcp":
			paths := bootstrapPaths()
			if err := mcp.RunStdio(paths); err != nil {
				log.Fatal(err)
			}
			return
		case "scouting":
			if err := runScoutingCLI(os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return
		case "vod":
			os.Exit(runVODCLI(os.Args[2:], defaultVODCLIDeps()))
			return
		case "sync-assets":
			if err := runSyncAssetsCLI(os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	webMode := flag.Bool("web", false, "run as a standalone HTTP web server instead of the desktop app")
	addr := flag.String("addr", "127.0.0.1:8765", "HTTP listen address in --web mode")
	printVersion := flag.Bool("version", false, "print the vlreplay version and exit")

	// Desktop startup hooks (used by smoke tests and screenshot automation).
	replayID := flag.String("replay", "", "open the replay with this id at startup")
	seekMs := flag.Int64("t", 0, "seek to this global time (ms) at startup")
	drawerOpen := flag.Bool("drawer", false, "open the coaching drawer at startup")
	pickerTab := flag.String("picker", "", "open the picker at startup: library or import")
	exportOpen := flag.Bool("export", false, "open the video export dialog at startup")
	helpOpen := flag.Bool("help", false, "open the shortcut help at startup")
	paletteOpen := flag.Bool("palette", false, "open the command palette at startup")
	settingsOpen := flag.Bool("settings", false, "open the display settings at startup")
	detailOpen := flag.Bool("detail", false, "open the player detail at startup")
	flag.Parse()

	if *printVersion {
		fmt.Println(versionString())
		return
	}

	if *webMode {
		if err := runWebServer(*addr); err != nil {
			log.Fatal(err)
		}
		return
	}

	// Desktop: the native MyGo UI is the product. There is deliberately no
	// WebView fallback here; `--web` serves the embedded Go WASM browser build.
	paths := bootstrapPaths()
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	assets.NewStore(paths).StartBackgroundSync(bgCtx, 1*time.Second, 24*time.Hour)
	ingest.NewManager(paths).CleanupStaleUploads(7 * 24 * time.Hour)
	var vrfArg string
	for _, arg := range flag.Args() {
		if strings.EqualFold(filepath.Ext(arg), ".vrf") {
			vrfArg = arg
			break
		}
	}
	if err := nativeui.Run(paths, nativeui.LaunchOptions{
		AppVersion: appVersion,
		VRFPath:    vrfArg,
		ReplayID:   *replayID,
		SeekMs:     *seekMs,
		Drawer:     *drawerOpen,
		PickerTab:  *pickerTab,
		Export:     *exportOpen,
		Help:       *helpOpen,
		Palette:    *paletteOpen,
		Settings:   *settingsOpen,
		Detail:     *detailOpen,
	}); err != nil {
		log.Fatal(err)
	}
}

// userDataDir resolves %APPDATA%\vlreplay without creating it. The legacy
// data migration must run before the directory exists, so the desktop entry
// point deliberately does not call mygo's PathUserData (which does an
// os.MkdirAll on first use).
func userDataDir() string {
	appData, err := mygo.App.Path(mygo.PathAppData)
	if err != nil {
		log.Printf("warning: failed to resolve the application data directory: %v", err)
		return ""
	}
	if strings.TrimSpace(appData) == "" {
		return ""
	}
	return filepath.Join(appData, "vlreplay")
}

// bootstrapPaths is the shared entry-point bootstrap for the desktop app,
// `--web`, `mcp` and `scouting`: it resolves the shared data/asset paths,
// migrates pre-rebrand user data from %APPDATA%\v2t and %APPDATA%\v2t-go, and
// only then creates the vlreplay data directory.
func bootstrapPaths() config.Paths {
	mygo.App.SetName("vlreplay")
	paths := config.Resolve(userDataDir())
	res := config.MigrateLegacyDataDir(paths.DataDir)
	if res.Migrated() {
		log.Printf("migrated legacy user data into %s: renamed=%v copied=%d skipped=%d sources=%v", paths.DataDir, res.Renamed, res.Copied, res.Skipped, res.Sources)
	}
	if res.Err != nil {
		log.Printf("warning: legacy user data migration incomplete: %v", res.Err)
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		log.Printf("warning: failed to create the user data directory %s: %v", paths.DataDir, err)
	}
	return paths
}

// runWebServer serves the embedded Pure Go + WASM web viewer and the shared
// HTTP API (`--web` mode). Returning an error instead of calling log.Fatal
// ensures deferred cleanup (such as exportsMgr.Shutdown) always runs.
func runWebServer(addr string) error {
	paths := bootstrapPaths()
	libStore := library.NewStore(paths)
	assetStore := assets.NewStore(paths)
	syncCtx, syncCancel := context.WithCancel(context.Background())
	defer syncCancel()
	assetStore.StartBackgroundSync(syncCtx, 1*time.Second, 24*time.Hour)
	sessionStore := session.NewStore(paths.DataDir)
	ingestMgr := ingest.NewManager(paths)
	ingestMgr.CleanupStaleUploads(7 * 24 * time.Hour)
	exportsMgr := videoexport.NewManager(filepath.Join(paths.DataDir, "exports"))
	exportsMgr.CleanupStale()
	defer exportsMgr.Shutdown()

	svc := service.NewReplayService(paths, libStore, assetStore, sessionStore, ingestMgr, exportsMgr, "web", appVersion, nil, nil)
	mux := web.NewMux(svc, libStore, assetStore, ingestMgr, exportsMgr, "")

	log.Printf("vlreplay %s web server listening at http://%s (embedded Go WASM frontend)", appVersion, addr)
	log.Printf("data: dir=%s local_assets=%s", paths.DataDir, paths.LocalAssetsDir)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func runScoutingCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vlreplay scouting <analyze|inspect|lint|export> [flags]")
	}
	paths := bootstrapPaths()
	lib := library.NewStore(paths)
	ast := assets.NewStore(paths)
	loadBundle := func(id string) (*replay.Bundle, error) {
		loaded, err := lib.LoadReplay(id)
		if err != nil {
			return nil, err
		}
		meta, _ := ast.GetMetadata()
		return replay.Load(loaded, meta)
	}
	switch args[0] {
	case "analyze":
		fs := flag.NewFlagSet("analyze", flag.ContinueOnError)
		id := fs.String("replay", "", "replay ID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		b, err := loadBundle(*id)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(scouting.Analyze(b))
	case "inspect":
		fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
		id := fs.String("replay", "", "replay ID")
		round := fs.Int("round", 1, "1-based round number")
		fromSec := fs.Float64("from", 0, "start seconds after buyEnd")
		toSec := fs.Float64("to", 15, "end seconds after buyEnd")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		b, err := loadBundle(*id)
		if err != nil {
			return err
		}
		res, err := scouting.InspectRound(b, *round, *fromSec, *toSec)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	case "lint":
		fs := flag.NewFlagSet("lint", flag.ContinueOnError)
		id := fs.String("replay", "", "optional replay ID")
		file := fs.String("file", "", "report markdown path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		raw, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		var an *scouting.Analysis
		if *id != "" {
			if b, err := loadBundle(*id); err == nil {
				an = scouting.Analyze(b)
			}
		}
		issues := scouting.LintReport(string(raw), an)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(issues)
		if len(issues) > 0 {
			return fmt.Errorf("lint found %d issue(s)", len(issues))
		}
		return nil
	case "export":
		fs := flag.NewFlagSet("export", flag.ContinueOnError)
		file := fs.String("file", "", "report markdown path")
		outDir := fs.String("out", "scouting-export", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		raw, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		mdPath, zipPath, err := scouting.ExportBundle(string(raw), filepath.Dir(*file), *outDir)
		if err != nil {
			return err
		}
		fmt.Printf("standalone: %s\nnotion_zip: %s\n", mdPath, zipPath)
		return nil
	default:
		return fmt.Errorf("unknown scouting subcommand: %s", args[0])
	}
}

func runSyncAssetsCLI(args []string) error {
	fs := flag.NewFlagSet("sync-assets", flag.ContinueOnError)
	outDir := fs.String("out", "", "target directory to write maps/agents/weapons JSON and PNG images")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*outDir) == "" {
		return errors.New("usage: vlreplay sync-assets --out <dir>")
	}
	absOut, err := filepath.Abs(*outDir)
	if err != nil {
		return err
	}
	store := assets.NewStore(config.Paths{
		DataDir:        filepath.Dir(absOut),
		LocalAssetsDir: absOut,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	updated, err := store.SyncFromValorantAPI(ctx)
	if err != nil {
		return err
	}
	log.Printf("vlreplay sync-assets: completed (updated=%v, dir=%s)", updated, absOut)
	return nil
}
