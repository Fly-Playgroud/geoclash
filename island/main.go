// geoclash-island：geoclash 的灵动岛浮窗，常驻屏幕顶部显示当前出口、检测进度并提供快捷操作。
// 只通过 HTTP 访问 geoclash 本地服务。
package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed frontend
var frontend embed.FS

// pidFile 与 geoclash 约定的 pid 文件名，位于 geoclash 数据目录（配置文件所在目录）。
const pidFile = "island.pid"

func main() {
	configFlag := flag.String("c", "", "geoclash 配置文件，默认为程序所在目录或 ~/.geoclash 下的 config.yaml")
	flag.Parse()
	if err := run(resolveConfig(*configFlag)); err != nil {
		log.Fatal(err)
	}
}

func run(configPath string) error {
	base, err := baseURL(configPath)
	if err != nil {
		return err
	}
	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		return err
	}
	svc := &IslandService{client: newGeoclashClient(base)}
	dataDir := filepath.Dir(configPath)
	app := application.New(application.Options{
		Name:     "geoclash-island",
		Services: []application.Service{application.NewService(svc)},
		Assets:   application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory, // 不出现在 Dock 与 Cmd-Tab
		},
		Windows:        application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{UniqueID: "com.geoclash.island"},
		// Wails 退出时直接结束进程，run 中的 defer 不会执行，因此在这里清理
		OnShutdown: func() { removePID(dataDir) },
	})
	svc.app = app
	window := newIslandWindow(app)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		// 等待屏幕信息期间不能阻塞事件回调：某些平台在主线程上分发启动事件，而屏幕信息在另一个启动回调中填充
		go func() {
			screen := waitPrimaryScreen(app)
			if screen == nil {
				app.Logger.Error("无法获取主屏幕信息")
				return
			}
			svc.attach(window, newGeometry(runtime.GOOS, screen.Bounds, screen.WorkArea))
			window.Show()
			keepWindowLevel(window)
			svc.watchHover(app.Context())
		}()
	})
	setupTray(app, window, svc)

	if err := writePID(dataDir); err != nil {
		app.Logger.Warn("写入 pid 文件失败，geoclash stop 将无法停止灵动岛", "error", err)
	}
	return app.Run()
}

// newIslandWindow 创建灵动岛窗口：无边框、透明、置顶、不抢焦点。
// 按展开尺寸创建并保持隐藏，启动后再缩小为胶囊：Wails v3 在 macOS 上的透明无边框窗口放大到
// 超过创建尺寸后会丢失鼠标事件（wailsapp/wails#4937），之后的展开因此不会超过创建尺寸。
// macOS 的面板设置与 Wails NotchWindow 一致，使窗口位于菜单栏之上、所有桌面空间可见、可覆盖全屏应用。
func newIslandWindow(app *application.App) *application.WebviewWindow {
	return app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:          "island",
		Title:         "geoclash 灵动岛",
		Width:         expandedSize.W,
		Height:        expandedSize.H,
		URL:           "/",
		Hidden:        true,
		Frameless:     true,
		DisableResize: true,
		// macOS 不设置：Wails 显示窗口后会按 AlwaysOnTop 把层级改回 Floating，覆盖下面的 PopUpMenu 层级，
		// 使窗口被限制在菜单栏下方
		AlwaysOnTop:      runtime.GOOS != "darwin",
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		Mac: application.MacWindow{
			Backdrop:      application.MacBackdropTransparent,
			DisableShadow: true,
			CornerType:    application.MacWindowCornerTypeSquare,
			WindowClass:   application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{
				NonActivating: true,
				FloatingPanel: true,
			},
			WindowLevel: application.MacWindowLevelPopUpMenu,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary |
				application.MacWindowCollectionBehaviorStationary |
				application.MacWindowCollectionBehaviorIgnoresCycle,
		},
		Windows: application.WindowsWindow{HiddenOnTaskbar: true},
	})
}

// screenWait 是启动时等待屏幕信息就绪的最长时间。
const screenWait = 5 * time.Second

// waitPrimaryScreen 等待并返回主屏幕信息；超时返回 nil。
// Wails 在另一个启动事件回调中缓存屏幕信息，与 ApplicationStarted 的先后顺序不确定，
// 而 ScreenManager.GetPrimary 只读取缓存。
func waitPrimaryScreen(app *application.App) *application.Screen {
	for end := time.Now().Add(screenWait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if s := app.Screen.GetPrimary(); s != nil {
			return s
		}
	}
	return nil
}

// writePID 把当前进程的 pid 写入数据目录，供 geoclash stop / uninstall 停止灵动岛。
func writePID(dataDir string) error {
	return os.WriteFile(filepath.Join(dataDir, pidFile), []byte(strconv.Itoa(os.Getpid())), 0o644)
}

// removePID 在退出时删除 pid 文件；文件已被新实例改写时保留。
func removePID(dataDir string) {
	p := filepath.Join(dataDir, pidFile)
	b, err := os.ReadFile(p)
	if err != nil || strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		return
	}
	if err := os.Remove(p); err != nil {
		fmt.Fprintln(os.Stderr, "删除 pid 文件失败：", err)
	}
}
