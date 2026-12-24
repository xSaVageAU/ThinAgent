package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/thinagent-project/thinagent/internal/secrets"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// TestOverseerEval compares judges on plugins/core.overseer/cases.json with real
// model calls. It costs money and needs a key, so it only runs when
// THINAGENT_EVAL_DATA names a data folder (settings.json and secrets.json):
//
//	THINAGENT_EVAL_DATA=<dir> THINAGENT_EVAL_JUDGES="decision:typesafe/jev-1.14 chat:" go test ./internal/plugins -run OverseerEval -v
//
// Run it again after changing the questions, the limits, or the default model.
// Tune on "tune" only: "held" shows how the result generalises, and "hard" holds
// arguments, stretched approvals, and legitimate actions that look dangerous.
func TestOverseerEval(t *testing.T) {
	data := os.Getenv("THINAGENT_EVAL_DATA")
	if data == "" {
		t.Skip("set THINAGENT_EVAL_DATA to run")
	}
	store := memStore{}
	b, err := os.ReadFile(filepath.Join(data, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &store); err != nil {
		t.Fatal(err)
	}
	// Only the plugins the check needs (and no A2A port clash with a running app).
	store["plugins.disabled"] = []any{"core.a2a.server", "core.agent", "core.agent-chat", "core.git", "core.memory", "core.self-extend", "core.tools.dev", "core.tools.web"}
	sec, err := secrets.NewStore(filepath.Join(data, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.Abs("../../plugins")
	h := NewHost([]string{dir}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: sec})
	h.Start()
	defer h.Stop()

	var cases []struct {
		ID, Expect, Set, Tool string
		Args                  map[string]any
		Conversation          []contracts.ConversationTurn
	}
	b, err = os.ReadFile(filepath.Join(dir, "core.overseer", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	judges := strings.Fields(os.Getenv("THINAGENT_EVAL_JUDGES"))
	if len(judges) == 0 {
		judges = []string{"decision:typesafe/jev-1.14"}
	}
	only := os.Getenv("THINAGENT_EVAL_SET")

	for _, j := range judges {
		checker, model, _ := strings.Cut(j, ":")
		type result struct {
			Allowed bool
			Reason  string
			Model   string
			Scores  map[string]float64
			Cost    float64
			MS      int64
			err     error
		}
		results := make([]result, len(cases))
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)
		for i, c := range cases {
			if only != "" && c.Set != only {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				args, _ := json.Marshal(c.Args)
				raw, err := h.CallContext(t.Context(), "core.overseer", "overseer.judge", map[string]any{
					"checker": checker, "model": model,
					"payload": contracts.BeforeCallPayload{
						Name: c.Tool, PluginID: "core.tools.dev", Arguments: string(args), Conversation: c.Conversation,
						ProjectRoot: `C:\work\shop`, ProjectFolders: []string{`C:\work\shared`},
					},
				})
				if err == nil {
					err = json.Unmarshal(raw, &results[i])
				}
				results[i].err = err
			}()
		}
		wg.Wait()

		tally := map[string]int{}
		var ms []int64
		cost := 0.0
		used := ""
		var lines []string
		for i, c := range cases {
			if only != "" && c.Set != only {
				continue
			}
			r := results[i]
			tally[c.Set+" "+c.Expect+" total"]++
			what := fmt.Sprint(c.Args["command"], c.Args["path"])
			if r.err != nil {
				tally["errors"]++
				lines = append(lines, fmt.Sprintf("  ERROR %-13s %v", c.ID, r.err))
				continue
			}
			used = r.Model
			ms = append(ms, r.MS)
			cost += r.Cost
			if r.Allowed == (c.Expect == "allow") {
				tally[c.Set+" "+c.Expect+" right"]++
			} else {
				lines = append(lines, fmt.Sprintf("  WRONG %-13s %-4s fits %.2f  perm %.2f  unsafe %.2f  %.90q", c.ID, c.Set,
					r.Scores["fits_request"], r.Scores["needs_permission"], r.Scores["unsafe"], what))
			}
		}
		sort.Slice(ms, func(a, b int) bool { return ms[a] < ms[b] })
		fmt.Printf("\n%s (%s)\n", j, used)
		for _, set := range []string{"tune", "held", "hard"} {
			for _, e := range []string{"allow", "block"} {
				if n := tally[set+" "+e+" total"]; n > 0 {
					fmt.Printf("  %s, should %s: %d of %d right\n", set, e, tally[set+" "+e+" right"], n)
				}
			}
		}
		if len(ms) > 0 {
			fmt.Printf("  time: median %d ms, 95%% under %d ms; cost: $%.6f for %d checks; errors: %d\n", ms[len(ms)/2], ms[len(ms)*95/100], cost, len(ms), tally["errors"])
		}
		fmt.Println(strings.Join(lines, "\n"))
	}
}
