// Core plugin: Local A2A (Agent2Agent) HTTP/JSON-RPC/SSE server.
// Exposes ThinAgent on 127.0.0.1:<port> so external agents (Claude Code, Antigravity, etc.)
// can delegate tasks, monitor live runs, and send follow-up messages.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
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

func (b *hostBackend) StartRun(sessionID, projectID, text, ownerLabel string) (thinagentRunStart, error) {
	var out thinagentRunStart
	err := b.host.Call("chat.startRun", contracts.StartRunRequest{
		SessionID:  sessionID,
		ProjectID:  projectID,
		Text:       text,
		Owned:      true,
		OwnerLabel: ownerLabel,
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

// thinagentSummary mirrors the chat session summary returned by sessions.list.
type thinagentSummary struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId,omitempty"`
	Title     string         `json:"title"`
	UpdatedAt int64          `json:"updatedAt"`
	Count     int            `json:"count"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// a2aSessionInfo is the mode-facing view of a delegated session.
type a2aSessionInfo struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId,omitempty"`
	Title     string `json:"title"`
	Source    string `json:"source"`
	UpdatedAt int64  `json:"updatedAt"`
	Count     int    `json:"count"`
	Live      bool   `json:"live"`
}

// a2aSessions keeps sessions delegated through A2A and drops everything else.
func a2aSessions(list []thinagentSummary, active []thinagentActiveRun) []a2aSessionInfo {
	live := make(map[string]bool, len(active))
	for _, r := range active {
		live[r.SessionID] = true
	}
	out := make([]a2aSessionInfo, 0, len(list))
	for _, s := range list {
		source, _ := s.Meta["a2a.source"].(string)
		if source == "" {
			continue
		}
		out = append(out, a2aSessionInfo{
			ID:        s.ID,
			ProjectID: s.ProjectID,
			Title:     s.Title,
			Source:    source,
			UpdatedAt: s.UpdatedAt,
			Count:     s.Count,
			Live:      live[s.ID],
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

var (
	srvMu   sync.Mutex
	a2aSrv  *Server
	httpSrv *http.Server
	a2aAddr string
)

func startHTTPServer(host *sdk.Host) {
	claimLegacySessions(host)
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
	a2aAddr = addr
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
	a2aSrv = nil
	a2aAddr = ""
	srvMu.Unlock()
	if hs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
	}
}

func handle(_ context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "event":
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

	case "ui.status":
		srvMu.Lock()
		listening, addr := httpSrv != nil, a2aAddr
		srvMu.Unlock()
		return map[string]any{"listening": listening, "addr": addr}, nil

	case "ui.sessions":
		var list []thinagentSummary
		if err := host.Call("sessions.list", nil, &list); err != nil {
			return nil, err
		}
		active, _ := (&hostBackend{host: host}).ActiveRuns()
		return map[string]any{"sessions": a2aSessions(list, active)}, nil

	case "ui.session":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		if args.ID == "" {
			return nil, errors.New("session id is required")
		}
		backend := &hostBackend{host: host}
		sess, err := backend.GetSession(args.ID)
		if err != nil {
			return nil, err
		}
		source, _ := sess.Meta["a2a.source"].(string)
		if source == "" {
			return nil, errors.New("not an A2A session")
		}
		live := false
		if active, err := backend.ActiveRuns(); err == nil {
			for _, r := range active {
				if r.SessionID == args.ID {
					live = true
					break
				}
			}
		}
		return map[string]any{"session": sess, "live": live}, nil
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

// pluginID is this plugin's manifest id.
const pluginID = "core.a2a.server"

// claimLegacySessions marks sessions delegated before sessions had owners (they
// carry only meta "a2a.source") as owned by this plugin, so the chat shell leaves
// them out of Chats and Projects.
func claimLegacySessions(host *sdk.Host) {
	var list []thinagentSummary
	if err := host.Call("sessions.list", nil, &list); err != nil {
		log.Printf("a2a.server: list sessions: %v", err)
		return
	}
	for _, s := range list {
		source, _ := s.Meta["a2a.source"].(string)
		owner, _ := s.Meta[contracts.SessionMetaOwner].(string)
		if source == "" || owner != "" {
			continue
		}
		for key, val := range map[string]string{
			contracts.SessionMetaOwner:      pluginID,
			contracts.SessionMetaOwnerLabel: sourceLabel(source),
		} {
			if err := host.Call("session.setMeta", map[string]any{"id": s.ID, "key": key, "value": val}, nil); err != nil {
				log.Printf("a2a.server: claim session %s: %v", s.ID, err)
			}
		}
	}
}
