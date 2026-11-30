//go:build darwin && purego && !private_mac_apis

package main

// 缺少 private_mac_apis 时 Wails 不设置 WKWebView 透明，岛以外的窗口区域会显示为白色。
// 引用未定义的标识符使这种构建直接失败；请使用 -tags purego,private_mac_apis（见 scripts/build.sh）。
var _ = buildTagPrivateMacAPIsRequired
