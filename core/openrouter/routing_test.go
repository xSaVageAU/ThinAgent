package openrouter

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func ep(tag, prompt, cacheRead string, uptime float64) endpoint {
	e := endpoint{Tag: tag}
	e.Pricing.Prompt, e.Pricing.InputCacheRead = prompt, cacheRead
	e.UptimeLast30m = &uptime
	return e
}

func TestIgnoredProviders(t *testing.T) {
	eps := []endpoint{
		ep("cheap/fp4", "0.00000002", "0.000000001", 100), // caches, up
		ep("nocache", "0.00000005", "", 100),              // no cache discount
		ep("flaky/fp8", "0.00000003", "0.000000002", 80),  // caches, low uptime
		ep("mixed/a", "0.00000004", "", 100),              // one endpoint without cache...
		ep("mixed/b", "0.00000004", "0.000000002", 100),   // ...another with: keep the provider
	}
	r := routing{cachingOnly: true, minUptime: 95}
	if got := ignoredProviders(r, eps); !reflect.DeepEqual(got, []string{"flaky", "nocache"}) {
		t.Fatalf("ignored = %v", got)
	}
	if got := ignoredProviders(routing{cachingOnly: true}, eps); !reflect.DeepEqual(got, []string{"nocache"}) {
		t.Fatalf("caching only = %v", got)
	}
	if got := ignoredProviders(routing{}, eps); got != nil {
		t.Fatalf("filters off = %v", got)
	}
	// Never skip every provider.
	if got := ignoredProviders(r, []endpoint{ep("nocache", "0.1", "", 100)}); got != nil {
		t.Fatalf("all excluded = %v", got)
	}
}

func TestApplyRouting(t *testing.T) {
	body := map[string]any{}
	eps := []endpoint{ep("good", "0.1", "0.01", 100), ep("bad", "0.1", "", 100)}
	applyRouting(body, routing{sticky: true, cachingOnly: true, minThroughput: 40}, "sess-1", eps)
	b, _ := json.Marshal(body)
	if string(b) != `{"provider":{"ignore":["bad"],"preferred_min_throughput":40},"session_id":"sess-1"}` {
		t.Fatalf("body = %s", b)
	}

	body = map[string]any{}
	applyRouting(body, routing{sticky: false}, "sess-1", nil)
	if len(body) != 0 {
		t.Fatalf("sticky off still sent %v", body)
	}
	body = map[string]any{}
	applyRouting(body, routing{sticky: true}, strings.Repeat("x", 300), nil)
	if len(body["session_id"].(string)) != 256 {
		t.Fatal("session_id must be capped at 256 characters")
	}
}

func TestUpstreamOf(t *testing.T) {
	if got := upstreamOf("Wafer", nil); got != "Wafer" {
		t.Fatal(got)
	}
	md := json.RawMessage(`{"endpoints":{"available":[{"provider":"A","selected":false},{"provider":"Alibaba","selected":true}]}}`)
	if got := upstreamOf("", md); got != "Alibaba" {
		t.Fatalf("metadata = %q", got)
	}
	if got := upstreamOf("", json.RawMessage(`{"provider":"River"}`)); got != "River" {
		t.Fatalf("metadata provider = %q", got)
	}
	if upstreamOf("", nil) != "" || modelPath("deepseek/x:nitro") != "deepseek/x" {
		t.Fatal("empty upstream or model path")
	}
}
