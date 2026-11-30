//go:build darwin

package proc

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// image 返回进程的可执行文件路径（ps 的 comm 在 macOS 上为完整路径）；进程不存在时返回 false。
func image(pid int) (string, bool) {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return "", false // ps 在进程不存在时以非 0 退出
	}
	return strings.TrimSpace(string(out)), true
}

func matches(img, base string) bool { return filepath.Base(img) == base }
