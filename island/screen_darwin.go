//go:build darwin

package main

import (
	"context"

	"github.com/ebitengine/purego/objc"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// nsEdgeInsets 对应 Cocoa 的 NSEdgeInsets。
type nsEdgeInsets struct{ Top, Left, Bottom, Right float64 }

var (
	selScreens        = objc.RegisterName("screens")
	selFirstObject    = objc.RegisterName("firstObject")
	selFrame          = objc.RegisterName("frame")
	selVisibleFrame   = objc.RegisterName("visibleFrame")
	selRespondsTo     = objc.RegisterName("respondsToSelector:")
	selSafeAreaInsets = objc.RegisterName("safeAreaInsets")
	selAuxTopLeft     = objc.RegisterName("auxiliaryTopLeftArea")
	selAuxTopRight    = objc.RegisterName("auxiliaryTopRightArea")
)

// screenGeometry 按主屏幕当前的参数计算布局；没有屏幕时返回 false。
// 屏幕边界、工作区与刘海在同一次主线程调用中直接从 NSScreen 读取，不使用 Wails 的屏幕缓存：
// 屏幕变化时缓存的刷新与本程序的事件回调先后不确定，混用两个来源可能得到不一致的布局。
func screenGeometry(*application.App) (geometry, bool) {
	var c cocoaScreen
	ok := false
	application.InvokeSync(func() { c, ok = readPrimaryScreen() })
	if !ok {
		return geometry{}, false
	}
	return geometryFromCocoa(c), true
}

// readPrimaryScreen 读取主屏幕（[NSScreen screens] 的第一项，与 Wails 的主屏幕一致）的参数，须在主线程调用。
// safeAreaInsets 与刘海两侧区域为 macOS 12+ 接口，逐个检查 respondsToSelector:，不支持时保持零值。
func readPrimaryScreen() (cocoaScreen, bool) {
	screen := objc.ID(objc.GetClass("NSScreen")).Send(selScreens).Send(selFirstObject)
	if screen == 0 {
		return cocoaScreen{}, false
	}
	c := cocoaScreen{Frame: objc.Send[nsRect](screen, selFrame), Visible: objc.Send[nsRect](screen, selVisibleFrame)}
	for _, sel := range []objc.SEL{selSafeAreaInsets, selAuxTopLeft, selAuxTopRight} {
		if !objc.Send[bool](screen, selRespondsTo, sel) {
			return c, true
		}
	}
	c.SafeTop = objc.Send[nsEdgeInsets](screen, selSafeAreaInsets).Top
	c.Left, c.Right = objc.Send[nsRect](screen, selAuxTopLeft), objc.Send[nsRect](screen, selAuxTopRight)
	return c, true
}

// onScreenChange 在屏幕参数变化（插拔显示器、修改分辨率、更换主屏幕等）时调用 f，阻塞直到 ctx 结束。
func onScreenChange(ctx context.Context, app *application.App, f func()) {
	cancel := app.Event.OnApplicationEvent(events.Mac.ApplicationDidChangeScreenParameters,
		func(*application.ApplicationEvent) { f() })
	<-ctx.Done()
	cancel()
}
