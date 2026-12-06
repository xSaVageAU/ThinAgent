// Package sdk lets a Go program act as a plugin: it speaks the host protocol
// over stdin/stdout so the plugin author only writes a request handler.
package sdk

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/hearth-project/hearth/pkg/rpc"
)

// Host calls back into the application (e.g. "sessions.list").
type Host struct{ peer *rpc.Peer }

func (h *Host) Call(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return h.peer.Call(ctx, method, params, result)
}

// Handler serves plugin methods such as "command.run". Return rpc errors or
// plain errors; they are relayed to the host.
type Handler func(host *Host, method string, params json.RawMessage) (any, error)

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
	host := &Host{}
	done := make(chan struct{})
	host.peer = rpc.NewPeer(os.Stdout, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "initialize":
			return map[string]any{}, nil
		case "shutdown":
			go func() { time.Sleep(50 * time.Millisecond); close(done) }()
			return nil, nil
		}
		return h(host, method, params)
	})
	errc := make(chan error, 1)
	go func() { errc <- host.peer.Serve(os.Stdin) }()
	select {
	case err := <-errc:
		return err
	case <-done:
		return nil
	}
}
