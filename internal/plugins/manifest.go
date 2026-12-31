// Package plugins discovers, runs, hot-reloads and serves plugins.
package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// APIVersion is the plugin API version this host speaks.
const APIVersion = "0"

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

type Manifest struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Version     string      `json:"version"`
	Description string      `json:"description"`
	APIVersion  string      `json:"apiVersion"`
	Backend     *Backend    `json:"backend,omitempty"`
	UI          *UI         `json:"ui,omitempty"`
	Contributes Contributes `json:"contributes"`

	// Replaces lists plugins, core or not, this one stands in for. While it runs
	// they do not, and calls addressed to them come here. If it stops or fails
	// they come back.
	Replaces []string `json:"replaces,omitempty"`
	// Overrides lists core operations this plugin takes over or wraps; see Host.Do.
	Overrides []Override `json:"overrides,omitempty"`

	// SettingsPage is the Settings page that shows this plugin's card: one of
	// core's ("models", "tools", ...) or a new one, named after the value.
	SettingsPage string `json:"settingsPage,omitempty"`
	// OffNote says what is lost when this plugin is turned off. The user is asked
	// to confirm it.
	OffNote string `json:"offNote,omitempty"`

	// Defines lists the interfaces this plugin owns: their kind, cardinality and version.
	Defines []InterfaceDef `json:"defines,omitempty"`
	// Provides lists the interfaces this plugin implements: service methods, hook
	// handlers, or event subscriptions.
	Provides []InterfaceProvide `json:"provides,omitempty"`
	// Consumes lists the interfaces this plugin calls: services it uses, hooks it runs.
	Consumes []InterfaceConsume `json:"consumes,omitempty"`
}

// Interface kinds.
const (
	KindService = "service"
	KindHook    = "hook"
	KindEvent   = "event"
)

// Service cardinalities.
const (
	CardinalityOne  = "one"  // one active provider, chosen by the role.<name> setting
	CardinalityMany = "many" // every running provider is used
)

// Override declares that the plugin handles a core operation. Its backend
// receives "override.run" for each one, lowest Priority first.
type Override struct {
	Operation string `json:"operation"`
	Priority  int    `json:"priority,omitempty"`
}

// InterfaceDef declares an interface. Label and SettingsPage are for people: what
// to call a provider of it, and which Settings page offers the choice between
// several. Version defaults to 1; Cardinality applies
// to services and defaults to "one".
type InterfaceDef struct {
	Interface   string `json:"interface"`
	Kind        string `json:"kind"`
	Cardinality string `json:"cardinality,omitempty"`
	Version     int    `json:"version,omitempty"`
	Description string `json:"description,omitempty"`

	Label        string `json:"label,omitempty"`
	SettingsPage string `json:"settingsPage,omitempty"`
}

// InterfaceProvide declares an implementation. Version 0 means "not stated" and
// is not checked against the definition. Default applies to services, Priority to
// hooks (ascending).
type InterfaceProvide struct {
	Interface   string `json:"interface"`
	Version     int    `json:"version,omitempty"`
	Default     bool   `json:"default,omitempty"`
	Priority    int    `json:"priority,omitempty"`
	Description string `json:"description,omitempty"`
	// Required is for hooks: when this handler cannot run (it fails, or its
	// enabled plugin is not running), the pipeline fails instead of skipping it.
	// Meant for checks that must not be bypassed by breaking them.
	Required bool `json:"required,omitempty"`
}

// InterfaceConsume declares a dependency. Version 0 means "not stated". An
// optional dependency is not reported when nothing provides it.
type InterfaceConsume struct {
	Interface string `json:"interface"`
	Version   int    `json:"version,omitempty"`
	Optional  bool   `json:"optional,omitempty"`
}

// Backend is an out-of-process executable speaking JSON-RPC on stdio.
// Command is relative to the plugin dir ("bin/foo"; ".exe" is added on Windows).
type Backend struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// UI is an ES module in the plugin dir exporting activate(api).
type UI struct {
	Entry string `json:"entry"`
}

type Contributes struct {
	Themes   []Theme       `json:"themes,omitempty"`
	Commands []Command     `json:"commands,omitempty"`
	Settings []Setting     `json:"settings,omitempty"`
	Roles    []RoleContrib `json:"roles,omitempty"`
	Hooks    []HookContrib `json:"hooks,omitempty"`
	Events   []string      `json:"events,omitempty"`
	// Agents are ready-made agents. One with the id of a core agent takes its place.
	Agents []contracts.Agent `json:"agents,omitempty"`
}

// RoleContrib is the legacy form of a provides entry for a service
// (e.g. "agent.runner", "llm.provider", "tools.provider").
type RoleContrib struct {
	Role        string `json:"role"`
	Default     bool   `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// HookContrib is the legacy form of a provides entry for a hook
// (e.g. "chat.beforeSend", "agent.beforeTurn", "tool.beforeCall").
type HookContrib struct {
	Hook     string `json:"hook"`
	Priority int    `json:"priority,omitempty"`
}

// Theme maps CSS custom properties (without the leading "--").
type Theme struct {
	ID    string            `json:"id"`
	Label string            `json:"label"`
	Dark  bool              `json:"dark"`
	Vars  map[string]string `json:"vars"`
}

// Command is a slash command handled by the plugin backend ("command.run").
// With Runner set it is only listed for discovery (the composer's slash menu):
// the message goes to the session's agent runner as a normal message, and the
// runner handles it (for example "/compact").
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Usage       string `json:"usage,omitempty"`
	Runner      bool   `json:"runner,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Setting is one declarative option rendered by core in the Settings dialog.
// Type: bool | string | number | enum | secret. Stored under "plugin.<id>.<key>"
// (or in the OS-backed secrets store when Type == "secret").
type Setting struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Default     any      `json:"default"`
	Options     []Option `json:"options,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Step        *float64 `json:"step,omitempty"`
}

func loadManifest(files fs.FS) (Manifest, error) {
	var m Manifest
	b, err := fs.ReadFile(files, "plugin.json")
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &m); err != nil {
		return m, fmt.Errorf("plugin.json: %w", err)
	}
	if !idRe.MatchString(m.ID) {
		return m, fmt.Errorf("invalid plugin id %q", m.ID)
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.APIVersion != APIVersion {
		return m, fmt.Errorf("unsupported apiVersion %q (host speaks %q)", m.APIVersion, APIVersion)
	}
	if m.UI != nil {
		clean := filepath.ToSlash(filepath.Clean(m.UI.Entry))
		if clean == "." || filepath.IsAbs(m.UI.Entry) || len(clean) >= 2 && clean[:2] == ".." {
			return m, fmt.Errorf("invalid ui.entry %q", m.UI.Entry)
		}
		m.UI.Entry = clean
	}
	if err := m.validateInterfaces(); err != nil {
		return m, err
	}
	return m, nil
}

var ifaceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (m *Manifest) validateInterfaces() error {
	for _, id := range m.Replaces {
		if !idRe.MatchString(id) || id == m.ID {
			return fmt.Errorf("replaces: invalid plugin id %q", id)
		}
	}
	for _, o := range m.Overrides {
		if !ifaceRe.MatchString(o.Operation) {
			return fmt.Errorf("overrides: invalid operation %q", o.Operation)
		}
	}
	for i := range m.Contributes.Agents {
		a := &m.Contributes.Agents[i]
		if !idRe.MatchString(a.ID) || a.Name == "" {
			return fmt.Errorf("agents: an agent needs a name and a lowercase id (got %q)", a.ID)
		}
		if a.Tools == nil {
			a.Tools = []string{}
		}
	}
	for i := range m.Defines {
		d := &m.Defines[i]
		if !ifaceRe.MatchString(d.Interface) {
			return fmt.Errorf("defines: invalid interface name %q", d.Interface)
		}
		switch d.Kind {
		case KindService:
			if d.Cardinality == "" {
				d.Cardinality = CardinalityOne
			}
			if d.Cardinality != CardinalityOne && d.Cardinality != CardinalityMany {
				return fmt.Errorf("defines %s: cardinality must be %q or %q", d.Interface, CardinalityOne, CardinalityMany)
			}
		case KindHook, KindEvent:
			if d.Cardinality != "" {
				return fmt.Errorf("defines %s: cardinality applies to services only", d.Interface)
			}
		default:
			return fmt.Errorf("defines %s: kind must be service, hook, or event", d.Interface)
		}
		if d.Version == 0 {
			d.Version = 1
		}
		if d.Version < 0 {
			return fmt.Errorf("defines %s: invalid version %d", d.Interface, d.Version)
		}
	}
	for _, p := range m.Provides {
		if !ifaceRe.MatchString(p.Interface) {
			return fmt.Errorf("provides: invalid interface name %q", p.Interface)
		}
		if p.Version < 0 {
			return fmt.Errorf("provides %s: invalid version %d", p.Interface, p.Version)
		}
	}
	for _, c := range m.Consumes {
		if !ifaceRe.MatchString(c.Interface) {
			return fmt.Errorf("consumes: invalid interface name %q", c.Interface)
		}
		if c.Version < 0 {
			return fmt.Errorf("consumes %s: invalid version %d", c.Interface, c.Version)
		}
	}
	return nil
}

// provided returns everything the plugin provides: the provides list, then the
// legacy contributes.roles / hooks / events entries for names it does not list.
// A "*" event subscription is not an interface and is handled by Emit.
func (m Manifest) provided() []InterfaceProvide {
	out := append([]InterfaceProvide(nil), m.Provides...)
	seen := map[string]bool{}
	for _, p := range out {
		seen[p.Interface] = true
	}
	add := func(p InterfaceProvide) {
		if p.Interface == "" || p.Interface == "*" || seen[p.Interface] {
			return
		}
		seen[p.Interface] = true
		out = append(out, p)
	}
	for _, r := range m.Contributes.Roles {
		add(InterfaceProvide{Interface: r.Role, Default: r.Default, Description: r.Description})
	}
	for _, h := range m.Contributes.Hooks {
		add(InterfaceProvide{Interface: h.Hook, Priority: h.Priority})
	}
	for _, e := range m.Contributes.Events {
		add(InterfaceProvide{Interface: e})
	}
	return out
}

func (m Manifest) provide(name string) (InterfaceProvide, bool) {
	for _, p := range m.provided() {
		if p.Interface == name {
			return p, true
		}
	}
	return InterfaceProvide{}, false
}
