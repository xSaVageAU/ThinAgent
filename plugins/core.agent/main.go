// Core plugin: Default streaming agent loop (implements the "agent.runner" role).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hearth-project/hearth/pkg/rpc"
	"github.com/hearth-project/hearth/pkg/sdk"
)

const defaultSystemPrompt = "You are a helpful, concise AI assistant."

type part struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

type message struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Parts []part `json:"parts"`
	Text  string `json:"text"`
}

type session struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId,omitempty"`
	Title     string    `json:"title"`
	Messages  []message `json:"messages"`
}

type project struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RootPath string `json:"rootPath"`
}

type runReq struct {
	StreamID string   `json:"streamId"`
	Session  session  `json:"session"`
	Project  *project `json:"project,omitempty"`
}

var (
	streams   sync.Map // subStreamID -> func(json.RawMessage)
	streamSeq atomic.Int64
)

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "stream.event":
		var ev struct {
			StreamID string          `json:"streamId"`
			Payload  json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(params, &ev) == nil && ev.StreamID != "" {
			if fn, ok := streams.Load(ev.StreamID); ok {
				fn.(func(json.RawMessage))(ev.Payload)
			}
		}
		return nil, nil

	case "agent.run":
		var req runReq
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return runAgent(ctx, host, req)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func getSystemPrompt(host *sdk.Host, proj *project) string {
	prompt := defaultSystemPrompt
	var v any
	if err := host.Call("settings.get", map[string]string{"key": "systemPrompt"}, &v); err == nil {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			prompt = strings.TrimSpace(s)
		}
	}
	if proj != nil && proj.RootPath != "" {
		prompt += fmt.Sprintf("\n\nActive project: %s (%s)", proj.Name, proj.RootPath)
	}
	return prompt
}

func buildMessages(sess session, sysPrompt string) []map[string]any {
	out := []map[string]any{
		{"role": "system", "content": sysPrompt},
	}
	for _, m := range sess.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		text := m.Text
		if text == "" && len(m.Parts) > 0 {
			var sb strings.Builder
			for _, p := range m.Parts {
				if p.Type == "text" && p.Text != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(p.Text)
				}
			}
			text = sb.String()
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		out = append(out, map[string]any{
			"role":    m.Role,
			"content": text,
		})
	}
	return out
}

func runAgent(ctx context.Context, host *sdk.Host, req runReq) (any, error) {
	sysPrompt := getSystemPrompt(host, req.Project)
	msgs := buildMessages(req.Session, sysPrompt)

	// Allow plugins registered on "agent.beforeTurn" to observe or enrich messages.
	var hookRes struct {
		Handled bool           `json:"handled"`
		Result  map[string]any `json:"result"`
	}
	_ = host.CallContext(ctx, "hook.run", map[string]any{
		"hook": "agent.beforeTurn",
		"payload": map[string]any{
			"sessionId":    req.Session.ID,
			"systemPrompt": sysPrompt,
		},
	}, &hookRes)
	if !hookRes.Handled && hookRes.Result != nil {
		if sp, ok := hookRes.Result["systemPrompt"].(string); ok && sp != "" {
			msgs[0]["content"] = sp
		}
	}

	subID := fmt.Sprintf("llm-%d", streamSeq.Add(1))
	var (
		mu          sync.Mutex
		reasonID    string
		textID      string
		partCounter int
	)

	streams.Store(subID, func(raw json.RawMessage) {
		var chunk struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		}
		if json.Unmarshal(raw, &chunk) != nil || chunk.Delta == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch chunk.Type {
		case "reasoning.delta":
			if reasonID == "" {
				partCounter++
				reasonID = fmt.Sprintf("%s-p%d", req.StreamID, partCounter)
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type": "part.added",
					"part": map[string]any{"id": reasonID, "type": "reasoning", "text": ""},
				})
			}
			_ = host.EmitStream(req.StreamID, map[string]any{
				"type":   "part.delta",
				"partId": reasonID,
				"delta":  chunk.Delta,
			})
		case "text.delta":
			if textID == "" {
				partCounter++
				textID = fmt.Sprintf("%s-p%d", req.StreamID, partCounter)
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type": "part.added",
					"part": map[string]any{"id": textID, "type": "text", "text": ""},
				})
			}
			_ = host.EmitStream(req.StreamID, map[string]any{
				"type":   "part.delta",
				"partId": textID,
				"delta":  chunk.Delta,
			})
		}
	})
	defer streams.Delete(subID)

	var resp struct {
		Model string         `json:"model"`
		Usage map[string]any `json:"usage"`
	}
	err := host.CallContext(ctx, "service.stream", map[string]any{
		"role":     "llm.provider",
		"method":   "llm.complete",
		"streamId": subID,
		"params": map[string]any{
			"streamId": subID,
			"messages": msgs,
		},
	}, &resp)
	if err != nil {
		return nil, err
	}
	if resp.Model != "" {
		_ = host.EmitStream(req.StreamID, map[string]any{"type": "meta", "key": "model", "value": resp.Model})
	}
	if resp.Usage != nil {
		_ = host.EmitStream(req.StreamID, map[string]any{"type": "meta", "key": "usage", "value": resp.Usage})
	}
	return map[string]any{"ok": true, "model": resp.Model}, nil
}
