//go:build !darwin

package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// screenPollInterval 是检查屏幕参数变化的间隔。
const screenPollInterval = 2 * time.Second

// screenGeometry 按 Wails 缓存的主屏幕信息计算布局；缓存尚未就绪时返回 false。
// Windows / Linux 的屏幕没有刘海。
func screenGeometry(app *application.App) (geometry, bool) {
	s := app.Screen.GetPrimary()
	if s == nil {
		return geometry{}, false
	}
	return newGeometry(s.Bounds, s.WorkArea, nil), true
}

// onScreenChange 定期调用 f，阻塞直到 ctx 结束。Wails 在 Windows / Linux 收到显示设置变化时刷新屏幕缓存，
// 但不对外发出事件，因此轮询；screenGeometry 只读缓存，开销很小。
func onScreenChange(ctx context.Context, _ *application.App, f func()) {
	ticker := time.NewTicker(screenPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f()
		}
	}
}
