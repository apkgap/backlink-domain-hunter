package main

import (
	"embed"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"backlink-domain-hunter/internal/storage"
)

//go:embed all:frontend/out
var assets embed.FS

const webView2BootstrapperURL = "https://aka.ms/webview2"

func main() {
	store, err := storage.OpenDefault()
	if err != nil {
		fatalExit("Backlink Domain Hunter could not open its database.\n\n" + err.Error())
	}
	app := NewApp(store)
	err = wails.Run(&options.App{
		Title:     "Backlink Domain Hunter",
		Width:     1440,
		Height:    900,
		MinWidth:  1024,
		MinHeight: 700,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 10, G: 10, B: 10, A: 255},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "backlink-domain-hunter-single-instance",
			OnSecondInstanceLaunch: func(secondInstanceData options.SecondInstanceData) {
				app.focusMainWindow()
			},
		},
		OnStartup:  app.OnStartup,
		OnShutdown: app.OnShutdown,
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		fatalExit(wailsFatalMessage(err))
	}
}

func wailsFatalMessage(err error) string {
	msg := "Backlink Domain Hunter could not start.\n\n" + err.Error()
	if strings.Contains(strings.ToLower(err.Error()), "webview2") {
		msg += "\n\nThe Microsoft Edge WebView2 Runtime is required. Install it from:\n" + webView2BootstrapperURL
	}
	return msg
}

func fatalExit(message string) {
	showFatalDialog("Backlink Domain Hunter", message)
	os.Exit(1)
}
