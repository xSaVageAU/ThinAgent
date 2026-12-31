package webtools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type result struct {
	Title, URL, Snippet string
}

// search runs the query on the configured service and formats the results.
func search(ctx context.Context, c config, query string, n int) (string, error) {
	var (
		results []result
		answer  string
		err     error
	)
	switch c.provider {
	case "brave":
		if c.braveKey == "" {
			return "", fmt.Errorf("no Brave Search API key is set. Add it in Plugins > Web Tools, or switch the search provider")
		}
		results, err = searchBrave(ctx, c, query, n)
	case "tavily", "":
		if c.tavilyKey == "" {
			return "", fmt.Errorf("no Tavily API key is set. Add it in Plugins > Web Tools, or switch the search provider")
		}
		results, answer, err = searchTavily(ctx, c, query, n)
	default:
		return "", fmt.Errorf("unknown search provider %q", c.provider)
	}
	if err != nil {
		return "", err
	}
	return formatResults(query, answer, results), nil
}

func formatResults(query, answer string, results []result) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Search results for %q:\n", query)
	if answer != "" {
		fmt.Fprintf(&sb, "\nSummary: %s\n", answer)
	}
	if len(results) == 0 {
		sb.WriteString("\nNo results.")
		return sb.String()
	}
	for i, r := range results {
		fmt.Fprintf(&sb, "\n%d. %s\n   %s\n", i+1, r.Title, r.URL)
		if s := strings.Join(strings.Fields(r.Snippet), " "); s != "" {
			fmt.Fprintf(&sb, "   %s\n", s)
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Search APIs are public services, so the plain client is used (no private-host check).
var apiClient = &http.Client{Timeout: 25 * time.Second}

func searchTavily(ctx context.Context, c config, query string, n int) ([]result, string, error) {
	body, _ := json.Marshal(map[string]any{
		"query":          query,
		"max_results":    n,
		"search_depth":   "basic",
		"include_answer": false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tavilyURL, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.tavilyKey)
	raw, err := doJSON(req, "Tavily")
	if err != nil {
		return nil, "", err
	}
	var res struct {
		Answer  string `json:"answer"`
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, "", fmt.Errorf("Tavily: unexpected response: %w", err)
	}
	out := make([]result, 0, len(res.Results))
	for _, r := range res.Results {
		out = append(out, result{r.Title, r.URL, r.Content})
	}
	return out, res.Answer, nil
}

func searchBrave(ctx context.Context, c config, query string, n int) ([]result, error) {
	u, err := url.Parse(c.braveURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("count", fmt.Sprint(n))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", c.braveKey)
	raw, err := doJSON(req, "Brave Search")
	if err != nil {
		return nil, err
	}
	var res struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("Brave Search: unexpected response: %w", err)
	}
	out := make([]result, 0, len(res.Web.Results))
	for _, r := range res.Web.Results {
		// Brave marks query terms with <strong> in titles and descriptions.
		out = append(out, result{stripTags(r.Title), r.URL, stripTags(r.Description)})
	}
	return out, nil
}

func doJSON(req *http.Request, service string) ([]byte, error) {
	resp, err := apiClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", service, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", service, err)
	}
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, fmt.Errorf("%s rejected the API key (HTTP %d): %s", service, resp.StatusCode, msg)
		case http.StatusTooManyRequests:
			return nil, fmt.Errorf("%s rate limit or quota reached (HTTP 429): %s", service, msg)
		}
		return nil, fmt.Errorf("%s: HTTP %d: %s", service, resp.StatusCode, msg)
	}
	return raw, nil
}

func stripTags(s string) string {
	_, text := htmlToText(s)
	return text
}
