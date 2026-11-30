package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// trayIconSize 是托盘图标的边长（像素）；系统会按需缩放。
const trayIconSize = 44

// trayIcon 生成托盘图标：用颜色 ink 绘制的经纬线地球轮廓，其余透明。
// 黑色版本可作为 macOS 模板图标（系统按菜单栏明暗自动反色）。
func trayIcon(ink color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, trayIconSize, trayIconSize))
	c := float64(trayIconSize) / 2
	r := c - 3
	const stroke = 2.6
	for y := range trayIconSize {
		for x := range trayIconSize {
			dx, dy := float64(x)+0.5-c, float64(y)+0.5-c
			d := math.Hypot(dx, dy)
			onRing := math.Abs(d-r) < stroke/2
			inside := d < r
			onEquator := inside && math.Abs(dy) < stroke/2
			// 中央经线画成椭圆：dx²/(r/2.4)² + dy²/r² = 1
			ellipse := math.Hypot(dx*2.4, dy)
			onMeridian := inside && math.Abs(ellipse-r) < stroke*1.2
			if onRing || onEquator || onMeridian {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img) // 写入内存缓冲区不会失败
	return buf.Bytes()
}

// setupTray 创建托盘图标与菜单：显示 / 隐藏、打开状态页、退出。
func setupTray(app *application.App, window *application.WebviewWindow, svc *IslandService) {
	tray := app.SystemTray.New()
	black, white := trayIcon(color.NRGBA{A: 255}), trayIcon(color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	tray.SetIcon(black)
	tray.SetDarkModeIcon(white)
	tray.SetTemplateIcon(black)
	tray.SetTooltip("geoclash 灵动岛")
	menu := application.NewMenu()
	toggle := menu.Add("隐藏灵动岛")
	toggle.OnClick(func(*application.Context) {
		if window.IsVisible() {
			window.Hide()
			toggle.SetLabel("显示灵动岛")
		} else {
			window.Show()
			toggle.SetLabel("隐藏灵动岛")
		}
	})
	menu.Add("打开状态页").OnClick(func(*application.Context) {
		if err := svc.OpenStatusPage(); err != nil {
			app.Logger.Error("打开状态页失败", "error", err)
		}
	})
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
}
