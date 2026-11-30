package main

import (
	"math"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// size 是岛的宽高（逻辑点）。
type size struct{ W, H int }

var (
	// collapsedSize 是普通屏幕上收起时的胶囊大小。
	collapsedSize = size{W: 240, H: 36}
	// expandedSize 是展开后的大小，也是窗口的创建尺寸（见 newIslandWindow）。
	expandedSize = size{W: 400, H: 280}
)

const (
	// notchSide 是刘海屏上收起时刘海左右两侧各自用于显示内容的宽度。
	notchSide = 100
	// topMargin 是非刘海屏上岛与工作区顶部的间距。
	topMargin = 8
)

// notchArea 描述屏幕顶部的刘海（相机区域），单位为逻辑点，X 坐标相对屏幕左边缘。
type notchArea struct {
	Left, Right float64 // 刘海的左右边缘
	Height      float64 // 刘海高度（安全区顶部）
}

// Layout 描述岛在当前屏幕上的布局，供前端调整尺寸与内容位置。
type Layout struct {
	Notch           bool `json:"notch"`           // 位于 macOS 刘海屏顶部，与刘海融为一体
	TopInset        int  `json:"topInset"`        // 内容区顶部需要避开的高度（刘海屏为刘海高度）
	NotchGap        int  `json:"notchGap"`        // 刘海屏上收起时中间留给刘海的宽度
	CollapsedWidth  int  `json:"collapsedWidth"`  // 收起时的宽度
	CollapsedHeight int  `json:"collapsedHeight"` // 收起时的高度
	ExpandedWidth   int  `json:"expandedWidth"`   // 展开时的宽度
	ExpandedHeight  int  `json:"expandedHeight"`  // 展开时的高度
}

// geometry 根据屏幕信息计算收起 / 展开时的窗口位置与大小。可比较，用于判断屏幕参数是否变化。
type geometry struct {
	layout    Layout
	screen    application.Rect // 屏幕边界（全局坐标，Y 向下）
	centerX   int              // 岛水平中心的 X 坐标（全局坐标）
	top       int              // 窗口顶边的 Y 坐标
	collapsed size
}

// newGeometry 计算布局。notch 非 nil 时（macOS 刘海屏）贴住屏幕顶边并以刘海为中心，收起高度与刘海一致，
// 刘海两侧各留 notchSide 显示内容；其他情况放在工作区顶部下方 topMargin 处、水平居中于屏幕
// （macOS 的工作区顶部即菜单栏下沿）。
func newGeometry(bounds, workArea application.Rect, notch *notchArea) geometry {
	g := geometry{
		screen: bounds, centerX: bounds.X + bounds.Width/2,
		top: workArea.Y + topMargin, collapsed: collapsedSize,
	}
	if notch != nil {
		gap := int(math.Ceil(notch.Right - notch.Left))
		gap += gap % 2 // 取偶数，使收起宽度为偶数，frame 中的整数除法不会让岛偏离刘海中心
		height := int(math.Ceil(notch.Height))
		g.top = bounds.Y
		g.centerX = bounds.X + int(math.Round((notch.Left+notch.Right)/2))
		// 窗口不能大于创建尺寸（见 newIslandWindow），刘海特别宽时压缩两侧
		g.collapsed = size{W: min(gap+2*notchSide, expandedSize.W), H: height}
		g.layout = Layout{Notch: true, TopInset: height, NotchGap: gap}
	}
	g.layout.CollapsedWidth, g.layout.CollapsedHeight = g.collapsed.W, g.collapsed.H
	g.layout.ExpandedWidth, g.layout.ExpandedHeight = expandedSize.W, expandedSize.H
	return g
}

// frame 返回收起或展开时的窗口边界，水平居中于 centerX。
func (g geometry) frame(expanded bool) application.Rect {
	s := g.collapsed
	if expanded {
		s = expandedSize
	}
	return application.Rect{X: g.centerX - s.W/2, Y: g.top, Width: s.W, Height: s.H}
}

// nsPoint 对应 Cocoa 的 NSPoint（CGFloat 在 64 位平台为 float64）。
type nsPoint struct{ X, Y float64 }

// nsRect 对应 Cocoa 的 NSRect。
type nsRect struct {
	Origin nsPoint
	W, H   float64
}

// top 返回矩形顶边的 Y 坐标（Cocoa 坐标 Y 向上）。
func (r nsRect) top() float64 { return r.Origin.Y + r.H }

// cocoaScreen 是从 NSScreen 读取的主屏幕参数（Cocoa 全局坐标：原点为主屏幕左下角，Y 向上）。
type cocoaScreen struct {
	Frame, Visible nsRect  // frame 与 visibleFrame
	Left, Right    nsRect  // auxiliaryTopLeftArea / auxiliaryTopRightArea，系统不支持时为零值
	SafeTop        float64 // safeAreaInsets.top，系统不支持时为 0
}

// geometryFromCocoa 把主屏幕的 Cocoa 参数换算为 Wails 坐标（Y 向下，原点为主屏幕左上角）并计算布局。
// 主屏幕的 frame 原点即 Cocoa 全局原点，因此边界为 (0, 0, 宽, 高)，工作区顶部为两者顶边之差。
// 安全区顶部大于 0 且刘海两侧区域都不为空、互不重叠时视为刘海屏，刘海即两侧区域之间的部分。
func geometryFromCocoa(c cocoaScreen) geometry {
	bounds := application.Rect{Width: int(c.Frame.W), Height: int(c.Frame.H)}
	work := application.Rect{
		X: int(c.Visible.Origin.X - c.Frame.Origin.X), Y: int(c.Frame.top() - c.Visible.top()),
		Width: int(c.Visible.W), Height: int(c.Visible.H),
	}
	var notch *notchArea
	left, right := c.Left.Origin.X+c.Left.W, c.Right.Origin.X
	if c.SafeTop > 0 && c.Left.W > 0 && c.Right.W > 0 && right > left {
		notch = &notchArea{Left: left - c.Frame.Origin.X, Right: right - c.Frame.Origin.X, Height: c.SafeTop}
	}
	return newGeometry(bounds, work, notch)
}
