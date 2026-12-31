package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// fakeOverride is what the test backend does with override.run. The plugin's id
// says how: "take.*" answers itself, "wrap.*" adds its id to core's answer,
// "ask.*" changes the request, "exit.*" dies.
func fakeOverride(host *sdk.Host, params json.RawMessage) (any, error) {
	var req struct {
		Operation string         `json:"operation"`
		Params    map[string]any `json:"params"`
		Caller    string         `json:"caller"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	id := filepath.Base(host.PluginDir())
	switch kind, _, _ := strings.Cut(id, "."); kind {
	case "take":
		return map[string]any{"handled": true, "result": map[string]any{"by": id, "operation": req.Operation, "caller": req.Caller}}, nil
	case "wrap":
		if req.Params == nil {
			req.Params = map[string]any{}
		}
		req.Params["onBehalfOf"] = req.Caller
		var out any
		if err := host.Call(req.Operation, req.Params, &out); err != nil {
			return nil, err
		}
		return map[string]any{"handled": true, "result": map[string]any{"by": id, "inner": out}}, nil
	case "ask":
		return map[string]any{"params": map[string]any{"changedBy": id}}, nil
	case "exit":
		os.Exit(3)
	}
	return nil, errors.New("deliberate failure")
}

func overrides(op string, priority int) obj {
	return obj{"overrides": []obj{{"operation": op, "priority": priority}}}
}

// The promise to plugins: whatever core does on request, a plugin can do instead.
func TestEveryOperationCanBeOverridden(t *testing.T) {
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	names := func(h *Host) (open []string, fixed []string) {
		for _, op := range h.Operations() {
			if op.Fixed {
				fixed = append(fixed, op.Name)
			} else {
				open = append(open, op.Name)
			}
		}
		return open, fixed
	}
	app := func(root string) *Host {
		store := memStore{}
		h := NewHost([]string{root}, nil, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: memSecrets{}})
		disk, err := chat.NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		h.UseChat(chat.NewService(h.Storage(disk), nil))
		return h
	}
	open, fixed := names(app(t.TempDir()))
	if len(open) < 40 {
		t.Fatalf("only %d open operations: %v", len(open), open)
	}
	// Only running plugins and reaching them at all is the host's own business.
	// Adding to this list takes something away from plugins: think twice.
	if want := []string{"core.operations", "log", "plugins.reload", "plugins.status", "process.track", "process.untrack", "stream.event"}; !reflect.DeepEqual(fixed, want) {
		t.Fatalf("fixed operations = %v, want %v", fixed, want)
	}

	var all []obj
	for _, op := range append(open, fixed...) {
		all = append(all, obj{"operation": op})
	}
	root := t.TempDir()
	writeManifest(t, root, "take.all", true, obj{"overrides": all})
	h := app(root)
	h.Start()
	defer h.Stop()
	for _, op := range open {
		var got struct{ By, Operation, Caller string }
		if err := h.DoInto(context.Background(), "someone", op, nil, &got); err != nil || got.By != "take.all" || got.Operation != op || got.Caller != "someone" {
			t.Errorf("%s: %+v %v", op, got, err)
		}
	}
	for _, op := range []string{"plugins.status", "core.operations"} {
		if raw, err := h.Do(context.Background(), "", op, nil); err != nil || strings.Contains(mustJSON(raw), `"by"`) {
			t.Errorf("%s must stay with the host: %v %v", op, raw, err)
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestOverrideChain(t *testing.T) {
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	root := t.TempDir()
	writeManifest(t, root, "wrap.outer", true, overrides("x.op", 1))
	writeManifest(t, root, "ask.middle", true, overrides("x.op", 2))
	writeManifest(t, root, "wrap.inner", true, overrides("x.op", 3))
	writeManifest(t, root, "fail.other", true, overrides("x.fails", 0))
	writeManifest(t, root, "exit.other", true, overrides("x.exits", 0))
	h := NewHost([]string{root}, nil, t.TempDir(), Deps{})
	for _, op := range []string{"x.op", "x.fails", "x.exits"} {
		h.handle(op, "", func(_ context.Context, caller string, params json.RawMessage) (any, error) {
			return map[string]any{"by": "core", "caller": caller, "params": params}, nil
		})
	}
	h.Start()
	defer h.Stop()
	do := func(caller, op string) (string, error) {
		raw, err := h.Do(context.Background(), caller, op, json.RawMessage(`{"n":1}`))
		return mustJSON(raw), err
	}

	// In priority order, each calling on: outer, middle (changes the request), inner, core.
	// Core still sees who asked first.
	got, err := do("asker", "x.op")
	if err != nil || !strings.HasPrefix(got, `{"by":"wrap.outer","inner":{"by":"wrap.inner","inner":{"by":"core","caller":"asker"`) || !strings.Contains(got, `"changedBy":"ask.middle"`) {
		t.Fatalf("chain = %s, %v", got, err)
	}
	// A plugin's own call starts after it, so it never comes back to it.
	if got, err = do("wrap.inner", "x.op"); err != nil || !strings.HasPrefix(got, `{"by":"core"`) {
		t.Fatalf("own call = %s, %v", got, err)
	}
	// An override that fails is an error, naming the plugin.
	if _, err = do("", "x.fails"); err == nil || !strings.Contains(err.Error(), "fail.other") {
		t.Fatalf("failing override: %v", err)
	}
	// One that dies leaves the operation to core.
	if got, err = do("", "x.exits"); err != nil || !strings.HasPrefix(got, `{"by":"core"`) {
		t.Fatalf("dying override = %s, %v", got, err)
	}
	// Turning a plugin off takes it out of line.
	h.mu.Lock()
	h.plugins["wrap.outer"].State = StateDisabled
	h.mu.Unlock()
	if got, _ = do("asker", "x.op"); !strings.HasPrefix(got, `{"by":"wrap.inner"`) {
		t.Fatalf("without outer = %s", got)
	}
}

// Chats go wherever a plugin says, with nothing else noticing.
func TestStorageOverride(t *testing.T) {
	disk, err := chat.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := NewHost(nil, []sdk.Core{memoryStorage()}, t.TempDir(), Deps{})
	svc := chat.NewService(h.Storage(disk), chat.EchoResponder{})
	h.UseChat(svc)
	h.Start()
	defer h.Stop()
	start, err := svc.StartRun("", "", "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	for len(svc.ActiveRuns()) > 0 {
		time.Sleep(5 * time.Millisecond)
	}
	sess, err := svc.GetSession(start.Session.ID)
	if err != nil || len(sess.Messages) != 2 || sess.Messages[1].Text != "Echo: hello" {
		t.Fatalf("session = %+v, %v", sess, err)
	}
	if list, _ := svc.ListSessions(); len(list) != 1 || list[0].Title != "hello" {
		t.Fatalf("list = %+v", list)
	}
	if onDisk, _ := disk.List(); len(onDisk) != 0 {
		t.Fatalf("also on disk: %+v", onDisk)
	}
}

func memoryStorage() sdk.Core {
	kept := map[string]map[string]any{}
	lock := make(chan struct{}, 1)
	return sdk.Core{
		Files: fstest.MapFS{"plugin.json": {Data: []byte(`{"id":"mem.storage","apiVersion":"0","overrides":[
			{"operation":"storage.session.get"},{"operation":"storage.session.save"},{"operation":"storage.sessions.list"}]}`)}},
		Backend: &sdk.Plugin{Handle: func(_ context.Context, _ *sdk.Host, method string, raw json.RawMessage) (any, error) {
			lock <- struct{}{}
			defer func() { <-lock }()
			var req struct {
				Operation string         `json:"operation"`
				Params    map[string]any `json:"params"`
			}
			_ = json.Unmarshal(raw, &req)
			id, _ := req.Params["id"].(string)
			answer := func(v any) (any, error) { return map[string]any{"handled": true, "result": v}, nil }
			switch req.Operation {
			case "storage.session.save":
				kept[id] = req.Params
				return answer(nil)
			case "storage.session.get":
				if kept[id] == nil {
					return nil, errors.New("not found")
				}
				return answer(kept[id])
			}
			list := []any{}
			for _, s := range kept {
				list = append(list, map[string]any{"id": s["id"], "title": s["title"]})
			}
			return answer(list)
		}},
	}
}

// A plugin can stand in for a core plugin; when it stops, the original is back.
func TestReplacingACorePlugin(t *testing.T) {
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	original := sdk.Core{
		Files: fstest.MapFS{"plugin.json": {Data: []byte(`{"id":"core.thing","apiVersion":"0","provides":[
			{"interface":"tools.provider","version":1},{"interface":"tool.beforeCall","version":1,"required":true}]}`)}},
		Backend: &sdk.Plugin{Handle: func(_ context.Context, _ *sdk.Host, method string, _ json.RawMessage) (any, error) {
			if method == "test.whoami" {
				return map[string]any{"plugin": "core.thing"}, nil
			}
			return map[string]any{}, nil
		}},
	}
	root := t.TempDir()
	writeManifest(t, root, "my.thing", true, obj{"replaces": []string{"core.thing"}, "provides": []obj{{"interface": "tools.provider", "version": 1}}})
	store := memStore{}
	h := NewHost([]string{root}, []sdk.Core{original}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()

	who := func() string {
		t.Helper()
		raw, err := h.Call("core.thing", "test.whoami", nil)
		if err != nil {
			t.Fatal(err)
		}
		return whoami(t, raw)
	}
	s := states(h)
	if s["core.thing"].State != StateReplaced || s["core.thing"].ReplacedBy != "my.thing" || who() != "my.thing" {
		t.Fatalf("states = %+v", s)
	}
	if got := h.ProvidersFor("tools.provider"); len(got) != 1 || got[0].PluginID != "my.thing" || !reflect.DeepEqual(got[0].Replaces, []string{"core.thing"}) {
		t.Fatalf("providers = %+v", got)
	}
	// An agent that names the original's tools gets the replacement's.
	if a := (&contracts.Agent{Tools: []string{"core.thing"}}); !a.AllowsTool("my.thing", []string{"core.thing"}, "x") {
		t.Fatal("the replacement's tools should count as the original's")
	}
	// The original's required check went with it.
	if _, _, _, err := h.RunHook(context.Background(), "tool.beforeCall", nil); err != nil {
		t.Fatalf("hook of a replaced plugin: %v", err)
	}
	rev := s["my.thing"].Rev
	h.scan() // a poll tick changes nothing
	if states(h)["my.thing"].Rev != rev {
		t.Fatal("restarted for no reason")
	}

	if err := h.SetEnabled("my.thing", false); err != nil {
		t.Fatal(err)
	}
	if states(h)["core.thing"].State != StateRunning || who() != "core.thing" {
		t.Fatalf("original not back: %+v", states(h))
	}
	if err := h.SetEnabled("my.thing", true); err != nil {
		t.Fatal(err)
	}
	if who() != "my.thing" {
		t.Fatal("not replaced again")
	}
	// Crashing brings the original back too, without waiting for a scan.
	h.mu.Lock()
	kill := h.plugins["my.thing"].proc.kill
	h.mu.Unlock()
	kill()
	for i := 0; states(h)["core.thing"].State != StateRunning; i++ {
		if i > 200 {
			t.Fatalf("original not back after a crash: %+v", states(h))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIDsAreNotTakenOverSilently(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "core.git", false, nil)
	h := NewHost([]string{root}, coreExceptA2A(), t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()
	s := states(h)
	if !s["core.git"].Core || s["core.git"].State != StateRunning {
		t.Fatalf("core.git = %+v", s["core.git"])
	}
	if bad := s["invalid:core.git"]; bad.State != StateFailed || !strings.Contains(bad.Error, "replaces") {
		t.Fatalf("copy = %+v", bad)
	}
}

func TestSafeModeAndRemove(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "my.git", false, obj{"replaces": []string{"core.git"}})
	store := memStore{}
	dataRoot := filepath.Join(t.TempDir(), "plugin-data")
	deps := Deps{Settings: store.all, SetSetting: store.set}
	h := NewHost([]string{root}, coreExceptA2A(), dataRoot, deps)
	h.SafeMode = true
	h.Start()
	if s := states(h); s["my.git"].State != StateDisabled || s["core.git"].State != StateRunning {
		t.Fatalf("safe mode: %+v", s)
	}
	// The switch still shows the user's choice, so the culprit can be turned off here.
	if !states(h)["my.git"].Enabled {
		t.Fatal("safe mode shows the plugin as turned off by the user")
	}
	if err := h.SetEnabled("my.git", false); err != nil || states(h)["my.git"].Enabled {
		t.Fatalf("could not turn it off in safe mode: %v", err)
	}
	if err := h.SetEnabled("my.git", true); err != nil {
		t.Fatal(err)
	}
	h.Stop()

	h = NewHost([]string{root}, coreExceptA2A(), dataRoot, deps)
	h.Start()
	defer h.Stop()
	if s := states(h); s["core.git"].State != StateReplaced {
		t.Fatalf("core.git = %+v", s["core.git"])
	}
	if _, err := h.Remove("core.git"); err == nil {
		t.Fatal("removed a core plugin")
	}
	to, err := h.Remove("my.git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, "plugin.json")); err != nil {
		t.Fatal("the folder should be kept:", err)
	}
	if s := states(h); s["core.git"].State != StateRunning || s["my.git"].Manifest.ID != "" {
		t.Fatalf("after remove: %+v", s)
	}
}

// Starting or stopping a slow plugin must not hold up replies that are streaming.
func TestSlowPluginDoesNotBlockStreams(t *testing.T) {
	slow := make(chan struct{})
	p := sdk.Core{
		Files:   fstest.MapFS{"plugin.json": {Data: []byte(`{"id":"slow","apiVersion":"0"}`)}},
		Backend: &sdk.Plugin{Handle: func(context.Context, *sdk.Host, string, json.RawMessage) (any, error) { return nil, nil }, Shutdown: func() { <-slow }},
	}
	h := NewHost(nil, []sdk.Core{p}, t.TempDir(), Deps{})
	h.Start()
	go h.Reload("slow")
	time.Sleep(50 * time.Millisecond) // now waiting for it to shut down
	got := make(chan struct{})
	h.RegisterStream("s", func(json.RawMessage) { close(got) })
	go h.Do(context.Background(), "", "stream.event", json.RawMessage(`{"streamId":"s","payload":1}`))
	select {
	case <-got:
	case <-time.After(300 * time.Millisecond):
		t.Error("a stream waited for another plugin to stop")
	}
	close(slow)
	h.Stop()
}

// Core plugins share the app's process: a panic in one is an error, not a crash.
func TestCorePluginPanicIsContained(t *testing.T) {
	p := sdk.Core{
		Files:   fstest.MapFS{"plugin.json": {Data: []byte(`{"id":"bad","apiVersion":"0"}`)}},
		Backend: &sdk.Plugin{Handle: func(context.Context, *sdk.Host, string, json.RawMessage) (any, error) { panic("boom") }},
	}
	h := NewHost(nil, []sdk.Core{p}, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()
	if _, err := h.Call("bad", "x", nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if states(h)["bad"].State != StateRunning {
		t.Fatal("the plugin should still run")
	}
}
