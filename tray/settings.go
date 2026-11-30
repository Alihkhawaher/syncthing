package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Settings live in settings.json next to sttray.exe (installDir), with the
// logs in installDir\logs. Nothing goes to %APPDATA%.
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
}

func defaultSettings() Settings {
	return Settings{
		Env: map[string]string{
			"STUSNJOURNAL": "1", // change journal (fork feature)
			"GOMAXPROCS":   "2", // never more than two cores
		},
		StartSyncthing:  true,
		NotifyConflicts: true,
		NotifyErrors:    true,
		NotifyDevices:   true,
	}
}

func installDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func settingsPath() string { return filepath.Join(installDir(), "settings.json") }
func logsDir() string      { return filepath.Join(installDir(), "logs") }

func loadSettings() Settings {
	s := defaultSettings()
	bs, err := os.ReadFile(settingsPath())
	if err != nil {
		return s
	}
	_ = json.Unmarshal(bs, &s)
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	return s
}

func (s Settings) save() error {
	bs, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := settingsPath() + ".tmp"
	if err := os.WriteFile(tmp, bs, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, settingsPath())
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
