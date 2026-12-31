package openrouter

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// signInHost is the app's side of the protocol, with a fake browser and OpenRouter.
type signInHost struct {
	t       *testing.T
	peer    *rpc.Peer
	mu      sync.Mutex
	baseURL string
	key     string
	changed chan struct{}
	pages   chan url.Values // the query of each page the browser was sent to
}

func newSignInHost(t *testing.T, exchange http.HandlerFunc) *signInHost {
	h := &signInHost{t: t, changed: make(chan struct{}, 10), pages: make(chan url.Values, 10)}
	router := httptest.NewServer(exchange)
	realBrowser, realExchange := openBrowser, keyExchange
	keyExchange = router.URL
	openBrowser = func(address string) error {
		u, err := url.Parse(address)
		if err != nil || !strings.HasPrefix(address, signInPage+"?") {
			t.Errorf("opened %q", address)
		}
		h.pages <- u.Query()
		return nil
	}

	toPlugin, fromHost := io.Pipe()
	toHost, fromPlugin := io.Pipe()
	h.peer = rpc.NewPeer(fromHost, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		var a struct{ Key, Value, Name string }
		_ = json.Unmarshal(params, &a)
		h.mu.Lock()
		defer h.mu.Unlock()
		switch method {
		case "settings.get":
			return h.baseURL, nil
		case "secrets.set":
			if a.Key != "apiKey" {
				t.Errorf("saved the secret %q", a.Key)
			}
			h.key = a.Value
		case "ui.emit":
			if a.Name == "auth.changed" {
				h.changed <- struct{}{}
			}
		}
		return map[string]any{}, nil
	})
	go func() { _ = h.peer.Serve(toHost) }()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = sdk.Plugin{Shutdown: signIns.cancel, Handle: handle}.ServeConn(toPlugin, fromPlugin)
	}()
	t.Cleanup(func() {
		h.call("shutdown")
		<-ended
		router.Close()
		openBrowser, keyExchange = realBrowser, realExchange
	})
	return h
}

func (h *signInHost) call(method string) (s signInStatus) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.peer.Call(ctx, method, nil, &s); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	return s
}

func (h *signInHost) savedKey() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.key
}

// waitEnd waits for the sign-in to end and returns what the UI then reads.
func (h *signInHost) waitEnd() signInStatus {
	h.t.Helper()
	select {
	case <-h.changed:
	case <-time.After(10 * time.Second):
		h.t.Fatal("the sign-in did not end")
	}
	return h.call("auth.status")
}

// comeBack is the browser returning to the app.
func (h *signInHost) comeBack(page url.Values, q url.Values) (int, string) {
	h.t.Helper()
	resp, err := http.Get(page.Get("callback_url") + "?" + q.Encode())
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestSignInSavesKey(t *testing.T) {
	var got map[string]string
	h := newSignInHost(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"key":"sk-or-v1-test","user_id":"u"}`)
	})
	if s := h.call("auth.status"); !s.Available || s.Waiting {
		t.Fatalf("before: %+v", s)
	}
	if s := h.call("auth.start"); !s.Waiting {
		t.Fatalf("started: %+v", s)
	}
	page := <-h.pages

	// A page that does not know the state gets nothing, and the sign-in goes on.
	if code, _ := h.comeBack(page, url.Values{"code": {"forged"}, "state": {"wrong"}}); code != http.StatusBadRequest {
		t.Errorf("forged state: HTTP %d", code)
	}
	if got != nil || !h.call("auth.status").Waiting {
		t.Fatal("a forged answer was used")
	}

	if _, text := h.comeBack(page, url.Values{"code": {"c1"}, "state": {page.Get("state")}}); !strings.Contains(text, "Sign-in complete") {
		t.Errorf("page: %s", text)
	}
	if s := h.waitEnd(); s.Waiting || s.Error != "" || h.savedKey() != "sk-or-v1-test" {
		t.Fatalf("after: %+v, key %q", s, h.savedKey())
	}
	sum := sha256.Sum256([]byte(got["code_verifier"]))
	if got["code"] != "c1" || page.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) || len(got["code_verifier"]) < 43 {
		t.Errorf("exchange %v does not match challenge %q", got, page.Get("code_challenge"))
	}
	if _, err := http.Get(page.Get("callback_url")); err == nil {
		t.Error("still listening after the sign-in")
	}
}

func TestSignInFailures(t *testing.T) {
	h := newSignInHost(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"message":"Invalid code or code_verifier","code":403}}`)
	})
	h.key = "old"

	h.call("auth.start")
	page := <-h.pages
	if _, text := h.comeBack(page, url.Values{"error": {"access_denied"}}); !strings.Contains(text, "Sign-in failed") {
		t.Errorf("page: %s", text)
	}
	if s := h.waitEnd(); s.Waiting || !strings.Contains(s.Error, "access was not granted") {
		t.Errorf("denied: %+v", s)
	}

	if s := h.call("auth.start"); s.Error != "" {
		t.Errorf("the old error is still shown: %+v", s)
	}
	page = <-h.pages
	h.comeBack(page, url.Values{"code": {"c1"}, "state": {page.Get("state")}})
	if s := h.waitEnd(); !strings.Contains(s.Error, "Invalid code or code_verifier") {
		t.Errorf("refused code: %+v", s)
	}

	h.call("auth.start")
	page = <-h.pages
	if s := h.call("auth.cancel"); s.Waiting || s.Error != "" {
		t.Errorf("cancelled: %+v", s)
	}
	for i := 0; ; i++ { // the port closes shortly after
		resp, err := http.Get(page.Get("callback_url") + "?code=c1&state=" + page.Get("state"))
		if err != nil {
			break
		}
		resp.Body.Close()
		if i > 100 {
			t.Fatal("still listening after Cancel")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if h.savedKey() != "old" {
		t.Errorf("key changed to %q", h.savedKey())
	}
}

func TestSignInNeedsOpenRouterBaseURL(t *testing.T) {
	h := newSignInHost(t, func(http.ResponseWriter, *http.Request) {})
	h.baseURL = "http://localhost:1234/v1"
	if h.call("auth.status").Available {
		t.Error("sign-in offered for another server")
	}
}
