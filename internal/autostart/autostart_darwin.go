//go:build darwin

package autostart

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// label 返回自启条目的 launchd label；geoclash 本体沿用早期版本的 label，升级后不会留下重复条目。
func label(name string) string {
	if name == NameService {
		return "com.geoclash.agent"
	}
	return "com.geoclash." + strings.TrimPrefix(name, "geoclash-")
}

func plistPath(name string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label(name)+".plist")
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// Install 写入 LaunchAgent 并通过 launchctl 启动。KeepAlive 只在异常退出时重启，正常退出（stop、托盘退出）不会被拉起。
func Install(s Spec) (managed bool, err error) {
	var args strings.Builder
	for _, a := range append([]string{s.Exe}, s.Args...) {
		fmt.Fprintf(&args, "\n    <string>%s</string>", html.EscapeString(a))
	}
	processType := "Background"
	if s.GUI {
		processType = "Interactive"
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>%s
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ProcessType</key><string>%s</string>
</dict>
</plist>
`, label(s.Name), args.String(), processType)
	p := plistPath(s.Name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(p, []byte(plist), 0o644); err != nil {
		return false, err
	}
	_ = exec.Command("launchctl", "bootout", domain()+"/"+label(s.Name)).Run()
	if out, err := exec.Command("launchctl", "bootstrap", domain(), p).CombinedOutput(); err != nil {
		return false, fmt.Errorf("launchctl bootstrap 失败：%v %s", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// Uninstall 卸载 LaunchAgent 并删除 plist；不存在时不报错。
func Uninstall(name string) error {
	_ = exec.Command("launchctl", "bootout", domain()+"/"+label(name)).Run()
	if err := os.Remove(plistPath(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Status 返回是否已安装。
func Status(name string) (bool, string) {
	if _, err := os.Stat(plistPath(name)); err != nil {
		return false, ""
	}
	return true, plistPath(name)
}
