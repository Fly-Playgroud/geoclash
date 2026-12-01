// Package app 编排一轮检测：读取节点 → 检测 → 生成分组 → 同步到 Clash，并按间隔循环执行。
package app

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/dns"

	"geoclash/internal/config"
	"geoclash/internal/discover"
	"geoclash/internal/plan"
	"geoclash/internal/probe"
	"geoclash/internal/source"
	"geoclash/internal/store"
)

// Snapshot 是对外提供服务的只读数据，每轮检测后整体替换。
type Snapshot struct {
	Plan      *plan.Plan
	Providers map[string][]byte // 分组 ID → provider YAML；没有节点的分组不在其中
	Block     string
	BlockHash string
	Env       *discover.Env
	EnvErr    string
	Notices   []string
	Nodes     []store.NodeState
	Round     store.Round
}

// App 是 geoclash 的运行实例。
type App struct {
	cfg    *config.Config
	store  *store.Store
	prober *probe.Prober
	log    *log.Logger
	client *http.Client // 拉取订阅用，不走系统代理

	mu      sync.Mutex // 串行化检测轮次与切换操作
	snap    atomic.Pointer[Snapshot]
	running atomic.Bool
	synced  atomic.Bool // 实测分组已加载到 Clash 内核
	// 当前这一遍检测的进度（重试时重新计数）
	progressDone  atomic.Int64
	progressTotal atomic.Int64
	trigger       chan struct{}
	lastFP        atomicString     // 上次读取节点时来源文件的指纹
	ctl           *controllerCache // controller 客户端的唯一获取入口
	exit          *exitMonitor     // 当前节点出口监测
}

// atomicString 是并发安全的字符串。
type atomicString struct{ v atomic.Value }

func (s *atomicString) Load() string {
	v, _ := s.v.Load().(string)
	return v
}

func (s *atomicString) Store(v string) { s.v.Store(v) }

// New 创建实例并加载上次的状态。
func New(cfg *config.Config, st *store.Store, logger *log.Logger) (*App, error) {
	var providers []probe.Provider
	for _, name := range cfg.Probe.Providers {
		pv, err := probe.NewProvider(name, cfg.CityLang)
		if err != nil {
			return nil, err
		}
		providers = append(providers, pv)
	}
	if err := setupDNS(cfg.DNS); err != nil {
		return nil, err
	}
	a := &App{
		cfg:   cfg,
		store: st,
		log:   logger,
		prober: &probe.Prober{
			Providers: providers,
			Timeout:   cfg.Probe.Timeout.D(),
			MinAgree:  cfg.Probe.MinAgree,
			Interface: cfg.Interface,
		},
		client:  &http.Client{Transport: &http.Transport{Proxy: nil}},
		trigger: make(chan struct{}, 1),
	}
	a.ctl = &controllerCache{cfg: cfg.Controller, discover: a.discover}
	a.exit = newExitMonitor(exitDeps{cfg: cfg, log: logger, ctl: a.ctl, appSnapshot: a.Snapshot, probe: a.probeNode})
	// 启动时立即用上次的结果提供服务，不必等第一轮检测完成
	env, envErr := a.discover()
	a.publish(a.buildSnapshot(env, envErr, nil))
	return a, nil
}

// setupDNS 为节点服务器域名解析配置自定义 DNS；为空时使用系统 DNS。
func setupDNS(servers []string) error {
	if len(servers) == 0 {
		return nil
	}
	ns, err := dns.ParseNameServer(servers)
	if err != nil {
		return fmt.Errorf("dns 配置无效：%w", err)
	}
	r := dns.NewResolver(dns.Config{Main: ns, Default: ns})
	resolver.DefaultResolver = r.Resolver
	resolver.ProxyServerHostResolver = r.Resolver
	return nil
}

// Snapshot 返回当前快照。
func (a *App) Snapshot() *Snapshot { return a.snap.Load() }

// Running 表示是否正在执行一轮检测。
func (a *App) Running() bool { return a.running.Load() }

// Synced 表示实测分组是否已加载到 Clash 内核。
func (a *App) Synced() bool { return a.synced.Load() }

// Progress 返回当前这一遍检测已完成和总共要检测的节点数；失败重试会开始新的一遍并重新计数。
// 仅在 Running 为 true 时有意义。
func (a *App) Progress() (done, total int) {
	return int(a.progressDone.Load()), int(a.progressTotal.Load())
}

func (a *App) publish(s *Snapshot) { a.snap.Store(s) }

// Trigger 请求立即执行一轮检测；已有待执行的请求时忽略。
func (a *App) Trigger() {
	select {
	case a.trigger <- struct{}{}:
	default:
	}
}

// Run 立即执行一轮完整检测，然后按间隔循环；同时按 watch 间隔检查节点来源文件，
// 文件变化时执行增量检测。当前节点出口监测在独立的 goroutine 中运行。直到 ctx 结束。
func (a *App) Run(ctx context.Context) {
	go a.exit.loop(ctx)
	a.initialSync(ctx)
	timer := time.NewTimer(0)
	defer timer.Stop()
	var watch <-chan time.Time
	if a.cfg.Watch.D() > 0 {
		t := time.NewTicker(a.cfg.Watch.D())
		defer t.Stop()
		watch = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-watch:
			if a.sourcesChanged(ctx) {
				a.Incremental(ctx)
			}
			continue
		case <-timer.C:
		case <-a.trigger:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		a.Round(ctx)
		timer.Reset(a.cfg.Interval.D())
	}
}

// initialSync 启动时如果已有上次的检测结果，立即用它接入 Clash（写入脚本区块、热重载或刷新 provider），
// 不必等第一轮检测完成。升级、重启、开机自启后分组马上可用；全新安装时没有结果，跳过。
func (a *App) initialSync(ctx context.Context) {
	snap := a.Snapshot()
	if snap == nil || len(snap.Plan.Groups) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.log.Printf("使用上次的检测结果接入 Clash（%d 个实测分组），随后开始新一轮检测", len(snap.Plan.Groups))
	if notices := a.syncClash(ctx, snap.Env, snap, nil); len(notices) > 0 {
		s := *a.Snapshot()
		s.Notices = append(append([]string(nil), s.Notices...), notices...)
		a.publish(&s)
	}
	if err := a.store.Save(); err != nil {
		a.log.Printf("保存状态失败：%v", err)
	}
}

// sourcesChanged 判断节点来源文件自上次读取后是否变化；变化后等待 watch-debounce，
// 确认文件不再变化（Clash 已写完）再返回 true。
func (a *App) sourcesChanged(ctx context.Context) bool {
	fp := a.fingerprint()
	if fp == "" || fp == a.lastFP.Load() {
		return false
	}
	wait := a.cfg.WatchDebounce.D()
	if wait <= 0 {
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
		next := a.fingerprint()
		if next == fp {
			return true
		}
		fp = next // 仍在写入，继续等待
	}
}

// fingerprint 汇总本地节点来源文件（当前订阅文件及其 provider 缓存）的路径、修改时间与大小。
// 切换订阅会改变文件路径，因此同样会被发现。订阅链接不在监视范围内，由定期检测负责。
func (a *App) fingerprint() string {
	env, _ := a.discover()
	var b strings.Builder
	for _, s := range a.specs(env) {
		if s.URL != "" {
			continue
		}
		for _, f := range source.Files(s) {
			if st, err := os.Stat(f); err == nil {
				fmt.Fprintf(&b, "%s|%d|%d;", f, st.ModTime().UnixNano(), st.Size())
			} else {
				fmt.Fprintf(&b, "%s|-;", f)
			}
		}
	}
	return b.String()
}

// loadTargets 读取全部来源中的节点并排除不需要检测的节点。
func (a *App) loadTargets(ctx context.Context) (env *discover.Env, envErr error, targets []source.Node, excluded int, errs []string, ok bool) {
	a.lastFP.Store(a.fingerprint())
	env, envErr = a.discover()
	specs := a.specs(env)
	if len(specs) == 0 {
		msg := "没有可用的节点来源"
		if envErr != nil {
			msg += "：" + envErr.Error()
		}
		errs = append(errs, msg)
		a.log.Print(msg)
	}
	nodes, loadErrs := source.Load(ctx, specs, a.client)
	for _, e := range loadErrs {
		errs = append(errs, "读取节点失败："+e.Error())
		a.log.Printf("读取节点失败：%v", e)
	}
	for _, n := range nodes {
		if config.MatchAny(a.cfg.ExcludeRe, n.Name) {
			excluded++
			continue
		}
		targets = append(targets, n)
	}
	// 读取节点完全失败时不应覆盖上次的结果，避免订阅暂时不可用导致分组被清空
	ok = len(targets) > 0 || len(loadErrs) == 0 && len(specs) > 0
	return
}

// Round 执行一轮完整检测并同步到 Clash。
func (a *App) Round(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running.Store(true)
	defer a.running.Store(false)

	round := store.Round{Start: time.Now()}
	env, envErr, targets, excluded, errs, ok := a.loadTargets(ctx)
	round.Errors, round.Excluded, round.Total = errs, excluded, len(targets)
	a.log.Printf("开始检测：%d 个节点（排除 %d 个）", len(targets), excluded)

	results := a.probeAll(ctx, targets)
	if ctx.Err() != nil {
		return
	}
	for _, r := range results {
		if r.OK() {
			round.OK++
		} else {
			round.Failed++
		}
	}
	round.End = time.Now()
	if ok {
		a.store.ApplyRound(targets, results)
		a.store.SetRound(round)
	}
	a.log.Printf("检测完成：成功 %d，失败 %d，耗时 %s", round.OK, round.Failed, round.End.Sub(round.Start).Round(time.Second))
	a.finish(ctx, env, envErr, round.Errors)
}

// Incremental 在节点来源变化后执行增量检测：只检测新增的节点，移除已删除的节点，其余节点保留原有结果。
func (a *App) Incremental(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running.Store(true)
	defer a.running.Store(false)

	env, envErr, targets, _, errs, ok := a.loadTargets(ctx)
	if !ok {
		a.log.Print("节点来源已变化，但读取节点失败，保留现有结果")
		return
	}
	known := a.store.Keys()
	var fresh []source.Node
	current := map[string]bool{}
	for _, n := range targets {
		k := store.NodeKey(n.Mapping)
		if !known[k] && !current[k] {
			fresh = append(fresh, n)
		}
		current[k] = true
	}
	removed := 0
	for k := range known {
		if !current[k] {
			removed++
		}
	}
	if len(fresh) == 0 && removed == 0 {
		a.log.Print("节点来源已更新，节点没有变化")
	} else {
		a.log.Printf("节点来源已变化：新增 %d 个，删除 %d 个，开始增量检测", len(fresh), removed)
	}
	results := a.probeAll(ctx, fresh)
	if ctx.Err() != nil {
		return
	}
	okCount := 0
	for _, r := range results {
		if r.OK() {
			okCount++
		}
	}
	// 未出现在 results 中的节点保持原有结果；名称、顺序随来源更新
	a.store.ApplyRound(targets, results)
	if len(fresh) > 0 {
		a.log.Printf("增量检测完成：新增节点成功 %d，失败 %d", okCount, len(results)-okCount)
	}
	a.finish(ctx, env, envErr, errs)
}

// finish 重新生成分组并同步到 Clash，然后保存状态。
func (a *App) finish(ctx context.Context, env *discover.Env, envErr error, errs []string) {
	var prev *plan.Plan
	if old := a.Snapshot(); old != nil {
		prev = old.Plan
	}
	snap := a.buildSnapshot(env, envErr, errs)
	a.store.SetOrder(snap.Plan.IDs())
	a.publish(snap)

	notices := a.syncClash(ctx, env, snap, prev)
	if len(notices) > 0 {
		s := *a.Snapshot()
		s.Notices = append(append([]string(nil), s.Notices...), notices...)
		a.publish(&s)
	}
	if err := a.store.Save(); err != nil {
		a.log.Printf("保存状态失败：%v", err)
	}
}

// discover 在需要时探测本机 Clash 环境。
func (a *App) discover() (*discover.Env, error) {
	env, err := discover.Discover()
	if err != nil && env == nil {
		return nil, err
	}
	return env, err
}

// specs 返回本轮的节点来源：优先使用配置，否则使用自动发现的当前订阅。
func (a *App) specs(env *discover.Env) []source.Spec {
	if len(a.cfg.Sources) > 0 {
		out := make([]source.Spec, 0, len(a.cfg.Sources))
		for _, s := range a.cfg.Sources {
			sp := source.Spec{URL: s.URL, File: s.File, UserAgent: s.UserAgent}
			if s.URL != "" {
				sp.Label = "订阅 " + hostOf(s.URL)
			} else {
				sp.Label = "文件 " + filepath.Base(s.File)
			}
			out = append(out, sp)
		}
		return out
	}
	if env != nil && env.ProfileFile != "" {
		return []source.Spec{{File: env.ProfileFile, BaseDir: env.Home, Label: env.ProfileName}}
	}
	return nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(无效链接)"
	}
	return u.Host
}

// Config 返回配置。
func (a *App) Config() *config.Config { return a.cfg }
