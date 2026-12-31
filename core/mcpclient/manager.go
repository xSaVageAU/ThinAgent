package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// States of a server, as the settings card shows them.
const (
	stateDisabled   = "disabled"
	stateConnecting = "connecting"
	stateSigningIn  = "signing-in" // waiting for the user in the browser
	stateSignIn     = "sign-in"    // needs the user to sign in
	stateConnected  = "connected"
	stateFailed     = "failed"
)

const (
	connectTimeout = 2 * time.Minute // npx and uvx download the server on first use
	signInTimeout  = 6 * time.Minute
	listWait       = 15 * time.Second // how long a run waits for servers that are starting
	retryAfter     = 30 * time.Second // between automatic attempts at a failed server
)

// manager owns the connections. Nothing polls: a connection that is lost or
// failed is tried again when an agent next needs it.
type manager struct {
	host   *sdk.Host
	once   sync.Once
	editMu sync.Mutex // one change to the stored servers at a time

	mu      sync.Mutex
	servers map[string]*server
	stopped bool
}

// server is one configured server. The manager's mu guards it.
type server struct {
	name     string
	cfg      config
	state    string
	err      string
	signedIn bool   // there is a stored sign-in
	tools    []tool // kept while disconnected, so a call can bring the server back
	conn     *connection
	cancel   context.CancelFunc // ends the current attempt
	ready    chan struct{}      // closed when the current attempt is over
	gen      int                // counts attempts: a result of an older one is dropped
	wasUp    bool               // the last attempt connected
	failedAt time.Time
}

func newManager(host *sdk.Host) *manager {
	return &manager{host: host, servers: map[string]*server{}}
}

func (m *manager) load() {
	m.once.Do(func() {
		configs, err := readConfigs(m.host)
		if err != nil {
			log.Printf("mcp: %v", err)
			return
		}
		signedIn := map[string]bool{}
		for name := range configs {
			signedIn[name], _ = readSecret(m.host, oauthKey(name), &savedSignIn{})
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		for name, cfg := range configs {
			s := &server{name: name, cfg: cfg, state: stateDisabled, signedIn: signedIn[name]}
			m.servers[name] = s
			if !cfg.Disabled {
				m.startLocked(s, false)
			}
		}
	})
}

// shutdown ends every connection. The host allows a plugin about a second, and
// closing the job objects stops whatever has not ended by then.
func (m *manager) shutdown() {
	m.mu.Lock()
	m.stopped = true
	var conns []*connection
	for _, s := range m.servers {
		if s.cancel != nil {
			s.cancel()
		}
		if s.conn != nil {
			conns = append(conns, s.conn)
		}
		s.conn = nil
		s.gen++
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(c.close)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(700 * time.Millisecond):
		for _, c := range conns {
			c.kill()
		}
	}
}

// changed tells the UI. toolsToo also tells everyone who shows the tools of all providers.
func (m *manager) changed(toolsToo bool) {
	_ = m.host.Notify("ui.emit", map[string]any{"name": "servers.changed"})
	if toolsToo {
		_ = m.host.Notify("ui.emit", map[string]any{"name": "tools.updated"})
	}
}

// ---- Connecting ----

// endLocked drops the server's connection or attempt.
func (m *manager) endLocked(s *server) {
	s.gen++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.conn != nil {
		go s.conn.close()
		s.conn = nil
	}
}

func (m *manager) startLocked(s *server, signIn bool) {
	m.endLocked(s)
	if m.stopped {
		return
	}
	timeout := connectTimeout
	s.state = stateConnecting
	if signIn {
		timeout, s.state = signInTimeout, stateSigningIn
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	s.err, s.cancel, s.ready = "", cancel, make(chan struct{})
	go m.run(ctx, cancel, s, s.gen, s.cfg, signIn, s.ready)
}

// run makes one attempt and records how it went.
func (m *manager) run(ctx context.Context, cancel context.CancelFunc, s *server, gen int, cfg config, signIn bool, ready chan struct{}) {
	defer close(ready)
	defer cancel()
	m.changed(false)

	var tools []tool
	c, err := dial(ctx, m.host, s.name, cfg, signIn, func() { go m.refreshTools(s, gen, ready) })
	if err == nil {
		if tools, err = listTools(ctx, s.name, c.session); err != nil {
			err = c.explain(err)
			c.close()
		}
	}

	m.mu.Lock()
	if s.gen != gen {
		m.mu.Unlock()
		if err == nil {
			c.close()
		}
		return
	}
	s.cancel = nil
	s.wasUp = err == nil
	if err != nil {
		s.fail(err)
	} else {
		s.state, s.conn, s.tools = stateConnected, c, tools
		s.signedIn = s.signedIn || c.signedIn()
	}
	m.mu.Unlock()
	if err == nil {
		go m.watch(s, gen, c)
	}
	m.changed(true)
}

// fail records why the server is not connected.
func (s *server) fail(err error) {
	// From the end of the attempt: listing the tools starts another one when it is
	// due, and every failure makes the UI list them.
	s.failedAt = time.Now()
	s.state, s.err = stateFailed, err.Error()
	var need *signInError
	if errors.As(err, &need) {
		s.state, s.err = stateSignIn, need.reason
	}
}

// watch waits for the connection to end by itself.
func (m *manager) watch(s *server, gen int, c *connection) {
	err := c.session.Wait()
	m.mu.Lock()
	lost := s.gen == gen && s.conn == c
	if lost {
		s.conn = nil
		if err == nil {
			err = errors.New("the server closed the connection")
		}
		s.fail(c.explain(err))
	}
	m.mu.Unlock()
	c.close()
	if lost {
		m.changed(true)
	}
}

// refreshTools reads the tools again after the server said they changed.
func (m *manager) refreshTools(s *server, gen int, ready chan struct{}) {
	<-ready
	m.mu.Lock()
	c := s.conn
	current := s.gen == gen && c != nil
	m.mu.Unlock()
	if !current {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tools, err := listTools(ctx, s.name, c.session)
	if err != nil {
		log.Printf("mcp: %s: list tools: %v", s.name, err)
		return
	}
	m.mu.Lock()
	if s.gen == gen {
		s.tools = tools
	}
	m.mu.Unlock()
	m.changed(true)
}

// ---- Tools ----

// ready brings servers back that are due for another attempt, waits a moment for
// those that are starting, and returns the connected ones by name.
func (m *manager) ready(ctx context.Context) []*server {
	var wait []chan struct{}
	m.mu.Lock()
	for _, s := range m.servers {
		was := s.wasUp || s.state == stateConnecting
		if s.state == stateFailed && time.Since(s.failedAt) > retryAfter {
			m.startLocked(s, false)
		}
		// One that failed before may well fail again: do not hold up the run for it.
		if s.state == stateConnecting && was {
			wait = append(wait, s.ready)
		}
	}
	m.mu.Unlock()

	limit := time.After(listWait)
	for _, ch := range wait {
		select {
		case <-ch:
			continue
		case <-ctx.Done():
		case <-limit:
		}
		break
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*server
	for _, name := range slices.Sorted(maps.Keys(m.servers)) {
		if s := m.servers[name]; s.state == stateConnected {
			out = append(out, s)
		}
	}
	return out
}

// find returns the server and tool behind a name an agent uses.
func (m *manager) find(name string) (*server, tool, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		if s.cfg.Disabled {
			continue
		}
		for _, t := range s.tools {
			if t.def.Function.Name == name && !slices.Contains(s.cfg.DisabledTools, t.name) {
				return s, t, true
			}
		}
	}
	return nil, tool{}, false
}

// connected returns the server's connection, connecting again when it was lost.
// stale is one the caller found to be dead.
func (m *manager) connected(ctx context.Context, s *server, stale *connection) (*connection, error) {
	m.mu.Lock()
	if s.conn == nil || s.conn == stale {
		if s.state == stateFailed || (stale != nil && s.conn == stale) {
			m.startLocked(s, false)
		}
	}
	ready := s.ready
	m.mu.Unlock()
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case s.conn != nil:
		return s.conn, nil
	case s.state == stateSignIn || s.state == stateSigningIn:
		return nil, errors.New("sign-in is required. The user can sign in under Settings > Integrations > MCP Servers")
	case s.err != "":
		return nil, errors.New(s.err)
	}
	return nil, errors.New("it is not connected")
}

// call runs a tool of s.
func (m *manager) call(ctx context.Context, s *server, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	c, err := m.connected(ctx, s, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.session.CallTool(ctx, params)
	if errors.Is(err, mcp.ErrSessionMissing) {
		// The server restarted and refused the call unread, so it is safe to repeat.
		if c, err = m.connected(ctx, s, c); err != nil {
			return nil, err
		}
		res, err = c.session.CallTool(ctx, params)
	}
	if err != nil && c.needsSignIn() {
		m.mu.Lock()
		if s.conn == c {
			m.endLocked(s)
			s.fail(&signInError{reason: "the sign-in has expired"})
		}
		m.mu.Unlock()
		m.changed(true)
		return nil, errors.New("the sign-in has expired. The user can sign in again under Settings > Integrations > MCP Servers")
	}
	return res, err
}

// ---- The settings card ----

type toolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// serverInfo is a server without its secrets.
type serverInfo struct {
	config
	Name            string     `json:"name"`
	State           string     `json:"state"`
	Error           string     `json:"error,omitempty"`
	SignedIn        bool       `json:"signedIn"`
	HasClientSecret bool       `json:"hasClientSecret"`
	Tools           []toolInfo `json:"tools"`
}

func (m *manager) list() []serverInfo {
	m.mu.Lock()
	out := []serverInfo{}
	for _, s := range m.servers {
		info := serverInfo{config: s.cfg, Name: s.name, State: s.state, Error: s.err, SignedIn: s.signedIn, Tools: []toolInfo{}}
		if s.state == stateConnected {
			for _, t := range s.tools {
				info.Tools = append(info.Tools, toolInfo{Name: t.name, Description: t.def.Function.Description, Enabled: !slices.Contains(s.cfg.DisabledTools, t.name)})
			}
		}
		out = append(out, info)
	}
	m.mu.Unlock()
	for i := range out {
		if out[i].ClientID != "" {
			var v secretValues
			_, _ = readSecret(m.host, secretKey(out[i].Name), &v)
			out[i].HasClientSecret = v.ClientSecret != ""
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// entry is an environment variable or header. Without a value the saved one stays.
type entry struct {
	Name  string  `json:"name"`
	Value *string `json:"value"`
}

type saveRequest struct {
	Original     string  `json:"original"` // the name before editing; empty for a new server
	Name         string  `json:"name"`
	Config       config  `json:"config"`
	Env          []entry `json:"env"`
	Headers      []entry `json:"headers"`
	ClientSecret *string `json:"clientSecret"` // nil keeps the saved one
}

// save adds a server or changes one, and connects to it.
func (m *manager) save(req saveRequest) error {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	configs, err := readConfigs(m.host)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(req.Name)
	var old secretValues
	before, existed := configs[req.Original]
	if req.Original != "" {
		if !existed {
			return errNoServer
		}
		if _, err := readSecret(m.host, secretKey(req.Original), &old); err != nil {
			return err
		}
	}
	cfg := req.Config
	cfg.Disabled, cfg.DisabledTools = before.Disabled, before.DisabledTools
	var values secretValues
	if cfg.Env, values.Env, err = merge(req.Env, old.Env); err != nil {
		return err
	}
	if cfg.Headers, values.Headers, err = merge(req.Headers, old.Headers); err != nil {
		return err
	}
	values.ClientSecret = old.ClientSecret
	if req.ClientSecret != nil {
		values.ClientSecret = strings.TrimSpace(*req.ClientSecret)
	}
	if err := cfg.check(name); err != nil {
		return err
	}
	delete(configs, req.Original)
	if err := nameTaken(configs, name); err != nil {
		return err
	}
	configs[name] = cfg

	// A sign-in belongs to one address and client.
	keepSignIn := existed && before.URL == cfg.URL && before.ClientID == cfg.ClientID
	signedIn := false
	if keepSignIn {
		var saved savedSignIn
		if signedIn, err = readSecret(m.host, oauthKey(req.Original), &saved); err != nil {
			return err
		}
		if signedIn && name != req.Original {
			if err := writeSecret(m.host, oauthKey(name), saved); err != nil {
				return err
			}
		}
	}
	if err := writeValues(m.host, name, values.only(cfg)); err != nil {
		return err
	}
	if err := writeConfigs(m.host, configs); err != nil {
		return err
	}
	if existed && (name != req.Original || !keepSignIn) {
		if err := writeSecret(m.host, oauthKey(req.Original), nil); err != nil {
			return err
		}
	}
	if existed && name != req.Original {
		if err := writeSecret(m.host, secretKey(req.Original), nil); err != nil {
			return err
		}
	}

	m.mu.Lock()
	if s := m.servers[req.Original]; s != nil {
		m.endLocked(s)
		delete(m.servers, req.Original)
	}
	m.addLocked(name, cfg, signedIn)
	m.mu.Unlock()
	m.changed(true)
	return nil
}

func (m *manager) addLocked(name string, cfg config, signedIn bool) {
	s := &server{name: name, cfg: cfg, state: stateDisabled, signedIn: signedIn}
	m.servers[name] = s
	if !cfg.Disabled {
		m.startLocked(s, false)
	}
}

// merge fills in the saved value where the user did not enter a new one.
func merge(entries []entry, saved map[string]string) ([]string, map[string]string, error) {
	var names []string
	values := map[string]string{}
	for _, e := range entries {
		name := strings.TrimSpace(e.Name)
		if _, twice := values[name]; twice {
			return nil, nil, fmt.Errorf("%q is listed twice", name)
		}
		if e.Value != nil {
			values[name] = strings.TrimSpace(*e.Value)
		} else if v, ok := saved[name]; ok {
			values[name] = v
		} else {
			return nil, nil, fmt.Errorf("a value is required for %q", name)
		}
		names = append(names, name)
	}
	return names, values, nil
}

// nameTaken refuses names whose tools could not be told apart.
func nameTaken(configs map[string]config, name string) error {
	for other := range configs {
		if strings.EqualFold(slug(other), slug(name)) {
			return fmt.Errorf("a server named %q already exists", other)
		}
	}
	return nil
}

func (m *manager) importJSON(text string) ([]string, error) {
	list, err := parseImport(text)
	if err != nil {
		return nil, err
	}
	m.editMu.Lock()
	defer m.editMu.Unlock()
	configs, err := readConfigs(m.host)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, im := range list {
		if err := nameTaken(configs, im.name); err != nil {
			return nil, err
		}
		configs[im.name] = im.cfg
		names = append(names, im.name)
	}
	for _, im := range list {
		if err := writeValues(m.host, im.name, im.values); err != nil {
			return nil, err
		}
	}
	if err := writeConfigs(m.host, configs); err != nil {
		return nil, err
	}
	m.mu.Lock()
	for _, im := range list {
		m.addLocked(im.name, im.cfg, false)
	}
	m.mu.Unlock()
	m.changed(true)
	return names, nil
}

// edit changes the stored config of one server and then, with mu held, the live one.
func (m *manager) edit(name string, change func(*config), apply func(*server)) error {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	configs, err := readConfigs(m.host)
	if err != nil {
		return err
	}
	cfg, ok := configs[name]
	if !ok {
		return errNoServer
	}
	change(&cfg)
	configs[name] = cfg
	if err := writeConfigs(m.host, configs); err != nil {
		return err
	}
	m.mu.Lock()
	if s := m.servers[name]; s != nil {
		s.cfg = cfg
		if apply != nil {
			apply(s)
		}
	}
	m.mu.Unlock()
	m.changed(true)
	return nil
}

func (m *manager) setEnabled(name string, on bool) error {
	return m.edit(name, func(c *config) { c.Disabled = !on }, func(s *server) {
		if on {
			m.startLocked(s, false)
			return
		}
		m.endLocked(s)
		s.state, s.err, s.wasUp = stateDisabled, "", false
	})
}

func (m *manager) setTool(name, toolName string, on bool) error {
	return m.edit(name, func(c *config) {
		c.DisabledTools = slices.DeleteFunc(slices.Clone(c.DisabledTools), func(t string) bool { return t == toolName })
		if !on {
			c.DisabledTools = append(c.DisabledTools, toolName)
		}
	}, nil)
}

func (m *manager) remove(name string) error {
	m.editMu.Lock()
	defer m.editMu.Unlock()
	configs, err := readConfigs(m.host)
	if err != nil {
		return err
	}
	if _, ok := configs[name]; !ok {
		return errNoServer
	}
	delete(configs, name)
	if err := writeConfigs(m.host, configs); err != nil {
		return err
	}
	m.mu.Lock()
	if s := m.servers[name]; s != nil {
		m.endLocked(s)
		delete(m.servers, name)
	}
	m.mu.Unlock()
	m.changed(true)
	return errors.Join(writeSecret(m.host, secretKey(name), nil), writeSecret(m.host, oauthKey(name), nil))
}

// connect starts a new attempt, for the buttons Reconnect and Sign in.
func (m *manager) connect(name string, signIn bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.servers[name]
	if s == nil {
		return errNoServer
	}
	if s.cfg.Disabled {
		return errors.New("the server is disabled")
	}
	m.startLocked(s, signIn)
	return nil
}

func (m *manager) signOut(name string) error {
	if err := writeSecret(m.host, oauthKey(name), nil); err != nil {
		return err
	}
	m.mu.Lock()
	s := m.servers[name]
	if s != nil {
		s.signedIn = false
	}
	m.mu.Unlock()
	if s == nil {
		return errNoServer
	}
	return m.connect(name, false)
}
