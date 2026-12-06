// Package paths defines Hearth's canonical on-disk storage layout.
// Set HEARTH_DATA_DIR to run an isolated/portable instance in any folder.
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// Dirs holds the root data directory and derives every standard storage location.
type Dirs struct {
	Root string
}

// Resolve returns the standard data root ($HEARTH_DATA_DIR if set, else <UserConfigDir>/<appName>).
func Resolve(appName string) (Dirs, error) {
	if env := strings.TrimSpace(os.Getenv("HEARTH_DATA_DIR")); env != "" {
		abs, err := filepath.Abs(env)
		if err != nil {
			return Dirs{}, err
		}
		return Dirs{Root: abs}, nil
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return Dirs{}, err
	}
	return Dirs{Root: filepath.Join(cfg, appName)}, nil
}

func (d Dirs) SettingsFile() string   { return filepath.Join(d.Root, "settings.json") }
func (d Dirs) SecretsFile() string    { return filepath.Join(d.Root, "secrets.json") }
func (d Dirs) SessionsDir() string    { return filepath.Join(d.Root, "sessions") }
func (d Dirs) UserPluginsDir() string { return filepath.Join(d.Root, "plugins") }
func (d Dirs) PluginDataRoot() string { return filepath.Join(d.Root, "plugin-data") }

// PluginDataDir is a plugin's durable data directory (passed as initialize.dataDir).
func (d Dirs) PluginDataDir(pluginID string) string {
	return filepath.Join(d.PluginDataRoot(), filepath.Base(pluginID))
}

// PluginCacheDir is a plugin's disposable cache directory (passed as initialize.cacheDir).
func (d Dirs) PluginCacheDir(pluginID string) string {
	return filepath.Join(d.PluginDataDir(pluginID), "cache")
}

// PluginStateFile is the lightweight JSON key-value store backing UI-only api.storage.
func (d Dirs) PluginStateFile(pluginID string) string {
	return filepath.Join(d.PluginDataDir(pluginID), "state.json")
}
