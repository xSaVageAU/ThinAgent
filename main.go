package main

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/hearth-project/hearth/internal/appinfo"
	"github.com/hearth-project/hearth/internal/chat"
	"github.com/hearth-project/hearth/internal/plugins"
	"github.com/hearth-project/hearth/internal/secrets"
	"github.com/hearth-project/hearth/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Frontend files in frontend/dist are embedded into the binary.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	cfg, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	store, err := chat.NewStore(filepath.Join(cfg, appinfo.Name, "sessions"))
	if err != nil {
		log.Fatal(err)
	}

	prefs, err := settings.NewService(filepath.Join(cfg, appinfo.Name, "settings.json"))
	if err != nil {
		log.Fatal(err)
	}

	secretStore, err := secrets.NewStore(filepath.Join(cfg, appinfo.Name, "secrets.json"))
	if err != nil {
		log.Fatal(err)
	}

	chatSvc := chat.NewService(store, nil)
	var onSettingsApplied func()
	host := plugins.NewHost(pluginDirs(cfg), filepath.Join(cfg, appinfo.Name, "plugin-data"), plugins.Deps{
		Sessions:       func() (any, error) { return chatSvc.ListSessions() },
		GetSession:     func(id string) (any, error) { return chatSvc.GetSession(id) },
		SetSessionMeta: store.SetSessionMeta,
		Projects:       func() (any, error) { return chatSvc.ListProjects() },
		Settings:       prefs.GetAll,
		SetSetting:     prefs.Set,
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
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: appinfo.Name,
		// Custom title bar on Windows/Linux (drawn by the frontend top bar).
		// macOS keeps its native hidden-inset title bar below.
		Frameless: runtime.GOOS != "darwin",
		Width:     1000,
		Height:    618,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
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
			Type   string         `json:"type"` // part.added | part.delta | part.updated | meta
			PartID string         `json:"partId"`
			Part   *chat.Part     `json:"part"`
			Delta  string         `json:"delta"`
			Key    string         `json:"key"`
			Value  any            `json:"value"`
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

// pluginDirs lists where plugins are discovered: $HEARTH_PLUGIN_DIRS, a
// ./plugins dev folder (cwd or next to the exe), then the user config dir.
func pluginDirs(cfg string) []string {
	var dirs []string
	if env := os.Getenv("HEARTH_PLUGIN_DIRS"); env != "" {
		dirs = append(dirs, filepath.SplitList(env)...)
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, "plugins"))
	}
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(d, "plugins"), filepath.Join(d, "..", "plugins"))
	}
	return append(dirs, filepath.Join(cfg, appinfo.Name, "plugins"))
}
