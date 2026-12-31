package mcpclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Transports.
const (
	typeStdio = "stdio" // a program on this computer
	typeHTTP  = "http"  // streamable HTTP
	typeSSE   = "sse"   // the HTTP transport from before 2025-03
)

// config is one server as stored in the setting "servers", by name. The values of
// environment variables and headers are often credentials, so only their names are
// here; the values are in the secrets store (secretValues).
type config struct {
	Type          string   `json:"type"`
	Command       string   `json:"command,omitempty"`
	Args          []string `json:"args,omitempty"`
	Cwd           string   `json:"cwd,omitempty"`
	Env           []string `json:"env,omitempty"`
	URL           string   `json:"url,omitempty"`
	Headers       []string `json:"headers,omitempty"`
	ClientID      string   `json:"oauthClientId,omitempty"` // for sign-in without automatic registration
	Disabled      bool     `json:"disabled,omitempty"`
	DisabledTools []string `json:"disabledTools,omitempty"`
}

// secretValues is the secret "server.<name>".
type secretValues struct {
	Env          map[string]string `json:"env,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	ClientSecret string            `json:"clientSecret,omitempty"`
}

func (s secretValues) empty() bool {
	return len(s.Env) == 0 && len(s.Headers) == 0 && s.ClientSecret == ""
}

var (
	validName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}$`)
	validEnv    = regexp.MustCompile(`^[^=\x00\s]+$`)
	validHeader = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	notNameChar = regexp.MustCompile(`[^A-Za-z0-9 ._-]+`)
)

// check cleans up c and says what is wrong with it.
func (c *config) check(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid server name %q: use up to 40 letters, digits, spaces, dots, dashes, and underscores", name)
	}
	c.Command, c.Cwd, c.URL, c.ClientID = strings.TrimSpace(c.Command), strings.TrimSpace(c.Cwd), strings.TrimSpace(c.URL), strings.TrimSpace(c.ClientID)
	switch c.Type {
	case typeStdio:
		if c.Command == "" {
			return errors.New("a command is required")
		}
		c.URL, c.Headers, c.ClientID = "", nil, ""
	case typeHTTP, typeSSE:
		u, err := url.Parse(c.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("the URL must start with http:// or https://")
		}
		c.Command, c.Args, c.Cwd, c.Env = "", nil, "", nil
	default:
		return fmt.Errorf("unknown server type %q", c.Type)
	}
	for _, k := range c.Env {
		if !validEnv.MatchString(k) {
			return fmt.Errorf("invalid environment variable name %q", k)
		}
	}
	for _, k := range c.Headers {
		if !validHeader.MatchString(k) {
			return fmt.Errorf("invalid header name %q", k)
		}
	}
	return nil
}

// ---- Storage ----

func secretKey(name string) string { return "server." + name }
func oauthKey(name string) string  { return "oauth." + name }

func readConfigs(host *sdk.Host) (map[string]config, error) {
	out := map[string]config{}
	var raw json.RawMessage
	if err := host.Call("settings.get", map[string]string{"key": "servers"}, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("the saved server list cannot be read: %w", err)
	}
	return out, nil
}

func writeConfigs(host *sdk.Host, c map[string]config) error {
	return host.Call("settings.set", map[string]any{"key": "servers", "value": c}, nil)
}

// readSecret decodes a JSON secret into v and reports whether there was one.
func readSecret(host *sdk.Host, key string, v any) (bool, error) {
	var res struct {
		Value string `json:"value"`
	}
	if err := host.Call("secrets.get", map[string]string{"key": key}, &res); err != nil {
		return false, err
	}
	if res.Value == "" {
		return false, nil
	}
	return true, json.Unmarshal([]byte(res.Value), v)
}

// writeSecret stores v as JSON; nil removes the secret.
func writeSecret(host *sdk.Host, key string, v any) error {
	value := ""
	if v != nil {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		value = string(b)
	}
	return host.Call("secrets.set", map[string]string{"key": key, "value": value}, nil)
}

func writeValues(host *sdk.Host, name string, v secretValues) error {
	if v.empty() {
		return writeSecret(host, secretKey(name), nil)
	}
	return writeSecret(host, secretKey(name), v)
}

// ---- Import ----

type imported struct {
	name   string
	cfg    config
	values secretValues
}

// parseImport reads the JSON that MCP servers document for other apps:
// {"mcpServers": {name: {...}}}, the same under "servers", or the inner object alone.
func parseImport(text string) ([]imported, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &root); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	for _, key := range []string{"mcpServers", "servers"} {
		if inner, ok := root[key]; ok {
			root = nil
			if err := json.Unmarshal(inner, &root); err != nil {
				return nil, fmt.Errorf("%q must be an object of servers by name", key)
			}
			break
		}
	}
	_, command := root["command"]
	_, address := root["url"]
	if command || address {
		return nil, errors.New(`the server has no name: use {"mcpServers": {"name": {...}}}`)
	}
	var out []imported
	for name, raw := range root {
		var e struct {
			Type      string         `json:"type"`
			Command   string         `json:"command"`
			Args      []string       `json:"args"`
			Cwd       string         `json:"cwd"`
			Env       map[string]any `json:"env"`
			URL       string         `json:"url"`
			ServerURL string         `json:"serverUrl"`
			Headers   map[string]any `json:"headers"`
			Disabled  bool           `json:"disabled"`
			OAuth     struct {
				ClientID     string `json:"clientId"`
				ClientSecret string `json:"clientSecret"`
			} `json:"oauth"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, fmt.Errorf("server %q: %w", name, err)
		}
		im := imported{
			// Registry names look like "io.github.owner/server".
			name: strings.Trim(notNameChar.ReplaceAllString(name, "-"), " ._-"),
			cfg:  config{Command: e.Command, Args: e.Args, Cwd: e.Cwd, URL: e.URL, ClientID: e.OAuth.ClientID, Disabled: e.Disabled},
		}
		if im.cfg.URL == "" {
			im.cfg.URL = e.ServerURL
		}
		switch strings.ToLower(e.Type) {
		case "sse":
			im.cfg.Type = typeSSE
		case "http", "streamable-http", "streamablehttp", "streamable_http":
			im.cfg.Type = typeHTTP
		case "stdio", "local":
			im.cfg.Type = typeStdio
		case "", "remote":
			switch {
			case e.Command != "":
				im.cfg.Type = typeStdio
			case strings.HasSuffix(strings.TrimRight(im.cfg.URL, "/"), "/sse"):
				im.cfg.Type = typeSSE
			default:
				im.cfg.Type = typeHTTP
			}
		default:
			return nil, fmt.Errorf("server %q: unknown type %q", name, e.Type)
		}
		im.cfg.Env, im.values.Env = split(e.Env)
		im.cfg.Headers, im.values.Headers = split(e.Headers)
		im.values.ClientSecret = e.OAuth.ClientSecret
		if err := im.cfg.check(im.name); err != nil {
			return nil, fmt.Errorf("server %q: %w", name, err)
		}
		im.values = im.values.only(im.cfg)
		out = append(out, im)
	}
	if len(out) == 0 {
		return nil, errors.New("no servers found in the JSON")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// split separates names, sorted, from values.
func split(m map[string]any) ([]string, map[string]string) {
	var names []string
	values := map[string]string{}
	for k, v := range m {
		names = append(names, k)
		if s, ok := v.(string); ok {
			values[k] = s
		} else {
			values[k] = fmt.Sprint(v)
		}
	}
	sort.Strings(names)
	return names, values
}

// only drops the values c has no use for.
func (s secretValues) only(c config) secretValues {
	keep := func(m map[string]string, names []string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			if slices.Contains(names, k) {
				out[k] = v
			}
		}
		return out
	}
	s.Env, s.Headers = keep(s.Env, c.Env), keep(s.Headers, c.Headers)
	if c.ClientID == "" {
		s.ClientSecret = ""
	}
	return s
}
