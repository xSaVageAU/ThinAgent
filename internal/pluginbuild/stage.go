package pluginbuild

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Stage copies every plugin under root/plugins to dst/<dir> as it should ship:
// everything except Go sources. A missing backend binary is an error, so an
// unbuilt plugin cannot be shipped by accident.
func Stage(root, dst string) (int, error) {
	built, err := Discover(root)
	if err != nil {
		return 0, err
	}
	for _, p := range built {
		if _, err := os.Stat(p.Out); err != nil {
			return 0, fmt.Errorf("%s: backend is not built: %w", p.ID, err)
		}
	}
	manifests, err := filepath.Glob(filepath.Join(root, "plugins", "*", "plugin.json"))
	if err != nil {
		return 0, err
	}
	for _, m := range manifests {
		dir := filepath.Dir(m)
		if err := copyPlugin(dir, filepath.Join(dst, filepath.Base(dir))); err != nil {
			return 0, err
		}
	}
	return len(manifests), nil
}

func copyPlugin(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		if strings.EqualFold(filepath.Ext(path), ".go") {
			return nil
		}
		return CopyFile(path, target)
	})
}

// CopyFile copies one file, replacing dst.
func CopyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}
