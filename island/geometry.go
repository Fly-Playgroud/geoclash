package main

import "github.com/wailsapp/wails/v3/pkg/application"

// size 是岛的宽高（逻辑点）。
type size struct{ W, H int }

var (
	// collapsedSize 是普通屏幕上收起时的胶囊大小。
	collapsedSize = size{W: 240, H: 36}
	// expandedSize 是展开后的大小，也是窗口的创建尺寸（见 newIslandWindow）。
	expandedSize = size{W: 400, H: 280}
)

const (
	// notchGap 是刘海屏上收起时中间留给刘海的宽度（刘海约 185–200pt）。
	notchGap = 200
	// collapsedNotchWidth 是刘海屏上收起时的宽度：左右两侧需要越过刘海才能显示内容。
	collapsedNotchWidth = 400
)

const (
	// notchMenuBarMin 是判定刘海屏的菜单栏高度下限：刘海机型的菜单栏约 37pt，普通屏幕约 24pt。
	notchMenuBarMin = 30
	// topMargin 是非刘海屏上岛与工作区顶部的间距。
	topMargin = 8
)

// Layout 描述岛在当前屏幕上的布局，供前端调整尺寸与内容位置。
type Layout struct {
	Notch           bool `json:"notch"`           // 位于 macOS 刘海屏顶部，与刘海融为一体
	TopInset        int  `json:"topInset"`        // 内容区顶部需要避开的高度（刘海屏为菜单栏高度）
	NotchGap        int  `json:"notchGap"`        // 刘海屏上收起时中间留给刘海的宽度
	CollapsedWidth  int  `json:"collapsedWidth"`  // 收起时的宽度
	CollapsedHeight int  `json:"collapsedHeight"` // 收起时的高度
	ExpandedWidth   int  `json:"expandedWidth"`   // 展开时的宽度
	ExpandedHeight  int  `json:"expandedHeight"`  // 展开时的高度
}

// geometry 根据屏幕信息计算收起 / 展开时的窗口位置与大小。
type geometry struct {
	layout    Layout
	screen    application.Rect // 屏幕边界（全局坐标，Y 向下）
	top       int              // 窗口顶边的 Y 坐标
	collapsed size
}

// newGeometry 计算布局：macOS 上贴住屏幕顶边（窗口层级高于菜单栏）；菜单栏足够高时视为刘海屏，
// 收起高度与菜单栏一致；其他平台放在工作区顶部下方 topMargin 处。
func newGeometry(goos string, bounds, workArea application.Rect) geometry {
	g := geometry{screen: bounds, top: workArea.Y + topMargin, collapsed: collapsedSize}
	if goos == "darwin" {
		g.top = bounds.Y
		menuBar := workArea.Y - bounds.Y
		if menuBar >= notchMenuBarMin {
			g.layout = Layout{Notch: true, TopInset: menuBar, NotchGap: notchGap}
			g.collapsed = size{W: collapsedNotchWidth, H: menuBar}
		} else {
			g.top = bounds.Y + menuBar + topMargin
		}
	}
	g.layout.CollapsedWidth, g.layout.CollapsedHeight = g.collapsed.W, g.collapsed.H
	g.layout.ExpandedWidth, g.layout.ExpandedHeight = expandedSize.W, expandedSize.H
	return g
}

// frame 返回收起或展开时的窗口边界，水平居中于屏幕。
func (g geometry) frame(expanded bool) application.Rect {
	s := g.collapsed
	if expanded {
		s = expandedSize
	}
	return application.Rect{X: g.screen.X + (g.screen.Width-s.W)/2, Y: g.top, Width: s.W, Height: s.H}
}
