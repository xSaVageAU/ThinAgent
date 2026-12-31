package webtools

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	defaultFetchChars = 20000
	maxFetchChars     = 60000
	maxBodyBytes      = 3 << 20
	userAgent         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) ThinAgent-web_fetch"
)

var errPrivateHost = errors.New("refusing to fetch a local or private network address (enable \"Allow local network fetches\" in the Web Tools settings)")

// blockedIP reports addresses web_fetch must not reach unless allowed:
// loopback, private, link-local, unspecified, multicast, and CGNAT ranges.
func blockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	return cgnat.Contains(ip)
}

// httpClient checks every address it dials, so redirects cannot reach a
// blocked host either. Environment proxies are not used: the dial check must
// see the real destination.
func httpClient(allowPrivate bool, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !allowPrivate && blockedIP(ip.IP) {
					return nil, errPrivateHost
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = fmt.Errorf("no addresses for %s", host)
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func fetchText(ctx context.Context, c config, rawURL string, maxChars int) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("need an absolute http(s) URL, got %q", rawURL)
	}
	if maxChars <= 0 {
		maxChars = defaultFetchChars
	}
	maxChars = min(maxChars, maxFetchChars)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,application/json;q=0.8,*/*;q=0.5")
	resp, err := httpClient(c.allowPrivateHosts, 25*time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, resp.Request.URL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return "", err
	}

	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	var title, text string
	switch {
	case ctype == "text/html" || ctype == "application/xhtml+xml" || (ctype == "" && looksHTML(body)):
		title, text = htmlToText(string(body))
	case strings.HasPrefix(ctype, "text/") || strings.HasSuffix(ctype, "json") || strings.HasSuffix(ctype, "xml"):
		text = strings.TrimSpace(string(body))
	default:
		return "", fmt.Errorf("unsupported content type %q at %s", ctype, resp.Request.URL)
	}

	var sb strings.Builder
	if title != "" {
		fmt.Fprintf(&sb, "Title: %s\n", title)
	}
	fmt.Fprintf(&sb, "URL: %s\n\n", resp.Request.URL)
	runes := []rune(text)
	if len(runes) > maxChars {
		sb.WriteString(string(runes[:maxChars]))
		fmt.Fprintf(&sb, "\n\n[truncated: %d more characters; call again with a larger max_chars to read more]", len(runes)-maxChars)
	} else {
		sb.WriteString(text)
	}
	if strings.TrimSpace(text) == "" {
		sb.WriteString("[no readable text found; the page may need JavaScript]")
	}
	return sb.String(), nil
}

func looksHTML(b []byte) bool {
	head := strings.ToLower(string(b[:min(len(b), 512)]))
	return strings.Contains(head, "<html") || strings.Contains(head, "<!doctype html")
}

var (
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reMain    = regexp.MustCompile(`(?is)<(main|article)\b[^>]*>(.*)</(?:main|article)>`)
	reTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpaces  = regexp.MustCompile(`[ \t\f\v\r]+`)
	reBlank   = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`)
	// Elements whose content is never page text, or rarely the content asked for.
	reDrop = func() []*regexp.Regexp {
		var out []*regexp.Regexp
		for _, t := range []string{"script", "style", "noscript", "svg", "template", "iframe", "head", "nav", "footer", "aside", "form", "button", "select"} {
			out = append(out, regexp.MustCompile(`(?is)<`+t+`\b[^>]*>.*?</`+t+`\s*>`))
		}
		return out
	}()
	reBreak   = regexp.MustCompile(`(?i)<(?:br|hr)\b[^>]*>|</?(?:p|div|section|article|main|header|blockquote|pre|table|tr|ul|ol|dl|dt|dd|figure|figcaption)\b[^>]*>`)
	reHeading = regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	reItem    = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	reCell    = regexp.MustCompile(`(?i)</t[dh]\s*>`)
)

// htmlToText extracts a page's title and readable text: the <main> or
// <article> content when there is one, without scripts, styles, navigation,
// and markup, with paragraph breaks, headings, and list items kept.
func htmlToText(doc string) (title, text string) {
	if m := reTitle.FindStringSubmatch(doc); m != nil {
		title = strings.Join(strings.Fields(html.UnescapeString(reTag.ReplaceAllString(m[1], ""))), " ")
	}
	s := reComment.ReplaceAllString(doc, "")
	for _, re := range reDrop {
		s = re.ReplaceAllString(s, "\n")
	}
	if m := reMain.FindStringSubmatch(s); m != nil && len(strings.TrimSpace(reTag.ReplaceAllString(m[2], ""))) > 200 {
		s = m[2]
	}
	s = reHeading.ReplaceAllStringFunc(s, func(h string) string {
		return "\n\n" + strings.Repeat("#", int(h[2]-'0')) + " "
	})
	s = reItem.ReplaceAllString(s, "\n- ")
	s = reCell.ReplaceAllString(s, " | ")
	s = reBreak.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	s = reBlank.ReplaceAllString(s, "\n\n")
	return title, strings.TrimSpace(s)
}
