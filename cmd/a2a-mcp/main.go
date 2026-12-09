// Command a2a-mcp is a lightweight stdio MCP server that bridges MCP clients
// (such as Claude Code or Antigravity) to an A2A (Agent2Agent) HTTP server
// (such as ThinAgent's core.a2a.server plugin).
//
// Usage:
//
//	a2a-mcp [-url http://127.0.0.1:19420] [-token <bearer>] [-source claude-code]
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const mcpProtocolVersion = "2024-11-05"

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

type a2aClient struct {
	baseURL string
	token   string
	source  string
	http    *http.Client
	seq     atomic.Int64
}

func newA2AClient(baseURL, token, source string) *a2aClient {
	return &a2aClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		source:  source,
		http:    &http.Client{Timeout: 10 * time.Minute},
	}
}

func (c *a2aClient) getJSON(path string) (json.RawMessage, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach A2A server at %s: %w (is ThinAgent running with core.a2a.server enabled?)", c.baseURL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.RawMessage(b), nil
}

func (c *a2aClient) rpc(method string, params any) (json.RawMessage, error) {
	id := c.seq.Add(1)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach A2A server at %s: %w (is ThinAgent running with core.a2a.server enabled?)", c.baseURL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, fmt.Errorf("invalid JSON-RPC response: %w", err)
	}
	if env.Error != nil {
		return nil, fmt.Errorf("A2A error %d: %s", env.Error.Code, env.Error.Message)
	}
	return env.Result, nil
}

type bridge struct {
	client *a2aClient
}

func (b *bridge) tools() []map[string]any {
	return []map[string]any{
		{
			"name":        "a2a_agent_info",
			"description": "Fetch the remote A2A agent card and (when connected to ThinAgent) the list of registered workspace projects.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "a2a_send_task",
			"description": "Delegate a new task to the A2A agent (ThinAgent) or send a follow-up message to an existing session/context. Returns a taskId and contextId (ThinAgent sessionId) for monitoring or follow-ups.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prompt": map[string]any{
						"type":        "string",
						"description": "Task instructions or follow-up message to send to the agent.",
					},
					"project_path": map[string]any{
						"type":        "string",
						"description": "Optional absolute path to the workspace/project folder on disk.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Optional existing ThinAgent project ID.",
					},
					"context_id": map[string]any{
						"type":        "string",
						"description": "Optional contextId (ThinAgent sessionId) to continue an existing conversation.",
					},
					"task_id": map[string]any{
						"type":        "string",
						"description": "Optional previous taskId to continue in the same session.",
					},
					"wait": map[string]any{
						"type":        "boolean",
						"description": "If true, wait until the agent finishes this turn before returning. Default false (returns immediately so you can poll with a2a_get_task).",
					},
				},
				"required": []string{"prompt"},
			},
		},
		{
			"name":        "a2a_get_task",
			"description": "Check the current status (working, completed, failed, canceled), recent tool activity, and partial/final response of a delegated A2A task.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "The taskId returned by a2a_send_task.",
					},
					"context_id": map[string]any{
						"type":        "string",
						"description": "Optional contextId (ThinAgent sessionId) if you want the latest task in that session.",
					},
				},
			},
		},
		{
			"name":        "a2a_cancel_task",
			"description": "Cancel an active delegated A2A task.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "The taskId to cancel.",
					},
				},
				"required": []string{"task_id"},
			},
		},
		{
			"name":        "a2a_list_tasks",
			"description": "List active and recent tasks delegated to the A2A server.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func (b *bridge) callTool(name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "a2a_agent_info":
		card, err := b.client.getJSON("/.well-known/agent-card.json")
		if err != nil {
			return nil, err
		}
		out := map[string]any{"agentCard": card}
		if projs, err := b.client.rpc("thinagent/projects", map[string]any{}); err == nil {
			out["thinagentProjects"] = projs
		}
		return toolJSONResult(out), nil

	case "a2a_send_task":
		var a struct {
			Prompt      string `json:"prompt"`
			ProjectPath string `json:"project_path"`
			ProjectID   string `json:"project_id"`
			ContextID   string `json:"context_id"`
			TaskID      string `json:"task_id"`
			Wait        bool   `json:"wait"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		msg := map[string]any{
			"role":  "user",
			"parts": []map[string]any{{"kind": "text", "text": a.Prompt}},
		}
		if a.ContextID != "" {
			msg["contextId"] = a.ContextID
		}
		if a.TaskID != "" {
			msg["taskId"] = a.TaskID
		}
		meta := map[string]any{}
		if a.ProjectPath != "" {
			meta["projectPath"] = a.ProjectPath
		}
		if a.ProjectID != "" {
			meta["projectId"] = a.ProjectID
		}
		if b.client.source != "" {
			meta["source"] = b.client.source
		}
		res, err := b.client.rpc("message/send", map[string]any{
			"message":       msg,
			"configuration": map[string]any{"blocking": a.Wait},
			"metadata":      meta,
		})
		if err != nil {
			return nil, err
		}
		return toolRawResult(res), nil

	case "a2a_get_task":
		var a struct {
			TaskID    string `json:"task_id"`
			ContextID string `json:"context_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		res, err := b.client.rpc("tasks/get", map[string]any{
			"id":        a.TaskID,
			"contextId": a.ContextID,
		})
		if err != nil {
			return nil, err
		}
		return toolRawResult(res), nil

	case "a2a_cancel_task":
		var a struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		res, err := b.client.rpc("tasks/cancel", map[string]any{"id": a.TaskID})
		if err != nil {
			return nil, err
		}
		return toolRawResult(res), nil

	case "a2a_list_tasks":
		res, err := b.client.rpc("tasks/list", map[string]any{})
		if err != nil {
			return nil, err
		}
		return toolRawResult(res), nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func toolJSONResult(v any) map[string]any {
	b, _ := json.MarshalIndent(v, "", "  ")
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(b)}},
	}
}

func toolRawResult(raw json.RawMessage) map[string]any {
	var pretty bytes.Buffer
	if json.Indent(&pretty, raw, "", "  ") == nil {
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": pretty.String()}},
		}
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(raw)}},
	}
}

func toolErrorResult(err error) map[string]any {
	return map[string]any{
		"isError": true,
		"content": []map[string]any{{"type": "text", "text": err.Error()}},
	}
}

func (b *bridge) handleRequest(req mcpRequest) *mcpResponse {
	// Notifications have no ID and expect no response.
	isNotif := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return &mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name":    "thinagent-a2a-mcp",
					"version": "0.1.0",
				},
			},
		}
	case "notifications/initialized", "initialized":
		return nil
	case "ping":
		return &mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return &mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": b.tools()},
		}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return &mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		res, err := b.callTool(p.Name, p.Arguments)
		if err != nil {
			return &mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  toolErrorResult(err),
			}
		}
		return &mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}
	default:
		if isNotif {
			return nil
		}
		return &mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func serveStdio(r io.Reader, w io.Writer, b *bridge) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req mcpRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(mcpResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &mcpError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		if resp := b.handleRequest(req); resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	urlFlag := flag.String("url", envOr("A2A_URL", "http://127.0.0.1:19420"), "A2A server base URL")
	tokenFlag := flag.String("token", envOr("A2A_TOKEN", ""), "Optional Bearer token for the A2A server")
	sourceFlag := flag.String("source", envOr("A2A_SOURCE", "mcp"), "Caller label recorded in ThinAgent session metadata (e.g. claude-code, antigravity)")
	flag.Parse()

	b := &bridge{client: newA2AClient(*urlFlag, *tokenFlag, *sourceFlag)}
	if err := serveStdio(os.Stdin, os.Stdout, b); err != nil {
		fmt.Fprintln(os.Stderr, "a2a-mcp:", err)
		os.Exit(1)
	}
}
