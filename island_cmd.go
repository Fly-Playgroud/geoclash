package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"geoclash/internal/autostart"
	"geoclash/internal/proc"
)

// islandPIDFile 是灵动岛写入数据目录的 pid 文件名，供 stop / uninstall 停止进程。
const islandPIDFile = "island.pid"

// islandExeName 返回灵动岛的可执行文件名；程序名与自启条目名一致。
func islandExeName() string { return exeName(autostart.NameIsland) }

// islandPID 读取数据目录中的灵动岛 pid；文件不存在或内容无效时返回 0。
func islandPID(dataDir string) int {
	b, err := os.ReadFile(filepath.Join(dataDir, islandPIDFile))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return pid
}

// islandRunning 判断数据目录对应的灵动岛是否在运行。
func islandRunning(dataDir string) bool {
	pid := islandPID(dataDir)
	return pid > 0 && proc.Running(pid, islandExeName())
}

// stopIsland 停止数据目录对应的灵动岛；没有运行时什么都不做。
// 停止后删除 pid 文件：Windows 上进程被直接结束，灵动岛来不及自己清理。
func stopIsland(dataDir string) {
	pid := islandPID(dataDir)
	if pid == 0 {
		return
	}
	stopped, err := proc.Stop(pid, islandExeName())
	switch {
	case err != nil:
		fmt.Println("停止灵动岛失败：", err)
	case stopped:
		_ = os.Remove(filepath.Join(dataDir, islandPIDFile)) // 灵动岛已自行删除时文件不存在，忽略
		fmt.Println("已停止灵动岛")
	}
}

// installIsland 在 srcDir 中有灵动岛程序时，把它复制到 dataDir、注册开机自启并启动；没有时什么都不做。
// 灵动岛安装失败不影响 geoclash 本体，只打印提示。
func installIsland(srcDir, dataDir, configPath string) {
	src := filepath.Join(srcDir, islandExeName())
	if !fileExists(src) {
		return
	}
	stopIsland(dataDir)
	exe := filepath.Join(dataDir, islandExeName())
	if !samePath(src, exe) {
		if err := copyFileRetry(src, exe); err != nil {
			fmt.Println("复制灵动岛失败：", err)
			return
		}
	}
	spec := autostart.IslandSpec(exe, configPath)
	managed, err := autostart.Install(spec)
	if err != nil {
		fmt.Println("安装灵动岛开机自启失败：", err)
		return
	}
	if !managed {
		if err := autostart.Spawn(spec); err != nil {
			fmt.Println("启动灵动岛失败：", err)
			return
		}
	}
	_, detail := autostart.Status(autostart.NameIsland)
	fmt.Println("已安装灵动岛并启动：", detail)
}

// uninstallIsland 移除灵动岛的开机自启并停止进程。
func uninstallIsland(dataDir string) {
	installed, _ := autostart.Status(autostart.NameIsland)
	if err := autostart.Uninstall(autostart.NameIsland); err != nil {
		fmt.Println("移除灵动岛开机自启失败：", err)
	} else if installed {
		fmt.Println("已移除灵动岛开机自启")
	}
	stopIsland(dataDir)
}

// startIsland 在数据目录中有灵动岛程序且未运行时，在后台启动它。
func startIsland(dataDir, configPath string) {
	exe := filepath.Join(dataDir, islandExeName())
	if !fileExists(exe) || islandRunning(dataDir) {
		return
	}
	if err := autostart.Spawn(autostart.IslandSpec(exe, configPath)); err != nil {
		fmt.Println("启动灵动岛失败：", err)
		return
	}
	fmt.Println("已启动灵动岛")
}

// printIslandStatus 输出灵动岛的自启与运行状态；没有安装灵动岛时不输出。
func printIslandStatus(dataDir string) {
	installed, detail := autostart.Status(autostart.NameIsland)
	if !installed && !fileExists(filepath.Join(dataDir, islandExeName())) {
		return
	}
	state := "未运行"
	if islandRunning(dataDir) {
		state = "运行中"
	}
	if installed {
		fmt.Printf("灵动岛：%s，开机自启已安装 — %s\n", state, detail)
	} else {
		fmt.Printf("灵动岛：%s，开机自启未安装\n", state)
	}
}
