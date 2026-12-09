// Command test compiles the plugin backends and runs the Go test suite.
//
//	go build -o test.exe ./cmd/test
//	./test.exe
//	./test.exe -v -run TestHost ./internal/plugins
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/internal/pluginbuild"
)

func main() {
	verbose := flag.Bool("v", false, "verbose test output")
	run := flag.String("run", "", "only run tests matching `regexp`")
	short := flag.Bool("short", false, "run tests in short mode")
	skipPlugins := flag.Bool("skip-plugins", false, "skip rebuilding plugin backends")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Builds plugin backends, then runs `go test`.\n\nUsage: %s [flags] [packages]\n\nPackages default to ./...\n\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()

	root, err := pluginbuild.FindRoot(".")
	if err != nil {
		fail("%v", err)
	}
	fmt.Printf("root %s\n", root)

	if !*skipPlugins {
		plugins, err := pluginbuild.Discover(root)
		if err != nil {
			fail("%v", err)
		}
		fmt.Printf("plugins (%d)\n", len(plugins))
		if len(plugins) > 0 {
			start := time.Now()
			if err := pluginbuild.Build(root, plugins, os.Stdout); err != nil {
				fail("plugins: %v", err)
			}
			fmt.Printf("  ok %.1fs\n", time.Since(start).Seconds())
		}
	}

	patterns := flag.Args()
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	args := []string{"test"}
	if *verbose {
		args = append(args, "-v")
	}
	if *short {
		args = append(args, "-short")
	}
	if *run != "" {
		args = append(args, "-run", *run)
	}
	args = append(args, patterns...)

	fmt.Printf("test %s\n", strings.Join(args[1:], " "))
	start := time.Now()
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fail("tests failed: %v", err)
	}
	fmt.Printf("  ok %.1fs\n", time.Since(start).Seconds())
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "test: "+format+"\n", args...)
	os.Exit(1)
}
