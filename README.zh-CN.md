# geoclash

[English](README.md) | 简体中文

定期实测 Clash 节点的**出口**归属地，按实际国家生成分组，并接入 Clash Verge Rev / mihomo。原有分组默认跟随实测分组，组内自动选择节点。

设计说明见 [docs/design.md](docs/design.md)。

## 快速开始

```bash
# 1. 查看自动发现的 Clash 环境，以及哪些分组会被挂接
geoclash discover

# 2. 安装开机自启并在后台启动（首次运行会生成默认配置）
geoclash install

# 3. 查看状态，或打开 http://127.0.0.1:9876/
geoclash status
```

默认配置下不需要填写任何内容：

- 自动读取 Clash Verge Rev 当前激活的订阅。
- 每 6 小时完整检测一次，按实测国家生成「🇺🇸 美国-实测」等分组，以及「🌍 实测国家」选择组。
- 监视 Clash 当前订阅文件：更新或切换订阅后约半分钟内，只检测新增节点、移除已删除节点。
- 自动写入 Verge 全局扩展脚本中的 geoclash 区块（与已有脚本串联，写入前备份为 `Script.js.geoclash.bak`）。
- 分组集合或分组类型变化时热重载内核；代理型分组首次挂接时自动切换到「🌍 实测国家」一次。
- 国家组默认按延迟自动选择节点（`url-test`）。设置 `group-type: select` 后只接受手动选择，选中的节点失效也不会自动切换；也可以设为 `fallback`。
- 节点出口城市或 IP 变化导致改名后，你在国家组中选中或固定的节点会迁移到新名字上。

全新安装时，需要等第一轮检测完成（约 1 分钟）才会接入 Clash，`install` 加 `--wait` 可以等到接入完成再返回。升级、重启、开机自启时会先用上次的检测结果立即接入。

## 灵动岛

`geoclash-island`（随发布包提供）是常驻屏幕顶部的灵动岛浮窗；在带刘海的 MacBook 上会与刘海融为一体。

- **收起**：当前出口国家、延迟、状态点（绿：正常；黄：检测中；红：异常 / geoclash 未运行）。
- **悬停展开**：出口 IP 与城市、选择链、最近 12 次出口实测（IP 变化处高亮）、检测进度、切换「🌍 实测国家」的国家按钮、当前分组的节点选择（固定节点或恢复自动）、重测出口 / 立即检测 / 打开状态页。
- 出口 IP 变化或一轮检测完成时，会自动展开几秒提示。

「当前节点」跟随 Clash 模式解析：global 模式从 `GLOBAL` 开始，rule 模式从订阅的第一个 select 分组（或 `exit-check.group`）开始。geoclash 每 5 分钟实测一次该节点的出口，节点变化时立即实测：

```yaml
exit-check:
  interval: 5m   # 0 关闭
  group: ""      # rule 模式下的起点分组；留空自动选择订阅的第一个 select 分组
```

`geoclash-island` 与 `geoclash` 放在同一目录时，`geoclash install` 会一并安装并开机自启；`start`、`stop`、`status`、`uninstall` 也会一并处理。退出请使用托盘图标。灵动岛是独立进程，通过本地 HTTP 端口访问 geoclash，不运行它不影响 geoclash 本身。

运行依赖：macOS 无；Windows 需要 WebView2（Windows 10/11 自带）；Linux 需要 GTK 4 与 WebKitGTK 6.0（Debian 12 / Ubuntu 24.04 及以上）。Linux 上能否置顶取决于窗口管理器，Wayland 下无法定位窗口。

## 命令

| 命令 | 说明 |
|---|---|
| `geoclash run` | 前台运行（默认命令） |
| `geoclash install [--here] [--wait]` | 复制程序到 `~/.geoclash/` 并开机自启、后台启动（有灵动岛时一并安装）；`--here` 留在当前位置，`--wait` 等实测分组接入 Clash 后再返回 |
| `geoclash uninstall` | 移除开机自启、停止进程（含灵动岛）、移除 Verge 脚本中的 geoclash 区块 |
| `geoclash start [--wait]` / `stop` | 在后台启动 / 停止（含灵动岛） |
| `geoclash status` | 运行状态、自启状态、上一轮检测摘要 |
| `geoclash refresh` | 立即检测一轮 |
| `geoclash reset-switch [组名…] [--all-profiles]` | 清除切换记录，重新执行一次「首次自动切换」 |
| `geoclash script` | 输出 geoclash 脚本区块（非 Verge 环境手动使用） |
| `geoclash discover` | 打印自动发现结果与挂接预览 |

通用参数：`-c <配置文件>`、`-log <日志文件>`。

## 文件位置

配置（`config.yaml`）、状态（`state.json`）和日志（`geoclash.log`）**始终与程序放在同一目录**。

- 默认位置是用户主目录下的 `.geoclash/`（Windows、macOS、Linux 一致）：`geoclash install` 会把程序复制到这里并从这里开机自启。
- 想放在其他目录：把程序放过去，执行 `geoclash install --here`。
- 程序所在目录不可写时（如 `/usr/local/bin`），数据存放在 `~/.geoclash/`。

## 构建

geoclash 需要 Go 1.23 或更高版本；灵动岛（`island/`，基于 Wails v3 的独立 Go module）需要 Go 1.26，`scripts/build.sh` 会自动下载对应工具链。两者都不需要 CGO：灵动岛使用 Wails 的 purego 后端，全部平台可在一台机器上交叉编译。灵动岛构建时带 `private_mac_apis` tag，通过 WebKit 私有键让 macOS 上的 WebView 背景透明（不上架 Mac App Store 即可使用）；用 `go run` 运行时也要带同样的 tag，否则 macOS 上灵动岛背景是白色。

```bash
go test ./...
(cd island && CGO_ENABLED=0 go test -tags purego,private_mac_apis ./...)
scripts/build.sh           # 版本号取自 git describe；也可以手动指定，如 scripts/build.sh 0.2.0
                           # 输出 6 个平台的二进制和发布包到 dist/
```

发布由 GitHub Actions 完成：推送 `v*` tag 后自动运行测试、构建并打包全部平台，创建 GitHub Release 并上传压缩包与 `SHA256SUMS`。

## 注意事项

- Clash 的 `find-process-mode` 不能为 `off`，否则 geoclash 的检测流量会被 TUN 再代理一层，测出的出口不正确。
- 实测分组中的节点是订阅节点的副本，名称形如 `🇺🇸 洛杉矶 .23.7 | 日本07`；原节点仍保留在订阅自带的分组中。

## 许可证

[MIT](LICENSE)
