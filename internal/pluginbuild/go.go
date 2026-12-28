// Go plugin backends: a plugin dir with main.go is a Go plugin unless its
// manifest declares another language.
package pluginbuild

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

func init() {
	register(Builder{
		Language: "go",
		Detect: func(dir string) bool {
			_, err := os.Stat(filepath.Join(dir, "main.go"))
			return err == nil
		},
		Build: buildGo,
	})
}

func buildGo(root string, p Plugin, w io.Writer) error {
	relDir, err := filepath.Rel(root, p.Dir)
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", p.Out, "./"+filepath.ToSlash(relDir))
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = w, w
	return cmd.Run()
}
