package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Settings live in settings.json in the data folder, with the logs in its
// logs\ subfolder. Nothing goes to %APPDATA%.
//
// Data folder: <project>\local\<COMPUTERNAME> when sttray.exe runs from
// <project>\bin, else <exe folder>\local\<COMPUTERNAME>. The project folder
// is synced between PCs, so each PC keeps its own settings under its own
// name (Ali, 2026-11-30); its logs\ subfolder is excluded from syncing.
type Settings struct {
	// SyncthingPath is the syncthing.exe to run. Empty: syncthing.exe next to
	// sttray.exe.
	SyncthingPath string `json:"syncthingPath"`
	// SyncthingHome is Syncthing's config directory. Empty: Syncthing's
	// default (%LOCALAPPDATA%\Syncthing).
	SyncthingHome string `json:"syncthingHome"`
	// Env is added to Syncthing's environment.
	Env map[string]string `json:"env"`
	// StartSyncthing runs Syncthing from the tray. When false, or when one is
	// already running, the tray only attaches to it.
	StartSyncthing bool `json:"startSyncthing"`

	NotifyConflicts bool `json:"notifyConflicts"`
	NotifyErrors    bool `json:"notifyErrors"`
	NotifyDevices   bool `json:"notifyDevices"`
	// NotifyEveryHours: at most one notification of any kind per this many
	// hours (default 24). The tray icon shows the rest.
	NotifyEveryHours float64 `json:"notifyEveryHours"`

	// Theme is the window's look: "system" (follow Windows' app mode, the
	// default), "light" or "dark".
	Theme string `json:"theme"`
}

func defaultSettings() Settings {
	return Settings{
		Env: map[string]string{
			"STUSNJOURNAL": "1", // change journal (fork feature)
			"GOMAXPROCS":   "2", // never more than two cores
		},
		StartSyncthing:   true,
		NotifyConflicts:  true,
		NotifyErrors:     true,
		NotifyDevices:    true,
		NotifyEveryHours: 24,
		Theme:            themeSystem,
	}
}

func installDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func dataDir() string { return dataDirFor(defaultProject()) }

func dataDirFor(project string) string {
	return filepath.Join(project, "local", computerName())
}

func computerName() string {
	if n := os.Getenv("COMPUTERNAME"); n != "" {
		return strings.ToUpper(n)
	}
	if n, err := os.Hostname(); err == nil && n != "" {
		return strings.ToUpper(n)
	}
	return "THIS-PC"
}

func settingsPath() string { return filepath.Join(dataDir(), "settings.json") }
func logsDir() string      { return filepath.Join(dataDir(), "logs") }

func loadSettings() Settings { return loadSettingsFrom(settingsPath()) }

func (s Settings) save() error { return s.saveTo(settingsPath()) }

// loadSettingsFrom reads a settings file over the defaults; a missing or
// unreadable file gives the defaults.
func loadSettingsFrom(path string) Settings {
	s := defaultSettings()
	bs, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(bs, &s)
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	s.Theme = normalizeTheme(s.Theme)
	return s
}

// saveTo writes the settings file whole: a temporary file, then a rename.
func (s Settings) saveTo(path string) error {
	bs, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, bs, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s Settings) syncthingExe() string {
	if s.SyncthingPath != "" {
		return s.SyncthingPath
	}
	return filepath.Join(installDir(), "syncthing.exe")
}

func (s Settings) syncthingHome() string {
	if s.SyncthingHome != "" {
		return s.SyncthingHome
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Syncthing")
}

// envText renders Env as KEY=VALUE lines for the settings editor.
func (s Settings) envText() string {
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + s.Env[k] + "\n")
	}
	return b.String()
}

func parseEnvText(t string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(t, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) != "" {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}
