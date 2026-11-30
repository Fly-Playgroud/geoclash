package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"geoclash/internal/probe"
	"geoclash/internal/source"
	"geoclash/internal/store"
)

// probeAll 并发检测全部节点；失败的节点在本轮内按 retries 重试，应对时通时断的节点。
func (a *App) probeAll(ctx context.Context, nodes []source.Node) map[string]probe.Result {
	results := a.probePass(ctx, nodes)
	// 全部失败多半是网络尚未就绪（例如刚从睡眠中唤醒，Clash 就更新了订阅），等一会儿再整体重测一次
	if len(nodes) >= 3 && countOK(results) == 0 && ctx.Err() == nil {
		a.log.Printf("全部 %d 个节点检测失败，可能网络尚未就绪，%s 后重试", len(nodes), outageWait)
		select {
		case <-ctx.Done():
			return results
		case <-time.After(outageWait):
		}
		results = a.probePass(ctx, nodes)
	}
	for i := 0; i < a.cfg.Probe.Retries && ctx.Err() == nil; i++ {
		var failed []source.Node
		for _, n := range nodes {
			if r, ok := results[store.NodeKey(n.Mapping)]; ok && !r.OK() {
				failed = append(failed, n)
			}
		}
		if len(failed) == 0 {
			break
		}
		a.log.Printf("重试失败的节点：%d 个", len(failed))
		for k, r := range a.probePass(ctx, failed) {
			if r.OK() {
				results[k] = r
			}
		}
	}
	return results
}

// outageWait 是全部节点检测失败时，整体重测前的等待时间。
const outageWait = 60 * time.Second

func countOK(results map[string]probe.Result) int {
	n := 0
	for _, r := range results {
		if r.OK() {
			n++
		}
	}
	return n
}

// probeNode 检测单个节点。总超时为依次查询全部接口并补查一次城市的时间，另留出拨号余量。
func (a *App) probeNode(ctx context.Context, mapping map[string]any) probe.Result {
	timeout := a.cfg.Probe.Timeout.D()*time.Duration(len(a.prober.Providers)+1) + 5*time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return a.prober.Probe(ctx, mapping, a.store.City)
}

func (a *App) probePass(ctx context.Context, nodes []source.Node) map[string]probe.Result {
	results := make(map[string]probe.Result, len(nodes))
	var mu sync.Mutex
	sem := make(chan struct{}, a.cfg.Probe.Concurrency)
	var wg sync.WaitGroup
	a.progressDone.Store(0)
	a.progressTotal.Store(int64(len(nodes)))
	for _, n := range nodes {
		key := store.NodeKey(n.Mapping)
		mu.Lock()
		_, dup := results[key]
		results[key] = probe.Result{} // 占位，避免重复节点被检测两次
		mu.Unlock()
		if dup {
			a.progressTotal.Add(-1)
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(n source.Node, key string) {
			defer wg.Done()
			defer func() { <-sem }()
			defer a.progressDone.Add(1)
			defer func() {
				if p := recover(); p != nil {
					mu.Lock()
					results[key] = probe.Result{Err: fmt.Sprintf("检测时发生异常：%v", p)}
					mu.Unlock()
				}
			}()
			r := a.probeNode(ctx, n.Mapping)
			mu.Lock()
			results[key] = r
			mu.Unlock()
		}(n, key)
	}
	wg.Wait()
	return results
}
