// Package autostart 实现用户级开机自启（不需要管理员 / root 权限），以及在后台启动进程。
// 支持多个自启条目：geoclash 本体与灵动岛各自独立安装、移除。
package autostart

import (
	"os"
	"os/exec"
)

// 自启条目名称。决定 launchd label、systemd unit、注册表 Run 值名与 desktop 文件名。
const (
	NameService = "geoclash"
	NameIsland  = "geoclash-island"
)

// Spec 描述一个自启条目。
type Spec struct {
	Name string   // NameService 或 NameIsland
	Exe  string   // 可执行文件（自启副本）
	Args []string // 命令行参数
	GUI  bool     // 图形程序：需要在图形会话中启动（Linux 写 XDG autostart，macOS 标记为交互进程）
}

// ServiceSpec 返回 geoclash 本体（run 子命令）的自启条目。
func ServiceSpec(exe, config, log string) Spec {
	return Spec{Name: NameService, Exe: exe, Args: []string{"run", "-c", config, "-log", log}}
}

// IslandSpec 返回灵动岛的自启条目；config 为 geoclash 的配置文件，灵动岛从中读取服务地址。
func IslandSpec(exe, config string) Spec {
	return Spec{Name: NameIsland, Exe: exe, Args: []string{"-c", config}, GUI: true}
}

// Spawn 在后台启动进程，并与当前终端脱离。
func Spawn(s Spec) error {
	cmd := exec.Command(s.Exe, s.Args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
