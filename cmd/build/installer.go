package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/internal/appinfo"
	"github.com/thinagent-project/thinagent/internal/pluginbuild"
)

// buildInstaller stages the app and its built plugins in bin/package and
// compiles build/windows/nsis/project.nsi around them.
func buildInstaller(root, appExe string) {
	makensis, err := findMakensis()
	if err != nil {
		fail("installer: %v", err)
	}
	fmt.Println("installer (NSIS)")
	start := time.Now()

	stage := filepath.Join(root, "bin", "package")
	if err := os.RemoveAll(stage); err != nil {
		fail("installer: %v", err)
	}
	n, err := pluginbuild.Stage(root, filepath.Join(stage, "plugins"))
	if err != nil {
		fail("installer: %v", err)
	}
	stagedExe := filepath.Join(stage, filepath.Base(appExe))
	if err := pluginbuild.CopyFile(appExe, stagedExe); err != nil {
		fail("installer: %v", err)
	}
	if err := pluginbuild.CopyFile(filepath.Join(root, "LICENSE"), filepath.Join(stage, "LICENSE.txt")); err != nil {
		fail("installer: %v", err)
	}

	nsisDir := filepath.Join(root, "build", "windows", "nsis")
	run(root, "wails3", "generate", "webview2bootstrapper", "-dir", nsisDir)
	run(nsisDir, makensis, "/V2", "/INPUTCHARSET", "UTF8",
		"/DINFO_PRODUCTVERSION="+appinfo.Version,
		"/DARG_WAILS_"+strings.ToUpper(runtime.GOARCH)+"_BINARY="+stagedExe,
		"/DARG_PACKAGE_DIR="+stage,
		"project.nsi")

	out := filepath.Join(root, "bin", fmt.Sprintf("%s-%s-installer.exe", appinfo.Name, runtime.GOARCH))
	st, err := os.Stat(out)
	if err != nil {
		fail("installer: %v", err)
	}
	fmt.Printf("  ok %s, %d plugins, %.1f MB, %.1fs\n", relPath(root, out), n, float64(st.Size())/(1<<20), time.Since(start).Seconds())
}

func findMakensis() (string, error) {
	if p, err := exec.LookPath("makensis"); err == nil {
		return p, nil
	}
	p := filepath.Join(os.Getenv("ProgramFiles(x86)"), "NSIS", "makensis.exe")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("NSIS is not installed: winget install NSIS.NSIS")
}

func run(dir, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fail("installer: %s: %v", filepath.Base(name), err)
	}
}
