#!/usr/bin/env bash
# Pin 构建脚本。依赖相邻仓 ../gox-core 与 ../gox-backend。
# 标准布局：GX 真源在 cmd/pin/*.gx + 手写 .go；gox dist 把整个项目镜像到 gxdist/；
# 最终可分发产物统一输出到 dist/。
set -euo pipefail
cd "$(dirname "$0")"

export GOTOOLCHAIN=auto
export GOSUMDB=sum.golang.org
export GOWORK=off
export CGO_ENABLED=1
export GOFLAGS="${GOFLAGS:--mod=mod}"

DIST=dist
GXDIST=gxdist
mkdir -p "$DIST"

# 1) 构建 gox 编译器（GX → Go）。可用 GOX_BIN 注入已编好的编译器。
if [ -n "${GOX_BIN:-}" ]; then
  GOX="$GOX_BIN"
else
  (cd ../gox-core && go build -o /tmp/gox-pin ./cmd/gox)
  GOX=/tmp/gox-pin
fi

# 2) gox dist 镜像（转译 .gx → .go，同时镜像手写 .go 与 internal/pin 子包）。
#    会把 go.mod 的相对 replace 重写为相对 gxdist 的路径，源码树保持纯净。
"$GOX" dist . -out "$GXDIST"

# 3) 在 gxdist 镜像里编译可执行文件。
#    -a 强制重编：cgo 链接的 Rust 静态库内容变化时 Go 构建缓存只按 #cgo
#    字符串判断依赖，不感知 .a 内容变化，可能复用旧链接产物。
GOOS_T="${GOOS:-$(go env GOOS 2>/dev/null || echo linux)}"
if [ "$GOOS_T" = "windows" ]; then
  OUT=pin.exe
  LDFLAGS="-s -w -H=windowsgui"
else
  OUT=pin
  LDFLAGS="-s -w"
fi

# Windows 版本资源 + UAC manifest：补齐 PE 的 VERSIONINFO（产品名/版本/描述）
# 与 asInvoker/supportedOS 清单。无资源信息的裸 exe 更易被杀软 QVM 启发式
# 误判为木马；资源注入是零成本的毒评优化。须在 go build 前生成 .syso。
# windres 缺失或失败时跳过，不阻塞构建。
if [ "$GOOS_T" = "windows" ]; then
  WR="$(command -v x86_64-w64-mingw32-windres || command -v windres || true)"
  if [ -n "$WR" ]; then
    VER="${PIN_VERSION:-0.2.1}"
    VER="${VER#v}"
    # SxS 校验：assemblyIdentity version 必须恰好四段（真机 Windows 严格校验，
    # 非法即报"并行配置不正确"拒绝启动；模板里不再补 .0，统一在此拼齐）
    # 补齐到恰好四段（0.2.6 → 0.2.6.0；纯数字如 20 → 20.0.0.0）
    while [ "${VER//[^.]/}" != "..." ]; do VER="$VER.0"; done
    MANIFEST="pin_version.manifest"
    RCFILE="pin_version.rc"
    sed "s/@VERSION@/${VER}/g" cmd/pin/manifest_windows.xml.in > "$MANIFEST"
    # 失败防护：版本号非法时直接中止构建而非产出坏 exe
    grep -qE 'version="[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+"' "$MANIFEST" || {
      echo "FATAL: manifest 版本号非法: $(grep -oE 'version="[^"]*"' "$MANIFEST")"; exit 1; }
    sed -e "s/@VERSION_CSV@/${VER//./,}/g" \
        -e "s/@VERSION@/${VER}/g" \
        -e "s|@MANIFEST@|${MANIFEST}|g" \
        cmd/pin/version_windows.rc.in > "$RCFILE"
    if "$WR" -c 65001 -o "$GXDIST/cmd/pin/pin_version.syso" "$RCFILE"; then
      echo "版本资源注入: VERSIONINFO=${VER} + UAC manifest"
    else
      rm -f "$GXDIST/cmd/pin/pin_version.syso"
      echo "WARN: windres 资源编译失败，跳过（不影响构建）"
    fi
    rm -f "$MANIFEST" "$RCFILE"
  else
    echo "WARN: 未找到 windres，跳过版本资源注入"
  fi
fi

(
  cd "$GXDIST"
  if [ "$GOOS_T" = "windows" ] && command -v garble >/dev/null 2>&1; then
    # garble 混淆：破坏 Go 符号/路径指纹，缓解杀软（银狐家族）按 Go 家族
    # 特征误判。仅 -tiny：符号表与调试信息打乱，不加密字符串（-literals
    # 会把数据段变高熵随机字节，压缩率崩坏、体积翻倍，指纹收益边际有限）。
    # 版本资源 .syso 与 cgo 静态库链接均不受影响（已实测）。
    echo "garble 混淆构建（-tiny）"
    garble -tiny build -ldflags="$LDFLAGS" -o "../$DIST/$OUT" ./cmd/pin
  else
    if [ "$GOOS_T" = "windows" ]; then
      echo "WARN: 未安装 garble，Windows 版跳过混淆（go build 直出）"
    fi
    go build -a -ldflags="$LDFLAGS" -o "../$DIST/$OUT" ./cmd/pin
  fi
)

# Windows GUI 子系统：cgo 外部链接不会给 gcc 传 --subsystem，
# 后处理把 PE Optional Header 的 Subsystem 2(CONSOLE) → 3(WINDOWS_GUI)。
if [ "$GOOS_T" = "windows" ]; then
python3 - "$DIST/$OUT" <<'PY'
import struct, sys
p = sys.argv[1]
d = bytearray(open(p, 'rb').read())
pe = struct.unpack_from('<I', d, 0x3c)[0]
sub = pe + 0x5c
if struct.unpack_from('<H', d, sub)[0] == 2:
    struct.pack_into('<H', d, sub, 3)
    open(p, 'wb').write(d)
    print('PE subsystem -> WINDOWS_GUI')
PY
fi

echo "构建完成：$DIST/$OUT ($(du -h "$DIST/$OUT" | cut -f1))"
echo "源码镜像：$GXDIST/（gox dist 生成，可独立 go build）"
