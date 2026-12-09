// Package appinfo holds the product name in one place.
package appinfo

const (
	Name        = "ThinAgent"
	Description = "Minimal, extensible, open-source AI agent chat app"
	Version     = "0.0.1"
	License     = "MIT"
	Repository  = "https://github.com/thinagent-project/thinagent"
)

// Info is shown in the About dialog.
type Info struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	License     string `json:"license"`
	Repository  string `json:"repository"`
}

// Service is registered with Wails so the frontend can read the app info.
type Service struct{}

func (*Service) Info() Info {
	return Info{Name, Description, Version, License, Repository}
}
