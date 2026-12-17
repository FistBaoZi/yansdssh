package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/FistBaoZi/yansdssh/internal/drag"
)

//go:embed all:frontend/dist
var assets embed.FS

func (a *App) startup(ctx context.Context) {
	go drag.Cleanup()
	a.ctx = ctx
	a.emit = func(event string, args ...any) { runtime.EventsEmit(ctx, event, args...) }
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.updating && !a.quitting {
		return true
	}
	if a.quitting || (len(a.sessions) == 0 && len(a.jobs) == 0 && !a.editorOpen) {
		return false
	}
	go runtime.EventsEmit(ctx, "request-exit")
	return true
}

// Keep the exit guard active even if the server closes while a draft is open.
func (a *App) EditorOpen(open bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store.unlocked() != nil {
		return
	}
	a.editorOpen = open
}

func (a *App) Exit() {
	a.mu.Lock()
	if a.updating {
		a.mu.Unlock()
		return
	}
	a.quitting = true
	a.mu.Unlock()
	runtime.Quit(a.ctx)
}

func main() {
	finishUpdate()
	dir, err := os.UserConfigDir()
	if err == nil {
		dir = filepath.Join(dir, "YunQiaoSSH")
	}
	a := newApp(dir)
	err = wails.Run(&options.App{
		Title: "烟神殿SSH", Width: 1220, Height: 780, MinWidth: 880, MinHeight: 580,
		Frameless: true, BackgroundColour: options.NewRGB(16, 20, 26),
		AssetServer: &assetserver.Options{Assets: assets},
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true},
		Bind:        []interface{}{a}, OnStartup: a.startup, OnShutdown: a.shutdown, OnBeforeClose: a.beforeClose,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "8b1b90e9-79e4-454e-add0-6f1de006ccde",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if a.ctx != nil {
					runtime.WindowUnminimise(a.ctx)
					runtime.WindowShow(a.ctx)
				}
			},
		},
		Windows: &windows.Options{Theme: windows.Dark, DisablePinchZoom: true,
			Messages: &windows.Messages{
				InstallationRequired: "需要 WebView2 运行时。单击确定下载并安装，请稍候。",
				UpdateRequired:       "需要更新 WebView2 运行时。单击确定下载并安装，请稍候。",
				MissingRequirements:  "缺少运行环境", Webview2NotInstalled: "未安装 WebView2 运行时",
				Error: "启动错误", FailedToInstall: "无法安装 WebView2，请手动安装。",
				DownloadPage:     "单击确定打开 WebView2 下载页面，最低版本为 ",
				PressOKToInstall: "单击确定安装。", ContactAdmin: "请联系管理员安装 WebView2。",
				InvalidFixedWebview2: "WebView2 路径或版本无效。",
				WebView2ProcessCrash: "WebView2 意外退出，请重新打开烟神殿SSH。",
			},
		},
	})
	if err != nil {
		log.Fatal("无法启动烟神殿SSH：", err)
	}
}
