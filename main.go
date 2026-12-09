package main

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/thinagent-project/thinagent/internal/appinfo"
	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/internal/paths"
	"github.com/thinagent-project/thinagent/internal/plugins"
	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/internal/secrets"
	"github.com/thinagent-project/thinagent/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Frontend files in frontend/dist are embedded into the binary.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	dirs, err := paths.Resolve(appinfo.Name)
	if err != nil {
		log.Fatal(err)
	}
	store, err := chat.NewStore(dirs.SessionsDir())
	if err != nil {
		log.Fatal(err)
	}

	prefs, err := settings.NewService(dirs.SettingsFile())
	if err != nil {
		log.Fatal(err)
	}

	secretStore, err := secrets.NewStore(dirs.SecretsFile())
	if err != nil {
		log.Fatal(err)
	}

	procs, err := procreg.Open(dirs.ProcessesFile())
	if err != nil {
		log.Printf("process registry: %v", err)
	} else {
		if killed, err := procs.Reap(); err != nil {
			log.Printf("process registry: %v", err)
		} else if len(killed) > 0 {
			log.Printf("process registry: stopped %d orphaned process(es)", len(killed))
		}
		defer func() {
			if killed, err := procs.Close(); err != nil {
				log.Printf("process registry: %v", err)
			} else if len(killed) > 0 {
				log.Printf("process registry: stopped %d leftover process(es)", len(killed))
			}
		}()
	}

	chatSvc := chat.NewService(store, nil)
	var onSettingsApplied func()
	host := plugins.NewHost(pluginDirs(dirs), dirs.PluginDataRoot(), plugins.Deps{
		Sessions:       func() (any, error) { return chatSvc.ListSessions() },
		GetSession:     func(id string) (any, error) { return chatSvc.GetSession(id) },
		SetSessionMeta: store.SetSessionMeta,
		Projects:       func() (any, error) { return chatSvc.ListProjects() },
		CreateProject:  func(name, rootPath string) (any, error) { return chatSvc.CreateProject(name, rootPath) },
		StartRun: func(sessionID, projectID, text string) (any, error) {
			return chatSvc.StartRun(sessionID, projectID, text)
		},
		CancelRun:  chatSvc.CancelRun,
		ActiveRuns: func() any { return chatSvc.ActiveRuns() },
		Settings:   prefs.GetAll,
		SetSetting: prefs.Set,
		ApplySettings: func(data map[string]any) error {
			if err := prefs.ReplaceAll(data); err != nil {
				return err
			}
			if onSettingsApplied != nil {
				onSettingsApplied()
			}
			return nil
		},
		Secrets: secretStore,
	})
	host.SetProcessRegistry(procs)
	chatSvc.Commands = host
	chatSvc.Hooks = host
	chatSvc.Responder = pluginAgentResponder{
		host:     host,
		fallback: chat.EchoResponder{Delay: 45 * time.Millisecond},
	}

	app := application.New(application.Options{
		Name:        appinfo.Name,
		Description: appinfo.Description,
		Services: []application.Service{
			application.NewService(chatSvc),
			application.NewService(plugins.NewService(host)),
			application.NewService(prefs),
			application.NewService(&appinfo.Service{}),
		},
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(assets),
			Middleware: host.AssetMiddleware,
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            appinfo.Name,
		Frameless:        true,
		Width:            1000,
		Height:           618,
		BackgroundColour: application.NewRGB(6, 7, 15),
		URL:              "/",
	})

	chatSvc.OnEvent = func(ev chat.RunEvent) {
		app.Event.Emit("chat:event", ev)
		host.Emit(ev.Type, ev)
	}
	chatSvc.PickFolder = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Choose project folder").
			CanChooseDirectories(true).
			CanChooseFiles(false).
			AttachToWindow(win).
			PromptForSingleSelection()
	}

	onSettingsApplied = func() { app.Event.Emit("settings:changed") }
	host.OnChange = func() { app.Event.Emit("plugins:changed") }
	host.OnEvent = func(pluginID, name string, data any) {
		app.Event.Emit("plugin:event", map[string]any{"pluginId": pluginID, "name": name, "data": data})
	}
	host.Start()
	defer host.Stop()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// pluginAgentResponder delegates RespondStream to the active "agent.runner" plugin,
// falling back to EchoResponder when no agent plugin is installed/enabled.
type pluginAgentResponder struct {
	host     *plugins.Host
	fallback chat.StreamResponder
}

func (r pluginAgentResponder) RespondStream(ctx context.Context, s chat.Session, proj *chat.Project, sink chat.RunSink) error {
	if _, ok := r.host.ActiveProvider("agent.runner"); !ok {
		return r.fallback.RespondStream(ctx, s, proj, sink)
	}
	streamID := "run-" + s.ID + "-" + time.Now().Format("150405.000000")
	params := map[string]any{
		"streamId": streamID,
		"session":  s,
		"project":  proj,
	}
	_, err := r.host.CallRoleStream(ctx, "agent.runner", "agent.run", streamID, params, func(raw json.RawMessage) {
		var chunk struct {
			Type   string     `json:"type"` // part.added | part.delta | part.updated | meta
			PartID string     `json:"partId"`
			Part   *chat.Part `json:"part"`
			Delta  string     `json:"delta"`
			Key    string     `json:"key"`
			Value  any        `json:"value"`
		}
		if json.Unmarshal(raw, &chunk) != nil {
			return
		}
		switch chunk.Type {
		case "part.added":
			if chunk.Part != nil {
				sink.AddPart(*chunk.Part)
			}
		case "part.delta":
			sink.AppendText(chunk.PartID, chunk.Delta)
		case "part.updated":
			if chunk.Part != nil {
				sink.UpdatePart(*chunk.Part)
			}
		case "meta":
			if chunk.Key != "" {
				sink.SetMeta(chunk.Key, chunk.Value)
			}
		}
	})
	return err
}

// pluginDirs lists where plugins are discovered: $THINAGENT_PLUGIN_DIRS
// (deprecated $HEARTH_PLUGIN_DIRS still works), a ./plugins dev folder (cwd or
// next to the exe), then the user plugins dir.
func pluginDirs(d paths.Dirs) []string {
	var dirs []string
	env := os.Getenv("THINAGENT_PLUGIN_DIRS")
	if env == "" {
		env = os.Getenv("HEARTH_PLUGIN_DIRS")
	}
	if env != "" {
		dirs = append(dirs, filepath.SplitList(env)...)
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, "plugins"))
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(p, "plugins"), filepath.Join(p, "..", "plugins"))
	}
	return append(dirs, d.UserPluginsDir())
}
