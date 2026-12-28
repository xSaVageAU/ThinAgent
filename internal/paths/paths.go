// Package paths defines ThinAgent's canonical on-disk storage layout.
// The installer can place the data elsewhere through LocationFile; THINAGENT_DATA_DIR
// runs an isolated instance in any folder.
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

// Pre-rename names are kept so existing installs migrate instead of starting empty.
const (
	legacyAppName    = "Hearth"
	legacyDataDirEnv = "HEARTH_DATA_DIR"
)

// Resolve returns the data root: $THINAGENT_DATA_DIR, else the folder named by LocationFile
// next to the executable, else <UserConfigDir>/<appName>.
// A pre-rename <UserConfigDir>/Hearth root is moved into place when the new root does not exist yet.
func Resolve(appName string) (Dirs, error) {
	if root, ok, err := envRoot("THINAGENT_DATA_DIR"); err != nil {
		return Dirs{}, err
	} else if ok {
		return Dirs{Root: root}, nil
	}
	if root, ok, err := envRoot(legacyDataDirEnv); err != nil {
		return Dirs{}, err
	} else if ok {
		return Dirs{Root: root}, nil
	}
	if exe, err := os.Executable(); err == nil {
		if root, ok, err := locationRoot(filepath.Dir(exe)); err != nil {
			return Dirs{}, err
		} else if ok {
			return Dirs{Root: root}, nil
		}
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return Dirs{}, err
	}
	return Dirs{Root: adoptLegacyRoot(filepath.Join(cfg, appName), filepath.Join(cfg, legacyAppName))}, nil
}

func envRoot(key string) (string, bool, error) {
	env := strings.TrimSpace(os.Getenv(key))
	if env == "" {
		return "", false, nil
	}
	abs, err := filepath.Abs(env)
	if err != nil {
		return "", false, err
	}
	return abs, true, nil
}

// adoptLegacyRoot prefers root; when root is absent but legacy exists it moves
// legacy to root. If the move fails (locked file, permissions) it keeps using
// legacy so the app still starts with the user's data and retries next launch.
func adoptLegacyRoot(root, legacy string) string {
	if root == legacy {
		return root
	}
	if _, err := os.Stat(root); err == nil {
		return root
	}
	if _, err := os.Stat(legacy); err != nil {
		return root
	}
	if err := os.Rename(legacy, root); err != nil {
		return legacy
	}
	return root
}

func (d Dirs) SettingsFile() string   { return filepath.Join(d.Root, "settings.json") }
func (d Dirs) SecretsFile() string    { return filepath.Join(d.Root, "secrets.json") }
func (d Dirs) SessionsDir() string    { return filepath.Join(d.Root, "sessions") }
func (d Dirs) UserPluginsDir() string { return filepath.Join(d.Root, "plugins") }
func (d Dirs) PluginDataRoot() string { return filepath.Join(d.Root, "plugin-data") }

// WebviewDir is WebView2's own profile and cache. Nothing in it is user data.
func (d Dirs) WebviewDir() string { return filepath.Join(d.Root, "webview2") }

// ProcessesFile is the child-process registry used to stop orphans left by a crash.
func (d Dirs) ProcessesFile() string { return filepath.Join(d.Root, "processes.json") }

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
