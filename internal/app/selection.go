package app

import (
	"context"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/plan"
)

// selectionFix 是一个实测分组需要恢复的选择：To 非空时重新选中 To，为空时清除 url-test / fallback 组的过期固定。
type selectionFix struct {
	Group string
	From  string // 刷新前内核记录的成员名
	To    string
}

// kernelGroupType 把配置中的分组类型映射为内核 /proxies 返回的类型名。
func kernelGroupType(t config.GroupType) string {
	switch t {
	case config.TypeURLTest:
		return controller.TypeURLTest
	case config.TypeFallback:
		return controller.TypeFallback
	case config.TypeSelect:
		return controller.TypeSelector
	}
	return ""
}

// recordedMember 返回内核为分组记住的手动选择：select 组取当前成员，url-test / fallback 组取固定的成员。
// select 组从未手动选择时当前成员即第一个成员，迁移后会变成显式选择，选中的仍是同一个节点。
func recordedMember(p controller.Proxy) string {
	if p.Type == controller.TypeSelector {
		return p.Now
	}
	return p.Fixed
}

// planSelectionFixes 计算节点改名后需要恢复的选择。
//
// 内核按成员名记住 select 组的选择与 url-test / fallback 组的固定；节点名含出口城市与 IP，
// 出口变化后改名，内核找不到旧名字时 select 组回到第一个成员，url-test / fallback 组回到自动选择。
// before 为刷新前从内核读取的分组状态，prev / next 为上一轮与本轮的分组结果，
// 通过「旧名字 → 节点 Key → 新名字」找回同一个节点。
// 节点已不在原分组（换了国家或被移出）时：url-test / fallback 组清除过期固定，select 组保持内核的默认行为。
// 旧名字在上一轮结果中查不到（例如上一轮未能同步到内核）时无法判断节点去向，不做处理。
// 分组类型与上一轮不同（用户修改了 type）时不迁移，避免把手动选择带到自动选择组里。
func planSelectionFixes(before map[string]controller.Proxy, prev, next *plan.Plan) []selectionFix {
	if prev == nil || next == nil {
		return nil
	}
	var fixes []selectionFix
	for i := range next.Groups {
		g := &next.Groups[i]
		p, ok := before[g.Name]
		if !ok || p.Type != kernelGroupType(g.Type) {
			continue
		}
		old := recordedMember(p)
		if old == "" || g.HasMember(old) {
			continue
		}
		key, known := prev.KeyOf(old)
		if !known {
			continue
		}
		if renamed := next.Names[key]; renamed != "" && g.HasMember(renamed) {
			fixes = append(fixes, selectionFix{Group: g.Name, From: old, To: renamed})
		} else if p.Type != controller.TypeSelector {
			fixes = append(fixes, selectionFix{Group: g.Name, From: old})
		}
	}
	return fixes
}

// applySelectionFixes 在 provider 刷新或热重载之后执行选择迁移。单个分组失败只记录日志，不影响其他分组。
func (a *App) applySelectionFixes(ctx context.Context, ctl *controller.Client, fixes []selectionFix) {
	for _, f := range fixes {
		if f.To == "" {
			if err := ctl.Unfix(ctx, f.Group); err != nil {
				a.log.Printf("清除分组「%s」的过期固定失败：%v", f.Group, err)
				continue
			}
			a.log.Printf("分组「%s」固定的「%s」已不在组内，已恢复自动选择", f.Group, f.From)
			continue
		}
		if err := ctl.Select(ctx, f.Group, f.To); err != nil {
			a.log.Printf("恢复分组「%s」的选择失败：%v", f.Group, err)
			continue
		}
		a.log.Printf("节点改名，分组「%s」的选择已从「%s」迁移到「%s」", f.Group, f.From, f.To)
	}
}
