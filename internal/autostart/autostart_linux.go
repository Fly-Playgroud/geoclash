//go:build linux

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func configHome() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

// unitName 返回自启条目的 systemd unit 名；geoclash 本体为 geoclash.service，与早期版本一致。
func unitName(name string) string { return name + ".service" }

func unitPath(name string) string {
	return filepath.Join(configHome(), "systemd", "user", unitName(name))
}

func desktopPath(name string) string {
	return filepath.Join(configHome(), "autostart", name+".desktop")
}

func hasSystemd() bool {
	return exec.Command("systemctl", "--user", "show-environment").Run() == nil
}

// shellQuote 按 systemd / desktop 文件的规则给参数加引号。
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func cmdline(s Spec) string {
	parts := []string{shellQuote(s.Exe)}
	for _, a := range s.Args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

// Install 优先使用 systemd user unit（由 systemd 启动并在异常退出时重启）；没有 systemd 时写入 XDG autostart。
// 图形程序一律写入 XDG autostart：systemd user service 拿不到图形会话的 DISPLAY / WAYLAND_DISPLAY。
func Install(s Spec) (managed bool, err error) {
	if !s.GUI && hasSystemd() {
		return true, installSystemd(s)
	}
	return false, installDesktop(s)
}

// installSystemd 写入 systemd user unit 并启用、（重新）启动。
func installSystemd(s Spec) error {
	unit := fmt.Sprintf(`[Unit]
Description=geoclash - 按实测归属地为 Clash 节点分组
After=network-online.target

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=10

[Install]
WantedBy=default.target
`, cmdline(s))
	if err := writeFile(unitPath(s.Name), unit); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unitName(s.Name)}, {"restart", unitName(s.Name)}} {
		if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl --user %s 失败：%v %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// installDesktop 写入 XDG autostart 文件，登录图形会话时启动；不会立即启动进程。
func installDesktop(s Spec) error {
	desktop := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Exec=%s
X-GNOME-Autostart-enabled=true
NoDisplay=true
`, s.Name, cmdline(s))
	return writeFile(desktopPath(s.Name), desktop)
}

// writeFile 创建父目录并写入文件。
func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// Uninstall 移除 systemd unit 或 XDG autostart 文件；不存在时不报错。
func Uninstall(name string) error {
	if _, err := os.Stat(unitPath(name)); err == nil {
		_ = exec.Command("systemctl", "--user", "disable", "--now", unitName(name)).Run()
		if err := os.Remove(unitPath(name)); err != nil {
			return err
		}
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	if err := os.Remove(desktopPath(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Status 返回是否已安装。
func Status(name string) (bool, string) {
	for _, p := range []string{unitPath(name), desktopPath(name)} {
		if _, err := os.Stat(p); err == nil {
			return true, p
		}
	}
	return false, ""
}
