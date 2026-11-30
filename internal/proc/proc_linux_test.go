//go:build linux

package proc

import "testing"

func TestMatchesTruncatedComm(t *testing.T) {
	tests := []struct {
		comm, base string
		want       bool
	}{
		{"geoclash-island", "geoclash-island", true},
		{"geoclash-island", "geoclash-island-extra", true}, // 恰好 15 个字符，视为截断
		{"geoclash-islan", "geoclash-island", false},       // 不足 15 个字符，不是截断
		{"geoclash", "geoclash-island", false},
	}
	for _, tt := range tests {
		if got := matches(tt.comm, tt.base); got != tt.want {
			t.Errorf("matches(%q, %q) = %v", tt.comm, tt.base, got)
		}
	}
}
