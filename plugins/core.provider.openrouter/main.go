// Core plugin: OpenRouter LLM provider (streaming SSE + tool calls + usage).
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultBaseURL = "https://openrouter.ai/api/v1"
	defaultModel   = "deepseek/deepseek-chat"
)

type completeReq struct {
	StreamID string           `json:"streamId"`
	Model    string           `json:"model,omitempty"`
	Messages []map[string]any `json:"messages"`
	Tools    []map[string]any `json:"tools,omitempty"`
}

type toolCallAccum struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Func struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type completeResp struct {
	Model     string          `json:"model"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning,omitempty"`
	ToolCalls []toolCallAccum `json:"toolCalls,omitempty"`
	Usage     map[string]any  `json:"usage,omitempty"`
}

// modelInfo is the compact model row the UI modal renders. Categories is the
// provider's classification of the model type (text, image, video, speech,
// decisions, embeddings, rerank, transcription, audio) so pickers can filter
// without re-deriving it from modalities.
type modelInfo struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	ContextLength    int      `json:"contextLength"`
	Created          int64    `json:"created,omitempty"`
	PromptPrice      string   `json:"promptPrice,omitempty"`
	CompletionPrice  string   `json:"completionPrice,omitempty"`
	InputModalities  []string `json:"inputModalities,omitempty"`
	OutputModalities []string `json:"outputModalities,omitempty"`
	Categories       []string `json:"categories,omitempty"`
}

// modelCategoryOrder is the picker's type-filter order.
var modelCategoryOrder = []string{
	"text", "image", "video", "speech", "decisions",
	"embeddings", "rerank", "transcription", "audio",
}

// Sort keys accepted by models.list. OpenRouter supports most-popular, newest,
// and top-weekly server-side; "oldest" is derived locally from created.
const (
	sortMostPopular = "most-popular"
	sortNewest      = "newest"
	sortOldest      = "oldest"
	sortTopWeekly   = "top-weekly"
)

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

func main() {
	log.SetFlags(0)
	if err := sdk.ServeLifecycle(onInit, nil, handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "llm.complete":
		var req completeReq
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return complete(ctx, host, req)
	case "models.list":
		return listModels(ctx, host, params)
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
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
// params: {"sort": "most-popular"|"newest"|"oldest"|"top-weekly", "refresh": true}.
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

// loadModelsFromAPI fetches one ordering. Oldest has no server-side sort, so it
// is derived locally from the full catalogue.
func loadModelsFromAPI(ctx context.Context, host *sdk.Host, baseURL, sortKey string) ([]modelInfo, error) {
	apiKey, _ := readAPIKey(host) // /models is public; send the key when present.
	apiSort := sortKey
	if sortKey == sortOldest {
		apiSort = ""
	}
	items, err := fetchModels(ctx, baseURL, apiKey, apiSort)
	if err != nil {
		return nil, err
	}
	if sortKey == sortOldest {
		sort.SliceStable(items, func(i, j int) bool {
			a, b := items[i].Created, items[j].Created
			if a == 0 || b == 0 {
				return a != 0 && b == 0
			}
			if a != b {
				return a < b
			}
			return items[i].Name < items[j].Name
		})
	}
	return items, nil
}

// onInit warms the on-disk catalogue when the plugin starts, so the picker can
// open without waiting on the network. The default ordering is always
// refreshed; other orderings only when their cache is missing or stale.
func onInit(host *sdk.Host) {
	baseURL := strings.TrimRight(getSettingStr(host, "baseUrl", defaultBaseURL), "/")
	var wg sync.WaitGroup
	for _, sortKey := range []string{sortMostPopular, sortNewest, sortOldest, sortTopWeekly} {
		path := modelsCachePath(host, baseURL, sortKey)
		if sortKey != sortMostPopular {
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
	case sortNewest:
		return sortNewest
	case sortOldest:
		return sortOldest
	case sortTopWeekly:
		return sortTopWeekly
	default:
		return sortMostPopular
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

func applyAnthropicCacheControl(model string, msgs []map[string]any) []map[string]any {
	low := strings.ToLower(model)
	if !strings.Contains(low, "claude") && !strings.Contains(low, "anthropic") {
		return msgs
	}
	if len(msgs) == 0 {
		return msgs
	}
	out := make([]map[string]any, len(msgs))
	for i, m := range msgs {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	mark := func(idx int) {
		if idx < 0 || idx >= len(out) {
			return
		}
		if text, ok := out[idx]["content"].(string); ok && text != "" {
			out[idx]["content"] = []map[string]any{
				{
					"type":          "text",
					"text":          text,
					"cache_control": map[string]any{"type": "ephemeral"},
				},
			}
		}
	}
	// Breakpoint 1: frozen system prompt header.
	if out[0]["role"] == "system" {
		mark(0)
	}
	// Breakpoint 2: end of prior conversation history (just before the newest user message).
	if len(out) >= 3 {
		for i := len(out) - 2; i >= 1; i-- {
			if text, ok := out[i]["content"].(string); ok && text != "" {
				mark(i)
				break
			}
		}
	}
	return out
}

func complete(ctx context.Context, host *sdk.Host, req completeReq) (completeResp, error) {
	apiKey, err := readAPIKey(host)
	if err != nil {
		return completeResp{}, err
	}
	if apiKey == "" {
		return completeResp{}, errors.New("OpenRouter API key is not set. Add it in Plugins → OpenRouter.")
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
	payload, err := json.Marshal(body)
	if err != nil {
		return completeResp{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return completeResp{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("HTTP-Referer", "https://github.com/thinagent-project/thinagent")
	httpReq.Header.Set("X-Title", "ThinAgent")

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return completeResp{}, err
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
		return completeResp{}, fmt.Errorf("OpenRouter HTTP %d: %s", resp.StatusCode, msg)
	}

	var (
		out        completeResp
		contentBuf strings.Builder
		reasonBuf  strings.Builder
		toolMap    = map[int]*toolCallAccum{}
		maxToolIdx = -1
	)
	out.Model = model

	scanner := bufio.NewScanner(resp.Body)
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
			break
		}

		var chunk struct {
			Model string         `json:"model"`
			Usage map[string]any `json:"usage"`
			Error *struct {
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
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return completeResp{}, errors.New("OpenRouter: " + chunk.Error.Message)
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		reason := d.Reasoning
		if reason == "" {
			reason = d.ReasoningContent
		}
		if reason != "" {
			reasonBuf.WriteString(reason)
			if req.StreamID != "" {
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":  "reasoning.delta",
					"delta": reason,
				})
			}
		}
		if d.Content != "" {
			contentBuf.WriteString(d.Content)
			if req.StreamID != "" {
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":  "text.delta",
					"delta": d.Content,
				})
			}
		}
		for _, tc := range d.ToolCalls {
			acc := toolMap[tc.Index]
			if acc == nil {
				acc = &toolCallAccum{Type: "function"}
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
				acc.Func.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.Func.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return completeResp{}, err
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
