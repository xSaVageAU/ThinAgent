// Package chat holds sessions, messages and their persistence.
package chat

import "context"

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

type Message struct {
	ID   string `json:"id"`
	Role Role   `json:"role"`
	Text string `json:"text"`
	At   int64  `json:"at"` // unix milliseconds
	// Source is the plugin id that produced this message (e.g. a slash command), if any.
	Source string `json:"source,omitempty"`
}

type Session struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Messages  []Message `json:"messages"`
	CreatedAt int64     `json:"createdAt"`
	UpdatedAt int64     `json:"updatedAt"`
}

// Summary is the lightweight form used by the sidebar.
type Summary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	UpdatedAt int64  `json:"updatedAt"`
	Count     int    `json:"count"`
}

// Responder produces the assistant's reply to a session. It is the seam where
// the agent loop (and plugins) will attach later.
type Responder interface {
	Respond(ctx context.Context, s Session) (string, error)
}

// EchoResponder is the placeholder responder used until an agent exists.
type EchoResponder struct{}

func (EchoResponder) Respond(_ context.Context, s Session) (string, error) {
	return "Echo: " + s.Messages[len(s.Messages)-1].Text, nil
}

// CommandRunner executes slash commands contributed by plugins. found is false
// when nothing handles the command, in which case the text is sent normally.
type CommandRunner interface {
	RunCommand(name, args, sessionID string) (text, pluginID string, found bool, err error)
}
