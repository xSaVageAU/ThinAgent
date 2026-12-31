// Core plugin: a Model Context Protocol (MCP) client. It connects to the servers
// the user configured and offers their tools to agents (provides "tools.provider").
//
//	config.go   server settings, where they are stored, importing mcpServers JSON
//	manager.go  the life of each server's connection
//	connect.go  the transports: a local process, streamable HTTP, SSE
//	oauth.go    signing in to remote servers
//	tools.go    MCP tools and results in the app's own form
package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

var (
	currentMu sync.Mutex
	current   *manager
)

// managerFor returns the manager of this run of the plugin. A request can arrive
// before start has, so whichever comes first makes it.
func managerFor(host *sdk.Host) *manager {
	currentMu.Lock()
	defer currentMu.Unlock()
	if current == nil || current.host != host {
		current = newManager(host)
	}
	return current
}

func start(host *sdk.Host) { managerFor(host).load() }

func stop() {
	currentMu.Lock()
	m := current
	currentMu.Unlock()
	if m != nil {
		m.shutdown()
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	m := managerFor(host)
	m.load()
	var a struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		Tool    string `json:"tool"`
		Text    string `json:"text"`
	}
	decode := func(into any) error {
		if len(params) == 0 {
			return nil
		}
		if err := json.Unmarshal(params, into); err != nil {
			return &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return nil
	}
	ok := map[string]any{}
	switch method {
	case "tools.list":
		return contracts.ToolsListResult{Tools: m.toolDefs(ctx)}, nil
	case "tools.call":
		var req contracts.ToolCallRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return m.callTool(ctx, req.Name, req.Arguments)

	// The rest is for the settings card (ui/index.js). None of it returns a secret.
	case "servers.list":
		return map[string]any{"servers": m.list()}, nil
	case "servers.save":
		var req saveRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return ok, m.save(req)
	}

	if err := decode(&a); err != nil {
		return nil, err
	}
	switch method {
	case "servers.import":
		names, err := m.importJSON(a.Text)
		return map[string]any{"names": names}, err
	case "servers.delete":
		return ok, m.remove(a.Name)
	case "servers.setEnabled":
		return ok, m.setEnabled(a.Name, a.Enabled)
	case "servers.setTool":
		return ok, m.setTool(a.Name, a.Tool, a.Enabled)
	case "servers.reconnect":
		return ok, m.connect(a.Name, false)
	case "servers.signIn": // returns at once; the state of the server says how it went
		return ok, m.connect(a.Name, true)
	case "servers.signOut":
		return ok, m.signOut(a.Name)
	}
	return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
}

var errNoServer = errors.New("no MCP server with this name")
