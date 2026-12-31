package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Decision models answer typed questions about a situation through OpenRouter's
// separate decisions endpoint (alpha: its format may change).

const (
	defaultDecisionModel = "typesafe/jev-1.14"
	decisionTimeout      = 8 * time.Second
)

// decisionsURL derives the endpoint from the chat base URL
// (https://openrouter.ai/api/v1 -> https://openrouter.ai/api/alpha/decisions).
func decisionsURL(baseURL string) string {
	return strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1") + "/alpha/decisions"
}

func decide(ctx context.Context, host *sdk.Host, req contracts.DecideRequest) (contracts.DecideResult, error) {
	if len(req.Questions) == 0 {
		return contracts.DecideResult{}, errors.New("no questions")
	}
	apiKey, err := readAPIKey(host)
	if err != nil {
		return contracts.DecideResult{}, err
	}
	if apiKey == "" {
		return contracts.DecideResult{}, errors.New("OpenRouter API key is not set. Add it in Plugins → OpenRouter.")
	}
	if strings.TrimSpace(req.Model) == "" {
		req.Model = defaultDecisionModel
	}
	url := decisionsURL(getSettingStr(host, "baseUrl", defaultBaseURL))

	// One retry: a decision usually holds something up, and most failures are brief.
	res, retry, err := postDecision(ctx, url, apiKey, req)
	if err != nil && retry && ctx.Err() == nil {
		res, _, err = postDecision(ctx, url, apiKey, req)
	}
	return res, err
}

func postDecision(ctx context.Context, url, apiKey string, req contracts.DecideRequest) (res contracts.DecideResult, retry bool, err error) {
	questions := map[string]any{}
	for key, q := range req.Questions {
		spec := map[string]any{"type": "noul", "instructions": q.Instructions}
		if q.Yes != "" && q.No != "" {
			spec["criteria"] = map[string]string{"true": q.Yes, "false": q.No}
		}
		questions[key] = spec
	}
	body := map[string]any{"model": req.Model, "state": req.State, "questions": questions}
	if req.ZeroRetention {
		body["provider"] = map[string]any{"zdr": true}
	}
	if req.SessionID != "" && len(req.SessionID) <= 256 {
		body["session_id"] = req.SessionID
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return res, false, err
	}

	ctx, cancel := context.WithTimeout(ctx, decisionTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return res, false, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("HTTP-Referer", "https://github.com/thinagent-project/thinagent")
	httpReq.Header.Set("X-Title", "ThinAgent")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return res, true, fmt.Errorf("decision request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return res, true, fmt.Errorf("decision response: %w", err)
	}

	var out struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type string   `json:"type"`
			Noul *float64 `json:"noul"`
		} `json:"answers"`
		Usage struct {
			Cost float64 `json:"cost"`
		} `json:"usage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	jsonErr := json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK {
		msg := out.Error.Message
		if msg == "" {
			msg = strings.TrimSpace(string(raw[:min(len(raw), 300)]))
		}
		return res, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500, fmt.Errorf("%s: HTTP %d: %s", req.Model, resp.StatusCode, msg)
	}
	if jsonErr != nil {
		return res, false, fmt.Errorf("%s: unexpected response: %w", req.Model, jsonErr)
	}
	res = contracts.DecideResult{Model: out.Model, Answers: map[string]float64{}, Cost: out.Usage.Cost}
	for key := range req.Questions {
		a, ok := out.Answers[key]
		if !ok || a.Noul == nil || *a.Noul < 0 || *a.Noul > 1 {
			return contracts.DecideResult{}, false, fmt.Errorf("%s did not answer %q", req.Model, key)
		}
		res.Answers[key] = *a.Noul
	}
	return res, false, nil
}
