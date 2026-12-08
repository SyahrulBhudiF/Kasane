package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// preferences are local UI choices that do not belong to a storage
// connection. They live next to the connection settings.
type preferences struct {
	Theme string `json:"theme,omitempty"`
}

func preferencesPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "preferences.json")
}

func loadPreferences(path string) preferences {
	data, err := os.ReadFile(path)
	if err != nil {
		return preferences{}
	}
	var p preferences
	if json.Unmarshal(data, &p) != nil {
		return preferences{}
	}
	p.Theme = normalizeTheme(p.Theme)
	return p
}

func savePreferences(path string, p preferences) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kasane-preferences-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func normalizeTheme(theme string) string {
	switch theme {
	case "light", "dark":
		return theme
	default:
		return "system"
	}
}

func (a *app) applyThemeSource() {
	if a.win == nil {
		return
	}
	switch a.theme {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *app) setTheme(theme string) {
	theme = normalizeTheme(theme)
	a.theme = theme
	a.themeErr = ""
	a.applyThemeSource()
	a.applyTheme()
	if err := savePreferences(preferencesPath(a.configPath), preferences{Theme: theme}); err != nil {
		a.themeErr = "Couldn’t save the appearance setting."
		a.logError("preferences", err)
	}
	a.postSyncUI()
}
