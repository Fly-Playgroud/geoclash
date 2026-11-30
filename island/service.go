package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// IslandService 是绑定给前端的服务（前端以 "main.IslandService.<方法>" 调用）。
// 它只转发 geoclash 本地接口并控制窗口大小，不包含业务逻辑。
type IslandService struct {
	client *geoclashClient
	app    *application.App

	mu       sync.Mutex
	window   *application.WebviewWindow
	geo      geometry
	expanded bool
	seq      int // 最近处理的 Resize 请求序号
}

// attach 在窗口创建、屏幕信息可用后设置窗口与布局，并把窗口放到收起位置。
func (s *IslandService) attach(w *application.WebviewWindow, g geometry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window, s.geo, s.expanded = w, g, false
	place(w, g.frame(false))
}

// place 移动并缩放窗口：先改大小再定位。不用 SetBounds：macOS 上它先按旧高度换算位置再改大小，
// 而改大小时保持左下角不变，窗口变矮后顶边会下移。
func place(w *application.WebviewWindow, r application.Rect) {
	w.SetSize(r.Width, r.Height)
	w.SetPosition(r.X, r.Y)
}

// State 返回 geoclash /api/island 的 JSON；geoclash 未运行时返回 ErrOffline。
func (s *IslandService) State(ctx context.Context) (json.RawMessage, error) {
	return s.client.island(ctx)
}

// Select 切换分组；member 为空表示解除 url-test / fallback 组的固定，恢复自动选择。
func (s *IslandService) Select(ctx context.Context, group, member string) error {
	return s.client.selectMember(ctx, group, member)
}

// Recheck 立即重测当前节点出口。
func (s *IslandService) Recheck(ctx context.Context) error {
	return s.client.exitCheck(ctx)
}

// Refresh 立即执行一轮完整检测。
func (s *IslandService) Refresh(ctx context.Context) error {
	return s.client.refresh(ctx)
}

// OpenStatusPage 用系统浏览器打开 geoclash 状态页。
func (s *IslandService) OpenStatusPage() error {
	return s.app.Browser.OpenURL(s.client.base + "/")
}

// Layout 返回岛在当前屏幕上的布局。
func (s *IslandService) Layout() Layout {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.geo.layout
}

// Resize 切换收起 / 展开时的窗口大小，保持顶部居中。seq 由前端递增：收起与展开的请求可能交错到达，
// 序号不大于已处理请求的视为过期并忽略；状态未变化时不操作窗口。
func (s *IslandService) Resize(expanded bool, seq int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq <= s.seq {
		return
	}
	s.seq = seq
	if s.window == nil || s.expanded == expanded {
		return
	}
	s.expanded = expanded
	place(s.window, s.geo.frame(expanded))
}

const (
	// hoverEvent 是通知前端鼠标进入 / 离开岛的事件名，数据为 bool。
	hoverEvent = "island:hover"
	// hoverPollInterval 是 macOS 上读取鼠标位置的间隔。
	hoverPollInterval = 80 * time.Millisecond
)

// watchHover 在 macOS 上检测鼠标是否位于岛内并通知前端。不激活应用的面板中 WKWebView 收不到
// 鼠标移动事件，前端的 mouseenter 不会触发，因此改为定期读取全局鼠标位置。其他平台直接返回。
func (s *IslandService) watchHover(ctx context.Context) {
	if _, ok := cursorPosition(0); !ok {
		return
	}
	ticker := time.NewTicker(hoverPollInterval)
	defer ticker.Stop()
	inside := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		ready, frame, height := s.window != nil, s.geo.frame(s.expanded), s.geo.screen.Y+s.geo.screen.Height
		s.mu.Unlock()
		if !ready {
			continue
		}
		p, _ := cursorPosition(height)
		if now := contains(frame, p); now != inside {
			inside = now
			s.app.Event.Emit(hoverEvent, now)
		}
	}
}

// contains 判断点 p 是否位于矩形 r 内。
func contains(r application.Rect, p application.Point) bool {
	return p.X >= r.X && p.X < r.X+r.Width && p.Y >= r.Y && p.Y < r.Y+r.Height
}
