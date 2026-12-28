package main

import (
	"embed"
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
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// Frontend files in frontend/dist are embedded into the binary.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	dirs, err := paths.Resolve(appinfo.Name)
	if err != nil {
		fatal(err)
	}
	store, err := chat.NewStore(dirs.SessionsDir())
	if err != nil {
		fatal(err)
	}

	prefs, err := settings.NewService(dirs.SettingsFile())
	if err != nil {
		fatal(err)
	}

	secretStore, err := secrets.NewStore(dirs.SecretsFile())
	if err != nil {
		fatal(err)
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
	host := plugins.NewHost(pluginDirs(dirs), dirs.PluginDataRoot(), plugins.Deps{
		Sessions:       func() (any, error) { return chatSvc.ListSessions() },
		GetSession:     func(id string) (any, error) { return chatSvc.GetSession(id) },
		SetSessionMeta: store.SetSessionMeta,
		Projects:       func() (any, error) { return chatSvc.ListProjects() },
		CreateProject:  func(name, rootPath string) (any, error) { return chatSvc.CreateProject(name, rootPath) },
		StartRun: func(sessionID, projectID, text string, opts *contracts.StartRunOptions) (any, error) {
			return chatSvc.StartRun(sessionID, projectID, text, opts)
		},
		CancelRun:  chatSvc.CancelRun,
		ActiveRuns: func() any { return chatSvc.ActiveRuns() },
		Settings:   prefs.GetAll,
		SetSetting: prefs.Set,
		Secrets:    secretStore,
	})
	host.SetProcessRegistry(procs)
	chatSvc.Commands = host
	chatSvc.Hooks = host
	chatSvc.Bindings = host
	chatSvc.Responder = plugins.AgentResponder{
		Host:     host,
		Fallback: chat.EchoResponder{Delay: 45 * time.Millisecond},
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
		Windows: application.WindowsOptions{WebviewUserDataPath: dirs.WebviewDir()},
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

	host.OnChange = func() { app.Event.Emit("plugins:changed") }
	host.OnSettingChange = func(key string) { app.Event.Emit("settings:changed", key) }
	host.OnEvent = func(pluginID, name string, data any) {
		app.Event.Emit("plugin:event", map[string]any{"pluginId": pluginID, "name": name, "data": data})
	}
	host.Start()
	defer host.Stop()

	if err := app.Run(); err != nil {
		fatal(err)
	}
}

// fatal reports a startup error in a dialog, since the app has no console, and exits.
func fatal(err error) {
	text, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString(appinfo.Name + " could not start")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
	log.Fatal(err)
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
