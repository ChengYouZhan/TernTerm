package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"freextern/internal/config"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	store, err := config.Open()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	app := NewApp(store)

	err = wails.Run(&options.App{
		Title:     "FreeXtern",
		Width:     1200,
		Height:    780,
		MinWidth:  640,
		MinHeight: 400,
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
