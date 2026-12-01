//go:build darwin

package autostart

import (
	"testing"
	"time"
)

func TestWaitUntil(t *testing.T) {
	cases := []struct {
		name      string
		okAt      int // 第几次检查时条件满足；0 表示始终不满足
		want      bool
		wantCalls int // 期望的检查次数；-1 表示不校验（超时场景次数取决于调度）
	}{
		{"首次检查即满足", 1, true, 1},
		{"第三次满足", 3, true, 3},
		{"始终不满足时超时", 0, false, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			cond := func() bool { calls++; return c.okAt > 0 && calls >= c.okAt }
			start := time.Now()
			got := waitUntil(cond, 20*time.Millisecond, time.Millisecond)
			if got != c.want {
				t.Errorf("返回 %v，期望 %v", got, c.want)
			}
			if c.wantCalls >= 0 && calls != c.wantCalls {
				t.Errorf("检查次数 = %d，期望 %d", calls, c.wantCalls)
			}
			if !c.want && time.Since(start) < 20*time.Millisecond {
				t.Errorf("未到超时就返回：%v", time.Since(start))
			}
		})
	}
}
