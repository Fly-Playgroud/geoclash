package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"geoclash/internal/config"
	"geoclash/internal/controller"
	"geoclash/internal/discover"
)

// controllerVerifyTimeout 是校验 controller 是否可用（GET /version）的超时。
const controllerVerifyTimeout = 5 * time.Second

// controllerCache 是获取 controller 客户端的唯一入口，供完整检测、自动切换、出口监测共用。
// 完整检测每轮调用 fresh 重新发现并校验；高频调用（出口监测、切换）使用 get 复用缓存。
// 请求失败时调用方应调用 invalidate，下次 get 会重新发现。可被多个 goroutine 并发使用。
type controllerCache struct {
	cfg      config.Controller // 配置中手动指定的地址与 secret，优先于自动发现
	discover func() (*discover.Env, error)
	cur      atomic.Pointer[controller.Client]
}

// get 返回缓存的客户端；没有时自动发现、校验并缓存。
func (c *controllerCache) get(ctx context.Context) (*controller.Client, error) {
	if cl := c.cur.Load(); cl != nil {
		return cl, nil
	}
	env, _ := c.discover()
	return c.fresh(ctx, env)
}

// fresh 按配置或 env 创建客户端并校验可用后替换缓存：优先使用配置，其次使用自动发现的地址。
func (c *controllerCache) fresh(ctx context.Context, env *discover.Env) (*controller.Client, error) {
	target := c.cfg
	if target.URL == "" && env != nil {
		target.URL = env.Controller.URL
		if target.Secret == "" {
			target.Secret = env.Controller.Secret
		}
	}
	if target.URL == "" {
		return nil, errors.New("没有找到可用的 controller")
	}
	cl, err := controller.New(target.URL, target.Secret)
	if err != nil {
		return nil, err
	}
	vctx, cancel := context.WithTimeout(ctx, controllerVerifyTimeout)
	defer cancel()
	if _, err := cl.Version(vctx); err != nil {
		c.invalidate()
		return nil, fmt.Errorf("controller %s 不可用：%w", target.URL, err)
	}
	c.cur.Store(cl)
	return cl, nil
}

// invalidate 清除缓存的客户端。
func (c *controllerCache) invalidate() { c.cur.Store(nil) }
