package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestBaseURL(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{"文件不存在", filepath.Join(dir, "missing.yaml"), "http://127.0.0.1:9876", false},
		{"未配置 listen", write("empty.yaml", "interval: 6h\n"), "http://127.0.0.1:9876", false},
		{"自定义端口", write("port.yaml", "listen: 127.0.0.1:9877\n"), "http://127.0.0.1:9877", false},
		{"监听全部地址", write("any.yaml", "listen: 0.0.0.0:9000\n"), "http://127.0.0.1:9000", false},
		{"listen 无效", write("bad.yaml", "listen: nope\n"), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := baseURL(tt.path)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("baseURL() = %q, %v", got, err)
			}
		})
	}
}

func TestGeometry(t *testing.T) {
	screen := application.Rect{X: 0, Y: 0, Width: 1512, Height: 982}
	tests := []struct {
		name          string
		goos          string
		work          application.Rect
		wantNotch     bool
		wantCollapsed application.Rect
	}{
		{"macOS 刘海屏", "darwin", application.Rect{Y: 38, Width: 1512, Height: 944}, true,
			application.Rect{X: 556, Y: 0, Width: 400, Height: 38}},
		{"macOS 普通屏幕", "darwin", application.Rect{Y: 24, Width: 1512, Height: 958}, false,
			application.Rect{X: 636, Y: 32, Width: 240, Height: 36}},
		{"Windows", "windows", application.Rect{Y: 0, Width: 1512, Height: 934}, false,
			application.Rect{X: 636, Y: 8, Width: 240, Height: 36}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newGeometry(tt.goos, screen, tt.work)
			if g.layout.Notch != tt.wantNotch || g.frame(false) != tt.wantCollapsed {
				t.Errorf("layout = %+v, collapsed = %+v", g.layout, g.frame(false))
			}
			exp := g.frame(true)
			if exp.Width != expandedSize.W || exp.Y != tt.wantCollapsed.Y || exp.X != (screen.Width-expandedSize.W)/2 {
				t.Errorf("expanded = %+v", exp)
			}
			// 前端完全依赖 Layout 设置尺寸，必须与窗口实际大小一致
			l := g.layout
			if l.CollapsedWidth != g.frame(false).Width || l.CollapsedHeight != g.frame(false).Height ||
				l.ExpandedWidth != expandedSize.W || l.ExpandedHeight != expandedSize.H || l.Notch != (l.NotchGap > 0) {
				t.Errorf("layout 与窗口尺寸不一致：%+v", l)
			}
			// 收起尺寸不能超过窗口创建尺寸（展开尺寸），见 newIslandWindow
			if c := g.frame(false); c.Width > expandedSize.W || c.Height > expandedSize.H {
				t.Errorf("收起尺寸 %+v 超过创建尺寸 %+v", c, expandedSize)
			}
		})
	}
}

func TestClient(t *testing.T) {
	var gotHeader, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(controlHeader)
		switch r.URL.Path {
		case "/api/island":
			_, _ = w.Write([]byte(`{"running":true}`))
		case "/api/select":
			b := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(b)
			gotBody = string(b)
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"controller 不可用"}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()
	c := newGeoclashClient(srv.URL)
	ctx := context.Background()

	raw, err := c.island(ctx)
	if err != nil || string(raw) != `{"running":true}` || gotHeader != "" {
		t.Fatalf("island() = %s, %v, header %q", raw, err, gotHeader)
	}
	err = c.selectMember(ctx, "🌍 实测国家", "🇯🇵 日本-实测")
	if err == nil || err.Error() != "HTTP 502：controller 不可用" || gotHeader != "1" {
		t.Fatalf("selectMember() err = %v, header %q", err, gotHeader)
	}
	if gotBody != `{"group":"🌍 实测国家","member":"🇯🇵 日本-实测"}` {
		t.Errorf("请求体 = %s", gotBody)
	}
	if err := c.exitCheck(ctx); err != nil || gotHeader != "1" {
		t.Errorf("exitCheck() err = %v, header %q", err, gotHeader)
	}
}

func TestClientOffline(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	_, err := newGeoclashClient(base).island(context.Background())
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("连接失败时应返回 ErrOffline，实际 %v", err)
	}
}

func TestPIDFile(t *testing.T) {
	dir := t.TempDir()
	if err := writePID(dir); err != nil {
		t.Fatal(err)
	}
	removePID(dir)
	if _, err := os.Stat(filepath.Join(dir, pidFile)); !os.IsNotExist(err) {
		t.Error("退出时应删除自己的 pid 文件")
	}
	// 新实例已改写 pid 文件时保留
	p := filepath.Join(dir, pidFile)
	if err := os.WriteFile(p, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	removePID(dir)
	if _, err := os.Stat(p); err != nil {
		t.Error("不应删除其他实例的 pid 文件")
	}
}

func TestContains(t *testing.T) {
	r := application.Rect{X: 556, Y: 0, Width: 400, Height: 33}
	tests := []struct {
		p    application.Point
		want bool
	}{
		{application.Point{X: 556, Y: 0}, true},
		{application.Point{X: 955, Y: 32}, true},
		{application.Point{X: 956, Y: 10}, false},
		{application.Point{X: 700, Y: 33}, false},
		{application.Point{X: 555, Y: 10}, false},
	}
	for _, tt := range tests {
		if got := contains(r, tt.p); got != tt.want {
			t.Errorf("contains(%+v) = %v", tt.p, got)
		}
	}
}

func TestResizeIgnoresStaleRequest(t *testing.T) {
	svc := &IslandService{expanded: true, seq: 5}
	svc.Resize(false, 4) // 过期请求：window 为 nil 也不会走到窗口操作
	if !svc.expanded || svc.seq != 5 {
		t.Fatalf("过期请求不应生效：expanded=%v seq=%d", svc.expanded, svc.seq)
	}
	svc.Resize(false, 6)
	if svc.seq != 6 {
		t.Fatalf("新请求应更新序号：seq=%d", svc.seq)
	}
}
