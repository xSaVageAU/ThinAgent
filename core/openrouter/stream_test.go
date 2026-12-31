package openrouter

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type brokenReader struct{ r io.Reader }

func (b brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		err = errors.New("connection reset")
	}
	return n, err
}

func TestReadStreamNoticesCutOffs(t *testing.T) {
	const (
		text   = `data: {"choices":[{"delta":{"content":"Hello"}}]}` + "\n\n"
		call   = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"write_file","arguments":"{\"path\":"}}]}}]}` + "\n\n"
		done   = "data: [DONE]\n\n"
		failed = `data: {"error":{"code":502,"message":"Provider disconnected"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}` + "\n\n"
	)
	finish := func(reason string) string {
		return `data: {"choices":[{"delta":{"content":""},"finish_reason":"` + reason + `"}]}` + "\n\n"
	}
	for _, c := range []struct {
		name, body, cutOff, detail, err string
		broken                          bool
	}{
		{name: "complete", body: ": OPENROUTER PROCESSING\n\n" + text + finish("stop") + `data: {"choices":[],"usage":{"prompt_tokens":1}}` + "\n\n" + done},
		{name: "tool calls", body: call + finish("tool_calls") + done},
		{name: "no finish reason", body: text + done},
		{name: "no DONE", body: text + finish("stop")},
		{name: "output limit", body: text + finish("length") + done, cutOff: contracts.CutOffLength},
		{name: "limit repeated with usage", body: text + finish("length") + finish("length") + done, cutOff: contracts.CutOffLength},
		{name: "content filter", body: text + finish("content_filter") + done, cutOff: contracts.CutOffFilter},
		{name: "ends early", body: text, cutOff: contracts.CutOffError, detail: "connection to OpenRouter was lost"},
		{name: "ends in a tool call", body: call, cutOff: contracts.CutOffError, detail: "was lost"},
		{name: "ends before anything", body: ": OPENROUTER PROCESSING\n\n", cutOff: contracts.CutOffError, detail: "was lost"},
		{name: "breaks", body: text, broken: true, cutOff: contracts.CutOffError, detail: "connection reset"},
		{name: "provider error", body: text + failed, cutOff: contracts.CutOffError, detail: "Provider disconnected"},
		{name: "provider error first", body: failed, err: "Provider disconnected"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var r io.Reader = strings.NewReader(c.body)
			if c.broken {
				r = brokenReader{r}
			}
			sent := ""
			res, err := readStream(r, func(_, delta string) { sent += delta })
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("error %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.CutOff != c.cutOff || !strings.Contains(res.CutOffDetail, c.detail) {
				t.Fatalf("cut off %q (%q)", res.CutOff, res.CutOffDetail)
			}
			if strings.HasPrefix(c.body, text) && (res.Content != "Hello" || sent != "Hello") {
				t.Fatalf("content %q, sent %q", res.Content, sent)
			}
		})
	}
}
