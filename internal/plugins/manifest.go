// Package plugins discovers, runs, hot-reloads and serves plugins.
package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
}

// RoleContrib declares that this plugin provides a named service/role
// (e.g. "agent.runner", "llm.provider", "tools.provider").
type RoleContrib struct {
	Role        string `json:"role"`
	Default     bool   `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// HookContrib declares that this plugin participates in a named hook pipeline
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
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Usage       string `json:"usage,omitempty"`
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

func loadManifest(dir string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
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
	return m, nil
}
