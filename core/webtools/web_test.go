package webtools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTMLToText(t *testing.T) {
	doc := `<!doctype html><html><head><title>Go &amp; Tests</title><style>.x{}</style></head>
<body><nav><a href="/">Home</a> <a href="/about">About</a></nav>
<script>alert("no")</script>
<main><h1>Release notes</h1><p>Version <b>1.2</b> adds &lt;fast&gt; mode.</p>
<ul><li>First item</li><li>Second item</li></ul>
<p>` + strings.Repeat("Long paragraph text. ", 20) + `</p></main>
<footer>Copyright</footer></body></html>`
	title, text := htmlToText(doc)
	if title != "Go & Tests" {
		t.Fatalf("title = %q", title)
	}
	for _, want := range []string{"# Release notes", "Version 1.2 adds <fast> mode.", "- First item", "- Second item"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, bad := range []string{"alert", "Home", "Copyright", ".x{}", "<b>"} {
		if strings.Contains(text, bad) {
			t.Errorf("should not contain %q:\n%s", bad, text)
		}
	}
}

func TestFetchBlocksPrivateHosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>Local</title></head><body><p>`+strings.Repeat("abc ", 100)+`</p></body></html>`)
	}))
	defer srv.Close()
	ctx := context.Background()

	if _, err := fetchText(ctx, config{}, srv.URL, 0); err == nil || !strings.Contains(err.Error(), "local or private") {
		t.Fatalf("want private-host refusal, got %v", err)
	}
	out, err := fetchText(ctx, config{allowPrivateHosts: true}, srv.URL, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Title: Local\nURL: ") || !strings.Contains(out, "[truncated:") {
		t.Fatalf("fetch output:\n%s", out)
	}
	for _, bad := range []string{"file:///C:/Windows/win.ini", "ftp://example.com/", "example.com/page"} {
		if _, err := fetchText(ctx, config{allowPrivateHosts: true}, bad, 0); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}

func TestSearchTavilyAndBrave(t *testing.T) {
	var gotAuth, gotBody, gotToken, gotQuery string
	tavily := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if gotAuth != "Bearer tv-key" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"detail":"bad key"}`)
			return
		}
		fmt.Fprint(w, `{"results":[{"title":"Go 1.26","url":"https://go.dev/doc","content":"Release   notes for Go."}]}`)
	}))
	defer tavily.Close()
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Subscription-Token")
		gotQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"web":{"results":[{"title":"The <strong>Go</strong> site","url":"https://go.dev","description":"Build <strong>fast</strong> software."}]}}`)
	}))
	defer brave.Close()
	ctx := context.Background()
	base := config{tavilyURL: tavily.URL, braveURL: brave.URL, maxResults: 5}

	c := base
	c.tavilyKey = "tv-key"
	out, isErr := execute(ctx, c, "web_search", json.RawMessage(`{"query":"go release","max_results":3}`))
	if isErr || !strings.Contains(out, "1. Go 1.26\n   https://go.dev/doc\n   Release notes for Go.") {
		t.Fatalf("tavily output (err=%v):\n%s", isErr, out)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(gotBody), &body)
	if body["query"] != "go release" || body["max_results"] != float64(3) {
		t.Fatalf("tavily request body = %s", gotBody)
	}

	c.tavilyKey = "wrong"
	if out, isErr := execute(ctx, c, "web_search", json.RawMessage(`{"query":"x"}`)); !isErr || !strings.Contains(out, "rejected the API key") {
		t.Fatalf("bad key: %s", out)
	}
	if out, isErr := execute(ctx, base, "web_search", json.RawMessage(`{"query":"x"}`)); !isErr || !strings.Contains(out, "no Tavily API key") {
		t.Fatalf("no key: %s", out)
	}

	c = base
	c.provider, c.braveKey = "brave", "br-key"
	out, isErr = execute(ctx, c, "web_search", json.RawMessage(`{"query":"golang"}`))
	if isErr || gotToken != "br-key" || !strings.Contains(gotQuery, "q=golang") || !strings.Contains(gotQuery, "count=5") ||
		!strings.Contains(out, "1. The Go site\n   https://go.dev\n   Build fast software.") {
		t.Fatalf("brave output (err=%v, token=%q, query=%q):\n%s", isErr, gotToken, gotQuery, out)
	}
}

func TestArgsAcceptStringOrObject(t *testing.T) {
	for _, raw := range []string{`"{\"query\":\"a\"}"`, `{"query":"a"}`} {
		var a struct{ Query string }
		if err := json.Unmarshal(argsObject(json.RawMessage(raw)), &a); err != nil || a.Query != "a" {
			t.Errorf("%s -> %+v %v", raw, a, err)
		}
	}
}
