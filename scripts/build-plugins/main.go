// Command build-plugins compiles every Go plugin backend under ./plugins.
//
//	go run ./scripts/build-plugins
//
// A plugin is built when its plugin.json declares a backend and the dir has a main.go.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func main() {
	dirs, _ := filepath.Glob(filepath.Join("plugins", "*", "plugin.json"))
	failed := false
	for _, mf := range dirs {
		var m struct {
			ID      string
			Backend *struct{ Command string }
		}
		b, _ := os.ReadFile(mf)
		if json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &m) != nil || m.Backend == nil {
			continue
		}
		dir := filepath.Dir(mf)
		if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
			continue // not a Go plugin (e.g. Rust)
		}
		out := filepath.Join(dir, filepath.FromSlash(m.Backend.Command))
		if runtime.GOOS == "windows" && filepath.Ext(out) == "" {
			out += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", out, "./"+filepath.ToSlash(dir))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		fmt.Println("building", m.ID, "->", out)
		if err := cmd.Run(); err != nil {
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
