// Package chat holds projects, sessions, messages, streaming runs and persistence.
package chat

import (
	"context"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
)

type MessageStatus string

const (
	StatusDone      MessageStatus = "done"
	StatusStreaming MessageStatus = "streaming"
	StatusCancelled MessageStatus = "cancelled"
	StatusError     MessageStatus = "error"
	// StatusInterrupted is a reply whose run ended because the app did.
	StatusInterrupted MessageStatus = contracts.StatusInterrupted
)

// Project is a lightweight workspace grouping sessions: a main folder, where
// commands start, and optionally more folders.
type Project struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	RootPath  string         `json:"rootPath"`          // main folder
	Folders   []string       `json:"folders,omitempty"` // other folders
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Part is one typed content block inside a message (text, reasoning, tool_call,
// tool_result, or a plugin-defined type such as "plugin:foo/card").
type Part struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

type Message struct {
	ID    string `json:"id"`
	Role  Role   `json:"role"`
	Parts []Part `json:"parts"`
	// Text mirrors concatenated text parts for convenience and legacy compatibility.
	Text string `json:"text,omitempty"`
	At   int64  `json:"at"` // unix milliseconds
	// Source is the plugin id that produced this message (e.g. a slash command), if any.
	Source string         `json:"source,omitempty"`
	Status MessageStatus  `json:"status,omitempty"`
	Error  string         `json:"error,omitempty"`
	Meta   map[string]any `json:"meta,omitempty"`
}

// PlainText returns all text parts joined together, falling back to m.Text.
func (m Message) PlainText() string {
	if len(m.Parts) == 0 {
		return m.Text
	}
	var sb strings.Builder
	for _, p := range m.Parts {
		if p.Type == "text" && p.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
	}
	if sb.Len() == 0 {
		return m.Text
	}
	return sb.String()
}

// normalizeMessage ensures Parts and Text stay in sync (including for older JSON files).
func normalizeMessage(m *Message) {
	if len(m.Parts) == 0 && m.Text != "" {
		m.Parts = []Part{{ID: m.ID + "-p0", Type: "text", Text: m.Text}}
	}
	if m.Parts == nil {
		m.Parts = []Part{}
	}
	if m.Status == "" {
		m.Status = StatusDone
	}
	m.Text = m.PlainText()
}

type Session struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId,omitempty"`
	Title     string         `json:"title"`
	Messages  []Message      `json:"messages"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Summary is the lightweight form used by the sidebar.
type Summary struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId,omitempty"`
	Title     string         `json:"title"`
	UpdatedAt int64          `json:"updatedAt"`
	Count     int            `json:"count"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// RunStart is returned immediately when an async run begins.
type RunStart struct {
	RunID     string  `json:"runId"`
	MessageID string  `json:"messageId"`
	Session   Session `json:"session"`
}

// ActiveRun describes a run currently in progress.
type ActiveRun struct {
	RunID     string `json:"runId"`
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

// RunEvent is emitted over the event bus as a run streams parts and completes.
type RunEvent struct {
	Type      string         `json:"type"` // run.started | part.added | part.delta | part.updated | run.finished
	RunID     string         `json:"runId"`
	SessionID string         `json:"sessionId"`
	MessageID string         `json:"messageId"`
	PartID    string         `json:"partId,omitempty"`
	Part      *Part          `json:"part,omitempty"`
	Delta     string         `json:"delta,omitempty"`
	Status    MessageStatus  `json:"status,omitempty"`
	Error     string         `json:"error,omitempty"`
	Source    string         `json:"source,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// RunSink receives incremental output from a StreamResponder.
type RunSink interface {
	AddPart(p Part) string
	AppendText(partID, delta string)
	UpdatePart(p Part)
	SetMeta(key string, val any)
}

// StreamResponder produces a streaming reply to a session. It is the core seam
// where the agent.runner plugin attaches.
type StreamResponder interface {
	RespondStream(ctx context.Context, s Session, proj *Project, sink RunSink) error
}

// Responder is the simpler one-shot responder seam (adapted automatically).
type Responder interface {
	Respond(ctx context.Context, s Session) (string, error)
}

// EchoResponder is the placeholder responder used until an agent plugin is active.
// It streams words gradually so streaming UI, cancellation, and concurrent runs can be tested.
type EchoResponder struct {
	Delay time.Duration
}

func (e EchoResponder) Respond(_ context.Context, s Session) (string, error) {
	if len(s.Messages) == 0 {
		return "Echo:", nil
	}
	return "Echo: " + s.Messages[len(s.Messages)-1].PlainText(), nil
}

func (e EchoResponder) RespondStream(ctx context.Context, s Session, proj *Project, sink RunSink) error {
	last := ""
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == RoleUser {
			last = s.Messages[i].PlainText()
			break
		}
	}
	reply := "Echo: " + last
	if proj != nil {
		reply += "\n\n[project: " + proj.Name + " (" + proj.RootPath + ")]"
	}
	partID := sink.AddPart(Part{Type: "text"})
	if e.Delay <= 0 {
		sink.AppendText(partID, reply)
		return nil
	}
	words := strings.SplitAfter(reply, " ")
	for i, w := range words {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(e.Delay):
			}
		}
		sink.AppendText(partID, w)
	}
	return nil
}

// CommandRunner executes slash commands contributed by plugins. found is false
// when nothing handles the command, in which case the text is sent normally.
type CommandRunner interface {
	RunCommand(name, args, sessionID string) (text, pluginID string, found bool, err error)
}
