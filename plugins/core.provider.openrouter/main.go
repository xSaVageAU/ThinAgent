// Core plugin: OpenRouter LLM provider (streaming SSE + tool calls + usage).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultBaseURL = "https://openrouter.ai/api/v1"
	defaultModel   = "deepseek/deepseek-chat"
)

type completeReq struct {
	StreamID string           `json:"streamId"`
	Model    string           `json:"model,omitempty"`
	Messages []map[string]any `json:"messages"`
	Tools    []map[string]any `json:"tools,omitempty"`
}

type toolCallAccum struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Func struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type completeResp struct {
	Model     string          `json:"model"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning,omitempty"`
	ToolCalls []toolCallAccum `json:"toolCalls,omitempty"`
	Usage     map[string]any  `json:"usage,omitempty"`
}

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "llm.complete":
		var req completeReq
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return complete(ctx, host, req)
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func getSettingStr(host *sdk.Host, key, def string) string {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return def
}

func getSettingFloat(host *sdk.Host, key string, def float64) float64 {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if f, ok := v.(float64); ok {
			return f
		}
	}
	return def
}

func applyAnthropicCacheControl(model string, msgs []map[string]any) []map[string]any {
	low := strings.ToLower(model)
	if !strings.Contains(low, "claude") && !strings.Contains(low, "anthropic") {
		return msgs
	}
	if len(msgs) == 0 {
		return msgs
	}
	out := make([]map[string]any, len(msgs))
	for i, m := range msgs {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	mark := func(idx int) {
		if idx < 0 || idx >= len(out) {
			return
		}
		if text, ok := out[idx]["content"].(string); ok && text != "" {
			out[idx]["content"] = []map[string]any{
				{
					"type":          "text",
					"text":          text,
					"cache_control": map[string]any{"type": "ephemeral"},
				},
			}
		}
	}
	// Breakpoint 1: frozen system prompt header.
	if out[0]["role"] == "system" {
		mark(0)
	}
	// Breakpoint 2: end of prior conversation history (just before the newest user message).
	if len(out) >= 3 {
		for i := len(out) - 2; i >= 1; i-- {
			if text, ok := out[i]["content"].(string); ok && text != "" {
				mark(i)
				break
			}
		}
	}
	return out
}

func complete(ctx context.Context, host *sdk.Host, req completeReq) (completeResp, error) {
	var sec struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := host.Call("secrets.get", map[string]string{"key": "apiKey"}, &sec); err != nil {
		return completeResp{}, fmt.Errorf("read api key: %w", err)
	}
	apiKey := strings.TrimSpace(sec.Value)
	if !sec.Found || apiKey == "" {
		return completeResp{}, errors.New("OpenRouter API key is not set. Add it in Plugins → OpenRouter.")
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = getSettingStr(host, "model", defaultModel)
	}
	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	temp := getSettingFloat(host, "temperature", 0.7)

	body := map[string]any{
		"model":          model,
		"messages":       applyAnthropicCacheControl(model, req.Messages),
		"temperature":    temp,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return completeResp{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return completeResp{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("HTTP-Referer", "https://github.com/thinagent-project/thinagent")
	httpReq.Header.Set("X-Title", "ThinAgent")

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return completeResp{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(errBody, &apiErr) == nil && apiErr.Error.Message != "" {
			msg = apiErr.Error.Message
		}
		return completeResp{}, fmt.Errorf("OpenRouter HTTP %d: %s", resp.StatusCode, msg)
	}

	var (
		out         completeResp
		contentBuf  strings.Builder
		reasonBuf   strings.Builder
		toolMap     = map[int]*toolCallAccum{}
		maxToolIdx  = -1
	)
	out.Model = model

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}

		var chunk struct {
			Model   string         `json:"model"`
			Usage   map[string]any `json:"usage"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					Reasoning        string `json:"reasoning"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return completeResp{}, errors.New("OpenRouter: " + chunk.Error.Message)
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		reason := d.Reasoning
		if reason == "" {
			reason = d.ReasoningContent
		}
		if reason != "" {
			reasonBuf.WriteString(reason)
			if req.StreamID != "" {
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":  "reasoning.delta",
					"delta": reason,
				})
			}
		}
		if d.Content != "" {
			contentBuf.WriteString(d.Content)
			if req.StreamID != "" {
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":  "text.delta",
					"delta": d.Content,
				})
			}
		}
		for _, tc := range d.ToolCalls {
			acc := toolMap[tc.Index]
			if acc == nil {
				acc = &toolCallAccum{Type: "function"}
				toolMap[tc.Index] = acc
				if tc.Index > maxToolIdx {
					maxToolIdx = tc.Index
				}
			}
			if tc.ID != "" {
				acc.ID = tc.ID
			}
			if tc.Type != "" {
				acc.Type = tc.Type
			}
			if tc.Function.Name != "" {
				acc.Func.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.Func.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return completeResp{}, err
	}

	out.Content = contentBuf.String()
	out.Reasoning = reasonBuf.String()
	for i := 0; i <= maxToolIdx; i++ {
		if tc := toolMap[i]; tc != nil {
			out.ToolCalls = append(out.ToolCalls, *tc)
		}
	}
	return out, nil
}
