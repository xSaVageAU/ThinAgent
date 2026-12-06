// Core plugin: Profiles — save, switch, update, and delete complete Hearth configurations
// (enabled/disabled plugins + plugin settings + core appearance/inspector settings; never secrets).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hearth-project/hearth/pkg/rpc"
	"github.com/hearth-project/hearth/pkg/sdk"
)

var slugRe = regexp.MustCompile(`[^a-z0-9-]+`)

type profile struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Updated     string         `json:"updated"`
	Settings    map[string]any `json:"settings"`
}

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "profiles.list":
		return map[string]any{
			"activeId": readActive(host),
			"profiles": listProfiles(host),
		}, nil

	case "profiles.save":
		var req struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		return saveProfile(ctx, host, req.ID, req.Name, req.Description)

	case "profiles.apply":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		return applyProfile(ctx, host, req.ID)

	case "profiles.delete":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		return map[string]any{"ok": true}, deleteProfile(host, req.ID)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func profilesDir(host *sdk.Host) (string, error) {
	root := host.DataDir()
	if root == "" {
		return "", errors.New("dataDir not initialized")
	}
	return filepath.Join(root, "profiles"), nil
}

func activePath(host *sdk.Host) string {
	return filepath.Join(host.DataDir(), "active.txt")
}

func readActive(host *sdk.Host) string {
	b, err := os.ReadFile(activePath(host))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeActive(host *sdk.Host, id string) {
	_ = os.WriteFile(activePath(host), []byte(id), 0o644)
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s == "" {
		s = fmt.Sprintf("profile-%d", time.Now().Unix())
	}
	return s
}

func listProfiles(host *sdk.Host) []profile {
	dir, err := profilesDir(host)
	if err != nil {
		return []profile{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []profile{}
	}
	out := make([]profile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			continue
		}
		var p profile
		if json.Unmarshal(b, &p) == nil && p.ID != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func saveProfile(ctx context.Context, host *sdk.Host, id, name, desc string) (profile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return profile{}, errors.New("profile name is required")
	}
	var current map[string]any
	if err := host.CallContext(ctx, "settings.export", nil, &current); err != nil {
		return profile{}, fmt.Errorf("export settings: %w", err)
	}
	if current == nil {
		current = map[string]any{}
	}

	dir, err := profilesDir(host)
	if err != nil {
		return profile{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return profile{}, err
	}
	slug := id
	if strings.TrimSpace(slug) == "" {
		slug = name
	}
	slug = slugify(slug)

	p := profile{
		ID:          slug,
		Name:        name,
		Description: strings.TrimSpace(desc),
		Updated:     time.Now().Format("2006-01-02 15:04"),
		Settings:    current,
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return profile{}, err
	}
	path := filepath.Join(dir, slug+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return profile{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return profile{}, err
	}
	writeActive(host, slug)
	return p, nil
}

func applyProfile(ctx context.Context, host *sdk.Host, id string) (profile, error) {
	dir, err := profilesDir(host)
	if err != nil {
		return profile{}, err
	}
	slug := slugify(id)
	b, err := os.ReadFile(filepath.Join(dir, slug+".json"))
	if err != nil {
		return profile{}, fmt.Errorf("profile %q not found", slug)
	}
	var p profile
	if err := json.Unmarshal(b, &p); err != nil {
		return profile{}, err
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	if err := host.CallContext(ctx, "settings.apply", map[string]any{"data": p.Settings}, nil); err != nil {
		return profile{}, err
	}
	writeActive(host, p.ID)
	return p, nil
}

func deleteProfile(host *sdk.Host, id string) error {
	dir, err := profilesDir(host)
	if err != nil {
		return err
	}
	slug := slugify(id)
	err = os.Remove(filepath.Join(dir, slug+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if readActive(host) == slug {
		writeActive(host, "")
	}
	return err
}
