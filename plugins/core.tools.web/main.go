// Core plugin: read-only web tools (provides "tools.provider").
//
//	web_search  query the configured search service (Tavily or Brave Search)
//	web_fetch   fetch a URL and return its readable text
package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "tools.list":
		return contracts.ToolsListResult{Tools: toolDefs()}, nil
	case "tools.call":
		var req struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		out, isErr := execute(ctx, configFrom(host), req.Name, argsObject(req.Arguments))
		return contracts.ToolCallResult{Output: out, IsError: isErr}, nil
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

// config is everything a tool call needs, read from settings per call.
type config struct {
	provider          string // "tavily" | "brave"
	tavilyKey         string
	braveKey          string
	maxResults        int
	allowPrivateHosts bool
	tavilyURL         string // overridable for tests (undeclared setting tavilyBaseUrl)
	braveURL          string // overridable for tests (undeclared setting braveBaseUrl)
}

const (
	defaultTavilyURL = "https://api.tavily.com/search"
	defaultBraveURL  = "https://api.search.brave.com/res/v1/web/search"
)

func configFrom(host *sdk.Host) config {
	get := func(key string) any {
		var v any
		_ = host.Call("settings.get", map[string]string{"key": key}, &v)
		return v
	}
	str := func(key, def string) string {
		if s, ok := get(key).(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		return def
	}
	secret := func(key string) string {
		var res struct {
			Value string `json:"value"`
		}
		_ = host.Call("secrets.get", map[string]string{"key": key}, &res)
		return strings.TrimSpace(res.Value)
	}
	c := config{
		provider:   str("searchProvider", "tavily"),
		tavilyKey:  secret("tavilyApiKey"),
		braveKey:   secret("braveApiKey"),
		maxResults: 5,
		tavilyURL:  str("tavilyBaseUrl", defaultTavilyURL),
		braveURL:   str("braveBaseUrl", defaultBraveURL),
	}
	if f, ok := get("maxResults").(float64); ok && f >= 1 {
		c.maxResults = int(f)
	}
	if b, ok := get("allowPrivateHosts").(bool); ok {
		c.allowPrivateHosts = b
	}
	return c
}

// argsObject accepts the arguments as a JSON-encoded string (the contract) or an object.
func argsObject(raw json.RawMessage) json.RawMessage {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return json.RawMessage("{}")
		}
		return json.RawMessage(s)
	}
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

func execute(ctx context.Context, c config, name string, args json.RawMessage) (string, bool) {
	switch name {
	case "web_search":
		var a struct {
			Query      string `json:"query"`
			MaxResults int    `json:"max_results"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if strings.TrimSpace(a.Query) == "" {
			return "query is required", true
		}
		n := a.MaxResults
		if n <= 0 {
			n = c.maxResults
		}
		n = min(max(n, 1), 10)
		out, err := search(ctx, c, strings.TrimSpace(a.Query), n)
		if err != nil {
			return "web_search: " + err.Error(), true
		}
		return out, false
	case "web_fetch":
		var a struct {
			URL      string `json:"url"`
			MaxChars int    `json:"max_chars"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		out, err := fetchText(ctx, c, strings.TrimSpace(a.URL), a.MaxChars)
		if err != nil {
			return "web_fetch: " + err.Error(), true
		}
		return out, false
	}
	return "unknown tool: " + name, true
}

func toolDefs() []contracts.ToolDef {
	def := func(name, desc string, props map[string]any, required []string) contracts.ToolDef {
		return contracts.ToolDef{Type: "function", Function: contracts.ToolDefFunc{
			Name:        name,
			Description: desc,
			Parameters:  map[string]any{"type": "object", "properties": props, "required": required},
		}}
	}
	return []contracts.ToolDef{
		def("web_search",
			"Search the web. Returns titles, URLs, and snippets of the top results. Use for current events, facts you are unsure of, documentation, or anything after your training data. Follow up with web_fetch to read a result in full.",
			map[string]any{
				"query":       map[string]any{"type": "string", "description": "Search query"},
				"max_results": map[string]any{"type": "integer", "description": "Number of results, 1-10 (default from settings)"},
			}, []string{"query"}),
		def("web_fetch",
			"Fetch a web page (http or https) and return its readable text, without markup. Use to read a search result or a URL the user gave.",
			map[string]any{
				"url":       map[string]any{"type": "string", "description": "Absolute http(s) URL"},
				"max_chars": map[string]any{"type": "integer", "description": "Maximum characters of text to return (default 20000, at most 60000)"},
			}, []string{"url"}),
	}
}
