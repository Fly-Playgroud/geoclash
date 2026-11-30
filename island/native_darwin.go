//go:build darwin

package main

import (
	"github.com/ebitengine/purego/objc"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// nsPopUpMenuWindowLevel 是 NSPopUpMenuWindowLevel：高于菜单栏（24），岛可以盖住刘海区域。
const nsPopUpMenuWindowLevel = 101

var selSetLevel = objc.RegisterName("setLevel:")

// keepWindowLevel 保持窗口位于菜单栏之上。Wails 在窗口首次成为 key window 时按 AlwaysOnTop
// 把层级重设为 Floating 或 Normal，覆盖创建时指定的 MacWindowLevel，且没有公开的层级接口，
// 因此通过原生 NSWindow 重新设置：立即设置一次，并在每次成为 key window 后再设置。
func keepWindowLevel(w *application.WebviewWindow) {
	applyWindowLevel(w)
	w.OnWindowEvent(events.Mac.WindowDidBecomeKey, func(*application.WindowEvent) {
		application.InvokeAsync(func() { applyWindowLevel(w) })
	})
}

// applyWindowLevel 在主线程上把窗口层级设为 nsPopUpMenuWindowLevel。
func applyWindowLevel(w *application.WebviewWindow) {
	application.InvokeSync(func() {
		if p := w.NativeWindow(); p != nil {
			objc.ID(p).Send(selSetLevel, nsPopUpMenuWindowLevel)
		}
	})
}

// nsPoint 对应 Cocoa 的 NSPoint（CGFloat 在 64 位平台为 float64）。
type nsPoint struct{ X, Y float64 }

var selMouseLocation = objc.RegisterName("mouseLocation")

// cursorPosition 返回鼠标在 Wails 坐标系中的位置（逻辑点，Y 向下，原点为主屏幕左上角）。
// +[NSEvent mouseLocation] 的原点在主屏幕左下角，需要用主屏幕高度换算。
// NSEvent 类在调用时查找：purego 后端在应用启动后才 dlopen AppKit，包初始化时还查不到。
func cursorPosition(primaryHeight int) (application.Point, bool) {
	p := objc.Send[nsPoint](objc.ID(objc.GetClass("NSEvent")), selMouseLocation)
	return application.Point{X: int(p.X), Y: primaryHeight - int(p.Y)}, true
}
