//go:build darwin

package autostart

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	unloadTimeout  = 10 * time.Second
	unloadInterval = 100 * time.Millisecond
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

// target 返回 launchctl 使用的服务标识 gui/<uid>/<label>。
func target(name string) string { return domain() + "/" + label(name) }

// loaded 判断 launchd 当前域中是否仍有该服务。
func loaded(name string) bool {
	return exec.Command("launchctl", "print", target(name)).Run() == nil
}

// waitUntil 每隔 interval 检查一次 cond，直到返回 true 或超过 timeout；返回最后一次检查的结果。
func waitUntil(cond func() bool, timeout, interval time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(interval)
	}
	return true
}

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
	// 服务未加载时 bootout 必然失败，属于预期情况；其输出只在等待卸载超时时用于说明原因
	bootout, _ := exec.Command("launchctl", "bootout", target(s.Name)).CombinedOutput()
	// 修复: bootout 返回时 launchd 可能仍在拆除服务（旧进程尚未退出），紧接着 bootstrap 会报
	// "5: Input/output error"；等服务从域中消失后再 bootstrap
	if !waitUntil(func() bool { return !loaded(s.Name) }, unloadTimeout, unloadInterval) {
		return false, fmt.Errorf("等待 launchd 卸载 %s 超时（%s），bootout 输出：%s",
			label(s.Name), unloadTimeout, strings.TrimSpace(string(bootout)))
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain(), p).CombinedOutput(); err != nil {
		return false, fmt.Errorf("launchctl bootstrap 失败：%v %s", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// Uninstall 卸载 LaunchAgent 并删除 plist；不存在时不报错。
func Uninstall(name string) error {
	_ = exec.Command("launchctl", "bootout", target(name)).Run()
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
