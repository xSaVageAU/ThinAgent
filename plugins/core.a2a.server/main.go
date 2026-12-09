// Core plugin: Local A2A (Agent2Agent) HTTP/JSON-RPC/SSE server.
// Exposes ThinAgent on 127.0.0.1:<port> so external agents (Claude Code, Antigravity, etc.)
// can delegate tasks, monitor live runs, and send follow-up messages.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const defaultPort = 19420

// hostBackend adapts sdk.Host RPC calls to the A2A Server's Backend interface.
type hostBackend struct {
	host *sdk.Host
}

func (b *hostBackend) ListProjects() ([]thinagentProject, error) {
	var out []thinagentProject
	err := b.host.Call("projects.list", nil, &out)
	return out, err
}

func (b *hostBackend) CreateProject(name, rootPath string) (thinagentProject, error) {
	var out thinagentProject
	err := b.host.Call("projects.create", map[string]any{
		"name":     name,
		"rootPath": rootPath,
	}, &out)
	return out, err
}

func (b *hostBackend) StartRun(sessionID, projectID, text string) (thinagentRunStart, error) {
	var out thinagentRunStart
	err := b.host.Call("chat.startRun", map[string]any{
		"sessionId": sessionID,
		"projectId": projectID,
		"text":      text,
	}, &out)
	return out, err
}

func (b *hostBackend) CancelRun(runID string) error {
	return b.host.Call("chat.cancelRun", map[string]any{"runId": runID}, nil)
}

func (b *hostBackend) ActiveRuns() ([]thinagentActiveRun, error) {
	var out []thinagentActiveRun
	err := b.host.Call("chat.activeRuns", nil, &out)
	return out, err
}

func (b *hostBackend) GetSession(sessionID string) (thinagentSession, error) {
	var out thinagentSession
	err := b.host.Call("session.get", map[string]any{"id": sessionID}, &out)
	return out, err
}

func (b *hostBackend) SetSessionMeta(sessionID, key string, val any) error {
	return b.host.Call("session.setMeta", map[string]any{
		"id":    sessionID,
		"key":   key,
		"value": val,
	}, nil)
}

var (
	srvMu   sync.Mutex
	a2aSrv  *Server
	httpSrv *http.Server
)

func startHTTPServer(host *sdk.Host) {
	port := readIntSetting(host, "port", defaultPort)
	if port < 1024 || port > 65535 {
		port = defaultPort
	}
	autoCreate := readBoolSetting(host, "autoCreateProject", true)
	token := readSecret(host, "authToken")

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("a2a.server: failed to listen on %s: %v", addr, err)
		return
	}

	s := NewServer(&hostBackend{host: host}, Config{
		BaseURL:           "http://" + addr,
		AuthToken:         token,
		AutoCreateProject: autoCreate,
	})
	hs := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	srvMu.Lock()
	a2aSrv = s
	httpSrv = hs
	srvMu.Unlock()

	log.Printf("a2a.server: listening on http://%s (auth=%v)", addr, token != "")
	if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Printf("a2a.server: serve error: %v", err)
	}
}

func stopHTTPServer() {
	srvMu.Lock()
	hs := httpSrv
	httpSrv = nil
	srvMu.Unlock()
	if hs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
	}
}

func handle(_ context.Context, _ *sdk.Host, method string, params json.RawMessage) (any, error) {
	if method == "event" {
		var env struct {
			Topic   string            `json:"topic"`
			Payload thinagentRunEvent `json:"payload"`
		}
		if json.Unmarshal(params, &env) == nil {
			srvMu.Lock()
			s := a2aSrv
			srvMu.Unlock()
			if s != nil {
				s.OnRunEvent(env.Payload)
			}
		}
		return nil, nil
	}
	return nil, nil
}

func readIntSetting(host *sdk.Host, key string, fallback int) int {
	var v any
	if err := host.Call("settings.get", map[string]any{"key": key}, &v); err != nil || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return fallback
	}
}

func readBoolSetting(host *sdk.Host, key string, fallback bool) bool {
	var v any
	if err := host.Call("settings.get", map[string]any{"key": key}, &v); err != nil || v == nil {
		return fallback
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}

func readSecret(host *sdk.Host, key string) string {
	var res struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := host.Call("secrets.get", map[string]any{"key": key}, &res); err != nil || !res.Found {
		return ""
	}
	return res.Value
}

func main() {
	log.SetFlags(0)
	if err := sdk.ServeLifecycle(startHTTPServer, stopHTTPServer, handle); err != nil {
		log.Fatal(err)
	}
}
