package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
	"golang.org/x/sys/windows"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Signing in follows the MCP authorization specification, which the SDK implements:
// the server names its authorization server, the app registers itself there, and the
// user agrees in the browser. This file adds what the SDK leaves to the app: the
// browser only opens when the user asked to sign in, and sign-ins are remembered.

// callbackPort is where the browser returns to. It is fixed so that it can be
// registered with providers that need a client ID.
const callbackPort = 19421

// signInError means only the user can continue, by signing in.
type signInError struct{ reason string }

func (e *signInError) Error() string {
	if e.reason == "" {
		return "sign-in is required"
	}
	return e.reason
}

// savedSignIn is the secret "oauth.<name>": the tokens, and what refreshing them takes.
type savedSignIn struct {
	URL          string           `json:"url"` // the server it is for
	ClientID     string           `json:"clientId"`
	ClientSecret string           `json:"clientSecret,omitempty"`
	TokenURL     string           `json:"tokenUrl"`
	AuthStyle    oauth2.AuthStyle `json:"authStyle"`
	Scopes       []string         `json:"scopes,omitempty"`
	Token        *oauth2.Token    `json:"token"`
}

// authorizer is the OAuth side of one connection attempt and the connection it makes.
type authorizer struct {
	host *sdk.Host
	name string
	url  string

	mu     sync.Mutex
	source oauth2.TokenSource
	flow   *auth.AuthorizationCodeHandler // set while the user may be sent to the browser
	need   *signInError                   // the server wants a sign-in there was none for
}

// newAuthorizer uses the saved sign-in, or with signIn starts over in the browser.
// done must be called when the attempt is over.
func newAuthorizer(host *sdk.Host, name string, cfg config, clientSecret string, signIn bool) (a *authorizer, done func(), err error) {
	a = &authorizer{host: host, name: name, url: cfg.URL}
	if !signIn {
		var saved savedSignIn
		found, err := readSecret(host, oauthKey(name), &saved)
		if err != nil {
			return nil, nil, err
		}
		if found && saved.URL == cfg.URL && saved.Token != nil {
			a.source = a.remember(context.Background(), saved)
		}
		return a, func() {}, nil
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", callbackPort))
	if err != nil && cfg.ClientID == "" {
		ln, err = net.Listen("tcp", "localhost:0") // the app registers whatever address it gets
	}
	if err != nil {
		return nil, nil, fmt.Errorf("sign-in cannot start: %w", err)
	}
	redirect := fmt.Sprintf("http://localhost:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	back := &callback{results: make(chan url.Values, 1)}
	srv := &http.Server{Handler: back, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	hc := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:              redirect,
		AuthorizationCodeFetcher: back.fetch,
		RequestRefreshToken:      true,
		AcceptUnadvertisedIss:    true,
		Client:                   &http.Client{Timeout: 30 * time.Second},
		NewTokenSource: func(ctx context.Context, c *oauth2.Config, t *oauth2.Token) (oauth2.TokenSource, error) {
			saved := savedSignIn{
				URL: cfg.URL, ClientID: c.ClientID, ClientSecret: c.ClientSecret,
				TokenURL: c.Endpoint.TokenURL, AuthStyle: c.Endpoint.AuthStyle, Scopes: c.Scopes, Token: t,
			}
			if err := writeSecret(host, oauthKey(name), saved); err != nil {
				return nil, fmt.Errorf("the sign-in could not be saved: %w", err)
			}
			src := a.remember(ctx, saved)
			a.mu.Lock()
			a.source = src
			a.mu.Unlock()
			return src, nil
		},
	}
	if cfg.ClientID != "" {
		hc.PreregisteredClient = &oauthex.ClientCredentials{ClientID: cfg.ClientID}
		if clientSecret != "" {
			hc.PreregisteredClient.ClientSecretAuth = &oauthex.ClientSecretAuth{ClientSecret: clientSecret}
		}
	} else {
		hc.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:              "ThinAgent",
			RedirectURIs:            []string{redirect},
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
			TokenEndpointAuthMethod: "none",
		}}
	}
	if a.flow, err = auth.NewAuthorizationCodeHandler(hc); err != nil {
		_ = srv.Close()
		return nil, nil, err
	}
	return a, func() {
		// Shutdown, not Close: the page that says the sign-in worked may still be on its way.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}

func (a *authorizer) hasToken() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.source != nil
}

// refused is set once the server asked for a sign-in that did not happen.
func (a *authorizer) refused() *signInError {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.need
}

// TokenSource implements auth.OAuthHandler.
func (a *authorizer) TokenSource(context.Context) (oauth2.TokenSource, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.source, nil
}

// Authorize implements auth.OAuthHandler: the server refused a request.
func (a *authorizer) Authorize(ctx context.Context, req *http.Request, resp *http.Response) error {
	challenge := strings.Join(resp.Header.Values("WWW-Authenticate"), " ")
	if resp.StatusCode == http.StatusForbidden && !strings.Contains(challenge, "insufficient_scope") {
		drain(resp)
		return nil // not about signing in: the retry reports it
	}
	a.mu.Lock()
	flow, had, need := a.flow, a.source != nil, a.need
	a.flow = nil // once per attempt, so that a refusal does not open the browser again
	a.mu.Unlock()
	if need != nil {
		drain(resp)
		return need
	}
	if flow == nil {
		drain(resp)
		need = &signInError{}
		if had {
			need.reason = "the sign-in has expired"
		}
	} else if err := flow.Authorize(ctx, req, resp); err != nil {
		if strings.Contains(err.Error(), "no configured client registration methods") {
			err = errors.New("the server does not support automatic client registration. Add an OAuth client ID or an Authorization header to the server")
		}
		need = &signInError{reason: "sign-in failed: " + err.Error()}
	}
	if need == nil {
		return nil
	}
	a.mu.Lock()
	a.need = need
	a.mu.Unlock()
	return need
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
}

// ---- Tokens ----

// tokens refreshes a sign-in's token when needed and saves each new one.
type tokens struct {
	a     *authorizer
	mu    sync.Mutex
	base  oauth2.TokenSource
	saved savedSignIn
}

func (a *authorizer) remember(ctx context.Context, saved savedSignIn) oauth2.TokenSource {
	if ctx.Value(oauth2.HTTPClient) == nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 30 * time.Second})
	}
	c := &oauth2.Config{
		ClientID: saved.ClientID, ClientSecret: saved.ClientSecret, Scopes: saved.Scopes,
		Endpoint: oauth2.Endpoint{TokenURL: saved.TokenURL, AuthStyle: saved.AuthStyle},
	}
	return &tokens{a: a, base: c.TokenSource(ctx, saved.Token), saved: saved}
}

func (t *tokens) Token() (*oauth2.Token, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.saved.Token.RefreshToken == "" {
		return t.saved.Token, nil // when it has expired, the server says so
	}
	tok, err := t.base.Token()
	if err != nil {
		var refused *oauth2.RetrieveError
		if errors.As(err, &refused) && refused.Response != nil && refused.Response.StatusCode < 500 {
			// The refresh token is no longer good. The old token makes the server
			// answer 401, which leads to "sign-in is required".
			return t.saved.Token, nil
		}
		return nil, err
	}
	if tok.AccessToken != t.saved.Token.AccessToken {
		t.saved.Token = tok
		if err := writeSecret(t.a.host, oauthKey(t.a.name), t.saved); err != nil {
			log.Printf("mcp: %s: save the refreshed sign-in: %v", t.a.name, err)
		}
	}
	return tok, nil
}

// ---- The browser ----

// openBrowser is replaced in tests.
var openBrowser = func(address string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// callback receives the browser when it returns from the authorization server.
type callback struct {
	mu      sync.Mutex
	state   string // of the sign-in under way; anything else is not for us
	results chan url.Values
}

func (c *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c.mu.Lock()
	ours := r.URL.Path == "/callback" && c.state != "" && q.Get("state") == c.state
	if ours {
		c.state = ""
	}
	c.mu.Unlock()
	if !ours {
		http.NotFound(w, r)
		return
	}
	c.results <- q
	text := "Sign-in complete. This tab can be closed."
	if q.Get("code") == "" {
		text = "Sign-in failed. This tab can be closed."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><title>ThinAgent</title><body style="font:16px system-ui;display:grid;place-items:center;height:90vh">%s</body>`, text)
}

// fetch sends the user to the authorization page and waits for the answer.
func (c *callback) fetch(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
	u, err := url.Parse(args.URL)
	// The address comes from the server, and Windows would open more than web pages.
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("the server gave an invalid sign-in address")
	}
	c.mu.Lock()
	c.state = u.Query().Get("state")
	c.mu.Unlock()
	if err := openBrowser(u.String()); err != nil {
		return nil, fmt.Errorf("the browser could not be opened: %w", err)
	}
	select {
	case q := <-c.results:
		if q.Get("code") == "" {
			return nil, errors.New(strings.TrimSpace(q.Get("error") + " " + q.Get("error_description")))
		}
		return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
	case <-ctx.Done():
		return nil, errors.New("no answer from the browser")
	}
}
