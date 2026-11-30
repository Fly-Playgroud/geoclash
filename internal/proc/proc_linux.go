//go:build linux

package proc

import (
	"os"
	"strconv"
	"strings"
)

// commLen 是 Linux 进程名（/proc/<pid>/comm）的最大长度，超出部分被截断。
const commLen = 15

// image 返回进程名（可能被截断）；进程不存在时返回 false。直接读 /proc，不依赖 ps 的参数支持（如 busybox）。
func image(pid int) (string, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func matches(comm, base string) bool {
	return comm == base || len(comm) == commLen && strings.HasPrefix(base, comm)
}
