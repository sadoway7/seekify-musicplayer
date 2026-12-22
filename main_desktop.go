//go:build desktop

// Seekify desktop entrypoint (Wails v3). Startup order is load-bearing:
// chdir into writable %APPDATA%\Seekify so every relative path the server
// uses (data/, .env) lands there; first-run folder picker if no library is
// configured; then the real server via runServer(false) - no browser
// auto-open, the window opens instead. Tray is the always-present control
// surface; closing the window hides to tray.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"musicapp/internal/desktopconfig"
	"musicapp/internal/handlers"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

//go:embed icon-rounded.png
var trayIcon []byte

type desktopApp struct {
	app               *application.App
	window            *application.WebviewWindow
	srv               *http.Server
	errCh             <-chan error
	port              string
	startHidden       bool // autostart: stay in tray until the user opens us
	openFailed        bool // server never answered: "Open Seekify" opens the browser instead
	pendingReload     bool // reopened window starts fresh after a close-to-tray
	shutdownRequested bool // tray Shutdown / restart: ShouldQuit returns true
}

func main() {
	// Writable data home: everything relative lands here after chdir.
	dataDir, err := os.UserConfigDir() // %APPDATA% on Windows
	if err != nil {
		panic("no user config dir: " + err.Error())
	}
	dataDir = filepath.Join(dataDir, "Seekify")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		panic(err)
	}
	if err := os.Chdir(dataDir); err != nil {
		panic(err)
	}

	// In-app updates swap only the exe: refresh the helper scripts here,
	// where they resolve before the installer's stale copies (see
	// helper_scripts.go). The bundled tools still come from the installer.
	if err := materializeScripts(dataDir); err != nil {
		log.Printf("[desktop] helper scripts: %v", err)
	}

	loadDotEnv(".env")

	// Consume --hidden BEFORE anything calls flag.Parse (runServer does):
	// the shared flag set doesn't define it and ExitOnError would kill the
	// app at every autostart.
	hidden, filteredArgs := desktopconfig.ParseHidden(os.Args)
	os.Args = filteredArgs

	// Resolve the port BEFORE the window is created: the window must be
	// born with its URL (SetURL after creation does not navigate - the
	// window would sit on Wails' empty built-in asset server showing 404).
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}

	d := &desktopApp{}

	opts := application.Options{
		Name: "Seekify",
		// Closing the last window must NOT quit the app: the server keeps
		// running headless behind the tray icon. Only an explicit Shutdown
		// (tray menu, or a restart relaunch) sets shutdownRequested.
		ShouldQuit: func() bool { return d.shutdownRequested },
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "ca.sadoway.seekify",
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				d.showWindow()
			},
		},
		Services: []application.Service{application.NewService(d)},
	}
	// Wails clears WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS, so remote devtools
	// go through the Wails-native option instead. Opt-in only - normal
	// installs never listen. Pick an uncommon port (e.g. SEEKIFY_DEVTOOLS_PORT=57319).
	if p := os.Getenv("SEEKIFY_DEVTOOLS_PORT"); p != "" {
		opts.Windows.AdditionalBrowserArgs = append(opts.Windows.AdditionalBrowserArgs, "--remote-debugging-port="+p)
	}
	app := application.New(opts)
	d.app = app

	// Auto-update from GitHub Releases: SHA256SUMS digest verification,
	// 24h background checks. Silent by design - WindowNone means offline
	// machines never get "Update Failed" popups; when an update is fully
	// staged the EventUpdateReady handler below asks to restart. Release
	// asset picked by the default matcher: seekify-windows-amd64.exe
	// (installers are ignored).
	gh, err := github.New(github.Config{
		Repository:    UpdateRepository,
		ChecksumAsset: "SHA256SUMS",
		// Windows releases are BETA for now (user decision): include
		// prereleases in update checks - GitHub's /releases/latest skips
		// them otherwise. Flip this off when the beta flag is lifted.
		Prerelease: true,
	})
	if err != nil {
		log.Printf("[desktop] updater provider: %v", err)
	} else if err := app.Updater.Init(updater.Config{
		CurrentVersion: Version,
		Providers:      []updater.Provider{gh},
		CheckInterval:  24 * time.Hour,
		Window:         updater.WindowNone,
	}); err != nil {
		log.Printf("[desktop] updater init: %v", err)
	} else {
		// Background checks are silent on screen but not in the log: a
		// failed check, download or verify is otherwise invisible.
		app.Event.On(updater.EventError, func(e *application.CustomEvent) {
			log.Printf("[desktop] updater: %v", e.Data)
		})
		// First update check right away - CheckInterval only fires AFTER the
		// interval, so without this a daily user (20 min/day sessions) would
		// never see an update notice. Stages in the background; the
		// EventUpdateReady handler below asks before restarting.
		go func() {
			_ = app.Updater.CheckAndInstall(context.Background())
		}()
		// Update staged in the background → ask before restarting.
		app.Event.On(updater.EventUpdateReady, func(*application.CustomEvent) {
			log.Printf("[desktop] updater: update staged (running %s)", Version)
			q := app.Dialog.Question().
				SetTitle("Seekify update ready").
				SetMessage("An update has been downloaded. Restart Seekify now to apply it?")
			yes := q.AddButton("Restart now")
			yes.OnClick(func() {
				// This error used to be discarded: the dialog closed, nothing
				// restarted, and the same prompt came back on the next check.
				// Restart only asks the app to quit, and close-to-tray vetoes
				// that unless an exit was requested. Without this the helper
				// gave up after 30s and every later check failed with "a
				// restart is already in progress".
				d.shutdownRequested = true
				if err := app.Updater.Restart(context.Background()); err != nil {
					d.shutdownRequested = false
					log.Printf("[desktop] updater: restart into update failed: %v", err)
					app.Dialog.Error().SetTitle("Update not applied").
						SetMessage("Seekify could not restart into the downloaded update.\n\n" + err.Error() +
							"\n\nTo update now, download Seekify-Setup.exe from\nhttps://github.com/" + UpdateRepository + "/releases").
						Show()
				}
			})
			cancel := q.AddButton("Later")
			cancel.OnClick(func() {})
			q.SetCancelButton(cancel)
			q.SetDefaultButton(yes)
			q.Show()
		})
	}

	// The window is created only after the server answers (see
	// ServiceStartup) - creating it earlier makes WebView2 render its
	// connection error before the server exists, and it never retries.
	// Tray and updater work without a window.
	d.port = port

	d.startHidden = hidden
	d.setupTray()

	if err := app.Run(); err != nil {
		panic(err)
	}
}

// ServiceStartup runs once the app event loop is live (dialogs need it):
// first-run picker → tools sync → server start → show window.
func (d *desktopApp) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	if desktopconfig.NeedsMusicDir(os.Getenv) {
		if !d.pickMusicDir() {
			d.app.Quit() // cancelled twice - exit before any server starts
			return nil
		}
	}

	// Seed writable tool copies (yt-dlp -U needs a writable home).
	if exe, err := os.Executable(); err == nil {
		if n, err := desktopconfig.SyncTools(filepath.Join(filepath.Dir(exe), "tools"), "bin"); err != nil {
			log.Printf("[desktop] tool sync: %v", err)
		} else if n > 0 {
			log.Printf("[desktop] synced %d bundled tool(s) into bin/", n)
		}
	}

	srv, errCh, err := runServer(false)
	if err != nil {
		// Port already taken is almost always a zombie Seekify from an
		// earlier version still serving (possibly 404s). Kill the other
		// instances (never ourselves) and try once more before giving up.
		// runServer now binds synchronously, so the error actually arrives
		// here (it used to vanish down errCh); errors.Is matches the
		// Windows errno (WSAEADDRINUSE), not the Linux error text.
		if errors.Is(err, syscall.EADDRINUSE) && runtime.GOOS == "windows" {
			pid := os.Getpid()
			script := fmt.Sprintf(`Get-Process seekify -ErrorAction SilentlyContinue | Where-Object { $_.Id -ne %d } | Stop-Process -Force`, pid)
			kill := exec.Command("powershell", "-NoProfile", "-Command", script)
			kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
			_ = kill.Run()
			time.Sleep(time.Second)
			srv, errCh, err = runServer(false)
		}
	}
	if err != nil {
		d.app.Dialog.Error().SetTitle("Seekify could not start").SetMessage(err.Error()).Show()
		d.app.Quit()
		return nil
	}
	d.srv, d.errCh = srv, errCh

	// Surface fatal server errors (e.g. port in use) as a dialog, not a
	// silent log.Fatalf with no console. ErrServerClosed = our own shutdown.
	go func() {
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.app.Dialog.Error().SetTitle("Seekify server error").SetMessage(err.Error()).Show()
			d.app.Quit()
		}
	}()

	// The window is created here - on the main thread, before the event loop
	// starts, the way every startup window is - but only once this server
	// answers: WebView2 never retries a navigation that meets a closed port,
	// so a window born earlier shows its connection error for good.
	if !d.serverReady(15 * time.Second) {
		d.openFailed = true
		d.app.Dialog.Error().SetTitle("Seekify").
			SetMessage("The Seekify server did not start correctly.\nIf another Seekify is running, close it (tray → Shutdown Server, or Task Manager) and try again.\n\nUntil then, Seekify is still reachable in a browser:\n" + d.url()).Show()
		return nil
	}
	d.createWindow()
	return nil
}

// url is this app's own page.
func (d *desktopApp) url() string { return "http://localhost:" + d.port + "/" }

// serverReady reports whether our own server answers 200 on its page before
// the timeout. Every probe is bounded, so one hung request cannot outlast it.
func (d *desktopApp) serverReady(timeout time.Duration) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(d.url()) //nolint:gosec // fixed localhost URL
		if err == nil {
			ok := resp.StatusCode == http.StatusOK
			resp.Body.Close()
			if ok {
				return true
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// createWindow builds the player window. Must run before the event loop
// starts (see ServiceStartup): it is what makes this an ordinary startup
// window rather than one assembled from a background goroutine.
func (d *desktopApp) createWindow() {
	d.window = d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   "main",
		Title:  "Seekify",
		Width:  1280,
		Height: 800,
		// Small minimums on purpose: below 768 CSS px the SPA switches to
		// its phone layout, so a narrow window is a supported way to use
		// Seekify.
		MinWidth:  380,
		MinHeight: 500,
		// The framework shows a non-hidden startup window itself, once the
		// first page has rendered (no empty frame). An autostarted app stays
		// in the tray until "Open Seekify".
		Hidden:    d.startHidden,
		Frameless: true, // custom in-app title bar (js/desktop-frame.js)
		URL:       d.url() + "?desktop=1",
		Windows: application.WindowsWindow{
			NonClientRegionSupport: true, // WebView2-native app-region: drag support for the title bar.
			// CompositionController hosting: without it Wails skips its own
			// border hit-testing, so frameless windows only resize from the
			// DWM caption strip (top edge) on Windows.
			WebView2CompositionHosting: true,
		},
	})
	d.setupCloseToTray()
	// Window-control seams for the custom title bar buttons (SPA calls
	// /api/window/*; these routes 404 in server/Docker builds where the
	// funcs stay nil). Wired here rather than wireCrossPackageHooks because
	// the hooks function is shared with the CLI build, which has no window.
	handlers.WindowMinimizeFunc = func() { d.window.Minimise() }
	handlers.WindowMaximizeFunc = d.window.ToggleMaximise
	handlers.WindowCloseFunc = func() {
		// Same semantics as the title-bar X: pause local audio, hide to
		// tray, mark the session for a fresh reload on reopen.
		d.pauseLocalAudio()
		if d.window != nil {
			d.window.Hide()
		}
		d.pendingReload = true
	}
	handlers.WindowRestartFunc = func() { go d.restartServer() } // async: Shutdown must not wait on its own HTTP request
	// CWD is %APPDATA%\Seekify - the same .env loadDotEnv/pickMusicDir use.
	handlers.DesktopPortSaveFunc = func(port string) error {
		return desktopconfig.AppendEnvVar(".env", "PORT", port)
	}
	// Settings → Library → Change location: persist MUSIC_DIR, then restart
	// so the fresh process rescans the new folder.
	handlers.LibraryPathSetFunc = func(newPath string) error {
		if err := desktopconfig.AppendEnvVar(".env", "MUSIC_DIR", newPath); err != nil {
			return err
		}
		go d.restartServer()
		return nil
	}
}

func (d *desktopApp) ServiceShutdown() error {
	if d.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.srv.Shutdown(ctx)
	}
	return nil
}

// pickMusicDir shows the first-run flow. Returns false when the user
// bails (cancelled twice). Writes MUSIC_DIR into .env on success.
func (d *desktopApp) pickMusicDir() bool {
	for attempt := 0; attempt < 2; attempt++ {
		q := d.app.Dialog.Question().
			SetTitle("Welcome to Seekify").
			SetMessage("Pick a NEW, EMPTY folder for your music. Seekify renames, retags and moves the files it rips - never point it at a collection you care about; copy your music into the folder instead.\nYou can change it later in " + mustCwd() + " → .env")
		proceed := make(chan bool, 1)
		yes := q.AddButton("Choose Folder")
		yes.OnClick(func() { proceed <- true })
		cancel := q.AddButton("Not Now")
		cancel.OnClick(func() { proceed <- false })
		q.SetCancelButton(cancel)
		q.SetDefaultButton(yes)
		q.Show()
		if !<-proceed {
			continue
		}

		path, err := d.app.Dialog.OpenFile().
			SetTitle("Select your music folder").
			SetDirectory(desktopconfig.DefaultMusicDir()).
			CanChooseDirectories(true).
			CanChooseFiles(false).
			PromptForSingleSelection()
		if err != nil || path == "" {
			continue // picker cancelled - re-prompt (exit on second cancel)
		}
		if err := desktopconfig.AppendEnvVar(".env", "MUSIC_DIR", path); err != nil {
			d.app.Dialog.Error().SetTitle("Seekify").SetMessage("Could not save music folder: " + err.Error()).Show()
			return false
		}
		os.Setenv("MUSIC_DIR", path)
		return true
	}
	return false
}

func mustCwd() string {
	wd, _ := os.Getwd()
	return wd
}

// pauseLocalAudio stops playback in THIS window's WebView before hiding it,
// so closing doesn't leave the local app playing to nobody. Remote clients
// (phones, browsers) are untouched - each manages its own. The guard must be
// `typeof Player`: app globals are top-level consts, invisible on window.
func (d *desktopApp) pauseLocalAudio() {
	if d.window != nil {
		d.window.ExecJS("if(typeof Player!=='undefined'&&Player.pause)try{Player.pause()}catch(e){}")
	}
}

func (d *desktopApp) setupCloseToTray() {
	// X hides the window to the tray; the server keeps running. Music is
	// paused first (destroying the window instead fought Wails' own
	// quit-when-last-window-closes behavior and killed the whole app).
	// "Shutdown Server" in the tray is the real exit.
	d.window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		d.pauseLocalAudio()
		event.Cancel()
		d.window.Hide()
		d.pendingReload = true // reopened window starts fresh
	})
}

func (d *desktopApp) setupTray() {
	tray := d.app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetLabel("Seekify " + Version)

	menu := d.app.NewMenu()
	menu.Add("Open Seekify").OnClick(func(*application.Context) { d.showWindow() })
	menu.Add("Open in Browser").OnClick(func(*application.Context) { handlers.OpenBrowser(d.url()) })
	menu.AddSeparator()
	// Informational only, so it is greyed out instead of a dead button.
	menu.Add("Version " + Version).SetEnabled(false)
	menu.AddSeparator()

	autoOn := false
	if d.app.Autostart != nil {
		if on, err := d.app.Autostart.IsEnabled(); err == nil {
			autoOn = on
		}
	}
	menu.AddCheckbox("Start with Windows", autoOn).OnClick(func(ctx *application.Context) {
		want := ctx.ClickedMenuItem().Checked()
		var err error
		if want {
			err = d.app.Autostart.EnableWithOptions(application.AutostartOptions{
				Arguments: []string{"--hidden"},
			})
		} else {
			err = d.app.Autostart.Disable()
		}
		if err != nil {
			log.Printf("[desktop] autostart: %v", err)
		}
		menu.Update()
	})

	updateItem := menu.Add("Check for Updates…")
	updateItem.OnClick(func(*application.Context) {
		if d.app.Updater != nil {
			go func() {
				// Manual check gives explicit feedback; background checks stay
				// silent (WindowNone) and only prompt when staged. A check that
				// finds nothing must say so too - it used to end in silence.
				switch err := d.app.Updater.CheckAndInstall(context.Background()); {
				case err != nil:
					d.app.Dialog.Error().SetTitle("Update check failed").SetMessage(err.Error()).Show()
				case d.app.Updater.State() == updater.StateUpToDate:
					d.app.Dialog.Info().SetTitle("Seekify is up to date").
						SetMessage("You are on the latest version (" + Version + ").").Show()
				}
			}()
		}
	})
	menu.AddSeparator()

	// go: this callback runs on the UI thread; restartServer blocks on
	// Shutdown, and the sync call was the one path that failed to relaunch
	// in the field (the async HTTP path provably works).
	menu.Add("Restart Server").OnClick(func(*application.Context) { go d.restartServer() })
	menu.Add("Shutdown Server").OnClick(func(*application.Context) {
		d.shutdownRequested = true
		d.app.Quit()
	})
	menu.Update()
	tray.SetMenu(menu)

	tray.OnClick(func() { d.showWindow() })
}

func (d *desktopApp) showWindow() {
	if d.window == nil {
		// No window was ever made because the server never answered. The
		// page may still be reachable, and "Open Seekify" must not be a
		// dead button: hand the user a browser instead of doing nothing.
		if d.openFailed {
			handlers.OpenBrowser(d.url())
		}
		return
	}
	d.window.Restore()
	d.window.Show()
	d.window.Focus()
	if d.pendingReload {
		// The user closed this window earlier: come back to a fresh page,
		// not the exact mid-song state they left behind. The reload must
		// wait a beat - an immediate ExecJS races the webview resuming
		// from a hidden state and silently does nothing.
		d.pendingReload = false
		time.AfterFunc(300*time.Millisecond, func() {
			if d.window != nil {
				d.window.ExecJS("location.reload()")
			}
		})
	}
}

// restartServer shuts the HTTP server down, then relaunches via a detached
// helper after a short delay - the single-instance mutex dies with us, so
// the new process starts clean instead of bouncing back as a "second
// instance".
func (d *desktopApp) restartServer() {
	// A restart is an explicit exit: ShouldQuit must allow it.
	d.shutdownRequested = true
	if d.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.srv.Shutdown(ctx)
	}
	exe, err := os.Executable()
	if err != nil {
		log.Printf("[desktop] restart: %v", err)
		return
	}
	if runtime.GOOS != "windows" {
		log.Printf("[desktop] restart only supported in the Windows build")
		d.app.Quit()
		return
	}
	// WMI create: the new process is parented to WmiPrvSE, so it survives
	// this process exiting (and any job object), and there is no PID-reuse
	// wait loop to hang on. The 1.2s delay covers exit + mutex release.
	script := fmt.Sprintf(`Start-Sleep -Milliseconds 1200; Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @('%s')`, exe)
	cmd := exec.Command("powershell", "-NoProfile", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
	if err := cmd.Start(); err != nil {
		log.Printf("[desktop] restart helper: %v", err)
	}
	d.app.Quit()
}
