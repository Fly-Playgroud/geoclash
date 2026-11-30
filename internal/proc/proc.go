// Package proc 按 pid 识别并停止进程。识别时核对程序名，防止 pid 被其他进程复用后误停。
package proc

import (
	"fmt"
	"path/filepath"
)

// Running 判断 pid 对应的进程是否在运行且确实是程序 exe（按文件名比较）。
func Running(pid int, exe string) bool {
	img, ok := image(pid)
	return ok && matches(img, filepath.Base(exe))
}

// Stop 在 pid 对应的进程确实是 exe 时让它退出（Unix 发送 SIGTERM，Windows 结束进程）；
// 进程不存在或不是 exe 时返回 false。
func Stop(pid int, exe string) (bool, error) {
	if !Running(pid, exe) {
		return false, nil
	}
	if err := terminate(pid); err != nil {
		return false, fmt.Errorf("停止进程 %d 失败：%w", pid, err)
	}
	return true, nil
}
