// Command build builds the app and, with -installer, its Windows installer.
// The core plugins are compiled into the app, so there is nothing else to build.
//
//	go run ./cmd/build
//	go run ./cmd/build -installer
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/thinagent-project/thinagent/internal/appinfo"
)

func main() {
	skipApp := flag.Bool("skip-app", false, "use the app that is already in bin (with -installer)")
	installer := flag.Bool("installer", false, "also build the Windows installer (needs NSIS)")
	flag.Parse()

	root, err := findRoot(".")
	if err != nil {
		fail("%v", err)
	}
	appExe := filepath.Join(root, "bin", appinfo.Name+".exe")
	if !*skipApp {
		buildApp(root, appExe)
	}
	if *installer {
		buildInstaller(root, appExe)
	}
}

func buildApp(root, appExe string) {
	wails, err := exec.LookPath("wails3")
	if err != nil {
		fail("wails3 not found in PATH: https://v3alpha.wails.io/getting-started/installation/")
	}
	fmt.Println("app (wails3 build)")
	start := time.Now()
	cmd := exec.Command(wails, "build")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fail("app: %v", err)
	}
	st, err := os.Stat(appExe)
	if err != nil {
		fail("app: wails3 build finished but %s is missing: %v", appExe, err)
	}
	fmt.Printf("  ok %s, %.1f MB, %.1fs\n", relPath(root, appExe), float64(st.Size())/(1<<20), time.Since(start).Seconds())
}

// findRoot is the repository root: the nearest folder above dir with go.mod and main.go.
func findRoot(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		_, modErr := os.Stat(filepath.Join(dir, "go.mod"))
		_, mainErr := os.Stat(filepath.Join(dir, "main.go"))
		if modErr == nil && mainErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run this inside the repository")
		}
		dir = parent
	}
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "build: "+format+"\n", args...)
	os.Exit(1)
}

func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}
