package app

import (
	"reflect"
	"testing"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/plan"
)

func testGroup(name string, typ config.GroupType, members ...string) plan.Group {
	g := plan.Group{Country: config.Country{Name: name, Type: typ}}
	for _, m := range members {
		g.Members = append(g.Members, plan.Member{DisplayName: m})
	}
	return g
}

func TestPlanSelectionFixes(t *testing.T) {
	const (
		tw = "🇹🇼 台湾-实测"
		jp = "🇯🇵 日本-实测"
		us = "🇺🇸 美国-实测"
		sg = "🇸🇬 新加坡-实测"
		hk = "🇭🇰 香港-实测"
	)
	prev := &plan.Plan{Names: map[string]string{
		"tw2": "🇹🇼 台北 .58.226 | 台湾02",
		"tw3": "🇹🇼 台北 .84.7 | 台湾03",
		"jp2": "🇯🇵 大阪 .78.43 | 日本02",
		"us1": "🇺🇸 洛杉矶 .1.1 | 美国01",
		"sg1": "🇸🇬 新加坡 .2.2 | 新加坡01",
	}}
	next := &plan.Plan{
		Names: map[string]string{
			"tw2": "🇹🇼 台北 .9.9 | 台湾02",
			"tw3": "🇹🇼 台北 .84.7 | 台湾03",
			"jp2": "🇺🇸 亚特兰大 .226.224 | 日本02",
			"us1": "🇺🇸 洛杉矶 .1.1 | 美国01",
			"sg1": "🇸🇬 新加坡 .3.3 | 新加坡01",
		},
		Groups: []plan.Group{
			testGroup(tw, config.TypeSelect, "🇹🇼 台北 .9.9 | 台湾02", "🇹🇼 台北 .84.7 | 台湾03"),
			testGroup(jp, config.TypeURLTest, "🇯🇵 大阪 .95.127 | 日本04"),
			testGroup(us, config.TypeURLTest, "🇺🇸 洛杉矶 .1.1 | 美国01", "🇺🇸 亚特兰大 .226.224 | 日本02"),
			testGroup(sg, config.TypeURLTest, "🇸🇬 新加坡 .3.3 | 新加坡01"),
			testGroup(hk, config.TypeSelect, "🇭🇰 香港 .5.5 | 香港01"),
		},
	}
	before := map[string]controller.Proxy{
		// select 组：选中的节点改名 → 迁移到新名字
		tw: {Type: controller.TypeSelector, Now: "🇹🇼 台北 .58.226 | 台湾02"},
		// url-test 组：固定的节点换到了别的国家 → 清除过期固定
		jp: {Type: controller.TypeURLTest, Now: "🇯🇵 大阪 .95.127 | 日本04", Fixed: "🇯🇵 大阪 .78.43 | 日本02"},
		// url-test 组：固定的节点没有改名 → 不处理
		us: {Type: controller.TypeURLTest, Now: "🇺🇸 洛杉矶 .1.1 | 美国01", Fixed: "🇺🇸 洛杉矶 .1.1 | 美国01"},
		// 类型从 select 改成 url-test → 不迁移
		sg: {Type: controller.TypeSelector, Now: "🇸🇬 新加坡 .2.2 | 新加坡01"},
		// select 组：选中的成员找不到对应节点 → 保持内核默认行为
		hk: {Type: controller.TypeSelector, Now: "🇭🇰 香港 .4.4 | 已删除"},
	}
	want := []selectionFix{
		{Group: tw, From: "🇹🇼 台北 .58.226 | 台湾02", To: "🇹🇼 台北 .9.9 | 台湾02"},
		{Group: jp, From: "🇯🇵 大阪 .78.43 | 日本02"},
	}
	if got := planSelectionFixes(before, prev, next); !reflect.DeepEqual(got, want) {
		t.Errorf("planSelectionFixes =\n%+v\n期望\n%+v", got, want)
	}
}

// url-test 组没有固定、或没有上一轮结果（启动时）时不做任何处理。
func TestPlanSelectionFixesNoop(t *testing.T) {
	next := &plan.Plan{
		Names:  map[string]string{"a": "新名字"},
		Groups: []plan.Group{testGroup("组", config.TypeURLTest, "新名字")},
	}
	before := map[string]controller.Proxy{"组": {Type: controller.TypeURLTest, Now: "旧名字"}}
	prev := &plan.Plan{Names: map[string]string{"a": "旧名字"}}
	if got := planSelectionFixes(before, prev, next); len(got) != 0 {
		t.Errorf("未固定的 url-test 组不应处理：%+v", got)
	}
	before["组"] = controller.Proxy{Type: controller.TypeURLTest, Fixed: "旧名字"}
	if got := planSelectionFixes(before, nil, next); len(got) != 0 {
		t.Errorf("没有上一轮结果时不应处理：%+v", got)
	}
	// 固定的名字在上一轮结果中查不到（上一轮未同步到内核）时无法判断节点去向，不能清除固定
	before["组"] = controller.Proxy{Type: controller.TypeURLTest, Fixed: "更早的名字"}
	if got := planSelectionFixes(before, prev, next); len(got) != 0 {
		t.Errorf("来源未知的固定不应被清除：%+v", got)
	}
}
