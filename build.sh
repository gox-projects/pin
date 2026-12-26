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
(
  cd "$GXDIST"
  go build -a -ldflags="$LDFLAGS" -o "../$DIST/$OUT" ./cmd/pin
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
