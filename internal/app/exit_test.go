package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/plan"
	"geoclash/internal/store"
)

func TestResolveChain(t *testing.T) {
	const sel = "🌍 实测国家"
	proxies := map[string]controller.Proxy{
		"GLOBAL":             {Name: "GLOBAL", Type: "Selector", Now: "节点选择", All: []string{"DIRECT", "REJECT", "日本06", "🇺🇸 美国-实测", sel, "节点选择", "流媒体"}},
		sel:                  {Name: sel, Type: "Selector", Now: "🇺🇸 美国-实测"},
		"🇺🇸 美国-实测":           {Type: "URLTest", Now: "🇺🇸 洛杉矶 .1.2 | 美国01"},
		"🇺🇸 洛杉矶 .1.2 | 美国01": {Type: "Hysteria2"},
		"节点选择":               {Type: "Selector", Now: sel},
		"流媒体":                {Type: "Selector", Now: "DIRECT"},
		"日本06":               {Type: "Trojan"},
		"DIRECT":             {Type: "Direct"},
		"REJECT":             {Type: "Reject"},
		"环A":                 {Type: "Selector", Now: "环B"},
		"环B":                 {Type: "Selector", Now: "环A"},
		"悬空":                 {Type: "Selector", Now: "provider 节点"},
	}
	own := map[string]bool{sel: true, "🇺🇸 美国-实测": true}
	tests := []struct {
		name  string
		mode  controller.Mode
		group string
		want  Chain
	}{
		{"rule 自动起点跳过自有分组", controller.ModeRule, "", Chain{Mode: "rule", End: ChainNode,
			Path: []string{"节点选择", sel, "🇺🇸 美国-实测", "🇺🇸 洛杉矶 .1.2 | 美国01"}}},
		{"rule 指定起点止于内置策略", controller.ModeRule, "流媒体", Chain{Mode: "rule", End: ChainBuiltin, Path: []string{"流媒体", "DIRECT"}}},
		{"global 从 GLOBAL 开始", controller.ModeGlobal, "流媒体", Chain{Mode: "global", End: ChainNode,
			Path: []string{"GLOBAL", "节点选择", sel, "🇺🇸 美国-实测", "🇺🇸 洛杉矶 .1.2 | 美国01"}}},
		{"direct 不解析", controller.ModeDirect, "", Chain{Mode: "direct", End: ChainDirect}},
		{"环路", controller.ModeRule, "环A", Chain{Mode: "rule", End: ChainBroken, Path: []string{"环A", "环B", "环A"}}},
		{"不在 proxies 中的成员视为 provider 节点", controller.ModeRule, "悬空", Chain{Mode: "rule", End: ChainNode, Path: []string{"悬空", "provider 节点"}}},
		{"起点不存在", controller.ModeRule, "没有这个组", Chain{Mode: "rule", End: ChainBroken, Path: []string{"没有这个组"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveChain(proxies, tt.mode, tt.group, own)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolveChain() = %+v\n期望 %+v", got, tt.want)
			}
		})
	}
}

func TestResolveChainNoSelectorGroup(t *testing.T) {
	proxies := map[string]controller.Proxy{
		"GLOBAL": {Type: "Selector", All: []string{"DIRECT", "自动"}},
		"自动":     {Type: "URLTest", Now: "a"},
		"DIRECT": {Type: "Direct"},
	}
	got := resolveChain(proxies, controller.ModeRule, "", nil)
	if got.End != ChainBroken || len(got.Path) != 0 {
		t.Errorf("没有 select 分组时应解析失败：%+v", got)
	}
}

func TestAppendHistory(t *testing.T) {
	var h []ExitSample
	h = appendHistory(h, ExitSample{IP: "1.1.1.1"}, 3)
	h = appendHistory(h, ExitSample{Err: "超时"}, 3)
	h = appendHistory(h, ExitSample{IP: "1.1.1.1"}, 3)
	h = appendHistory(h, ExitSample{IP: "2.2.2.2"}, 3)
	var ips []string
	var changed []bool
	for _, c := range h {
		ips = append(ips, c.IP)
		changed = append(changed, c.IPChanged)
	}
	if !reflect.DeepEqual(ips, []string{"", "1.1.1.1", "2.2.2.2"}) {
		t.Errorf("应只保留最近 3 条：%v", ips)
	}
	// 失败记录不参与比较：第三条与第一条 IP 相同，不算变化
	if !reflect.DeepEqual(changed, []bool{false, false, true}) {
		t.Errorf("IPChanged = %v", changed)
	}
}

func TestFindNode(t *testing.T) {
	snap := &Snapshot{
		Plan: &plan.Plan{Names: map[string]string{"k1": "🇺🇸 洛杉矶 .1.2 | 美国01"}},
		Nodes: []store.NodeState{
			{Key: "k1", Name: "美国01"},
			{Key: "k2", Name: "日本06"},
		},
	}
	tests := []struct {
		name    string
		wantKey string
		wantOK  bool
	}{
		{"🇺🇸 洛杉矶 .1.2 | 美国01", "k1", true},
		{"日本06", "k2", true},
		{"自建节点", "", false},
	}
	for _, tt := range tests {
		n, ok := findNode(snap, tt.name)
		if ok != tt.wantOK || n.Key != tt.wantKey {
			t.Errorf("findNode(%q) = %q, %v", tt.name, n.Key, ok)
		}
	}
}

func TestExitMonitorSnapshotIsCopy(t *testing.T) {
	m := newExitMonitor(exitDeps{cfg: config.Default()})
	m.update(func(s *ExitStatus) { s.History = []ExitSample{{IP: "1.1.1.1", At: time.Now()}} })
	s := m.snapshot()
	s.History[0].IP = "改动"
	if m.last().IP != "1.1.1.1" {
		t.Error("snapshot 应返回历史记录的副本")
	}
}

func TestExitCheckDue(t *testing.T) {
	now := time.Now()
	ok := &ExitSample{Node: "a", At: now.Add(-2 * time.Minute)}
	failed := &ExitSample{Node: "a", At: now.Add(-2 * time.Minute), Err: "超时"}
	recentFail := &ExitSample{Node: "a", At: now.Add(-30 * time.Second), Err: "超时"}
	tests := []struct {
		name string
		last *ExitSample
		leaf string
		want bool
	}{
		{"从未实测", nil, "a", true},
		{"节点变化", ok, "b", true},
		{"未到间隔", ok, "a", false},
		{"失败超过重试间隔", failed, "a", true},
		{"失败未到重试间隔", recentFail, "a", false},
	}
	for _, tt := range tests {
		if got := exitCheckDue(tt.last, tt.leaf, 5*time.Minute, now); got != tt.want {
			t.Errorf("%s：exitCheckDue() = %v", tt.name, got)
		}
	}
}

func TestWalkChain(t *testing.T) {
	proxies := map[string]controller.Proxy{
		"节点选择":   {Type: "Selector", Now: "自动"},
		"自动":     {Type: "URLTest", Now: "provider 节点"},
		"直连组":    {Type: "Selector", Now: "DIRECT"},
		"空组":     {Type: "Selector", Now: ""},
		"日本06":   {Type: "Trojan"},
		"DIRECT": {Type: "Direct"},
	}
	tests := []struct {
		start    string
		wantPath []string
		wantEnd  ChainEnd
	}{
		{"节点选择", []string{"节点选择", "自动", "provider 节点"}, ChainNode},
		{"直连组", []string{"直连组", "DIRECT"}, ChainBuiltin},
		{"空组", []string{"空组"}, ChainBroken},
		{"日本06", []string{"日本06"}, ChainNode},
		{"不存在", []string{"不存在"}, ChainBroken},
		{"", nil, ChainBroken},
	}
	for _, tt := range tests {
		path, end := walkChain(proxies, tt.start)
		if !reflect.DeepEqual(path, tt.wantPath) || end != tt.wantEnd {
			t.Errorf("walkChain(%q) = %v, %s；期望 %v, %s", tt.start, path, end, tt.wantPath, tt.wantEnd)
		}
	}
}

func TestSelectMemberRejectsOtherGroups(t *testing.T) {
	cfg := config.Default()
	cfg.SelectorName = "Exit Country"
	m := newExitMonitor(exitDeps{cfg: cfg})
	m.update(func(s *ExitStatus) { s.Group = &GroupState{Name: "🇯🇵 JP"} })
	err := m.selectMember(context.Background(), "Streaming", "a")
	if !errors.Is(err, ErrGroupNotAllowed) {
		t.Fatalf("err = %v，期望 ErrGroupNotAllowed", err)
	}
	for _, want := range []string{"Streaming", "Exit Country", "🇯🇵 JP"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息应包含实际分组名 %q：%v", want, err)
		}
	}
}

func TestGroupNotAllowedMessage(t *testing.T) {
	tests := []struct{ selector, current, want string }{
		{"Exit Country", "🇯🇵 JP", "不允许切换分组「x」：只能切换「Exit Country」或「🇯🇵 JP」"},
		{"Exit Country", "", "不允许切换分组「x」：只能切换「Exit Country」"},
		{"Exit Country", "Exit Country", "不允许切换分组「x」：只能切换「Exit Country」"},
	}
	for _, tt := range tests {
		if got := groupNotAllowed("x", tt.selector, tt.current).Error(); got != tt.want {
			t.Errorf("groupNotAllowed(%q, %q) = %q，期望 %q", tt.selector, tt.current, got, tt.want)
		}
	}
}
