package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// defaultListen 与 geoclash 的默认 listen 一致；配置文件不存在或未填写时使用。
const defaultListen = "127.0.0.1:9876"

// resolveConfig 返回 geoclash 配置文件路径：优先使用 flagPath；否则与 geoclash 相同，
// 取程序所在目录的 config.yaml，不存在时取 ~/.geoclash/config.yaml。
func resolveConfig(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		p := filepath.Join(filepath.Dir(exe), "config.yaml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".geoclash", "config.yaml")
}

// baseURL 读取配置中的 listen 并返回 geoclash 本地服务的地址；配置文件不存在时使用默认地址。
func baseURL(configPath string) (string, error) {
	listen := defaultListen
	data, err := os.ReadFile(configPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	default:
		var c struct {
			Listen string `yaml:"listen"`
		}
		if err := yaml.Unmarshal(data, &c); err != nil {
			return "", fmt.Errorf("解析 %s 失败：%w", configPath, err)
		}
		if c.Listen != "" {
			listen = c.Listen
		}
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("listen 无效 %q：%w", listen, err)
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}
