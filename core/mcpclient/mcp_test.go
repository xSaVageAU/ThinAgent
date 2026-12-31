package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
)

// TestMain doubles as a local MCP server, started by the plugin under test.
func TestMain(m *testing.M) {
	switch os.Getenv("MCP_TEST_ROLE") {
	case "server":
		if os.Getenv("MCP_TEST_CRASH") != "" {
			fmt.Fprintln(os.Stderr, "missing API key")
			os.Exit(3)
		}
		if err := testServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type textArgs struct {
	Text string `json:"text"`
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func testServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	add := func(name string, run func(textArgs) *mcp.CallToolResult) {
		mcp.AddTool(s, &mcp.Tool{Name: name, Description: "Does " + name}, func(_ context.Context, _ *mcp.CallToolRequest, a textArgs) (*mcp.CallToolResult, any, error) {
			return run(a), nil, nil
		})
	}
	add("echo", func(a textArgs) *mcp.CallToolResult { return text(a.Text) })
	add("env", func(a textArgs) *mcp.CallToolResult { return text(os.Getenv(a.Text)) })
	add("args", func(textArgs) *mcp.CallToolResult { return text(strings.Join(os.Args[1:], "|")) })
	add("exit", func(textArgs) *mcp.CallToolResult { os.Exit(0); return nil })
	add("slow", func(textArgs) *mcp.CallToolResult { time.Sleep(20 * time.Second); return text("done") })
	add("fail", func(textArgs) *mcp.CallToolResult { r := text("no such thing"); r.IsError = true; return r })
	add("spawn", func(textArgs) *mcp.CallToolResult { // a child that outlives its parent, like a launcher's
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "MCP_TEST_ROLE=sleep")
		if err := cmd.Start(); err != nil {
			return text(err.Error())
		}
		return text(strconv.Itoa(cmd.Process.Pid))
	})
	add("grow", func(textArgs) *mcp.CallToolResult {
		add("grown", func(textArgs) *mcp.CallToolResult { return text("new") })
		return text("ok")
	})
	return s
}

// fakeHost is the app's side of the protocol: settings, secrets, and UI events.
type fakeHost struct {
	t        *testing.T
	peer     *rpc.Peer
	mu       sync.Mutex
	settings map[string]json.RawMessage
	secrets  map[string]string
	stopOnce sync.Once
}

func startPlugin(t *testing.T, settings map[string]json.RawMessage, secrets map[string]string) *fakeHost {
	t.Helper()
	if settings == nil {
		settings, secrets = map[string]json.RawMessage{}, map[string]string{}
	}
	h := &fakeHost{t: t, settings: settings, secrets: secrets}
	toPlugin, fromHost := io.Pipe()
	toHost, fromPlugin := io.Pipe()
	h.peer = rpc.NewPeer(fromHost, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		var a struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		_ = json.Unmarshal(params, &a)
		h.mu.Lock()
		defer h.mu.Unlock()
		switch method {
		case "settings.get":
			return h.settings[a.Key], nil
		case "settings.set":
			h.settings[a.Key] = a.Value
		case "secrets.get":
			return map[string]any{"value": h.secrets[a.Key]}, nil
		case "secrets.set":
			var v string
			_ = json.Unmarshal(a.Value, &v)
			if v == "" {
				delete(h.secrets, a.Key)
			} else {
				h.secrets[a.Key] = v
			}
		}
		return nil, nil
	})
	go func() { _ = h.peer.Serve(toHost) }()
	go func() { _ = Plugin.Backend.ServeConn(toPlugin, fromPlugin) }()
	h.call("initialize", map[string]any{}, nil)
	t.Cleanup(h.stop)
	return h
}

func (h *fakeHost) stop() {
	h.stopOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.peer.Call(ctx, "shutdown", nil, nil)
	})
}

func (h *fakeHost) try(method string, params, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return h.peer.Call(ctx, method, params, out)
}

func (h *fakeHost) call(method string, params, out any) {
	h.t.Helper()
	if err := h.try(method, params, out); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
}

func (h *fakeHost) server(name string) serverInfo {
	h.t.Helper()
	var res struct {
		Servers []serverInfo `json:"servers"`
	}
	h.call("servers.list", nil, &res)
	for _, s := range res.Servers {
		if s.Name == name {
			return s
		}
	}
	h.t.Fatalf("no server %q in %+v", name, res.Servers)
	return serverInfo{}
}

func (h *fakeHost) waitFor(name, state string) serverInfo {
	h.t.Helper()
	var s serverInfo
	for range 400 {
		if s = h.server(name); s.State == state {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("%s: state %s (%s), want %s", name, s.State, s.Error, state)
	return s
}

func (h *fakeHost) tools() []string {
	h.t.Helper()
	var res contracts.ToolsListResult
	h.call("tools.list", nil, &res)
	names := []string{}
	for _, t := range res.Tools {
		names = append(names, t.Function.Name)
	}
	return names
}

func (h *fakeHost) tool(name, arg string) contracts.ToolCallResult {
	h.t.Helper()
	args, _ := json.Marshal(textArgs{Text: arg})
	var res contracts.ToolCallResult
	h.call("tools.call", contracts.ToolCallRequest{Name: name, Arguments: string(args)}, &res)
	return res
}

func value(s string) *string { return &s }

func localServer(env ...entry) saveRequest {
	return saveRequest{
		Name: "Local one", Config: config{Type: typeStdio, Command: os.Args[0]},
		Env: append([]entry{{Name: "MCP_TEST_ROLE", Value: value("server")}}, env...),
	}
}

func TestLocalServer(t *testing.T) {
	h := startPlugin(t, nil, nil)
	h.call("servers.save", localServer(entry{Name: "API_KEY", Value: value("s3cret")}), nil)

	// A run that starts right away waits for the server.
	if names := h.tools(); !slices.Contains(names, "mcp__Local_one__echo") {
		t.Fatalf("tools: %v", names)
	}
	if res := h.tool("mcp__Local_one__echo", "hello"); res.IsError || res.Output != "hello" {
		t.Errorf("echo: %+v", res)
	}
	if res := h.tool("mcp__Local_one__env", "API_KEY"); res.Output != "s3cret" {
		t.Errorf("env: %+v", res)
	}
	if res := h.tool("mcp__Local_one__fail", ""); !res.IsError || res.Output != "no such thing" {
		t.Errorf("fail: %+v", res)
	}
	if res := h.tool("mcp__Local_one__nope", ""); !res.IsError {
		t.Errorf("unknown tool: %+v", res)
	}

	// The value is in the secrets store and nowhere else.
	h.mu.Lock()
	stored := string(h.settings["servers"])
	h.mu.Unlock()
	listed, _ := json.Marshal(h.server("Local one"))
	if strings.Contains(stored, "s3cret") || strings.Contains(string(listed), "s3cret") || !strings.Contains(stored, "API_KEY") {
		t.Errorf("secret leaked or name lost:\n%s\n%s", stored, listed)
	}

	// Editing without entering the value again keeps it, also under a new name.
	edit := localServer(entry{Name: "API_KEY"})
	edit.Original, edit.Name = "Local one", "renamed"
	h.call("servers.save", edit, nil)
	h.waitFor("renamed", stateConnected)
	if res := h.tool("mcp__renamed__env", "API_KEY"); res.Output != "s3cret" {
		t.Errorf("after rename: %+v", res)
	}

	// Tools can be turned off one by one, and the server as a whole.
	h.call("servers.setTool", map[string]any{"name": "renamed", "tool": "echo", "enabled": false}, nil)
	if slices.Contains(h.tools(), "mcp__renamed__echo") || !h.tool("mcp__renamed__echo", "x").IsError {
		t.Error("a disabled tool is still offered or callable")
	}
	h.call("servers.setEnabled", map[string]any{"name": "renamed", "enabled": false}, nil)
	if names := h.tools(); len(names) != 0 {
		t.Errorf("tools of a disabled server: %v", names)
	}
	h.call("servers.setEnabled", map[string]any{"name": "renamed", "enabled": true}, nil)
	if names := h.tools(); !slices.Contains(names, "mcp__renamed__env") || slices.Contains(names, "mcp__renamed__echo") {
		t.Errorf("tools after enabling: %v", names)
	}

	h.call("servers.delete", map[string]any{"name": "renamed"}, nil)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.secrets) != 0 || string(h.settings["servers"]) != "{}" {
		t.Errorf("left after delete: %v %s", h.secrets, h.settings["servers"])
	}
}

func TestToolListChanges(t *testing.T) {
	h := startPlugin(t, nil, nil)
	h.call("servers.save", localServer(), nil)
	h.waitFor("Local one", stateConnected)
	h.tool("mcp__Local_one__grow", "")
	for range 100 {
		if slices.Contains(h.tools(), "mcp__Local_one__grown") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the new tool did not appear")
}

// A server that dies is started again by the next call; the call it died in fails.
func TestLocalServerDies(t *testing.T) {
	h := startPlugin(t, nil, nil)
	h.call("servers.save", localServer(), nil)
	h.waitFor("Local one", stateConnected)
	if res := h.tool("mcp__Local_one__exit", ""); !res.IsError {
		t.Errorf("exit: %+v", res)
	}
	h.waitFor("Local one", stateFailed)
	if res := h.tool("mcp__Local_one__echo", "back"); res.IsError || res.Output != "back" {
		t.Errorf("after the server died: %+v", res)
	}
}

func TestLocalServerErrors(t *testing.T) {
	h := startPlugin(t, nil, nil)
	h.call("servers.save", localServer(entry{Name: "MCP_TEST_CRASH", Value: value("1")}), nil)
	if s := h.waitFor("Local one", stateFailed); !strings.Contains(s.Error, "missing API key") {
		t.Errorf("the server's own message is missing: %q", s.Error)
	}
	if h.tools(); h.server("Local one").State != stateFailed {
		t.Error("listing the tools started a server that had just failed")
	}
	h.call("servers.save", saveRequest{Name: "gone", Config: config{Type: typeStdio, Command: "no-such-command-xyz"}}, nil)
	if s := h.waitFor("gone", stateFailed); !strings.Contains(s.Error, "was not found") {
		t.Errorf("missing command: %q", s.Error)
	}
	for what, req := range map[string]saveRequest{
		"no command": {Name: "x", Config: config{Type: typeStdio}},
		"bad url":    {Name: "x", Config: config{Type: typeHTTP, URL: "file:///c:/x"}},
		"bad name":   {Name: "a/b", Config: config{Type: typeStdio, Command: "x"}},
		"same slug":  {Name: "local_one", Config: config{Type: typeStdio, Command: "x"}},
		"no value":   {Name: "x", Config: config{Type: typeStdio, Command: "x"}, Env: []entry{{Name: "A"}}},
	} {
		if err := h.try("servers.save", req, nil); err == nil {
			t.Errorf("%s: saved", what)
		}
	}
}

func TestCallTimeout(t *testing.T) {
	h := startPlugin(t, map[string]json.RawMessage{"callTimeout": json.RawMessage("1")}, map[string]string{})
	h.call("servers.save", localServer(), nil)
	h.waitFor("Local one", stateConnected)
	if res := h.tool("mcp__Local_one__slow", ""); !res.IsError || !strings.Contains(res.Output, "did not answer within 1s") {
		t.Errorf("slow: %+v", res)
	}
	if res := h.tool("mcp__Local_one__echo", "still here"); res.Output != "still here" {
		t.Errorf("after a timeout: %+v", res)
	}
}

// Stopping the plugin stops what the server started, too.
func TestNoProcessLeftBehind(t *testing.T) {
	h := startPlugin(t, nil, nil)
	h.call("servers.save", localServer(), nil)
	h.waitFor("Local one", stateConnected)
	pid, err := strconv.Atoi(h.tool("mcp__Local_one__spawn", "").Output)
	if err != nil {
		t.Fatal(err)
	}
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(p)
	h.stop()
	if ev, _ := windows.WaitForSingleObject(p, 5000); ev != windows.WAIT_OBJECT_0 {
		t.Error("the server's child is still running")
	}
}

func TestRemoteServerWithHeader(t *testing.T) {
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return testServer() }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k3y" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h := startPlugin(t, nil, nil)
	req := saveRequest{Name: "remote", Config: config{Type: typeHTTP, URL: srv.URL}, Headers: []entry{{Name: "Authorization", Value: value("Bearer k3y")}}}
	h.call("servers.save", req, nil)
	h.waitFor("remote", stateConnected)
	if res := h.tool("mcp__remote__echo", "over http"); res.Output != "over http" {
		t.Errorf("echo: %+v", res)
	}
	req.Original, req.Headers[0].Value = "remote", value("Bearer wrong")
	h.call("servers.save", req, nil)
	h.waitFor("remote", stateFailed) // a wrong key is an error, not a reason to sign in
}

func TestSSEServer(t *testing.T) {
	srv := httptest.NewServer(mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return testServer() }, nil))
	t.Cleanup(srv.Close) // after the plugin has disconnected
	h := startPlugin(t, nil, nil)
	h.call("servers.save", saveRequest{Name: "old", Config: config{Type: typeSSE, URL: srv.URL}}, nil)
	h.waitFor("old", stateConnected)
	if res := h.tool("mcp__old__echo", "over sse"); res.Output != "over sse" {
		t.Errorf("echo: %+v", res)
	}
}

// oauthServer is a protected MCP server and its authorization server.
type oauthServer struct {
	*httptest.Server
	registered, refreshed atomic.Int32
	expiresIn             atomic.Int32
	mu                    sync.Mutex
	token, refresh        string
}

func newOAuthServer(t *testing.T) *oauthServer {
	o := &oauthServer{}
	o.expiresIn.Store(3600)
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return testServer() }, nil)
	reply := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"resource": o.URL + "/mcp", "authorization_servers": []string{o.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{
			"issuer": o.URL, "authorization_endpoint": o.URL + "/authorize", "token_endpoint": o.URL + "/token",
			"registration_endpoint": o.URL + "/register", "response_types_supported": []string{"code"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		o.registered.Add(1)
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		m["client_id"] = "client-1"
		reply(w, http.StatusCreated, m)
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"code-1"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		o.mu.Lock()
		defer o.mu.Unlock()
		if r.Form.Get("grant_type") == "refresh_token" {
			if r.Form.Get("refresh_token") != o.refresh || r.Form.Get("client_id") != "client-1" {
				reply(w, 400, map[string]any{"error": "invalid_grant"})
				return
			}
			o.refreshed.Add(1)
		} else if r.Form.Get("code") != "code-1" || r.Form.Get("code_verifier") == "" {
			reply(w, 400, map[string]any{"error": "invalid_grant"})
			return
		}
		stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
		o.token, o.refresh = "access-"+stamp, "refresh-"+stamp
		reply(w, 200, map[string]any{"access_token": o.token, "refresh_token": o.refresh, "token_type": "Bearer", "expires_in": o.expiresIn.Load()})
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		good := o.token != "" && r.Header.Get("Authorization") == "Bearer "+o.token
		o.mu.Unlock()
		if !good {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+o.URL+`/.well-known/oauth-protected-resource"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	})
	o.Server = httptest.NewServer(mux)
	t.Cleanup(o.Close)
	return o
}

func TestSignIn(t *testing.T) {
	var opened atomic.Int32
	refuse := atomic.Bool{}
	real := openBrowser
	defer func() { openBrowser = real }()
	openBrowser = func(address string) error {
		opened.Add(1)
		u, _ := url.Parse(address)
		if refuse.Load() {
			back := u.Query().Get("redirect_uri") + "?" + url.Values{"error": {"access_denied"}, "state": {u.Query().Get("state")}}.Encode()
			address = back
		}
		go func() {
			res, err := http.Get(address)
			if err == nil {
				res.Body.Close()
			}
		}()
		return nil
	}
	o := newOAuthServer(t)
	h := startPlugin(t, nil, nil)
	h.call("servers.save", saveRequest{Name: "cloud", Config: config{Type: typeHTTP, URL: o.URL + "/mcp"}}, nil)
	h.waitFor("cloud", stateSignIn)
	if opened.Load() != 0 || o.registered.Load() != 0 {
		t.Fatal("the browser opened, or the app registered, before the user asked to sign in")
	}

	refuse.Store(true)
	h.call("servers.signIn", map[string]any{"name": "cloud"}, nil)
	for range 100 {
		if strings.Contains(h.server("cloud").Error, "access_denied") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if s := h.server("cloud"); s.State != stateSignIn || !strings.Contains(s.Error, "access_denied") || opened.Load() != 1 {
		t.Fatalf("refused sign-in: %s %q, browser opened %d times", s.State, s.Error, opened.Load())
	}

	refuse.Store(false)
	o.expiresIn.Store(1) // expires at once, so that the next connection has to refresh
	h.call("servers.signIn", map[string]any{"name": "cloud"}, nil)
	if s := h.waitFor("cloud", stateConnected); !s.SignedIn {
		t.Error("not shown as signed in")
	}
	if res := h.tool("mcp__cloud__echo", "signed in"); res.Output != "signed in" {
		t.Errorf("echo: %+v", res)
	}
	h.stop()

	// The sign-in outlives the app, and its token is refreshed.
	o.expiresIn.Store(3600)
	before := opened.Load()
	h = startPlugin(t, h.settings, h.secrets)
	h.waitFor("cloud", stateConnected)
	if opened.Load() != before || o.refreshed.Load() == 0 {
		t.Errorf("after a restart: browser opened %d more times, %d refreshes", opened.Load()-before, o.refreshed.Load())
	}

	// Access withdrawn by the provider: the user is asked, not sent to the browser.
	o.mu.Lock()
	o.token, o.refresh = "revoked", "revoked"
	o.mu.Unlock()
	if res := h.tool("mcp__cloud__echo", "x"); !res.IsError || !strings.Contains(res.Output, "sign in again") {
		t.Errorf("call after access was withdrawn: %+v", res)
	}
	h.waitFor("cloud", stateSignIn)

	h.call("servers.signOut", map[string]any{"name": "cloud"}, nil)
	if _, left := h.secrets["oauth.cloud"]; left || opened.Load() != before {
		t.Error("signing out left the tokens or opened the browser")
	}
}

func TestImport(t *testing.T) {
	list, err := parseImport(`{"mcpServers": {
		"io.github.acme/files": {"command": "npx", "args": ["-y", "@acme/files", "C:\\Data"], "env": {"KEY": "v", "PORT": 80}},
		"docs": {"url": "https://docs.example/mcp", "headers": {"X-Key": "h"}},
		"legacy": {"url": "https://old.example/sse"},
		"off": {"type": "streamable-http", "url": "https://x.example", "disabled": true, "oauth": {"clientId": "id"}}
	}}`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]imported{}
	for _, im := range list {
		got[im.name] = im
	}
	files := got["io.github.acme-files"]
	if files.cfg.Type != typeStdio || len(files.cfg.Args) != 3 || files.values.Env["PORT"] != "80" || !slices.Equal(files.cfg.Env, []string{"KEY", "PORT"}) {
		t.Errorf("files: %+v", files)
	}
	if d := got["docs"]; d.cfg.Type != typeHTTP || d.values.Headers["X-Key"] != "h" {
		t.Errorf("docs: %+v", d)
	}
	if got["legacy"].cfg.Type != typeSSE || !got["off"].cfg.Disabled || got["off"].cfg.ClientID != "id" {
		t.Errorf("legacy/off: %+v %+v", got["legacy"], got["off"])
	}
	if one, err := parseImport(`{"servers": {"a": {"type": "stdio", "command": "x"}}}`); err != nil || one[0].name != "a" {
		t.Errorf("VS Code form: %v %v", one, err)
	}
	for _, bad := range []string{`nope`, `{}`, `{"command": "npx"}`, `{"mcpServers": {"a": {}}}`, `{"mcpServers": {"a": {"type": "carrier-pigeon"}}}`} {
		if _, err := parseImport(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestToolNames(t *testing.T) {
	if n := toolName("My Server", "do.it", false); n != "mcp__My_Server__do_it" {
		t.Error(n)
	}
	long := toolName("s", strings.Repeat("x", 80)+"1", false)
	if other := toolName("s", strings.Repeat("x", 80)+"2", false); len(long) != maxToolName || long == other {
		t.Errorf("%s %s", long, other)
	}
	p := parameters(map[string]any{"$schema": "x", "type": "object"})
	if p["$schema"] != nil || p["properties"] == nil {
		t.Errorf("%v", p)
	}
	if s := truncate(strings.Repeat("é", maxOutputBytes)); !strings.Contains(s, "truncated") || strings.Contains(s, "\uFFFD") {
		t.Error("bad cut")
	}
}

// Launchers on Windows are batch files, whose arguments go through cmd.exe.
func TestBatchLauncher(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dir, "launch.cmd")
	if err := os.WriteFile(launcher, []byte("@\""+os.Args[0]+"\" %*\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := startPlugin(t, nil, nil)
	req := localServer()
	req.Config.Command = launcher
	req.Config.Args = []string{"-y", `C:\some dir\`, "100%PATH%", "a&b", `say "hi"`, "é!^"}
	h.call("servers.save", req, nil)
	h.waitFor("Local one", stateConnected)
	if res := h.tool("mcp__Local_one__args", ""); res.Output != strings.Join(req.Config.Args, "|") {
		t.Errorf("arguments arrived as %s", res.Output)
	}
}
