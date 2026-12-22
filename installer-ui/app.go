package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Single version source for the installer UI footer. The engine .iss
// AppVersion is bumped alongside (two spots, kept adjacent in the build
// docs); the app binary reports its own -ldflags-stamped version.
const Version = "1.1.7"

//go:embed embed/engine.exe
var engineBin []byte

type App struct {
	mu      sync.Mutex
	running bool
	done    bool
	errStr  string
	ctx     context.Context
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) { a.ctx = ctx }

type Info struct {
	Version      string `json:"version"`
	Existing     bool   `json:"existing"`
	CurrentMusic string `json:"currentMusic"`
}

// GetInfo reports the installer version, whether Seekify is already
// installed, and the music folder configured in an existing .env (used to
// pre-fill the music-folder screen on upgrades).
func (a *App) GetInfo() Info {
	return Info{
		Version:      Version,
		Existing:     a.installedExe() != "",
		CurrentMusic: a.readEnvMusicDir(),
	}
}

func (a *App) installedExe() string {
	p := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Seekify", "seekify.exe")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

// DefaultDir mirrors the old NSIS per-user install location.
func (a *App) DefaultDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Seekify")
}

// DefaultMusic mirrors the NSIS page default: a NEW subfolder of the user's
// Music library - never the existing library itself.
func (a *App) DefaultMusic() string {
	return filepath.Join(os.Getenv("USERPROFILE"), "Music", "Seekify")
}

func envPath() string {
	return filepath.Join(os.Getenv("APPDATA"), "Seekify", ".env")
}

// readEnvMusicDir pulls MUSIC_DIR out of an existing .env (ASCII; the app
// only ever writes ASCII lines). Returns "" when absent or unparseable.
func (a *App) readEnvMusicDir() string {
	data, err := os.ReadFile(envPath())
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if strings.HasPrefix(line, "MUSIC_DIR=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "MUSIC_DIR="))
		}
	}
	return ""
}

// StartInstall extracts the embedded Inno engine, writes a small .bat (so
// the /DIR path with spaces is quoted exactly once), and runs it hidden.
// Progress is polled via GetProgress.
func (a *App) StartInstall(dir, musicDir string, desktopIcon bool) bool {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return false
	}
	a.running, a.done, a.errStr = true, false, ""
	a.mu.Unlock()

	go func() {
		err := a.runEngine(dir, musicDir, desktopIcon)
		a.mu.Lock()
		a.done = true
		if err != nil {
			a.errStr = err.Error()
		}
		a.running = false
		a.mu.Unlock()
	}()
	return true
}

func (a *App) runEngine(dir, musicDir string, desktopIcon bool) error {
	if dir == "" {
		return fmt.Errorf("install location is required")
	}
	if musicDir == "" {
		return fmt.Errorf("music folder is required")
	}

	tmp := filepath.Join(os.TempDir(), "seekify-setup")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}
	engine := filepath.Join(tmp, "engine.exe")
	if err := os.WriteFile(engine, engineBin, 0o755); err != nil {
		return fmt.Errorf("extract engine: %w", err)
	}

	tasks := "!desktopicon"
	if desktopIcon {
		tasks = "desktopicon"
	}
	bat := filepath.Join(tmp, "install.bat")
	script := fmt.Sprintf("@echo off\r\n\"%s\" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /DIR=\"%s\" /MERGETASKS=%s\r\n",
		engine, dir, tasks)
	if err := os.WriteFile(bat, []byte(script), 0o644); err != nil {
		return fmt.Errorf("write launcher: %w", err)
	}

	cmd := exec.Command("cmd", "/c", bat)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installer engine failed: %w", err)
	}

	if err := a.applyEnv(musicDir); err != nil {
		return err
	}

	// Drop a pointer file for support: which folder the library uses.
	return nil
}

// applyEnv writes MUSIC_DIR into %APPDATA%\Seekify\.env: creates the file on
// fresh installs, replaces just the MUSIC_DIR line when the user changed the
// folder on an existing install, and leaves everything else (PORT, slsk
// credentials) untouched.
func (a *App) applyEnv(musicDir string) error {
	p := envPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("appdata dir: %w", err)
	}
	existing, _ := os.ReadFile(p)
	var kept []string
	changed := false
	for _, line := range strings.Split(string(existing), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "MUSIC_DIR=") {
			if strings.TrimSpace(strings.TrimPrefix(t, "MUSIC_DIR=")) == musicDir {
				changed = true // identical: keep file byte-stable
			}
			continue // replaced below
		}
		kept = append(kept, t)
	}
	if !changed {
		lines := append(kept, "MUSIC_DIR="+musicDir)
		out := strings.Join(lines, "\n") + "\n"
		tmpf := p + ".tmp"
		if err := os.WriteFile(tmpf, []byte(out), 0o644); err != nil {
			return fmt.Errorf("write .env: %w", err)
		}
		if err := os.Rename(tmpf, p); err != nil {
			// Windows rename-over-existing fails on some volumes; fall back.
			if err2 := os.WriteFile(p, []byte(out), 0o644); err2 != nil {
				return fmt.Errorf("write .env: %w", err2)
			}
		}
	}
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		return fmt.Errorf("create music folder: %w", err)
	}
	return nil
}

// ChooseDirectory opens the native folder picker. Returns "" on cancel/error.
func (a *App) ChooseDirectory(start string) string {
	p, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Select folder",
		DefaultDirectory: start,
	})
	if err != nil {
		return ""
	}
	return p
}

// QuitApp / MinimiseApp route the titlebar buttons through Go: the injected
// window.runtime object proved unreliable in this embedded build.
func (a *App) QuitApp()     { runtime.Quit(a.ctx) }
func (a *App) MinimiseApp() { runtime.WindowMinimise(a.ctx) }

// shortcut: expectedInstallBytes approximates the shipped payload (exe
// 22.5MB + ffmpeg 105MB + yt-dlp 24MB + python 46MB + scripts); re-stamp
// when setup-engine.iss' file list changes.
const expectedInstallBytes = 197_462_000

// GetInstallProgress walks the install folder for a true progress bar, plus
// the engine's done/error state (single poll from the frontend).
func (a *App) GetInstallProgress() map[string]interface{} {
	var bytes int64
	_ = filepath.Walk(a.DefaultDir(), func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			bytes += info.Size()
		}
		return nil
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]interface{}{
		"bytes":    bytes,
		"expected": expectedInstallBytes,
		"done":     a.done,
		"error":    a.errStr,
	}
}

// LaunchSeekify starts the freshly installed app (Finish screen checkbox).
func (a *App) LaunchSeekify(dir string) {
	exe := filepath.Join(dir, "seekify.exe")
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: false}
	_ = cmd.Start()
}
