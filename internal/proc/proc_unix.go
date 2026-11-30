//go:build !windows

package proc

import (
	"os"
	"syscall"
)

// terminate 发送 SIGTERM，让进程正常退出（退出码 0，launchd / systemd 不会拉起）。
func terminate(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Signal(syscall.SIGTERM)
}
