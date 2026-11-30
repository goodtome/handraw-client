//go:build !windows && !nogui

package desktop

import "github.com/wailsapp/wails/v3/pkg/application"

func ensureMainWindowChrome(_ *application.WebviewWindow) {}
