package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// AgentResponder runs each chat turn on an agent.runner plugin: the session's
// agent.runner binding when it has one, else the selected provider. With no
// runner running and no binding, it uses Fallback.
type AgentResponder struct {
	Host     *Host
	Fallback chat.StreamResponder
}

// runnerFor picks the runner for a session. ok is false when the session is
// unbound and no runner is running.
func (r AgentResponder) runnerFor(s chat.Session) (id string, ok bool, err error) {
	if bound := chat.SessionBindings(s)[contracts.AgentRunner]; bound != "" {
		if err := r.Host.CheckBinding(contracts.AgentRunner, bound); err != nil {
			return "", false, fmt.Errorf("this session's agent runner is unavailable: %w", err)
		}
		return bound, true, nil
	}
	id, err = r.Host.resolveOne(contracts.AgentRunner)
	if err != nil {
		return "", false, nil
	}
	return id, true, nil
}

func (r AgentResponder) RespondStream(ctx context.Context, s chat.Session, proj *chat.Project, sink chat.RunSink) error {
	runner, ok, err := r.runnerFor(s)
	if err != nil {
		return err
	}
	if !ok {
		if r.Fallback == nil {
			return errors.New("no agent runner is running")
		}
		return r.Fallback.RespondStream(ctx, s, proj, sink)
	}
	sink.SetMeta(contracts.MetaRunner, runner)

	streamID := "run-" + s.ID + "-" + time.Now().Format("150405.000000")
	// chat.Session and chat.Project have the wire shape of contracts.Session / contracts.Project.
	params := map[string]any{
		"streamId": streamID,
		"session":  s,
		"project":  proj,
	}
	_, err = r.Host.callStream(ctx, runner, "agent.run", streamID, params, func(raw json.RawMessage) {
		var chunk contracts.RunChunk
		if json.Unmarshal(raw, &chunk) != nil {
			return
		}
		switch chunk.Type {
		case contracts.ChunkPartAdded:
			if chunk.Part != nil {
				sink.AddPart(chat.Part(*chunk.Part))
			}
		case contracts.ChunkPartDelta:
			sink.AppendText(chunk.PartID, chunk.Delta)
		case contracts.ChunkPartUpdated:
			if chunk.Part != nil {
				sink.UpdatePart(chat.Part(*chunk.Part))
			}
		case contracts.ChunkMeta:
			if chunk.Key != "" {
				sink.SetMeta(chunk.Key, chunk.Value)
			}
		}
	})
	return err
}
