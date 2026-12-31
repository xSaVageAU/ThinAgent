package openrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Provider routing: OpenRouter serves most models from many upstream
// providers, and each keeps its own prompt cache. Sending the conversation's
// session_id makes OpenRouter keep a conversation on one provider from its
// first request ("sticky routing"; it falls back if that provider fails and
// expires after an hour idle). The provider preferences below only narrow or
// reorder OpenRouter's own choice: provider.order and provider.sort would turn
// sticky routing off.

// routing is the settings that shape a request's provider choice.
type routing struct {
	sticky        bool    // send session_id
	cachingOnly   bool    // skip providers whose cached input is not cheaper
	minUptime     float64 // skip providers below this uptime % over 30 minutes; 0 = off
	minThroughput float64 // prefer providers at least this fast (tokens/s, p50); 0 = off
}

func routingSettings(host *sdk.Host) routing {
	return routing{
		sticky:        getSettingBool(host, "stickyRouting", true),
		cachingOnly:   getSettingBool(host, "cachingProvidersOnly", true),
		minUptime:     getSettingFloat(host, "minUptime", 95),
		minThroughput: getSettingFloat(host, "minThroughput", 0),
	}
}

func getSettingBool(host *sdk.Host, key string, def bool) bool {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

// endpoint is the part of OpenRouter's per-model endpoint listing we use.
type endpoint struct {
	ProviderName string `json:"provider_name"`
	Tag          string `json:"tag"`
	Pricing      struct {
		Prompt         string `json:"prompt"`
		InputCacheRead string `json:"input_cache_read"`
	} `json:"pricing"`
	UptimeLast30m *float64 `json:"uptime_last_30m"`
}

// slug is the provider slug OpenRouter's routing fields take: the first segment of the tag.
func (e endpoint) slug() string {
	s := e.Tag
	if s == "" {
		s = strings.ToLower(strings.ReplaceAll(e.ProviderName, " ", "-"))
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return s
}

func (e endpoint) cachesCheaper() bool {
	prompt, err1 := strconv.ParseFloat(e.Pricing.Prompt, 64)
	read, err2 := strconv.ParseFloat(e.Pricing.InputCacheRead, 64)
	return err1 == nil && err2 == nil && prompt > 0 && read > 0 && read < prompt
}

const endpointsTTL = time.Hour

var endpointsCache = struct {
	sync.Mutex
	byModel map[string]endpointsEntry
}{byModel: map[string]endpointsEntry{}}

type endpointsEntry struct {
	at        time.Time
	endpoints []endpoint
}

// modelPath turns a model id into the author/slug path of the endpoints API,
// dropping variant suffixes such as ":nitro".
func modelPath(model string) string {
	if i := strings.IndexByte(model, ':'); i >= 0 {
		model = model[:i]
	}
	return model
}

// endpointsFor lists a model's endpoints, cached for an hour. Errors leave the
// list empty: routing then falls back to OpenRouter's defaults.
func endpointsFor(ctx context.Context, baseURL, apiKey, model string) []endpoint {
	key := baseURL + "|" + modelPath(model)
	endpointsCache.Lock()
	entry, ok := endpointsCache.byModel[key]
	endpointsCache.Unlock()
	if ok && time.Since(entry.at) < endpointsTTL {
		return entry.endpoints
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/models/%s/endpoints", baseURL, modelPath(model)), nil)
	if err != nil {
		return nil
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var out []endpoint
	if resp.StatusCode == http.StatusOK {
		var body struct {
			Data struct {
				Endpoints []endpoint `json:"endpoints"`
			} `json:"data"`
		}
		if json.NewDecoder(resp.Body).Decode(&body) == nil {
			out = body.Data.Endpoints
		}
	}
	// Cache misses too, so an unknown model does not cost a request per turn.
	endpointsCache.Lock()
	endpointsCache.byModel[key] = endpointsEntry{at: time.Now(), endpoints: out}
	endpointsCache.Unlock()
	return out
}

// ignoredProviders lists provider slugs to skip: those that do not discount
// cached input (when cachingOnly) and those below minUptime. A provider is
// skipped only if none of its endpoints qualify, and nothing is skipped when
// that would leave no provider at all.
func ignoredProviders(r routing, eps []endpoint) []string {
	if len(eps) == 0 || (!r.cachingOnly && r.minUptime <= 0) {
		return nil
	}
	good := map[string]bool{}
	all := map[string]bool{}
	for _, e := range eps {
		s := e.slug()
		if s == "" {
			continue
		}
		all[s] = true
		ok := true
		if r.cachingOnly && !e.cachesCheaper() {
			ok = false
		}
		if r.minUptime > 0 && e.UptimeLast30m != nil && *e.UptimeLast30m < r.minUptime {
			ok = false
		}
		if ok {
			good[s] = true
		}
	}
	if len(good) == 0 {
		return nil
	}
	var out []string
	for s := range all {
		if !good[s] {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// upstreamOf names the provider that served a response: the chunk's provider
// field, or the selected endpoint in openrouter_metadata.
func upstreamOf(provider string, metadata json.RawMessage) string {
	if provider != "" {
		return provider
	}
	if len(metadata) == 0 {
		return ""
	}
	var md struct {
		Provider  string `json:"provider"`
		Endpoints struct {
			Available []struct {
				Provider string `json:"provider"`
				Selected bool   `json:"selected"`
			} `json:"available"`
		} `json:"endpoints"`
	}
	if json.Unmarshal(metadata, &md) != nil {
		return ""
	}
	if md.Provider != "" {
		return md.Provider
	}
	for _, e := range md.Endpoints.Available {
		if e.Selected {
			return e.Provider
		}
	}
	return ""
}

// applyRouting adds session_id and provider preferences to a chat completions body.
func applyRouting(body map[string]any, r routing, sessionID string, eps []endpoint) {
	if r.sticky && sessionID != "" {
		id := sessionID
		if len(id) > 256 {
			id = id[:256]
		}
		body["session_id"] = id
	}
	prefs := map[string]any{}
	if ignore := ignoredProviders(r, eps); len(ignore) > 0 {
		prefs["ignore"] = ignore
	}
	if r.minThroughput > 0 {
		prefs["preferred_min_throughput"] = r.minThroughput
	}
	if len(prefs) > 0 {
		body["provider"] = prefs
	}
}
