#!/usr/bin/env bash
# 交叉编译 geoclash 的全部发布目标，并打包成发布用的压缩包，输出到 dist/。
# 用法：scripts/build.sh [版本号]，版本号默认取 git describe，失败时为 dev。
#
# 产物：
#   dist/geoclash-<os>-<arch>[.exe]          裸二进制（本地直接使用）
#   dist/geoclash-island-<os>-<arch>[.exe]   灵动岛（island/ 独立 module，Wails purego 后端，同样无 CGO）
#   dist/geoclash_<版本>_<os>_<arch>.tar.gz  macOS / Linux 发布包
#   dist/geoclash_<版本>_windows_<arch>.zip  Windows 发布包
#   dist/SHA256SUMS                          发布包校验和
#
# 发布包由 scripts/pack 生成：程序统一命名为 geoclash(.exe) / geoclash-island(.exe) 并带可执行权限，
# 附带中英文 README 与 LICENSE。
# 灵动岛依赖的 Wails v3 要求 Go 1.26，构建它时允许自动下载 island/go.mod 指定的工具链；主程序仍使用本地 Go。
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-$(git describe --tags --always 2>/dev/null || echo dev)}"
VERSION="${VERSION#v}"
TARGETS=(windows/amd64 windows/arm64 darwin/amd64 darwin/arm64 linux/amd64 linux/arm64)
# 灵动岛的构建 tag：purego 为无 CGO 后端，production 关闭调试，private_mac_apis 见下方构建处说明
ISLAND_TAGS="purego,production,private_mac_apis"
export GOTOOLCHAIN=local

# 只删除旧的构建产物：dist/ 中可能还放着配置与状态文件（数据默认保存在可执行文件所在目录）
mkdir -p dist && rm -f dist/geoclash-* dist/geoclash_* dist/SHA256SUMS

for t in "${TARGETS[@]}"; do
  os="${t%/*}" arch="${t#*/}"
  bin="dist/geoclash-${os}-${arch}"
  name="geoclash"
  ext="tar.gz"
  ldflags="-s -w -X main.version=${VERSION}"
  if [ "$os" = windows ]; then
    bin+=".exe"
    name+=".exe"
    ext="zip"
    # GUI 子系统：开机自启时不弹出控制台窗口；终端中运行时通过 AttachConsole 输出
    ldflags+=" -H=windowsgui"
  fi
  echo "building ${bin}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$bin" .

  island="dist/geoclash-island-${os}-${arch}"
  island_name="geoclash-island"
  island_ldflags="-s -w"
  if [ "$os" = windows ]; then
    island+=".exe"
    island_name+=".exe"
    island_ldflags+=" -H=windowsgui"
  fi
  echo "building ${island}"
  # 修复: 未启用 private_mac_apis 时 Wails 在 macOS 上不设置 WKWebView 透明（没有公开 API），
  # WebView 在整个窗口铺白色背景，岛的圆角外侧和展开 / 收起过程中岛以外的区域显示为白色。
  # 该 tag 通过 drawsBackground 私有 KVC 键关闭 WebView 背景，只影响 macOS（不能上架 App Store）
  (cd island && GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -tags "$ISLAND_TAGS" -ldflags "$island_ldflags" -o "../${island}" .)

  pkg="geoclash_${VERSION}_${os}_${arch}"
  go run ./scripts/pack "dist/${pkg}.${ext}" "$pkg" "${bin}:${name}" "${island}:${island_name}" \
    README.md README.zh-CN.md LICENSE
done

(cd dist && sha256sum geoclash_*.tar.gz geoclash_*.zip > SHA256SUMS)
ls -l dist
