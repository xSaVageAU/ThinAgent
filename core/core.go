// Package core lists the plugins compiled into the app: the default agent,
// provider, tools, and panels.
//
// They are ordinary plugins. Each has a manifest, talks to the host through the
// same protocol as a plugin folder, and can be turned off, replaced, or wrapped by
// a third-party plugin. To build a different product, change this list.
package core

import (
	"github.com/thinagent-project/thinagent/core/a2a"
	"github.com/thinagent-project/thinagent/core/agent"
	"github.com/thinagent-project/thinagent/core/devtools"
	"github.com/thinagent-project/thinagent/core/git"
	"github.com/thinagent-project/thinagent/core/mcpclient"
	"github.com/thinagent-project/thinagent/core/memory"
	"github.com/thinagent-project/thinagent/core/modelpicker"
	"github.com/thinagent-project/thinagent/core/openrouter"
	"github.com/thinagent-project/thinagent/core/overseer"
	"github.com/thinagent-project/thinagent/core/selfextend"
	"github.com/thinagent-project/thinagent/core/stats"
	"github.com/thinagent-project/thinagent/core/webtools"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Plugins are the core plugins.
func Plugins() []sdk.Core {
	return []sdk.Core{
		agent.Plugin,
		openrouter.Plugin,
		modelpicker.Plugin,
		devtools.Plugin,
		webtools.Plugin,
		mcpclient.Plugin,
		overseer.Plugin,
		memory.Plugin,
		selfextend.Plugin,
		git.Plugin,
		stats.Plugin,
		a2a.Plugin,
	}
}
