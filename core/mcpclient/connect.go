package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// connection is a session with a server and what belongs to it.
type connection struct {
	session *mcp.ClientSession
	job     *job        // stdio: the server's processes
	stderr  *tail       // stdio: the end of what it logged
	auth    *authorizer // http, unless an Authorization header is configured
	once    sync.Once
}

func (c *connection) close() {
	c.once.Do(func() {
		if c.session != nil {
			_ = c.session.Close()
		}
		c.kill()
	})
}

func (c *connection) kill() {
	if c.job != nil {
		c.job.close()
	}
}

func (c *connection) signedIn() bool    { return c.auth != nil && c.auth.hasToken() }
func (c *connection) needsSignIn() bool { return c.auth != nil && c.auth.refused() != nil }

// explain adds what is known about why the connection failed.
func (c *connection) explain(err error) error {
	if c.auth != nil {
		if need := c.auth.refused(); need != nil {
			return need
		}
	}
	if c.stderr != nil {
		if out := c.stderr.String(); out != "" {
			return fmt.Errorf("%w\n%s", err, out)
		}
	}
	return err
}

// dial connects to a server. ctx bounds the attempt, not the connection.
func dial(ctx context.Context, host *sdk.Host, name string, cfg config, signIn bool, toolsChanged func()) (*connection, error) {
	var values secretValues
	if _, err := readSecret(host, secretKey(name), &values); err != nil {
		return nil, err
	}
	c := &connection{}
	var transport mcp.Transport
	if cfg.Type == typeStdio {
		cmd, err := command(cfg, values.Env)
		if err != nil {
			return nil, err
		}
		if c.job, err = newJob(); err != nil {
			return nil, err
		}
		c.stderr = &tail{}
		cmd.Stderr = c.stderr
		transport = &processTransport{cmd: cmd, job: c.job}
	} else {
		client := &http.Client{Transport: withHeaders(cfg.URL, values.Headers)}
		if cfg.Type == typeSSE {
			transport = &mcp.SSEClientTransport{Endpoint: cfg.URL, HTTPClient: client}
		} else {
			t := &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: client}
			if !hasAuthorization(values.Headers) {
				auth, done, err := newAuthorizer(host, name, cfg, values.ClientSecret, signIn)
				if err != nil {
					return nil, err
				}
				defer done()
				c.auth, t.OAuthHandler = auth, auth
			}
			transport = t
		}
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "ThinAgent", Version: "0.1.0"}, &mcp.ClientOptions{
		Capabilities:           &mcp.ClientCapabilities{},
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { toolsChanged() },
	})
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		c.close()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("the server did not answer in time")
		}
		return nil, c.explain(err)
	}
	c.session = session
	return c, nil
}

// ---- Local servers ----

func command(cfg config, env map[string]string) (*exec.Cmd, error) {
	path, err := exec.LookPath(cfg.Command)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("the command %q was not found. Install it, or enter its full path", cfg.Command)
		}
		return nil, err
	}
	cmd := exec.Command(path, cfg.Args...)
	sdk.HideWindow(cmd)
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" {
		line, err := batchLine(path, cfg.Args)
		if err != nil {
			return nil, err
		}
		cmd = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
		sdk.HideWindow(cmd)
		cmd.SysProcAttr.CmdLine = line
	}
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if cmd.Dir = cfg.Cwd; cmd.Dir == "" {
		cmd.Dir, _ = os.UserHomeDir()
	} else if st, err := os.Stat(cmd.Dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("the working directory %q does not exist", cmd.Dir)
	}
	cmd.WaitDelay = 2 * time.Second // a grandchild may keep stderr open
	return cmd, nil
}

// batchLine is the command line that runs a batch file, which npx and most other
// launchers are on Windows. Left to itself, cmd.exe loses the quotes when both the
// path and an argument have spaces, and acts on characters such as & and %.
func batchLine(path string, args []string) (string, error) {
	var sb strings.Builder
	sb.WriteString(`cmd.exe /e:ON /v:OFF /d /s /c ""` + path + `"`)
	for _, arg := range args {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return "", errors.New("an argument contains a line break, which this command cannot receive")
		}
		sb.WriteString(` "`)
		slashes := 0
		for _, c := range arg {
			switch c {
			case '\\':
				slashes++
			case '"': // backslashes before a quote count double
				sb.WriteString(strings.Repeat(`\`, slashes) + `"`)
				slashes = 0
			default:
				slashes = 0
			}
			if c == '%' {
				sb.WriteString(`%%cd:~,`) // expands to nothing, so that %NAME% is not a variable
			}
			sb.WriteRune(c)
		}
		sb.WriteString(strings.Repeat(`\`, slashes) + `"`)
	}
	sb.WriteString(`"`)
	return sb.String(), nil
}

// processTransport is the SDK's stdio transport with the process in a job.
type processTransport struct {
	cmd *exec.Cmd
	job *job
}

func (t *processTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := (&mcp.CommandTransport{Command: t.cmd, TerminateDuration: 2 * time.Second}).Connect(ctx)
	if err != nil {
		return nil, err
	}
	if err := t.job.add(t.cmd.Process.Pid); err != nil {
		log.Printf("mcp: %s: %v", t.cmd.Path, err) // it runs, only its children may outlive it
	}
	return conn, nil
}

// job is a Windows job object. Launchers such as npx start the real server as a
// child of a child; closing the job stops all of them. Windows closes it when the
// app ends, however that happens, so no server is left behind.
type job struct {
	mu sync.Mutex
	h  windows.Handle
}

func newJob() (*job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("set up job object: %w", err)
	}
	return &job{h: h}, nil
}

func (j *job) add(pid int) error {
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open server process: %w", err)
	}
	defer windows.CloseHandle(p)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h == 0 {
		return windows.TerminateProcess(p, 1) // closed while the process was starting
	}
	if err := windows.AssignProcessToJobObject(j.h, p); err != nil {
		return fmt.Errorf("assign server process to job: %w", err)
	}
	return nil
}

func (j *job) close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h != 0 {
		_ = windows.CloseHandle(j.h)
		j.h = 0
	}
}

// tail keeps the end of what is written to it.
type tail struct {
	mu sync.Mutex
	b  []byte
}

const maxTail = 2000

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > maxTail {
		t.b = append([]byte(nil), t.b[len(t.b)-maxTail:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.b), ""))
}

// ---- Remote servers ----

// headers adds the configured headers to requests to the server itself, and to no
// other place a request may be sent on to.
type headers struct {
	base   http.RoundTripper
	scheme string
	host   string
	values map[string]string
}

func withHeaders(endpoint string, values map[string]string) http.RoundTripper {
	base := http.DefaultTransport
	u, err := url.Parse(endpoint)
	if err != nil || len(values) == 0 {
		return base
	}
	return &headers{base: base, scheme: u.Scheme, host: u.Host, values: values}
}

func (h *headers) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == h.host && req.URL.Scheme == h.scheme {
		req = req.Clone(req.Context())
		for k, v := range h.values {
			req.Header.Set(k, v)
		}
	}
	return h.base.RoundTrip(req)
}

func hasAuthorization(values map[string]string) bool {
	for k := range values {
		if strings.EqualFold(k, "Authorization") {
			return true
		}
	}
	return false
}
