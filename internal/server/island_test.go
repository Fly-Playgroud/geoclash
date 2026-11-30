package server

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"geoclash/internal/app"
	"geoclash/internal/config"
	"geoclash/internal/store"
)

// newTestServer 用默认配置和空状态创建服务；不调用 App.Run，不会访问网络或修改 Clash。
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.New(config.Default(), st, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(a, "test", func() {}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestIslandView(t *testing.T) {
	srv := newTestServer(t)
	resp, err := http.Get(srv.URL + "/api/island")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v IslandView
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, err = %v", resp.StatusCode, err)
	}
	if v.Running || v.Exit.History == nil || v.GroupNodes == nil || !v.Exit.Enabled {
		t.Errorf("视图不正确：%+v", v)
	}
}

func TestIslandControl(t *testing.T) {
	srv := newTestServer(t)
	tests := []struct {
		name   string
		path   string
		header bool
		body   string
		want   int
	}{
		{"缺少控制头", "/api/select", false, `{"group":"a","member":"b"}`, http.StatusForbidden},
		{"请求体无效", "/api/select", true, `{`, http.StatusBadRequest},
		{"缺少分组名", "/api/select", true, `{"member":"b"}`, http.StatusBadRequest},
		{"不允许的分组", "/api/select", true, `{"group":"流媒体","member":"b"}`, http.StatusBadRequest},
		{"重测出口缺少控制头", "/api/exit-check", false, ``, http.StatusForbidden},
		{"重测出口", "/api/exit-check", true, ``, http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+tt.path, strings.NewReader(tt.body))
			if tt.header {
				req.Header.Set(ControlHeader, "1")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d，期望 %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestIslandJSONHasSingleHistory(t *testing.T) {
	b, err := json.Marshal(IslandView{Exit: ExitView{
		ExitStatus: app.ExitStatus{History: []app.ExitSample{{IP: "1.1.1.1"}}},
		History:    []ExitSampleView{{ExitSample: app.ExitSample{IP: "1.1.1.1"}, CountryName: "🇯🇵 日本"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Exit struct {
			History []map[string]any `json:"history"`
		} `json:"exit"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Exit.History) != 1 || raw.Exit.History[0]["countryName"] != "🇯🇵 日本" {
		t.Errorf("exit.history 应为附带显示名的那一份：%s", b)
	}
}

func TestExitCheckDisabled(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.ExitCheck.Interval = 0
	a, err := app.New(cfg, st, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(a, "test", func() {}).Handler())
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/exit-check", nil)
	req.Header.Set(ControlHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("出口监测关闭时应返回 409，实际 %d", resp.StatusCode)
	}
}
