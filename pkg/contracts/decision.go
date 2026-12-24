package contracts

// ---- decision.provider (defined by core.agent-contracts) ----
//
// Version 1. Method:
//   decisions.decide DecideRequest -> DecideResult
//
// Quick yes/no judgments about a situation, for software to branch on. The
// model returns probabilities, not text, so there is nothing to parse and no
// explanation: ask several narrow questions to learn why.

const (
	DecisionProvider        = "decision.provider" // service, one: decisions.decide
	DecisionProviderVersion = 1
)

// YesNoQuestion is one question about DecideRequest.State.
type YesNoQuestion struct {
	Instructions string `json:"instructions"`
	Yes          string `json:"yes,omitempty"` // when the answer is yes
	No           string `json:"no,omitempty"`  // when the answer is no
}

// DecideRequest is the params of decisions.decide.
type DecideRequest struct {
	Model     string                   `json:"model,omitempty"` // empty: the provider's default decision model
	State     any                      `json:"state"`           // the situation: text or a JSON object
	Questions map[string]YesNoQuestion `json:"questions"`
	// ZeroRetention only allows servers that do not keep the request.
	ZeroRetention bool   `json:"zeroRetention,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
}

// DecideResult is the result of decisions.decide. Every question has an
// answer; a provider that cannot answer one fails the call.
type DecideResult struct {
	Model   string             `json:"model"`
	Answers map[string]float64 `json:"answers"`        // question -> probability of yes, 0 to 1
	Cost    float64            `json:"cost,omitempty"` // USD
}
