package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"time"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/discover"
	"geoclash/internal/plan"
	"geoclash/internal/verge"
)

// 自动切换的处理结果。
const (
	OutcomeSwitched   = "switched"     // 已切换到实测分组
	OutcomeBuiltin    = "skip-builtin" // 当前最终走 DIRECT / REJECT 等内置策略，不切换
	OutcomeAlready    = "already"      // 当前链路已经经过实测分组
	OutcomeNotFound   = "not-found"    // 分组不存在
	OutcomeNotAttach  = "not-attached" // 分组存在，但没有挂接实测分组（不是 select 组或不在挂接范围内）
	OutcomeFailed     = "failed"       // 切换请求失败，下次重试
	OutcomeNoSelector = "no-selector"  // 实测分组尚未加载到内核
)

// OutcomeText 返回处理结果的中文说明。
func OutcomeText(o string) string {
	switch o {
	case OutcomeSwitched:
		return "已切换"
	case OutcomeBuiltin:
		return "跳过（当前走内置策略）"
	case OutcomeAlready:
		return "跳过（已经经过实测分组）"
	case OutcomeNotFound:
		return "跳过（分组不存在）"
	case OutcomeNotAttach:
		return "跳过（不是 select 组或不在挂接范围内）"
	case OutcomeFailed:
		return "失败（下次重试）"
	case OutcomeNoSelector:
		return "跳过（实测分组尚未加载到内核）"
	}
	return o
}

// SwitchResult 是一个分组的自动切换结果。
type SwitchResult struct {
	Group   string `json:"group"`
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
}

// syncClash 把本轮结果同步到 Clash：写入脚本区块 → 热重载或刷新 provider → 迁移改名节点的选择 → 首次自动切换。
// prev 为上一轮的分组结果，用于把选择迁移到改名后的节点；为 nil 时不迁移。返回需要在状态页提示的信息。
func (a *App) syncClash(ctx context.Context, env *discover.Env, snap *Snapshot, prev *plan.Plan) []string {
	isVerge := env != nil && env.Kind == discover.KindVerge
	var notices []string
	scriptChanged := false
	if isVerge && a.cfg.Verge.WriteScript {
		notices, scriptChanged = a.writeGlobalScript(env, snap.Block)
	}

	ctl, err := a.ctl.fresh(ctx, env)
	if err != nil {
		return append(notices, err.Error()+"；provider 将依靠自身的刷新周期更新")
	}
	// before 是刷新前的内核状态：用于判断分组结构是否变化，其中仍是上一轮的节点名，供迁移选择使用
	before, err := ctl.Proxies(ctx)
	if err != nil {
		a.ctl.invalidate()
		return append(notices, "读取内核分组失败："+err.Error())
	}

	if a.groupsChanged(before, snap, scriptChanged) {
		if n := a.reloadKernel(ctx, ctl, env, snap); n != "" {
			notices = append(notices, n)
		}
	}
	// 修复: 热重载重建 provider 时，mihomo 会优先加载 1 小时内的本地缓存文件，内核仍持有旧节点；
	// 因此热重载之后同样主动刷新 provider，而不只在未重载时刷新
	a.refreshProviders(ctx, ctl, snap)
	a.applySelectionFixes(ctx, ctl, planSelectionFixes(before, prev, snap.Plan))
	if a.cfg.AutoSwitch == config.SwitchOnce {
		a.autoSwitchOnce(ctx, ctl, env)
	}

	latest, err := ctl.Proxies(ctx)
	if err != nil {
		return notices
	}
	notices = append(notices, a.attachNotices(latest)...)
	_, ok := latest[a.cfg.SelectorName]
	a.synced.Store(ok)
	return notices
}

// writeGlobalScript 把区块写入 Verge 全局扩展脚本，返回提示信息与脚本是否发生变化。
func (a *App) writeGlobalScript(env *discover.Env, block string) (notices []string, changed bool) {
	if env.GlobalScript == "" {
		return []string{"没有找到 Clash Verge Rev 的全局扩展脚本，无法自动写入"}, false
	}
	if script, err := os.ReadFile(env.GlobalScript); err == nil && verge.HasConstMain(string(script)) {
		notices = append(notices, "全局扩展脚本用 const 声明了 main，geoclash 区块无法生效；请改为 function main 或 var main")
	}
	changed, err := verge.WriteScript(env.GlobalScript, block)
	if err != nil {
		return append(notices, "写入全局扩展脚本失败："+err.Error()), false
	}
	if changed {
		a.log.Printf("已更新全局扩展脚本中的 geoclash 区块：%s", env.GlobalScript)
	}
	return notices, changed
}

// groupsChanged 判断是否需要热重载：实测分组集合与内核不一致，或脚本区块内容变化（例如修改了分组类型）。
func (a *App) groupsChanged(before map[string]controller.Proxy, snap *Snapshot, scriptChanged bool) bool {
	if len(snap.Plan.Groups) == 0 {
		return false
	}
	sel, loaded := before[a.cfg.SelectorName]
	return !loaded || !sameSet(sel.All, groupNames(snap.Plan)) || scriptChanged
}

// reloadKernel 热重载内核使实测分组生效；无法或不允许热重载时返回提示信息，成功时返回空串。
func (a *App) reloadKernel(ctx context.Context, ctl *controller.Client, env *discover.Env, snap *Snapshot) string {
	switch {
	case env == nil || env.Kind != discover.KindVerge:
		return "实测分组已变化：请用 geoclash script 获取最新脚本区块并重新生成 Clash 配置"
	case !a.cfg.Verge.HotReload:
		return "实测分组已变化：将在 Clash Verge Rev 下次生成配置时生效（hot-reload 已关闭）"
	}
	if err := a.hotReload(ctx, ctl, env, snap.Block); err != nil {
		return "热重载失败：" + err.Error()
	}
	a.log.Printf("已热重载内核配置（实测分组：%v）", groupNames(snap.Plan))
	return ""
}

// refreshProviders 让内核立即重新拉取各实测分组的 provider；内核中不存在的 provider 忽略。
func (a *App) refreshProviders(ctx context.Context, ctl *controller.Client, snap *Snapshot) {
	for _, g := range snap.Plan.Groups {
		if _, ok := snap.Providers[g.ID]; !ok {
			continue
		}
		err := ctl.RefreshProvider(ctx, verge.ProviderPrefix+g.ID)
		if err != nil && !errors.Is(err, controller.ErrNotFound) {
			a.log.Printf("刷新 provider %s 失败：%v", g.ID, err)
		}
	}
}

// autoSwitchOnce 读取内核最新状态，对新挂接的分组执行首次自动切换。
func (a *App) autoSwitchOnce(ctx context.Context, ctl *controller.Client, env *discover.Env) {
	proxies, err := ctl.Proxies(ctx)
	if err != nil {
		return
	}
	for _, r := range a.autoSwitch(ctx, ctl, proxies, profileOf(env), nil) {
		if r.Outcome == OutcomeSwitched {
			a.log.Printf("首次挂接，已把分组「%s」切换到「%s」", r.Group, a.cfg.SelectorName)
		}
	}
}

func groupNames(p *plan.Plan) []string {
	names := make([]string, len(p.Groups))
	for i, g := range p.Groups {
		names[i] = g.Name
	}
	return names
}

// hotReload 把区块应用到 Verge 的运行时配置并提交给内核。
func (a *App) hotReload(ctx context.Context, ctl *controller.Client, env *discover.Env, block string) error {
	raw, err := os.ReadFile(env.RuntimeConfig)
	if err != nil {
		return fmt.Errorf("读取运行时配置失败：%w", err)
	}
	payload, err := verge.ApplyRuntime(raw, block)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return ctl.Reload(rctx, payload)
}

// attachNotices 提示显式列表中不存在或无法挂接的分组。
func (a *App) attachNotices(proxies map[string]controller.Proxy) []string {
	if a.cfg.AttachTo.Mode != config.AttachList || proxies == nil {
		return nil
	}
	if _, ok := proxies[a.cfg.SelectorName]; !ok {
		return nil
	}
	var out []string
	for _, name := range a.cfg.AttachTo.Groups {
		p, ok := proxies[name]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("attach-to 中的分组「%s」在当前订阅中不存在，已跳过", name))
		case p.Type != controller.TypeSelector:
			out = append(out, fmt.Sprintf("attach-to 中的分组「%s」不是 select 组（%s），已跳过", name, p.Type))
		}
	}
	return out
}

func profileOf(env *discover.Env) string {
	if env == nil || env.ProfileName == "" {
		return "default"
	}
	return env.ProfileName
}

// autoSwitch 对已挂接、尚无切换记录的分组执行一次切换判断。only 非空时只处理这些分组（同时报告不存在的分组）。
func (a *App) autoSwitch(ctx context.Context, ctl *controller.Client, proxies map[string]controller.Proxy, profile string, only []string) []SwitchResult {
	selName := a.cfg.SelectorName
	var results []SwitchResult
	add := func(g, o string) { results = append(results, SwitchResult{Group: g, Outcome: o, Text: OutcomeText(o)}) }

	if _, ok := proxies[selName]; !ok {
		for _, g := range only {
			add(g, OutcomeNoSelector)
		}
		return results
	}

	var names []string
	if len(only) > 0 {
		names = only
	} else {
		for name := range proxies {
			names = append(names, name)
		}
		sort.Strings(names)
	}
	for _, name := range names {
		p, ok := proxies[name]
		if !ok {
			add(name, OutcomeNotFound)
			continue
		}
		// GLOBAL 是内核内置的全局模式选择组，包含所有分组，不属于挂接对象
		if name == selName || name == controller.GlobalGroup || p.Type != controller.TypeSelector || !slices.Contains(p.All, selName) {
			if len(only) > 0 {
				add(name, OutcomeNotAttach)
			}
			continue
		}
		if _, done := a.store.Switched(profile, name); done {
			continue
		}
		outcome := decide(proxies, name, selName)
		if outcome == OutcomeSwitched {
			if err := ctl.Select(ctx, name, selName); err != nil {
				a.log.Printf("切换分组「%s」失败：%v", name, err)
				add(name, OutcomeFailed)
				continue
			}
		}
		a.store.RecordSwitch(profile, name, outcome)
		add(name, outcome)
	}
	return results
}

// decide 沿着 now 逐层解析分组当前的选择，决定是否需要切换：链路已经过实测分组时不切换；
// 最终指向真实节点时切换；指向内置策略或出现环路时保守处理，不切换。
func decide(proxies map[string]controller.Proxy, group, selector string) string {
	path, end := walkChain(proxies, group)
	switch {
	case slices.Contains(path, selector):
		return OutcomeAlready
	case end == ChainNode:
		return OutcomeSwitched
	default:
		return OutcomeBuiltin
	}
}

// ResetSwitch 清除切换记录并立即重新判断。geoclash 正在运行时由 HTTP 接口调用。
func (a *App) ResetSwitch(ctx context.Context, groups []string, allProfiles bool) ([]SwitchResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	env, _ := a.discover()
	profile := profileOf(env)
	a.store.ResetSwitch(profile, groups, allProfiles)
	defer func() {
		if err := a.store.Save(); err != nil {
			a.log.Printf("保存状态失败：%v", err)
		}
	}()
	ctl, err := a.ctl.fresh(ctx, env)
	if err != nil {
		return nil, fmt.Errorf("记录已清除，但无法立即切换：%w", err)
	}
	proxies, err := ctl.Proxies(ctx)
	if err != nil {
		return nil, err
	}
	return a.autoSwitch(ctx, ctl, proxies, profile, groups), nil
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
		if m[s] < 0 {
			return false
		}
	}
	return true
}
