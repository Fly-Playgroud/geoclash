package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// controlHeader 是 geoclash 控制接口要求的请求头（与 geoclash server.ControlHeader 一致）。
const controlHeader = "X-Geoclash"

// requestTimeout 是访问 geoclash 本地服务的超时；控制接口会访问 Clash 内核，留出余量。
const requestTimeout = 15 * time.Second

// ErrOffline 表示无法连接 geoclash（未运行或正在重启）。
var ErrOffline = errors.New("geoclash 未运行")

// geoclashClient 访问 geoclash 本地 HTTP 服务。
type geoclashClient struct {
	base string
	hc   *http.Client
}

func newGeoclashClient(base string) *geoclashClient {
	return &geoclashClient{
		base: base,
		// 本地服务不能走系统代理
		hc: &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: requestTimeout},
	}
}

// do 发送请求并返回响应体；连接失败时返回 ErrOffline，HTTP 错误时返回 geoclash 给出的错误信息。
func (c *geoclashClient) do(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if method != http.MethodGet {
		req.Header.Set(controlHeader, "1")
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrOffline, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return nil, fmt.Errorf("HTTP %d：%s", resp.StatusCode, e.Error)
	}
	return data, nil
}

// island 返回 /api/island 的原始 JSON。
func (c *geoclashClient) island(ctx context.Context) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/island", nil)
}

// selectMember 切换分组；member 为空表示解除 url-test / fallback 组的固定。
func (c *geoclashClient) selectMember(ctx context.Context, group, member string) error {
	_, err := c.do(ctx, http.MethodPost, "/api/select", map[string]string{"group": group, "member": member})
	return err
}

// exitCheck 请求立即重测当前节点出口。
func (c *geoclashClient) exitCheck(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, "/api/exit-check", nil)
	return err
}

// refresh 请求立即执行一轮完整检测。
func (c *geoclashClient) refresh(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, "/api/refresh", nil)
	return err
}
