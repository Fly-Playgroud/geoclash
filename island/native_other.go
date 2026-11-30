//go:build !darwin

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// keepWindowLevel 在 Windows / Linux 上不需要额外处理：置顶由 AlwaysOnTop 完成。
func keepWindowLevel(*application.WebviewWindow) {}

// cursorPosition 在 Windows / Linux 上不提供：鼠标移动事件会送达未激活的窗口，前端 mouseenter 即可检测悬停。
func cursorPosition(int) (application.Point, bool) { return application.Point{}, false }
