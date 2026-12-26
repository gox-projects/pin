# Pin — PixPin 类桌面截图 / 标注 / 贴图 / 取色 / 二维码 / OCR / 录屏工具

基于 **GX 语言 + gox-core + gox-backend** 实现的离线桌面工具，覆盖 PixPin 的核心能力链：**采集桌面已有像素与全局输入 → 编辑 → 识别（OCR / 二维码）→ 录制 → 贴图**。

## 功能清单

| 能力 | 入口 | 实现 |
|---|---|---|
| 框选截图 | `F1` / 「框选截图」 | 全屏透明覆盖层拖拽 → 物理坐标抓屏 → 标注窗口 |
| 窗口截图 | `F2` / 「窗口截图」 | 顶层窗口枚举 + 按窗口 ID 抓取（Win32 PrintWindow / macOS CoreGraphics / X11） |
| 全屏截图 | `F3` / 「全屏截图」 | 主屏 RGBA 抓取 + PNG 编码 + 历史 |
| 剪贴板贴图 | 「剪贴板贴图」 | 读取系统剪贴板 PNG 并直接贴图 |
| 几何标注 | 标注窗口拖拽 | 矩形 / 椭圆 / 直线 / 箭头 / 画笔，颜色与笔宽可选 |
| 图像滤镜 | 标注窗口拖拽 | 马赛克 / 模糊 / 聚光灯，撤销 / 重做 |
| 屏幕取色 | `F4` / 「取色」 | HEX / RGB / HSL / HSV，像素放大镜，自动复制 HEX |
| OCR 文字识别 | `F7` / 右栏「识别文字」 | 离线中英识别（行/词级 bbox + 置信度）、语言切换、分行点击复制、全文复制、标注窗口「划选文字 OCR」拖框复制 |
| 敏感词自动打码 | 右栏「敏感词自动打码」 | 手机号 / 身份证 / 银行卡 / 邮箱一键打码 + 自定义关键词打码，基于 OCR 词框定位 → 马赛克滤镜 |
| 二维码 | 右栏「识别 / 生成」 | 一图多码识别 + 文本生成二维码（gozxing） |
| 录屏编码 | `F5` / 「开始录制」 | MP4 / GIF / WebP，区域与帧率可配（ffmpeg 编排） |
| 桌面贴图 | `F6` / 「贴图到桌面」 | 透明无边框置顶 + 区域级鼠标穿透 + 拖拽移动 + Z 序 / 对齐 / 历史恢复 |
| 保存 / 复制 | 左栏按钮 / 标注窗 `Ctrl+S` | PNG 落盘 + 系统剪贴板图片 |

> OCR 走各平台系统原生引擎，不随包分发模型：macOS 用 Vision `VNRecognizeTextRequest`、Windows 用 `Windows.Media.Ocr` WinRT（均系统自带，中英日韩开箱可用）；Linux 调用本地 `tesseract`，中文需安装 `tesseract-ocr-chi-sim`（英文默认可用）。

## 架构

Rust 后端每个窗口创建独立 winit EventLoop，同进程开第二窗会 panic，因此本应用采用 **主进程 + 独立功能窗口进程**（与 PixPin 形态一致）：

```
pin (main)      常驻桌面小工具条（置顶无边框胶囊：截/窗/贴/文/录/色/设）
                + 全局输入（F1–F7 热键 / F4 取色）+ 托盘
 ├─ pin -mode=settings  设置面板（完整功能页，由工具条「设」拉起）
 ├─ pin -mode=overlay   全屏框选覆盖层，拖拽结果写 JSON 后退出
 ├─ pin -mode=editor    标注编辑器，自带悬浮工具条，编辑结果写回 PNG
 └─ pin -mode=pin       桌面贴图窗口，置顶 / 穿透 / 拖拽
```

- **GX 真源**：`cmd/pin/*.gx`（界面与响应式信号）
- **手写 Go**：`cmd/pin/bridge.go`（信号桥、动作派发、自检）、`windows.go`（多进程窗口与真实输入）、`toolbar.go`（工具条几何与动作）、`editorbar.go`（编辑器工具条几何与动作）、`tray_*.go`
- **核心引擎**：`internal/pin/`（采集 / 标注滤镜 / 取色放大镜 / OCR / 二维码 / 录屏 / 贴图板 / 全局输入），全部基于 gox-backend 真实能力

## 构建与验证

依赖相邻仓 `../gox-core` 与 `../gox-backend`，以及 `rust-prebuilt` 静态库落位到 `../gox-backend/rust/rust/target/release/libgxbackend_rust.a`。

```bash
bash build.sh    # gox dist → gxdist/ → dist/pin
bash test.sh     # 引擎自检 + 离屏渲染 + Xvfb/xdotool 真实输入端到端
```

运行：

```bash
./dist/pin               # 常驻桌面工具条（默认）
./dist/pin -mode=settings # 设置面板
./dist/pin -selftest     # 真实显示服务下的引擎逐项自检
./dist/pin -offscreen -out verify   # 离屏渲染设置面板 PNG
```

`PIN_DEBUG=1` 打开事件与动作日志。

## 平台权限

- **macOS**：抓屏需 TCC「屏幕录制」授权，全局输入需「辅助功能」授权
- **Linux**：需 X11（抓屏 libX11、全局输入 libXtst）、ffmpeg（录屏）、托盘可选 `libayatana-appindicator3`；OCR 需 `tesseract`（英文），中文另需 `tesseract-ocr-chi-sim`
- **Windows**：无需额外授权；录制依赖 ffmpeg
