//go:build windows

package proc

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// image 返回进程的可执行文件完整路径；进程不存在或无权查询时返回 false。
func image(pid int) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

// matches 比较文件名；Windows 文件名不区分大小写。
func matches(img, base string) bool { return strings.EqualFold(filepath.Base(img), base) }

// terminate 结束进程（Windows 没有 SIGTERM）。
func terminate(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
