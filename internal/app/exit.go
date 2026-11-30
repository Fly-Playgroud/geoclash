package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/probe"
	"geoclash/internal/store"
)

const (
	// exitWatchInterval 是读取内核选择链的间隔：只读 /configs 与 /proxies，开销很小，
	// 用于及时发现当前节点变化（例如在 Clash 客户端中手动切换）并刷新选择视图。
	exitWatchInterval = 5 * time.Second
	// exitRetryWait 是内核不可用时，下次尝试前的等待时间，避免反复执行进程枚举等自动发现操作。
	exitRetryWait = 30 * time.Second
	// exitFailRetry 是上次出口实测失败时的重试间隔：启动时的首次实测常与完整检测同时进行而超时。
	exitFailRetry = time.Minute
	// exitHistorySize 是保留的出口实测记录条数。
	exitHistorySize = 12
	// exitReadTimeout 是读取一次内核模式与分组的超时。
	exitReadTimeout = 10 * time.Second
	// exitDelayGrace 是测速请求在内核测速超时之外额外等待的时间。
	exitDelayGrace = 2 * time.Second
)

// ErrGroupNotAllowed 表示请求切换的分组既不是 selector-name 分组，也不是当前节点所在的分组。
// selectMember 返回的错误包装了它，并附带实际配置的分组名。
var ErrGroupNotAllowed = errors.New("不允许切换分组")

// ErrExitCheckDisabled 表示出口监测已关闭（exit-check.interval 为 0）。
var ErrExitCheckDisabled = errors.New("出口监测已关闭（exit-check.interval 为 0）")

// ExitSample 是一次当前节点出口实测的结果。
type ExitSample struct {
	At        time.Time `json:"at"`
	Node      string    `json:"node"`
	Known     bool      `json:"known"` // 在检测结果中找到了该节点；为 false 时只测延迟
	IP        string    `json:"ip,omitempty"`
	Country   string    `json:"country,omitempty"`
	City      string    `json:"city,omitempty"`
	Err       string    `json:"error,omitempty"`
	Delay     int       `json:"delay"` // 毫秒；0 表示测速失败
	DelayErr  string    `json:"delayError,omitempty"`
	IPChanged bool      `json:"ipChanged"` // 与上一条有出口 IP 的记录相比 IP 不同
}

// ExitStatus 是当前节点出口监测的状态快照。
type ExitStatus struct {
	Enabled   bool         `json:"enabled"`
	Chain     Chain        `json:"chain"`
	Selector  *GroupState  `json:"selector,omitempty"` // selector-name 分组
	Group     *GroupState  `json:"group,omitempty"`    // 链路末端节点所在的分组
	Checking  bool         `json:"checking"`
	History   []ExitSample `json:"history"` // 从旧到新，最后一条为最近一次实测
	Err       string       `json:"error,omitempty"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

// exitDeps 是出口监测依赖的外部能力，由 App 注入，监测逻辑不直接访问 App 的其他状态。
type exitDeps struct {
	cfg *config.Config
	log *log.Logger
	ctl *controllerCache
	// appSnapshot 返回当前检测结果快照（与 exitMonitor.snapshot 返回的监测状态区分）
	appSnapshot func() *Snapshot
	probe       func(ctx context.Context, mapping map[string]any) probe.Result
}

// exitMonitor 监测当前实际使用的节点：读取选择链、定期实测出口、执行切换。status 可被 HTTP 请求并发读取。
type exitMonitor struct {
	exitDeps
	trigger  chan struct{}
	checking atomic.Bool

	mu     sync.Mutex
	status ExitStatus // 只能整体替换其中的切片与指针，禁止原地修改，snapshot 依赖这一点做浅拷贝
}

func newExitMonitor(deps exitDeps) *exitMonitor {
	m := &exitMonitor{exitDeps: deps, trigger: make(chan struct{}, 1)}
	m.status.Enabled = deps.cfg.ExitCheck.Interval.D() > 0
	return m
}

// snapshot 返回状态的副本。
func (m *exitMonitor) snapshot() ExitStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.History = append([]ExitSample(nil), s.History...)
	s.Checking = m.checking.Load()
	return s
}

// update 在锁内修改状态。
func (m *exitMonitor) update(f func(s *ExitStatus)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(&m.status)
}

// last 返回最近一次实测；没有时返回 nil。
func (m *exitMonitor) last() *ExitSample {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.status.History); n > 0 {
		c := m.status.History[n-1]
		return &c
	}
	return nil
}

// requestCheck 请求立即实测一次；已有待执行的请求时忽略。出口监测关闭时返回 ErrExitCheckDisabled。
func (m *exitMonitor) requestCheck() error {
	if !m.status.Enabled {
		return ErrExitCheckDisabled
	}
	select {
	case m.trigger <- struct{}{}:
	default:
	}
	return nil
}

// selectMember 切换分组：member 非空时选择该成员（select 组切换、url-test / fallback 组固定），
// 为空时解除 url-test / fallback 组的固定。只允许 selector-name 分组与当前节点所在的分组。
func (m *exitMonitor) selectMember(ctx context.Context, group, member string) error {
	current := ""
	if g := m.snapshot().Group; g != nil {
		current = g.Name
	}
	if group == "" || group != m.cfg.SelectorName && group != current {
		return groupNotAllowed(group, m.cfg.SelectorName, current)
	}
	ctl, err := m.ctl.get(ctx)
	if err != nil {
		return err
	}
	if member == "" {
		err = ctl.Unfix(ctx, group)
	} else {
		err = ctl.Select(ctx, group, member)
	}
	if err != nil {
		m.ctl.invalidate()
		return err
	}
	if member == "" {
		member = "自动选择"
	}
	m.log.Printf("已切换分组：%s → %s", group, member)
	_ = m.requestCheck() // 出口监测关闭时返回的 ErrExitCheckDisabled 无需处理
	return nil
}

// groupNotAllowed 返回包装 ErrGroupNotAllowed 的错误，列出当前允许切换的分组名。
func groupNotAllowed(group, selector, current string) error {
	allowed := "「" + selector + "」"
	if current != "" && current != selector {
		allowed += "或「" + current + "」"
	}
	return fmt.Errorf("%w「%s」：只能切换%s", ErrGroupNotAllowed, group, allowed)
}

// loop 持续读取选择链；当前节点变化、到达实测间隔或收到触发请求时实测出口。直到 ctx 结束。
func (m *exitMonitor) loop(ctx context.Context) {
	if !m.status.Enabled {
		return
	}
	ticker := time.NewTicker(exitWatchInterval)
	defer ticker.Stop()
	var retryAt time.Time
	force := false
	for {
		if force || !time.Now().Before(retryAt) {
			if err := m.tick(ctx, force); err != nil {
				retryAt = time.Now().Add(exitRetryWait)
			} else {
				retryAt = time.Time{}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			force = false
		case <-m.trigger:
			force = true
		}
	}
}

// chainView 是一次读取内核得到的选择链及其上下文。
type chainView struct {
	ctl     *controller.Client
	proxies map[string]controller.Proxy
	chain   Chain
}

// parent 返回链路末端节点所在的分组；链路不足两级时返回空字符串。
func (v chainView) parent() string {
	if n := len(v.chain.Path); n >= 2 {
		return v.chain.Path[n-2]
	}
	return ""
}

// tick 读取一次选择链并在需要时实测出口；返回内核访问错误。
func (m *exitMonitor) tick(ctx context.Context, force bool) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("出口监测发生异常：%v", p)
			m.log.Print(err)
		}
	}()
	v, err := m.readChain(ctx)
	if err != nil {
		m.update(func(s *ExitStatus) { s.Err, s.UpdatedAt = err.Error(), time.Now() })
		return err
	}
	m.update(func(s *ExitStatus) {
		s.Err, s.UpdatedAt, s.Chain = "", time.Now(), v.chain
		s.Selector = groupState(v.proxies, m.cfg.SelectorName)
		s.Group = groupState(v.proxies, v.parent())
	})
	if v.chain.End != ChainNode {
		return nil
	}
	if !force && !exitCheckDue(m.last(), v.chain.Leaf(), m.cfg.ExitCheck.Interval.D(), time.Now()) {
		return nil
	}
	m.checking.Store(true)
	defer m.checking.Store(false)
	c := m.measure(ctx, v)
	m.update(func(s *ExitStatus) { s.History = appendHistory(s.History, c, exitHistorySize) })
	logSample(m.log, c)
	return nil
}

// exitCheckDue 判断是否需要实测出口：从未实测、当前节点变化、到达实测间隔，或上次失败且已过 exitFailRetry。
func exitCheckDue(last *ExitSample, leaf string, interval time.Duration, now time.Time) bool {
	if last == nil || last.Node != leaf {
		return true
	}
	wait := interval
	if last.Err != "" {
		wait = min(wait, exitFailRetry)
	}
	return now.Sub(last.At) >= wait
}

// readChain 从内核读取模式与全部分组并解析选择链；请求失败时使缓存的客户端失效。
func (m *exitMonitor) readChain(ctx context.Context) (chainView, error) {
	ctl, err := m.ctl.get(ctx)
	if err != nil {
		return chainView{}, err
	}
	rctx, cancel := context.WithTimeout(ctx, exitReadTimeout)
	defer cancel()
	mode, err := ctl.Mode(rctx)
	var proxies map[string]controller.Proxy
	if err == nil {
		proxies, err = ctl.Proxies(rctx)
	}
	if err != nil {
		m.ctl.invalidate()
		return chainView{}, fmt.Errorf("读取内核状态失败：%w", err)
	}
	chain := resolveChain(proxies, mode, m.cfg.ExitCheck.Group, m.ownGroups())
	return chainView{ctl: ctl, proxies: proxies, chain: chain}, nil
}

// ownGroups 返回 geoclash 自有的分组名：各实测分组与 selector-name 分组。
func (m *exitMonitor) ownGroups() map[string]bool {
	own := map[string]bool{m.cfg.SelectorName: true}
	for _, g := range m.appSnapshot().Plan.Groups {
		own[g.Name] = true
	}
	return own
}

// measure 经内核测延迟，并用末端节点的配置直接拨号实测出口。
// provider 中的节点不能直接经 controller 测速，改测其所在分组：分组测速会经由当前选中的节点拨号。
func (m *exitMonitor) measure(ctx context.Context, v chainView) ExitSample {
	leaf := v.chain.Leaf()
	c := ExitSample{At: time.Now(), Node: leaf}
	via := v.parent()
	if via == "" {
		via = leaf
	}
	timeout := m.cfg.Probe.Timeout.D()
	dctx, cancel := context.WithTimeout(ctx, timeout+exitDelayGrace)
	delay, err := v.ctl.Delay(dctx, via, testURL(v.proxies, v.parent()), timeout)
	cancel()
	if err != nil {
		c.DelayErr = err.Error()
	}
	c.Delay = delay
	n, ok := findNode(m.appSnapshot(), leaf)
	if !ok {
		c.Err = "非订阅节点，无法实测出口"
		return c
	}
	c.Known = true
	r := m.probe(ctx, n.Mapping)
	c.IP, c.Country, c.City, c.Err = r.IP, r.Country, r.City, r.Err
	return c
}

// appendHistory 追加一条实测记录并标记 IP 是否变化，超过 limit 时丢弃最旧的记录。
func appendHistory(history []ExitSample, c ExitSample, limit int) []ExitSample {
	if c.IP != "" {
		for _, h := range slices.Backward(history) {
			if h.IP != "" {
				c.IPChanged = h.IP != c.IP
				break
			}
		}
	}
	history = append(history, c)
	if len(history) > limit {
		history = append([]ExitSample(nil), history[len(history)-limit:]...)
	}
	return history
}

// findNode 按实测名或原名在检测结果中查找节点。
func findNode(snap *Snapshot, name string) (store.NodeState, bool) {
	key := ""
	for k, display := range snap.Plan.Names {
		if display == name {
			key = k
			break
		}
	}
	for _, n := range snap.Nodes {
		if n.Key == key || key == "" && n.Name == name {
			return n, true
		}
	}
	return store.NodeState{}, false
}

func logSample(l *log.Logger, c ExitSample) {
	switch {
	case c.Err != "":
		l.Printf("当前节点出口实测：%s，%s（延迟 %d ms）", c.Node, c.Err, c.Delay)
	case c.IPChanged:
		l.Printf("当前节点出口实测：%s → %s %s %s（出口 IP 已变化，延迟 %d ms）", c.Node, c.Country, c.City, c.IP, c.Delay)
	default:
		l.Printf("当前节点出口实测：%s → %s %s %s（延迟 %d ms）", c.Node, c.Country, c.City, c.IP, c.Delay)
	}
}

// ExitStatus 返回当前节点出口监测的状态。
func (a *App) ExitStatus() ExitStatus { return a.exit.snapshot() }

// TriggerExitCheck 请求立即实测一次当前节点出口；出口监测关闭时返回 ErrExitCheckDisabled。
func (a *App) TriggerExitCheck() error { return a.exit.requestCheck() }

// SelectMember 切换 selector-name 分组或当前节点所在分组的成员；member 为空表示解除 url-test / fallback 组的固定。
// 其他分组返回包装 ErrGroupNotAllowed 的错误（用 errors.Is 判断），错误信息中列出允许切换的分组名。
// 切换后立即重新读取选择链并实测出口。
func (a *App) SelectMember(ctx context.Context, group, member string) error {
	return a.exit.selectMember(ctx, group, member)
}
