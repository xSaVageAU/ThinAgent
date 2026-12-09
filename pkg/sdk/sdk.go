// Package sdk lets a Go program act as a plugin: it speaks the host protocol
// over stdin/stdout so the plugin author only writes a request handler.
package sdk

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
)

// Host calls back into the application (e.g. "sessions.list", "secrets.get", "service.call").
type Host struct {
	peer      *rpc.Peer
	pluginDir string
	dataDir   string
	cacheDir  string
}

func (h *Host) PluginDir() string { return h.pluginDir }
func (h *Host) DataDir() string   { return h.dataDir }
func (h *Host) CacheDir() string  { return h.cacheDir }

func (h *Host) Call(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.peer.Call(ctx, method, params, result)
}

func (h *Host) CallContext(ctx context.Context, method string, params, result any) error {
	return h.peer.Call(ctx, method, params, result)
}

func (h *Host) Notify(method string, params any) error {
	return h.peer.Notify(method, params)
}

// EmitStream sends a streaming chunk/event notification for a streamId (e.g. runId).
func (h *Host) EmitStream(streamID string, payload any) error {
	return h.peer.Notify("stream.event", map[string]any{
		"streamId": streamID,
		"payload":  payload,
	})
}

// ProcessInfo describes a child process the host should track for crash cleanup.
type ProcessInfo struct {
	Label string   `json:"label,omitempty"`
	Exe   string   `json:"exe,omitempty"`
	Args  []string `json:"args,omitempty"`
	Dir   string   `json:"dir,omitempty"`
}

// TrackProcess asks the host to record pid so a later launch can stop it if the
// app crashes. The host only accepts processes whose parent is this backend.
func (h *Host) TrackProcess(pid int, info ProcessInfo) error {
	return h.Call("process.track", map[string]any{
		"pid":   pid,
		"label": info.Label,
		"exe":   info.Exe,
		"args":  info.Args,
		"dir":   info.Dir,
	}, nil)
}

// UntrackProcess forgets pid after it exits.
func (h *Host) UntrackProcess(pid int) error {
	return h.Call("process.untrack", map[string]any{"pid": pid}, nil)
}

// Handler serves plugin methods such as "command.run" or "agent.run".
// Return rpc errors or plain errors; they are relayed to the host.
type Handler func(host *Host, method string, params json.RawMessage) (any, error)

// ContextHandler is like Handler but also receives a cancellable context.
type ContextHandler func(ctx context.Context, host *Host, method string, params json.RawMessage) (any, error)

// CommandCall is the params of the "command.run" method.
type CommandCall struct {
	Command   string `json:"command"`
	Args      string `json:"args"`
	SessionID string `json:"sessionId"`
}

// CommandResult is the result of "command.run".
type CommandResult struct {
	Text string `json:"text"`
}

// Serve runs the plugin until the host closes the pipe or sends "shutdown".
// Log to stderr only: stdout is the protocol channel.
func Serve(h Handler) error {
	return ServeContext(func(_ context.Context, host *Host, method string, params json.RawMessage) (any, error) {
		return h(host, method, params)
	})
}

// ServeContext is like Serve, passing a cancellable context to each request handler.
func ServeContext(h ContextHandler) error {
	return ServeLifecycle(nil, nil, h)
}

// ServeLifecycle is like ServeContext, with optional hooks invoked once after
// "initialize" (onInit) and on "shutdown" / exit (onShutdown).
func ServeLifecycle(onInit func(*Host), onShutdown func(), h ContextHandler) error {
	host := &Host{}
	done := make(chan struct{})
	host.peer = rpc.NewPeer(os.Stdout, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "initialize":
			var init struct {
				PluginDir string `json:"pluginDir"`
				DataDir   string `json:"dataDir"`
				CacheDir  string `json:"cacheDir"`
			}
			_ = json.Unmarshal(params, &init)
			host.pluginDir = init.PluginDir
			host.dataDir = init.DataDir
			host.cacheDir = init.CacheDir
			if onInit != nil {
				go onInit(host)
			}
			return map[string]any{}, nil
		case "shutdown":
			if onShutdown != nil {
				onShutdown()
			}
			go func() { time.Sleep(50 * time.Millisecond); close(done) }()
			return nil, nil
		}
		return h(ctx, host, method, params)
	})
	errc := make(chan error, 1)
	go func() { errc <- host.peer.Serve(os.Stdin) }()
	select {
	case err := <-errc:
		if onShutdown != nil {
			onShutdown()
		}
		return err
	case <-done:
		return nil
	}
}
