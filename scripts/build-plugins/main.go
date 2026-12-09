// Command build-plugins compiles every Go plugin backend under ./plugins.
//
//	go run ./scripts/build-plugins
//
// A plugin is built when its plugin.json declares a backend and the dir has a main.go.
package main

import (
	"fmt"
	"os"

	"github.com/thinagent-project/thinagent/internal/pluginbuild"
)

func main() {
	root, err := pluginbuild.FindRoot(".")
	if err != nil {
		fatal(err)
	}
	plugins, err := pluginbuild.Discover(root)
	if err != nil {
		fatal(err)
	}
	if err := pluginbuild.Build(root, plugins, os.Stdout); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "build-plugins:", err)
	os.Exit(1)
}
