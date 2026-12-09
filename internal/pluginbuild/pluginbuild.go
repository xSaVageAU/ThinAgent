// Package pluginbuild discovers plugin backends and compiles them with a
// per-language builder. Go is registered today; other languages add a file in
// this package that registers their own builder.
package pluginbuild

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Plugin is a backend candidate discovered from plugin.json.
type Plugin struct {
	ID       string
	Language string // build language: backend.language, or detected from sources
	Dir      string // plugin directory
	Out      string // backend binary path
}

// Builder compiles one backend language. Detect reports whether dir holds that
// language's sources and is nil when the sources are not recognized by files.
type Builder struct {
	Language string
	Detect   func(dir string) bool
	Build    func(root string, p Plugin, w io.Writer) error
}

// builders is ordered: auto-detection tries languages in registration order.
var builders []Builder

// register adds a language builder. Duplicate languages are a programming error.
func register(b Builder) {
	for _, existing := range builders {
		if existing.Language == b.Language {
			panic("pluginbuild: duplicate language " + b.Language)
		}
	}
	builders = append(builders, b)
}

func lookup(language string) (Builder, bool) {
	for _, b := range builders {
		if b.Language == language {
			return b, true
		}
	}
	return Builder{}, false
}

// FindRoot walks up from dir to the module root (the directory holding go.mod).
func FindRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	start := abs
	for {
		if st, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil && !st.IsDir() {
			return abs, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", fmt.Errorf("no go.mod found above %s", start)
		}
		abs = parent
	}
}

// Discover lists plugins that declare a backend and have recognizable sources.
// A backend with no declared language and no detected sources is treated as
// prebuilt and skipped; an explicitly declared language is kept so Build can
// report a missing builder.
func Discover(root string) ([]Plugin, error) {
	manifests, err := filepath.Glob(filepath.Join(root, "plugins", "*", "plugin.json"))
	if err != nil {
		return nil, err
	}
	plugins := make([]Plugin, 0, len(manifests))
	for _, path := range manifests {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var m struct {
			ID      string
			Backend *struct {
				Command  string
				Language string
			}
		}
		if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &m); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if m.Backend == nil || m.Backend.Command == "" {
			continue // UI-only plugin
		}
		dir := filepath.Dir(path)
		language := strings.ToLower(strings.TrimSpace(m.Backend.Language))
		if language == "" {
			for _, b := range builders {
				if b.Detect != nil && b.Detect(dir) {
					language = b.Language
					break
				}
			}
			if language == "" {
				continue // prebuilt backend: no sources to compile
			}
		}
		out := filepath.Join(dir, filepath.FromSlash(m.Backend.Command))
		if filepath.Ext(out) == "" {
			out += ".exe"
		}
		plugins = append(plugins, Plugin{ID: m.ID, Language: language, Dir: dir, Out: out})
	}
	return plugins, nil
}

// Build compiles each plugin sequentially, writing progress to w.
// Failures are collected and returned as one error.
func Build(root string, plugins []Plugin, w io.Writer) error {
	var errs []error
	for _, p := range plugins {
		fmt.Fprintf(w, "  %-24s %-6s %s\n", p.ID, p.Language, relPath(root, p.Out))
		b, ok := lookup(p.Language)
		if !ok {
			errs = append(errs, fmt.Errorf("%s: no builder registered for language %q", p.ID, p.Language))
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p.Out), 0o755); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.ID, err))
			continue
		}
		if err := b.Build(root, p, w); err != nil {
			fmt.Fprintf(w, "  %-24s FAILED\n", p.ID)
			errs = append(errs, fmt.Errorf("%s: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Clean deletes built backend binaries. A backend command without a
// subdirectory removes only the binary, never the plugin source directory.
func Clean(root string, plugins []Plugin) error {
	for _, p := range plugins {
		dir := filepath.Dir(p.Out)
		if dir == p.Dir {
			if err := os.Remove(p.Out); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("%s: %w", p.ID, err)
			}
			continue
		}
		rel, err := filepath.Rel(p.Dir, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%s: backend dir %s is outside the plugin", p.ID, dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("%s: %w", p.ID, err)
		}
	}
	return nil
}

func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}
