package nativeui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/updater"
)

type updateState struct {
	checking    bool
	downloading bool
	syncingData bool
	info        *updater.ReleaseInfo
	progress    updater.DownloadProgress
	cancel      context.CancelFunc
	lastError   string
	launched    bool
	// quitting is set once the app hands the process over to the installer, so
	// a second click or a late result cannot start the download again.
	quitting bool
}

// updateExitDelay is how long the app keeps its window after the installer has
// started before it ends the process. The installer is already running (Start
// returned), but it needs a moment to unpack and draw its own window: exiting
// instantly would leave the user looking at an empty desktop after pressing
// 更新, and a crash-look on a working update is worse than half a second of
// waiting. It is a variable so tests never sleep.
var updateExitDelay = 600 * time.Millisecond

// checkAppUpdate queries GitHub Releases in the background for a newer
// versioned vlreplay release. When manual is true, "already up to date" or
// errors are surfaced as a toast.
func (a *App) checkAppUpdate(manual bool) {
	if a.update.checking || a.update.downloading {
		return
	}
	a.update.checking = true
	curVer := a.appVersion
	a.spawnUIJob(func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		info, err := updater.CheckLatest(ctx, curVer)
		return func() {
			a.update.checking = false
			if err != nil {
				if manual {
					a.notifyWarning("更新の確認に失敗しました", err.Error())
				}
				return
			}
			a.update.info = info
			if info != nil && info.AuthRequiredToView {
				if manual {
					if info.HTMLURL != "" {
						_ = openExternalURL(a, info.HTMLURL)
					}
					a.notifyInfo("リリースページをブラウザで開きました", "Private リポジトリのため、自動確認には gh ログインまたは GITHUB_TOKEN が必要です")
				}
				return
			}
			if info != nil && info.HasUpdate {
				a.notifyInfo(
					fmt.Sprintf("新しいバージョン %s があります", info.LatestTag),
					"インストーラーをダウンロードして起動できます",
				)
			} else if manual {
				ver := strings.TrimSpace(curVer)
				if ver == "" {
					ver = "dev"
				}
				a.notifyInfo("最新バージョンです", fmt.Sprintf("現在: %s", ver))
			}
		}
	})
}

// installAppUpdate downloads the latest Windows setup installer (with mandatory
// SHA-256 verification, Authenticode when signed, and live progress reporting)
// and launches it. An unsigned installer is allowed only after SHA-256 matched
// unless VLREPLAY_REQUIRE_AUTHENTICODE=1.
//
// A successful launch ends the app (finishAppUpdate): the setup has to replace
// vlreplay.exe, and a running copy is exactly what made the installer show its
// "セットアップはすべてのアプリケーションを自動的に終了することができませんでした"
// dialog. The installer restarts the app when it finishes.
func (a *App) installAppUpdate() {
	info := a.update.info
	if info == nil || !info.HasUpdate || a.update.downloading || a.update.quitting {
		return
	}
	if info.InstallerURL == "" && info.InstallerAPIURL == "" {
		if info.HTMLURL != "" {
			_ = openExternalURL(a, info.HTMLURL)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	a.update.downloading = true
	a.update.cancel = cancel
	a.update.lastError = ""
	a.update.launched = false
	a.update.progress = updater.DownloadProgress{Stage: "checksum", Total: -1}
	a.spawnUIJob(func() func() {
		defer cancel()
		_, err := updater.DownloadAndLaunchWithProgress(ctx, info, func(p updater.DownloadProgress) {
			a.deferToUI(func() {
				if a.update.downloading {
					a.update.progress = p
				}
			})
		})
		return func() { a.finishAppUpdate(err) }
	})
}

// finishAppUpdate applies the result of the download-and-launch job on the UI
// thread.
//
// On failure the app keeps running and shows the error: exiting on a failed
// launch would leave the user with neither the app nor an installer, which is
// precisely the "silently did nothing" behaviour this path must not have. On
// success the process is handed over to the setup.
func (a *App) finishAppUpdate(err error) {
	a.update.downloading = false
	a.update.cancel = nil
	if err != nil {
		if errors.Is(err, context.Canceled) {
			a.notifyInfo("アップデートをキャンセルしました", "")
			return
		}
		a.update.lastError = err.Error()
		a.notifyError("アップデートに失敗しました", err.Error())
		return
	}
	a.update.launched = true
	a.notifyInfo("インストーラーを起動しました", "このアプリはまもなく終了します。インストール完了後に自動で起動し直します。")
	a.quitForUpdate()
}

// quitForUpdate stops the app's own background work, saves the app state and
// ends the process, so the running setup finds no vlreplay.exe to close.
//
// The order matters. The setup was started before this runs, so its Install
// step must not hit a half-alive app: exports.Shutdown (through shutdown) kills
// the ffmpeg children and removes their partial files, and saveNativeState
// writes the state now because os.Exit skips Run's deferred shutdown. The exit
// itself is deferred by updateExitDelay so the handoff notice is painted and
// the setup gets its window up first.
//
// It runs on the UI thread, which is the only thread that mutates update.*.
func (a *App) quitForUpdate() {
	if a.update.quitting {
		return
	}
	a.update.quitting = true
	a.saveNativeState()
	a.shutdown()
	// A timer, not time.Sleep: the wait happens off the UI thread (the arch lint
	// bans sleeping in nativeui production code), and an updateExitDelay of zero
	// in a test fires at once.
	timer := time.NewTimer(updateExitDelay)
	go func() {
		defer timer.Stop()
		<-timer.C
		a.exitApp(0)
	}()
}

// cancelAppUpdate cancels an in-flight update download.
func (a *App) cancelAppUpdate() {
	if a.update.cancel != nil {
		a.update.cancel()
	}
}

// updateButtonLabel returns the header update button's live label. The badge
// names the object and, when there is one, the version rather than a bare verb
// (F-37): "v0.4.0 が利用可能" is more informative than "更新あり".
func (a *App) updateButtonLabel() string {
	if a.update.info == nil {
		return "アプリ更新"
	}
	if !a.update.downloading {
		tag := strings.TrimSpace(a.update.info.LatestTag)
		if tag == "" {
			return "アプリを更新"
		}
		return fmt.Sprintf("%s が利用可能", tag)
	}
	p := a.update.progress
	if p.Stage == "downloading" && p.Total > 0 {
		pct := int(math.Round(float64(p.Downloaded) * 100 / float64(p.Total)))
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("アプリ更新中 %d%%", pct)
	}
	switch p.Stage {
	case "checksum":
		return "検証準備中..."
	case "verifying":
		return "検証中..."
	case "launching":
		return "起動中..."
	default:
		return "アプリ更新中..."
	}
}

// updateProgressText returns a clear human-readable status line for the active
// update stage and byte count.
func updateProgressText(tag string, p updater.DownloadProgress) string {
	prefix := "最新版"
	if strings.TrimSpace(tag) != "" {
		prefix = tag
	}
	switch p.Stage {
	case "checksum":
		return fmt.Sprintf("%s を更新中 — チェックサム (SHA256SUMS.txt) を取得しています...", prefix)
	case "downloading":
		if p.Total > 0 {
			pct := float64(p.Downloaded) * 100 / float64(p.Total)
			if pct > 100 {
				pct = 100
			}
			return fmt.Sprintf("%s をダウンロード中 — %.1f / %.1f MB (%.0f%%)",
				prefix, float64(p.Downloaded)/(1024*1024), float64(p.Total)/(1024*1024), pct)
		}
		if p.Downloaded > 0 {
			return fmt.Sprintf("%s をダウンロード中 — %.1f MB", prefix, float64(p.Downloaded)/(1024*1024))
		}
		return fmt.Sprintf("%s のダウンロードを開始しています...", prefix)
	case "verifying":
		return fmt.Sprintf("%s を検証中 — SHA-256 ハッシュを確認しています...", prefix)
	case "launching":
		return fmt.Sprintf("%s のインストーラーを起動しています...", prefix)
	default:
		return fmt.Sprintf("%s を更新中...", prefix)
	}
}

// updateStatusBanner renders a live progress bar while downloading an update,
// a clear actionable error bar on failure, or a confirmation bar once the
// installer has launched.
func (a *App) updateStatusBanner(c *ui.Context) {
	t := a.theme
	tag := ""
	htmlURL := ""
	if a.update.info != nil {
		tag = a.update.info.LatestTag
		htmlURL = a.update.info.HTMLURL
	}

	switch {
	case a.update.downloading:
		p := a.update.progress
		msg := updateProgressText(tag, p)
		frac := float32(-1)
		switch p.Stage {
		case "downloading":
			if p.Total > 0 {
				f := float64(p.Downloaded) / float64(p.Total)
				if f < 0 {
					f = 0
				}
				if f > 1 {
					f = 1
				}
				frac = float32(f)
			}
		case "verifying", "launching":
			frac = 1
		}
		ui.Column(c).FillWidth().Padding(spaceS, spaceM).Gap(spaceXS).
			Background(t.Surface).Border(1, t.Accent.Alpha(0.5)).Radius(8).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, msg).FontSize(fontSizeSmall).Bold().TextColor(t.Text).Grow(1)
				if ui.Button(c.Key("update-cancel"), "キャンセル").
					FontSize(fontSizeMeta).Padding(spaceXS, spaceM).Clicked() {
					a.cancelAppUpdate()
					c.Invalidate()
				}
			})
			ui.Box(c).FillWidth().Height(6).Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, t.Border, 3)
				if frac >= 0 {
					w := r.W * frac
					if w > 0 {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, t.Accent, 3)
					}
					return
				}
				// Indeterminate sweep animation so the UI never looks frozen.
				pt.AnimationFrame()
				phase := math.Mod(float64(pt.Now().UnixMilli())/1200.0, 1.0)
				barW := r.W * 0.28
				x := r.X + float32(phase)*(r.W+barW) - barW
				pt.Clip(r, 3, func() {
					pt.Fill(ui.Rect{X: x, Y: r.Y, W: barW, H: r.H}, t.Accent, 3)
				})
			})
		})

	case a.update.lastError != "":
		ui.Row(c).FillWidth().Padding(spaceS, spaceM).Gap(spaceS).AlignItems(ui.Center).
			Background(t.Surface).Border(1, t.Danger.Alpha(0.6)).Radius(8).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "アップデートに失敗しました").FontSize(fontSizeSmall).Bold().TextColor(t.Danger)
				ui.Text(c, a.update.lastError).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			})
			if ui.Button(c.Key("update-retry"), "再試行").FontSize(fontSizeMeta).Padding(spaceXS, spaceM).Clicked() {
				a.installAppUpdate()
				c.Invalidate()
			}
			if htmlURL != "" {
				if ui.Button(c.Key("update-open-release"), "リリースページを開く").FontSize(fontSizeMeta).Padding(spaceXS, spaceM).Clicked() {
					_ = openExternalURL(a, htmlURL)
				}
			}
			if ui.Button(c.Key("update-err-close"), "閉じる").FontSize(fontSizeMeta).Padding(spaceXS, spaceS).Clicked() {
				a.update.lastError = ""
				c.Invalidate()
			}
		})

	case a.update.launched:
		ui.Row(c).FillWidth().Padding(spaceS, spaceM).Gap(spaceS).AlignItems(ui.Center).
			Background(t.Surface).Border(1, t.Accent.Alpha(0.5)).Radius(8).Children(func() {
			ui.Textf(c, "%s のインストーラーを起動しました。アプリを終了してインストーラーに引き継ぎます。インストール完了後に vlreplay が自動で起動し直します。", tag).
				FontSize(fontSizeSmall).TextColor(t.Text).Grow(1)
			if ui.Button(c.Key("update-launched-close"), "閉じる").FontSize(fontSizeMeta).Padding(spaceXS, spaceS).Clicked() {
				a.update.launched = false
				c.Invalidate()
			}
		})
	}
}

// syncGameDataNow manually refreshes VALORANT maps/agents/weapons JSON and PNG
// images from valorant-api.com (useful right after a new VALORANT patch).
func (a *App) syncGameDataNow() {
	if a.update.syncingData || a.assets == nil {
		return
	}
	a.update.syncingData = true
	a.notifyInfo("ゲームデータを更新中...", "valorant-api.com から最新アセットを確認しています")
	a.spawnUIJob(func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		updated, err := a.assets.SyncFromValorantAPI(ctx)
		meta, _ := a.assets.Reload()
		return func() {
			a.update.syncingData = false
			if meta != nil {
				a.setMeta(meta)
			}
			if err != nil {
				a.notifyWarning("ゲームデータの更新に失敗しました", err.Error())
				return
			}
			if updated {
				a.notifyInfo("ゲームデータを更新しました", "最新のマップ・エージェント・武器アセットを反映しました")
			} else {
				a.notifyInfo("ゲームデータは最新です", "新しい VALORANT パッチはありませんでした")
			}
		}
	})
}

func (a *App) spawnUIJob(work func() func()) {
	a.bgPending.Add(1)
	run := a.runBackground
	if run == nil {
		run = func(fn func()) { go fn() }
	}
	run(func() {
		defer a.bgPending.Add(-1)
		if apply := work(); apply != nil {
			a.deferToUI(apply)
		}
	})
}

func openExternalURL(a *App, target string) error {
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return fmt.Errorf("refusing to open non-https URL: %q", target)
	}
	safe := u.String()
	if a != nil && a.openPath != nil {
		return a.openPath(safe)
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", safe).Start()
	case "darwin":
		return exec.Command("open", safe).Start()
	default:
		return exec.Command("xdg-open", safe).Start()
	}
}
