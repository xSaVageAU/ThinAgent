package modelpicker

import (
	"embed"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

//go:embed plugin.json ui
var files embed.FS

// Plugin is this core plugin. It is only UI.
var Plugin = sdk.Core{Files: files}
