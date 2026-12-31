// Core plugin: OpenRouter LLM provider (streaming SSE + tool calls + usage).
package openrouter

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultBaseURL = "https://openrouter.ai/api/v1"
	defaultModel   = "deepseek/deepseek-chat"
)

// modelInfo is the llm.provider models.list row.
type modelInfo = contracts.ModelInfo

// modelCategoryOrder is the picker's type-filter order.
var modelCategoryOrder = []string{
	"text", "image", "video", "speech", "decisions",
	"embeddings", "rerank", "transcription", "audio",
}

type cachedModels struct {
	at    time.Time
	hash  string
	items []modelInfo
}

// diskModels is the on-disk shape of one sorted catalogue.
type diskModels struct {
	FetchedAt time.Time   `json:"fetchedAt"`
	Hash      string      `json:"hash,omitempty"`
	Models    []modelInfo `json:"models"`
}

var modelsCache = struct {
	sync.Mutex
	bySort map[string]cachedModels
}{bySort: map[string]cachedModels{}}

const (
	modelsCacheTTL = 10 * time.Minute
	modelsDiskTTL  = 12 * time.Hour
)

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "llm.complete":
		var req contracts.CompleteRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return complete(ctx, host, req)
	case "models.list":
		return listModels(ctx, host, params)
	case "models.current":
		return currentModel(host), nil
	case "decisions.decide":
		var req contracts.DecideRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return decide(ctx, host, req)
	case "models.select":
		var req contracts.SelectModelRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		id := strings.TrimSpace(req.ID)
		if id == "" {
			return nil, &rpc.Error{Code: -32602, Message: "model id required"}
		}
		if err := host.Call("settings.set", map[string]any{"key": "model", "value": id}, nil); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	case "auth.status":
		return signIns.status(host), nil
	case "auth.start":
		if err := signIns.start(host); err != nil {
			return nil, err
		}
		return signIns.status(host), nil
	case "auth.cancel":
		signIns.cancel()
		return signIns.status(host), nil
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

// currentModel reports the selected model, with its name and context length
// from the cached catalogue (memory, then disk; onInit warms it). It never
// waits on the network: without a cached catalogue only the id is known.
func currentModel(host *sdk.Host) contracts.CurrentModel {
	cur := contracts.CurrentModel{ID: getSettingStr(host, "model", defaultModel)}
	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	sortKey := normalizeModelSort("")
	modelsCache.Lock()
	entry, ok := modelsCache.bySort[baseURL+"|"+sortKey]
	modelsCache.Unlock()
	if !ok || len(entry.items) == 0 {
		entry, ok = readDiskModels(modelsCachePath(host, baseURL, sortKey))
	}
	if !ok {
		return cur
	}
	for _, m := range entry.items {
		if m.ID == cur.ID {
			cur.Name, cur.ContextLength = m.Name, m.ContextLength
			break
		}
	}
	return cur
}

func getSettingStr(host *sdk.Host, key, def string) string {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return def
}

func getSettingFloat(host *sdk.Host, key string, def float64) float64 {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if f, ok := v.(float64); ok {
			return f
		}
	}
	return def
}

var errNoAPIKey = errors.New("OpenRouter API key is not set. Sign in or add a key in Settings > Models.")

func readAPIKey(host *sdk.Host) (string, error) {
	var sec struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := host.Call("secrets.get", map[string]string{"key": "apiKey"}, &sec); err != nil {
		return "", fmt.Errorf("read api key: %w", err)
	}
	if !sec.Found {
		return "", nil
	}
	return strings.TrimSpace(sec.Value), nil
}

// listModels serves the catalogue for the model picker. It answers from memory,
// then from the on-disk warm cache, and only hits the network on a cold cache.
// params: {"sort": "most-popular"|"newest"|"top-weekly", "refresh": true}.
func listModels(ctx context.Context, host *sdk.Host, params json.RawMessage) ([]modelInfo, error) {
	var req struct {
		Sort    string `json:"sort"`
		Refresh bool   `json:"refresh"`
	}
	_ = json.Unmarshal(params, &req)
	sortKey := normalizeModelSort(req.Sort)

	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	cacheKey := baseURL + "|" + sortKey
	if !req.Refresh {
		modelsCache.Lock()
		entry, ok := modelsCache.bySort[cacheKey]
		fresh := ok && len(entry.items) > 0 && time.Since(entry.at) < modelsCacheTTL
		modelsCache.Unlock()
		if fresh {
			return entry.items, nil
		}
	}

	path := modelsCachePath(host, baseURL, sortKey)
	if !req.Refresh {
		if entry, ok := readDiskModels(path); ok {
			stale := time.Since(entry.at) > modelsDiskTTL
			modelsCache.Lock()
			// Mark the memory copy fresh so concurrent opens don't each launch a refresh.
			modelsCache.bySort[cacheKey] = cachedModels{at: time.Now(), hash: entry.hash, items: entry.items}
			modelsCache.Unlock()
			if stale {
				go refreshModels(host, baseURL, sortKey, path)
			}
			return entry.items, nil
		}
	}

	prior, hadPrior := cachedModelsBefore(host, baseURL, sortKey, path)
	items, err := loadModelsFromAPI(ctx, host, baseURL, sortKey)
	if err != nil {
		return nil, err
	}
	hash := modelsHash(items)
	modelsCache.Lock()
	modelsCache.bySort[cacheKey] = cachedModels{at: time.Now(), hash: hash, items: items}
	modelsCache.Unlock()
	if !hadPrior || prior.hash != hash {
		writeDiskModels(path, items, hash)
	}
	return items, nil
}

// loadModelsFromAPI fetches one ordering from OpenRouter.
func loadModelsFromAPI(ctx context.Context, host *sdk.Host, baseURL, sortKey string) ([]modelInfo, error) {
	apiKey, _ := readAPIKey(host) // /models is public; send the key when present.
	return fetchModels(ctx, baseURL, apiKey, sortKey)
}

// onInit warms the on-disk catalogue when the plugin starts, so the picker can
// open without waiting on the network. The default ordering is always
// refreshed; other orderings only when their cache is missing or stale.
func onInit(host *sdk.Host) {
	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	var wg sync.WaitGroup
	for _, sortKey := range []string{contracts.SortMostPopular, contracts.SortNewest, contracts.SortTopWeekly} {
		path := modelsCachePath(host, baseURL, sortKey)
		if sortKey != contracts.SortMostPopular {
			if entry, ok := readDiskModels(path); ok && time.Since(entry.at) < modelsDiskTTL {
				continue
			}
		}
		wg.Add(1)
		go func(sortKey, path string) {
			defer wg.Done()
			refreshModels(host, baseURL, sortKey, path)
		}(sortKey, path)
	}
	wg.Wait()
}

// refreshModels fetches one ordering in the background. Identical payloads only
// refresh the memory timestamp; the disk file and UI are left untouched.
func refreshModels(host *sdk.Host, baseURL, sortKey, path string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	prior, hadPrior := cachedModelsBefore(host, baseURL, sortKey, path)
	items, err := loadModelsFromAPI(ctx, host, baseURL, sortKey)
	if err != nil {
		return // keep serving the previous cache; the next call retries
	}
	hash := modelsHash(items)
	modelsCache.Lock()
	modelsCache.bySort[baseURL+"|"+sortKey] = cachedModels{at: time.Now(), hash: hash, items: items}
	modelsCache.Unlock()
	if hadPrior && prior.hash == hash {
		return
	}
	writeDiskModels(path, items, hash)
	// Tell any open picker that the catalogue changed; it re-reads the cache.
	_ = host.Notify("ui.emit", map[string]any{
		"name": "models.updated",
		"data": map[string]any{"sort": sortKey, "count": len(items)},
	})
}

// cachedModelsBefore returns the newest copy we can compare a fresh pull against.
func cachedModelsBefore(host *sdk.Host, baseURL, sortKey, path string) (cachedModels, bool) {
	modelsCache.Lock()
	entry, ok := modelsCache.bySort[baseURL+"|"+sortKey]
	modelsCache.Unlock()
	if ok && len(entry.items) > 0 {
		if entry.hash == "" {
			entry.hash = modelsHash(entry.items)
		}
		return entry, true
	}
	return readDiskModels(path)
}

// modelsHash identifies a catalogue payload so identical refreshes are no-ops.
func modelsHash(items []modelInfo) string {
	raw, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum)
}

// modelsCachePath keeps one file per endpoint and ordering under the plugin's
// disposable cache directory. The "v1" prefix versions the row schema.
func modelsCachePath(host *sdk.Host, baseURL, sortKey string) string {
	dir := host.CacheDir()
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256([]byte(baseURL))
	return filepath.Join(dir, "models", fmt.Sprintf("v1-%s-%x.json", sortKey, sum[:6]))
}

func readDiskModels(path string) (cachedModels, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return cachedModels{}, false
	}
	var d diskModels
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Models) == 0 {
		return cachedModels{}, false
	}
	if d.Hash == "" {
		d.Hash = modelsHash(d.Models)
	}
	return cachedModels{at: d.FetchedAt, hash: d.Hash, items: d.Models}, true
}

func writeDiskModels(path string, items []modelInfo, hash string) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(diskModels{FetchedAt: time.Now(), Hash: hash, Models: items})
	if err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".models-*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	_, werr := f.Write(raw)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

func normalizeModelSort(s string) string {
	switch strings.TrimSpace(s) {
	case contracts.SortNewest:
		return contracts.SortNewest
	case contracts.SortTopWeekly:
		return contracts.SortTopWeekly
	default:
		return contracts.SortMostPopular
	}
}

func fetchModels(ctx context.Context, baseURL, apiKey, apiSort string) ([]modelInfo, error) {
	endpoint, err := url.Parse(baseURL + "/models")
	if err != nil {
		return nil, err
	}
	if apiSort != "" {
		q := endpoint.Query()
		q.Set("sort", apiSort)
		endpoint.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("HTTP-Referer", "https://github.com/thinagent-project/thinagent")
	req.Header.Set("X-Title", "ThinAgent")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("OpenRouter HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Data []struct {
			ID            string         `json:"id"`
			Name          string         `json:"name"`
			ContextLength int            `json:"context_length"`
			Created       int64          `json:"created"`
			Pricing       map[string]any `json:"pricing"`
			Architecture  struct {
				InputModalities  []string `json:"input_modalities"`
				OutputModalities []string `json:"output_modalities"`
			} `json:"architecture"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode OpenRouter models: %w", err)
	}

	items := make([]modelInfo, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		info := modelInfo{
			ID:               id,
			Name:             name,
			ContextLength:    m.ContextLength,
			Created:          m.Created,
			PromptPrice:      priceValue(m.Pricing, "prompt"),
			CompletionPrice:  priceValue(m.Pricing, "completion"),
			InputModalities:  m.Architecture.InputModalities,
			OutputModalities: m.Architecture.OutputModalities,
		}
		info.Categories = modelCategories(info)
		items = append(items, info)
	}
	return items, nil
}

// modelCategories classifies a model by type. Categories describe what the
// model produces (plus transcription, which is audio-in/text-out), not every
// input modality it accepts, so vision-capable chat models stay "text".
func modelCategories(m modelInfo) []string {
	has := func(list []string, want string) bool {
		for _, v := range list {
			if v == want {
				return true
			}
		}
		return false
	}
	in, out := m.InputModalities, m.OutputModalities
	lower := strings.ToLower(m.ID + " " + m.Name)
	present := map[string]bool{
		"text":          has(out, "text"),
		"image":         has(out, "image"),
		"video":         has(out, "video"),
		"audio":         has(out, "audio"),
		"speech":        has(out, "speech"), // v1 reports TTS as audio; "speech" appears in richer catalogues
		"transcription": has(out, "transcription") || (has(in, "audio") && has(out, "text")),
		"embeddings":    has(out, "embeddings") || strings.Contains(lower, "embed"),
		"rerank":        has(out, "rerank") || strings.Contains(lower, "rerank"),
		"decisions":     has(out, "decision") || has(out, "decisions"),
	}
	cats := make([]string, 0, len(present))
	for _, c := range modelCategoryOrder {
		if present[c] {
			cats = append(cats, c)
		}
	}
	return cats
}

// priceValue normalizes OpenRouter pricing fields (strings today, numbers in some payloads).
func priceValue(pricing map[string]any, key string) string {
	switch v := pricing[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func applyAnthropicCacheControl(model string, msgs []contracts.ChatMessage) []contracts.ChatMessage {
	low := strings.ToLower(model)
	if !strings.Contains(low, "claude") && !strings.Contains(low, "anthropic") {
		return msgs
	}
	if len(msgs) == 0 {
		return msgs
	}
	out := append([]contracts.ChatMessage(nil), msgs...)
	mark := func(idx int) {
		if idx < 0 || idx >= len(out) {
			return
		}
		if text, ok := out[idx].Content.(string); ok && text != "" {
			out[idx].Content = []map[string]any{
				{
					"type":          "text",
					"text":          text,
					"cache_control": map[string]any{"type": "ephemeral"},
				},
			}
		}
	}
	// Breakpoint 1: frozen system prompt header.
	if out[0].Role == "system" {
		mark(0)
	}
	// Breakpoint 2: end of prior conversation history (just before the newest user message).
	if len(out) >= 3 {
		for i := len(out) - 2; i >= 1; i-- {
			if text, ok := out[i].Content.(string); ok && text != "" {
				mark(i)
				break
			}
		}
	}
	return out
}

func complete(ctx context.Context, host *sdk.Host, req contracts.CompleteRequest) (contracts.CompleteResult, error) {
	apiKey, err := readAPIKey(host)
	if err != nil {
		return contracts.CompleteResult{}, err
	}
	if apiKey == "" {
		return contracts.CompleteResult{}, errNoAPIKey
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = getSettingStr(host, "model", defaultModel)
	}
	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	temp := getSettingFloat(host, "temperature", 0.7)

	body := map[string]any{
		"model":          model,
		"messages":       applyAnthropicCacheControl(model, req.Messages),
		"temperature":    temp,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
	}
	r := routingSettings(host)
	var eps []endpoint
	if r.cachingOnly || r.minUptime > 0 {
		eps = endpointsFor(ctx, baseURL, apiKey, model)
	}
	applyRouting(body, r, req.SessionID, eps)
	payload, err := json.Marshal(body)
	if err != nil {
		return contracts.CompleteResult{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return contracts.CompleteResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("HTTP-Referer", "https://github.com/thinagent-project/thinagent")
	httpReq.Header.Set("X-Title", "ThinAgent")
	httpReq.Header.Set("X-OpenRouter-Metadata", "enabled") // reports the upstream provider

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return contracts.CompleteResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(errBody, &apiErr) == nil && apiErr.Error.Message != "" {
			msg = apiErr.Error.Message
		}
		return contracts.CompleteResult{}, fmt.Errorf("OpenRouter HTTP %d: %s", resp.StatusCode, msg)
	}

	out, err := readStream(resp.Body, func(kind, delta string) {
		if req.StreamID != "" {
			_ = host.EmitStream(req.StreamID, contracts.LLMChunk{Type: kind, Delta: delta})
		}
	})
	if ctx.Err() != nil {
		return contracts.CompleteResult{}, ctx.Err()
	}
	if out.Model == "" {
		out.Model = model
	}
	return out, err
}

// readStream reads a streamed answer, passing on its text and reasoning as they
// arrive. An answer that breaks off is returned as far as it came, with CutOff
// set; it is an error only when the provider reports one before sending anything.
func readStream(body io.Reader, emit func(kind, delta string)) (contracts.CompleteResult, error) {
	var (
		out        contracts.CompleteResult
		contentBuf strings.Builder
		reasonBuf  strings.Builder
		toolMap    = map[int]*contracts.ToolCall{}
		maxToolIdx = -1
		ended      bool // the provider said that the answer is over
		failure    string
	)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			ended = true
			break
		}

		var chunk struct {
			Model    string          `json:"model"`
			Provider string          `json:"provider"`
			Metadata json.RawMessage `json:"openrouter_metadata"`
			Usage    map[string]any  `json:"usage"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					Reasoning        string `json:"reasoning"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			failure = "OpenRouter: " + chunk.Error.Message
			break
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if up := upstreamOf(chunk.Provider, chunk.Metadata); up != "" {
			out.Upstream = up
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		switch chunk.Choices[0].FinishReason {
		case "":
		case "length":
			ended, out.CutOff = true, contracts.CutOffLength
		case "content_filter":
			ended, out.CutOff = true, contracts.CutOffFilter
		case "error":
			failure = "OpenRouter: the provider reported an error"
		default:
			ended = true
		}
		d := chunk.Choices[0].Delta
		reason := d.Reasoning
		if reason == "" {
			reason = d.ReasoningContent
		}
		if reason != "" {
			reasonBuf.WriteString(reason)
			emit(contracts.ChunkReasoningDelta, reason)
		}
		if d.Content != "" {
			contentBuf.WriteString(d.Content)
			emit(contracts.ChunkTextDelta, d.Content)
		}
		for _, tc := range d.ToolCalls {
			acc := toolMap[tc.Index]
			if acc == nil {
				acc = &contracts.ToolCall{Type: "function"}
				toolMap[tc.Index] = acc
				if tc.Index > maxToolIdx {
					maxToolIdx = tc.Index
				}
			}
			if tc.ID != "" {
				acc.ID = tc.ID
			}
			if tc.Type != "" {
				acc.Type = tc.Type
			}
			if tc.Function.Name != "" {
				acc.Function.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if failure == "" && !ended {
		failure = "the connection to OpenRouter was lost"
		if err := scanner.Err(); err != nil {
			failure += ": " + err.Error()
		}
	} else if failure != "" && contentBuf.Len() == 0 && reasonBuf.Len() == 0 && maxToolIdx < 0 {
		return contracts.CompleteResult{}, errors.New(failure)
	}
	if failure != "" {
		out.CutOff, out.CutOffDetail = contracts.CutOffError, failure
	}

	out.Content = contentBuf.String()
	out.Reasoning = reasonBuf.String()
	for i := 0; i <= maxToolIdx; i++ {
		if tc := toolMap[i]; tc != nil {
			out.ToolCalls = append(out.ToolCalls, *tc)
		}
	}
	return out, nil
}
