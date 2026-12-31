package contracts

// Agent is a saved way of working: who it is, which model and tools it uses, and
// the engine (an agent.runner plugin) that runs it. Agents are data. Plugins
// contribute them in their manifest (contributes.agents) and the user creates and
// edits them in Settings > Agents; a new kind of agent needs no code.
type Agent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Engine is the agent.runner plugin that runs this agent. Empty uses the
	// selected engine, so choosing another engine moves such agents to it.
	Engine string `json:"engine,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// Provider is the llm.provider plugin to use; empty uses the selected one.
	Provider string `json:"provider,omitempty"`
	// Model is a model id of that provider; empty uses the provider's current model.
	Model string `json:"model,omitempty"`
	// Tools are the tools the agent may use: "*" for all, a tools.provider plugin
	// id for all of that plugin's tools, or a tool name.
	Tools []string `json:"tools"`
	// MaxSteps bounds the model calls of one turn; 0 uses the engine's default.
	MaxSteps int `json:"maxSteps,omitempty"`
	// Tab makes this the default agent of a tab, "chats" or "projects", until the
	// user picks another.
	Tab string `json:"tab,omitempty"`
	// Options are extra settings for the engine. Core passes them on unread.
	Options map[string]any `json:"options,omitempty"`
}

// AllowsTool reports whether the agent may use the tool name offered by the
// plugin id, or by a plugin that replaces one of replaces.
func (a *Agent) AllowsTool(pluginID string, replaces []string, name string) bool {
	if a == nil {
		return true
	}
	for _, t := range a.Tools {
		if t == "*" || t == pluginID || (name != "" && t == name) {
			return true
		}
		for _, r := range replaces {
			if t == r {
				return true
			}
		}
	}
	return false
}
