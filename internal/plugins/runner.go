package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// AgentResponder runs each chat turn on the session's agent: the engine plugin
// the agent resolves to does the work. When no agent can run, it uses Fallback.
type AgentResponder struct {
	Host     *Host
	Fallback chat.StreamResponder
}

func (r AgentResponder) RespondStream(ctx context.Context, s chat.Session, proj *chat.Project, sink chat.RunSink) error {
	agent, ok, err := r.Host.agentFor(s)
	if err != nil {
		return err
	}
	if !ok {
		if r.Fallback == nil {
			return errors.New("no agent can run: turn on an agent engine in Settings > Agents")
		}
		return r.Fallback.RespondStream(ctx, s, proj, sink)
	}
	sink.SetMeta(contracts.MetaRunner, agent.RunsOn)
	sink.SetMeta(contracts.MetaAgent, agent.ID)
	sink.SetMeta(contracts.MetaAgentName, agent.Name)

	streamID := "run-" + s.ID + "-" + time.Now().Format("150405.000000")
	// chat.Session and chat.Project have the wire shape of contracts.Session / contracts.Project.
	params := map[string]any{
		"streamId": streamID,
		"session":  s,
		"project":  proj,
		"agent":    agent.Agent,
	}
	_, err = r.Host.callStream(ctx, agent.RunsOn, "agent.run", streamID, params, func(raw json.RawMessage) {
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
