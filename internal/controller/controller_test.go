package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// newTestClient 启动一个模拟内核并返回指向它的客户端。
func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMode(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/configs" {
			t.Errorf("请求 = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer s3cret" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"mode":"Global","port":0}`))
	})
	mode, err := c.Mode(context.Background())
	if err != nil || mode != ModeGlobal {
		t.Fatalf("Mode() = %q, %v", mode, err)
	}
}

func TestDelay(t *testing.T) {
	tests := []struct {
		name        string
		timeout     time.Duration
		status      int
		body        string
		wantTimeout string
		want        int
		wantErr     bool
	}{
		{"正常", 5 * time.Second, http.StatusOK, `{"delay":123}`, "5000", 123, false},
		{"超时上限", time.Minute, http.StatusOK, `{"delay":1}`, "32767", 1, false},
		{"不可用", 5 * time.Second, http.StatusServiceUnavailable, `{"message":"An error occurred in the delay test"}`, "5000", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/proxies/🇺🇸 a|b/delay" {
					t.Errorf("path = %q", r.URL.Path)
				}
				if got := r.URL.Query().Get("timeout"); got != tt.wantTimeout {
					t.Errorf("timeout = %q，期望 %q", got, tt.wantTimeout)
				}
				if got := r.URL.Query().Get("url"); got != "https://example.com/204?x=1" {
					t.Errorf("url = %q", got)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			got, err := c.Delay(context.Background(), "🇺🇸 a|b", "https://example.com/204?x=1", tt.timeout)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("Delay() = %d, %v；期望 %d, wantErr=%v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestUnfix(t *testing.T) {
	called := false
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodDelete || r.URL.Path != "/proxies/🇯🇵 日本-实测" {
			t.Errorf("请求 = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.Unfix(context.Background(), "🇯🇵 日本-实测"); err != nil || !called {
		t.Fatalf("Unfix() err = %v, called = %v", err, called)
	}
}
