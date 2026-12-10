package contracts

// ---- Run events (defined and emitted by core) ----
//
// A plugin receives them by providing the event interface (or listing the topic
// under contributes.events). The host sends the notification "event" with
// EventNotification for each run event.

type EventNotification struct {
	Topic   string   `json:"topic"`
	Payload RunEvent `json:"payload"`
}

// RunEvent is the payload of every run event.
type RunEvent struct {
	Type      string         `json:"type"` // the topic
	RunID     string         `json:"runId"`
	SessionID string         `json:"sessionId"`
	MessageID string         `json:"messageId"`
	PartID    string         `json:"partId,omitempty"`
	Part      *Part          `json:"part,omitempty"`
	Delta     string         `json:"delta,omitempty"`
	Status    string         `json:"status,omitempty"` // run.finished: done | error | cancelled
	Error     string         `json:"error,omitempty"`
	Source    string         `json:"source,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}
