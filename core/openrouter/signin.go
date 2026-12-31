package openrouter

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Signing in is OpenRouter's OAuth PKCE flow. The user agrees in the browser, which
// returns to a local address with a code, and the code is exchanged for an ordinary
// API key. From there on the key is no different from one entered by hand.

const (
	signInPage = "https://openrouter.ai/auth"
	// signInTimeout is how long OpenRouter's codes are valid.
	signInTimeout = 10 * time.Minute
)

// Replaced in tests.
var (
	openBrowser = sdk.OpenBrowser
	keyExchange = defaultBaseURL + "/auth/keys"
)

// signInStatus is what the settings card shows.
type signInStatus struct {
	// Available is false when the base URL is not OpenRouter's: its keys are of no
	// use elsewhere.
	Available bool   `json:"available"`
	Waiting   bool   `json:"waiting"`
	Error     string `json:"error,omitempty"`
}

// signInFlow runs one sign-in at a time.
type signInFlow struct {
	mu     sync.Mutex
	stop   context.CancelFunc // set while waiting
	gen    int                // counts attempts: an older one no longer reports
	failed string             // why the last attempt ended without a key
}

var signIns = &signInFlow{}

func (f *signInFlow) status(host *sdk.Host) signInStatus {
	base, err := url.Parse(getSettingStr(host, "baseUrl", defaultBaseURL))
	f.mu.Lock()
	defer f.mu.Unlock()
	return signInStatus{
		Available: err == nil && base.Hostname() == "openrouter.ai",
		Waiting:   f.stop != nil,
		Error:     f.failed,
	}
}

// cancel ends the sign-in under way, if any.
func (f *signInFlow) cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
	f.gen++
	f.failed = ""
}

// start opens the browser and returns. "auth.changed" tells the UI when the sign-in
// has ended, one way or the other.
func (f *signInFlow) start(host *sdk.Host) error {
	f.cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("sign-in could not start: %w", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), signInTimeout)
	f.mu.Lock()
	if f.stop != nil { // another start came in between
		f.stop()
	}
	f.gen++
	gen := f.gen
	f.stop, f.failed = stop, ""
	f.mu.Unlock()

	state, verifier := rand.Text(), rand.Text()+rand.Text() // PKCE wants at least 43 characters
	challenge := sha256.Sum256([]byte(verifier))
	page := signInPage + "?" + url.Values{
		"callback_url":          {fmt.Sprintf("http://localhost:%d/callback", ln.Addr().(*net.TCPAddr).Port)},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
		"key_label":             {"ThinAgent"},
	}.Encode()

	go func() {
		defer stop()
		err := waitForKey(ctx, ln, state, page, func(code string) error {
			key, err := exchangeCode(ctx, code, verifier)
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return host.Call("secrets.set", map[string]string{"key": "apiKey", "value": key}, nil)
		})
		f.mu.Lock()
		current := f.gen == gen
		if current {
			f.stop = nil
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = errors.New("no answer from the browser")
			}
			if err != nil {
				f.failed = "Sign-in failed: " + err.Error()
			}
		}
		f.mu.Unlock()
		if current {
			_ = host.Notify("ui.emit", map[string]any{"name": "auth.changed"})
		}
	}()
	return nil
}

// waitForKey shows page and serves the address it returns to until save has run
// for its code, or ctx ends. It closes ln.
func waitForKey(ctx context.Context, ln net.Listener, state, page string, save func(code string) error) error {
	result := make(chan error, 1)
	var answered atomic.Bool
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		// A refusal comes without the state. All it can do is end this attempt.
		q := r.URL.Query()
		code := q.Get("code")
		if (code != "" && q.Get("state") != state) || !answered.CompareAndSwap(false, true) {
			showResult(w, http.StatusBadRequest, "This sign-in is no longer active. This tab can be closed.")
			return
		}
		err := errors.New("access was not granted")
		if code != "" {
			err = save(code)
		}
		if err != nil {
			showResult(w, http.StatusOK, "Sign-in failed. This tab can be closed.")
		} else {
			showResult(w, http.StatusOK, "Sign-in complete. This tab can be closed.")
		}
		result <- err
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		// Shutdown, not Close: the page with the result may still be on its way.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	if err := openBrowser(page); err != nil {
		return fmt.Errorf("the browser could not be opened: %w", err)
	}
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func showResult(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><title>ThinAgent</title><body style="font:16px system-ui;display:grid;place-items:center;height:90vh">%s</body>`, text)
}

// exchangeCode turns the code from the browser into an API key.
func exchangeCode(ctx context.Context, code, verifier string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"code": code, "code_verifier": verifier, "code_challenge_method": "S256"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, keyExchange, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var res struct {
		Key   string `json:"key"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&res)
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(strings.TrimSpace(fmt.Sprintf("OpenRouter HTTP %d: %s", resp.StatusCode, res.Error.Message)))
	}
	if err != nil || res.Key == "" {
		return "", errors.New("OpenRouter did not return an API key")
	}
	return res.Key, nil
}
