package overseer

import (
	"embed"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

//go:embed plugin.json ui
var files embed.FS

// Plugin is this core plugin.
var Plugin = sdk.Core{Files: files, Backend: &sdk.Plugin{Handle: handle}}
