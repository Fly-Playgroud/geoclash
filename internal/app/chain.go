package app

import (
	"geoclash/internal/config"
	"geoclash/internal/controller"
)

// ChainEnd 表示选择链的解析结果。
type ChainEnd string

// ChainEnd 的取值。
const (
	ChainNode    ChainEnd = "node"    // 解析到真实节点
	ChainDirect  ChainEnd = "direct"  // 内核为 direct 模式
	ChainBuiltin ChainEnd = "builtin" // 链路止于 DIRECT / REJECT 等内置策略
	ChainBroken  ChainEnd = "broken"  // 起点不存在、分组未选择成员或出现环路
)

// Chain 是从起点分组沿 now 逐级解析得到的选择链。
type Chain struct {
	Mode controller.Mode `json:"mode"`
	Path []string        `json:"path"` // 起点 → … → 末端
	End  ChainEnd        `json:"end"`
}

// Leaf 返回链路末端的名称；链路为空时返回空字符串。
func (c Chain) Leaf() string {
	if len(c.Path) == 0 {
		return ""
	}
	return c.Path[len(c.Path)-1]
}

// GroupState 是内核中一个分组的当前状态，作为对外视图与内核 DTO（controller.Proxy）解耦。
type GroupState struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Now   string   `json:"now"`
	Fixed string   `json:"fixed,omitempty"`
	All   []string `json:"all"`
}

// walkChain 从 start 沿 now 逐级向下，返回经过的名称与末端类型：
// 遇到非分组节点为 ChainNode，内置策略为 ChainBuiltin，起点不存在、分组未选择成员或出现环路为 ChainBroken。
// GET /proxies 不包含 proxy-provider 中的节点，因此分组的 now 不在 proxies 中时视为节点。
func walkChain(proxies map[string]controller.Proxy, start string) (path []string, end ChainEnd) {
	seen := map[string]bool{}
	for name := start; ; {
		if name == "" {
			return path, ChainBroken
		}
		path = append(path, name)
		p, ok := proxies[name]
		switch {
		case seen[name], !ok && name == start:
			return path, ChainBroken
		case !ok, !p.IsGroup() && !p.IsBuiltin():
			return path, ChainNode
		case p.IsBuiltin():
			return path, ChainBuiltin
		}
		seen[name] = true
		name = p.Now
	}
}

// startGroup 返回 rule 模式下选择链的起点：配置了 group 时直接使用；
// 否则取 GLOBAL 成员中第一个 select 分组（不含 own 中的 geoclash 自有分组）。
// GLOBAL 的成员顺序为内置策略、节点、按配置文件顺序排列的分组，因此通常就是订阅的主分组。
func startGroup(proxies map[string]controller.Proxy, group string, own map[string]bool) string {
	if group != "" {
		return group
	}
	for _, name := range proxies[controller.GlobalGroup].All {
		if p, ok := proxies[name]; ok && p.Type == controller.TypeSelector && !own[name] {
			return name
		}
	}
	return ""
}

// resolveChain 按内核模式解析当前实际使用的节点：global 从 GLOBAL 开始，rule 从 startGroup 开始；
// direct 模式不解析。
func resolveChain(proxies map[string]controller.Proxy, mode controller.Mode, group string, own map[string]bool) Chain {
	c := Chain{Mode: mode}
	switch mode {
	case controller.ModeDirect:
		c.End = ChainDirect
	case controller.ModeGlobal:
		c.Path, c.End = walkChain(proxies, controller.GlobalGroup)
	default:
		c.Path, c.End = walkChain(proxies, startGroup(proxies, group, own))
	}
	return c
}

// groupState 把内核分组转换为 GroupState；不存在时返回 nil。
func groupState(proxies map[string]controller.Proxy, name string) *GroupState {
	p, ok := proxies[name]
	if !ok || !p.IsGroup() {
		return nil
	}
	return &GroupState{Name: p.Name, Type: p.Type, Now: p.Now, Fixed: p.Fixed, All: append([]string(nil), p.All...)}
}

// testURL 返回分组的测速地址，没有时使用默认地址。
func testURL(proxies map[string]controller.Proxy, group string) string {
	if u := proxies[group].TestURL; u != "" {
		return u
	}
	return config.DefaultTestURL
}
