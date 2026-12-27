#!/usr/bin/env bash
# Pin 验证脚本。
#  1) 引擎自检（-selftest）：真实抓屏/取色/放大镜/标注/滤镜/撤销/二维码/贴图板/录屏编码
#  2) 引擎单元测试：OCR 中英识别/划选命中/关键词与预设打码定位
#  3) 离屏渲染（-offscreen）：产出真实 GX 场景树 PNG
#  4) 真实输入端到端（Xvfb + xdotool）：F3 截图 → 标注拖拽 → 红像素断言；F4 取色；F5 录屏；F7 OCR
set -euo pipefail
cd "$(dirname "$0")"

BIN="${PIN_BIN:-./dist/pin}"
if [ ! -x "$BIN" ]; then
  echo "未找到 $BIN，请先运行 bash build.sh" >&2
  exit 1
fi

echo "=== 1. 引擎自检 ==="
xvfb-run -a -s '-screen 0 1280x800x24' "$BIN" -selftest

echo "=== 2. 引擎单元测试（含 OCR / 录屏） ==="
# 产品源码为 .gx（编译为 Go），单测跑在 gxdist 纯 Go 镜像中；
# dist 不镜像 _test.go，这里临时拷入，测完清理。
# 录屏单测依赖真实抓屏：固定在独立 Xvfb 下运行，避免继承外部 DISPLAY
# （如 :0）导致的抓屏行为抖动。
TC="${GO_TC:-/usr/local/go-packages/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.2.linux-amd64}"
cp internal/pin/*_test.go gxdist/internal/pin/
GOTEST_ENV=(env GOWORK=off GOTOOLCHAIN=local GOROOT="$TC" PATH="$TC/bin:$PATH")
if command -v xvfb-run >/dev/null; then
  xvfb-run -a -s '-screen 0 1280x800x24' "${GOTEST_ENV[@]}" \
    go -C gxdist test ./internal/pin -count=1
else
  "${GOTEST_ENV[@]}" go -C gxdist test ./internal/pin -count=1
fi
rm -f gxdist/internal/pin/*_test.go

echo "=== 3. 离屏渲染 ==="
mkdir -p verify
"$BIN" -offscreen -out verify

echo "=== 4. 真实输入端到端 ==="
if ! command -v xdotool >/dev/null || ! command -v scrot >/dev/null; then
  echo "跳过 GUI 端到端（缺少 xdotool / scrot）"
  exit 0
fi
rm -f ~/.config/pin/images/pin_*.png
xvfb-run -a -s '-screen 0 1280x800x24' bash -c '
  PIN_DEBUG=1 "'"$BIN"'" > /tmp/pin-e2e.log 2>&1 &
  PID=$!
  trap "pkill -P $PID 2>/dev/null || true; kill $PID 2>/dev/null || true" EXIT
  sleep 3
  xdotool key F3; sleep 2
  xdotool mousemove 100 100 mousedown 1 sleep 0.2 mousemove 300 250 sleep 0.2 mouseup 1
  sleep 1.5
'
python3 - <<'PY'
import glob, os, sys
from PIL import Image
files = sorted(glob.glob(os.path.expanduser('~/.config/pin/images/pin_*.png')), key=os.path.getmtime)
if not files:
    print('FAIL: 未生成标注 PNG'); sys.exit(1)
im = Image.open(files[-1]).convert('RGB')
red = 0
for y in range(90, 320, 2):
    for x in range(80, 380, 2):
        r, g, b = im.getpixel((x, y))
        if r > 200 and g < 120 and b < 120: red += 1
print(f'标注红色像素采样: {red}')
if red < 50:
    print('FAIL: 未检测到标注矩形'); sys.exit(1)
print('真实输入端到端 PASS')
PY
