// Command build builds the app and every Go plugin backend in one run.
//
//	go build -o build.exe ./cmd/build
//	./build.exe
//	./build.exe -clean
//	./build.exe -installer
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/thinagent-project/thinagent/internal/appinfo"
	"github.com/thinagent-project/thinagent/internal/pluginbuild"
)

func main() {
	clean := flag.Bool("clean", false, "delete built binaries before building")
	skipPlugins := flag.Bool("skip-plugins", false, "skip plugin backend builds")
	skipApp := flag.Bool("skip-app", false, "skip the app build (wails3 build)")
	installer := flag.Bool("installer", false, "also build the Windows installer (needs NSIS)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Builds every Go plugin backend and the app itself.\n\nUsage: %s [flags]\n\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()

	if *skipPlugins && *skipApp && !*installer {
		fail("nothing to build: -skip-plugins and -skip-app are both set")
	}
	root, err := pluginbuild.FindRoot(".")
	if err != nil {
		fail("%v", err)
	}
	plugins, err := pluginbuild.Discover(root)
	if err != nil {
		fail("%v", err)
	}
	if !*skipPlugins && len(plugins) == 0 {
		fail("no Go plugin backends found under %s", filepath.Join(root, "plugins"))
	}

	appExe := filepath.Join(root, "bin", appinfo.Name+".exe")
	fmt.Printf("root %s\n", root)

	if *clean {
		if err := pluginbuild.Clean(root, plugins); err != nil {
			fail("clean: %v", err)
		}
		if err := os.Remove(appExe); err != nil && !os.IsNotExist(err) {
			fail("clean: %v", err)
		}
		fmt.Println("clean built binaries")
	}

	if !*skipPlugins {
		fmt.Printf("plugins (%d)\n", len(plugins))
		start := time.Now()
		if err := pluginbuild.Build(root, plugins, os.Stdout); err != nil {
			fail("plugins: %v", err)
		}
		fmt.Printf("  ok %.1fs\n", time.Since(start).Seconds())
	}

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
