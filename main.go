package main

import (
	"embed"
	"io/fs"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"ternterm/internal/clipath"
	"ternterm/internal/config"
	"ternterm/internal/mcp"
)

//go:embed all:frontend/dist
var assets embed.FS

// The plugins shipped with the app (see internal/plugin).
//
//go:embed all:plugins
var bundledPlugins embed.FS

// pluginsFS is the bundled plugin folder. TERNTERM_PLUGINS_DIR points it at
// a folder on disk instead, so plugin edits show up on reload during
// development without rebuilding the exe.
func pluginsFS() fs.FS {
	if dir := os.Getenv("TERNTERM_PLUGINS_DIR"); dir != "" {
		return os.DirFS(dir)
	}
	sub, _ := fs.Sub(bundledPlugins, "plugins")
	return sub
}

func main() {
	// Installer hooks: `ternterm --path-add <dir>` / `--path-remove <dir>`
	// (build/windows/installer/project.nsi).
	if handled, code := clipath.RunInstallerCommand(os.Args[1:]); handled {
		os.Exit(code)
	}
	// CLI mode: `ternterm exec vmware "..."`, `ternterm upload ...`, etc.
	if len(os.Args) > 1 && mcp.IsCLISubcommand(os.Args[1]) {
		mcp.AttachParentConsole()
		os.Exit(mcp.RunCLI(mcp.DefaultConfigDir(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}

	// Stdio MCP bridge mode: `ternterm --mcp-stdio` forwards stdin/stdout
	// JSON-RPC to the running Ternterm GUI's local MCP HTTP server.
	for _, arg := range os.Args[1:] {
		if arg == "--mcp-stdio" {
			if err := mcp.RunStdioBridge(mcp.DefaultConfigDir(), os.Stdin, os.Stdout); err != nil {
				log.Fatalf("mcp-stdio: %v", err)
			}
			return
		}
	}

	store, err := config.Open()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	app := NewApp(store, pluginsFS())

	var singleLock *options.SingleInstanceLock
	if os.Getenv("TERNTERM_ALLOW_MULTI") != "1" {
		singleLock = &options.SingleInstanceLock{
			UniqueId:               "io.github.chengyouzhan.ternterm",
			OnSecondInstanceLaunch: app.onSecondInstanceLaunch,
		}
	}

	err = wails.Run(&options.App{
		Title:              "Ternterm",
		Width:              1200,
		Height:             780,
		MinWidth:           640,
		MinHeight:          400,
		Frameless:          true,
		SingleInstanceLock: singleLock,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 24, G: 26, B: 31, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		// Files dropped on elements with CSS `--wails-drop-target: drop`
		// (the SFTP panel) arrive in the frontend via OnFileDrop.
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
		Bind:        []interface{}{app},
	})
	if err != nil {
		log.Fatal(err)
	}
}
