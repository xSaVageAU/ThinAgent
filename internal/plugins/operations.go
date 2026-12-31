package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"

	"github.com/thinagent-project/thinagent/pkg/rpc"
)

// Operations are everything core does on request: list the chats, start a reply,
// read a setting, save a session. The frontend, core plugins, and third-party
// plugins all ask through Host.Do, so there is one list of what core can do and
// one place to change how it is done.
//
// A plugin takes over an operation by naming it in its manifest under
// "overrides". Its backend then receives
//
//	override.run {operation, params, caller}
//
// and answers {"handled": true, "result": ...} to do it its own way, or {} to
// leave it to the next in line; {"params": ...} without handled changes the
// request on its way there. To add to core's result rather than replace it, the
// plugin calls the operation itself: a plugin's own calls start after it in line,
// so they never come back to it. "onBehalfOf": caller in the params keeps the
// original caller, for operations that depend on who asks.

type operationFunc func(ctx context.Context, caller string, params json.RawMessage) (any, error)

type operation struct {
	description string
	run         operationFunc
	// fixed operations cannot be overridden. They are how a plugin is run,
	// stopped, and reached at all.
	fixed bool
}

// OperationInfo describes one core operation.
type OperationInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Fixed operations belong to the plugin host and cannot be overridden.
	Fixed bool `json:"fixed,omitempty"`
	// Overrides are the running plugins that handle it before core, in order.
	Overrides []string `json:"overrides"`
}

func (h *Host) handle(name, description string, fn operationFunc) {
	h.ops[name] = operation{description: description, run: fn}
}

func (h *Host) handleFixed(name, description string, fn operationFunc) {
	h.ops[name] = operation{description: description, run: fn, fixed: true}
}

// Operations lists every core operation and who overrides it.
func (h *Host) Operations() []OperationInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]OperationInfo, 0, len(h.ops))
	for name, op := range h.ops {
		info := OperationInfo{Name: name, Description: op.description, Fixed: op.fixed, Overrides: []string{}}
		if !op.fixed {
			for _, p := range h.overridersLocked(name) {
				info.Overrides = append(info.Overrides, p.Manifest.ID)
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// overridersLocked lists the live plugins that override an operation: ascending
// priority, then id. h.mu must be held.
func (h *Host) overridersLocked(name string) []*Plugin {
	type entry struct {
		p        *Plugin
		priority int
	}
	var list []entry
	for _, p := range h.sortedLocked() {
		if !live(p) {
			continue
		}
		for _, o := range p.Manifest.Overrides {
			if o.Operation == name {
				list = append(list, entry{p, o.Priority})
				break
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].priority < list[j].priority })
	out := make([]*Plugin, len(list))
	for i, e := range list {
		out[i] = e.p
	}
	return out
}

// overridden reports whether any plugin handles an operation before core.
func (h *Host) overridden(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.overridersLocked(name)) > 0
}

// Do carries out an operation for caller, a plugin id or "" for the app itself.
func (h *Host) Do(ctx context.Context, caller, name string, params json.RawMessage) (any, error) {
	h.mu.Lock()
	op, ok := h.ops[name]
	var chain []*Plugin
	if ok && !op.fixed {
		chain = h.overridersLocked(name)
	}
	h.mu.Unlock()
	if !ok {
		return nil, &rpc.Error{Code: -32601, Message: "unknown operation: " + name}
	}
	if at := slices.IndexFunc(chain, func(p *Plugin) bool { return p.Manifest.ID == caller }); at >= 0 {
		chain = chain[at+1:]
		var a struct {
			OnBehalfOf *string `json:"onBehalfOf"`
		}
		if json.Unmarshal(params, &a) == nil && a.OnBehalfOf != nil {
			caller = *a.OnBehalfOf
		}
	}
	for _, p := range chain {
		id := p.Manifest.ID
		raw, err := h.CallContext(ctx, id, "override.run", map[string]any{
			"operation": name, "params": params, "caller": caller,
		})
		if errors.Is(err, rpc.ErrClosed) {
			// It stopped mid-call. Core still knows how to do this.
			log.Printf("[plugin %s] stopped while handling %s", id, name)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		var res struct {
			Handled bool            `json:"handled"`
			Result  json.RawMessage `json:"result"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("%s: unreadable answer to override.run: %w", id, err)
		}
		if res.Handled {
			if len(res.Result) == 0 {
				return nil, nil
			}
			return res.Result, nil
		}
		if len(res.Params) > 0 {
			params = res.Params
		}
	}
	return op.run(ctx, caller, params)
}

// DoInto is Do for Go callers: it encodes params and decodes the result into out
// (which may be nil).
func (h *Host) DoInto(ctx context.Context, caller, name string, params, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, err := h.Do(ctx, caller, name, b)
	if err != nil || out == nil {
		return err
	}
	raw, ok := res.(json.RawMessage)
	if !ok {
		if raw, err = json.Marshal(res); err != nil {
			return err
		}
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// typed adapts a function with typed params to an operationFunc.
func typed[P any](fn func(ctx context.Context, caller string, p P) (any, error)) operationFunc {
	return func(ctx context.Context, caller string, params json.RawMessage) (any, error) {
		var p P
		if len(params) > 0 && string(params) != "null" {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
			}
		}
		return fn(ctx, caller, p)
	}
}

// done is the result of an operation that has nothing to say.
func done(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}
