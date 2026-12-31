package overseer

import (
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func TestReadSignals(t *testing.T) {
	call := func(args, out string, failed bool, ms int64) contracts.StepCall {
		return contracts.StepCall{Name: "run_shell", Arguments: args, OutputHash: out, IsError: failed, MS: ms}
	}
	for name, tc := range map[string]struct {
		calls []contracts.StepCall
		want  signals
	}{
		"new results":               {[]contracts.StepCall{call("a", "1", false, 5), call("a", "2", false, 5), call("b", "1", false, 5)}, signals{}},
		"same call, same result":    {[]contracts.StepCall{call("a", "1", false, 5), call("a", "1", false, 5), call("a", "1", false, 5)}, signals{repeats: 2, quick: 2}},
		"back and forth":            {[]contracts.StepCall{call("a", "1", false, 5), call("b", "2", false, 5), call("a", "1", false, 5), call("b", "2", false, 5)}, signals{repeats: 2, quick: 2}},
		"something new resets it":   {[]contracts.StepCall{call("a", "1", false, 5), call("a", "1", false, 5), call("c", "3", false, 5)}, signals{}},
		"a slow repeat is a wait":   {[]contracts.StepCall{call("a", "1", false, 60000), call("a", "1", false, 60000), call("a", "1", false, 60000)}, signals{repeats: 2}},
		"failures, until one works": {[]contracts.StepCall{call("a", "1", true, 5), call("b", "2", true, 5)}, signals{failures: 2}},
	} {
		if got := readSignals(tc.calls); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
