package main

import (
	"context"
	_ "embed"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/egoist/mygo"

	"aliyun-yunxiao-desktop/internal/server"
)

//go:embed web/index.html
var embeddedHTML []byte

//go:embed web/preload.js
var desktopPreloadJS string

func main() {
	mygo.App.SetName("云效 Codeup")
	mygo.App.SetVersion("1.0.0")

	var mainWin *mygo.Window

	srv := server.New(embeddedHTML, desktopPreloadJS, server.DesktopHooks{
		OpenExternal: func(rawURL string) error {
			return mygo.Shell.OpenExternal(rawURL)
		},
		SetTitle: func(title string) {
			if mainWin != nil && title != "" {
				mainWin.SetTitle(title)
			}
		},
		PickDirectory: func(defaultDir string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:      mainWin,
				Title:       "选择本地 Codeup 仓库工作区",
				DefaultPath: defaultDir,
				Directory:   true,
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		},
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen loopback failed: %v", err)
	}
	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("http server error: %v", err)
		}
	}()

	appURL := "http://" + ln.Addr().String() + "/"

	mygo.App.WhenReady(func() {
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           "云效 Codeup",
			URL:             appURL,
			Width:           1180,
			Height:          820,
			MinWidth:        820,
			MinHeight:       600,
			BackgroundColor: "#141416",
			Page: mygo.PageOptions{
				PreloadScript: desktopPreloadJS,
				DevTools:      mygo.DevToolsAuto,
			},
		})
	})

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
