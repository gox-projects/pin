package main

// toolbar.go —— PixPin 式常驻桌面小工具条。
//
// 主进程不再渲染整页设置面板，而是一个置顶、无边框的小工具条胶囊：
//   shot(F1 框选) win(F2 窗口截图) clip(剪贴板贴图) ocr(F7 OCR)
//   rec(F5 录屏) pick(F4 取色) cfg(打开设置窗)
// 按钮全部为内嵌线性图标（tools/gen_icons.py 生成）。
// 几何由 Go 单一来源计算（tbItemsList），sig 下发给 GX 渲染，Go 侧命中测试共用同一份数据，
// 渲染与命中不可能错位。设置/历史等完整面板拆到 -mode=settings 子进程。

import (
	"os"
	"os/exec"
	"sync"

	"github.com/robertpanvip/gox-core/platform"
)

// ---- 工具条几何常量（GX 与命中测试共用）----

const (
	tbBtn  = 40 // 按钮边长
	tbGap  = 6  // 按钮间距
	tbPad  = 12 // 条内左右留白
	tbBarH = 58 // 窗口高
	tbBtnY = 9  // 按钮纵向起点（(58-40)/2）
)

// TbItem 工具条按钮。
type TbItem struct {
	ID   string
	Icon string // 24×24 网格 SVG 文本（矢量，经 widgets.icon 绘制）
	X    int    // 条内偏移（Go 计算，渲染与命中共用）
	W    int
}

// tbItemsList 计算条目布局，返回条宽与条目。
func tbItemsList() (int, []TbItem) {
	ids := []struct{ id, icon string }{
		{"shot", "shot"}, {"win", "win"}, {"clip", "clip"}, {"ocr", "ocr"},
		{"rec", "rec"}, {"pick", "pick"}, {"cfg", "cfg"},
	}
	x := tbPad
	items := make([]TbItem, 0, len(ids))
	for _, it := range ids {
		items = append(items, TbItem{ID: it.id, Icon: iconSVG(it.icon), X: x, W: tbBtn})
		x += tbBtn + tbGap
	}
	return x - tbGap + tbPad, items
}

// publishToolbar 把布局下发给 GX。
func publishToolbar() {
	_, items := tbItemsList()
	setTbItems(items)
}

// tbHitButton 判断窗口坐标是否落在按钮上（否则进入拖动区）。
func tbHitButton(x, y int) bool {
	_, items := tbItemsList()
	if y < tbBtnY || y > tbBtnY+tbBtn {
		return false
	}
	for _, it := range items {
		if x >= it.X && x <= it.X+it.W {
			return true
		}
	}
	return false
}

// TbAction 工具条按钮动作（GX onClick 调入）。
func TbAction(id string) {
	switch id {
	case "shot":
		debugf("toolbar: 框选截图")
		beginRegionSelect()
	case "win":
		debugf("toolbar: 窗口截图")
		shotWindowUnderCursor()
	case "clip":
		DoAction("shot_clipboard")
	case "ocr":
		DoAction("ocr_run")
	case "rec":
		toggleRecord()
	case "pick":
		armColorPicker()
	case "cfg":
		openSettingsWindow()
	default:
		debugf("toolbar: 未知动作 %s", id)
	}
}

// ---- 工具条拖动（全局输入屏幕坐标，避免窗口相对坐标反馈振荡）----

var tbDrag struct {
	mu         sync.Mutex
	active     bool
	offX, offY int
}

// tbDragStart 从光标当前位置与窗口位置计算拖动偏移。
func tbDragStart() {
	px, py, _, _, err := platform.WindowCtl.GetBounds()
	if err != nil {
		return
	}
	cx, cy := cursorPos()
	tbDrag.mu.Lock()
	tbDrag.active, tbDrag.offX, tbDrag.offY = true, px-cx, py-cy
	tbDrag.mu.Unlock()
	debugf("tb drag start win=(%d,%d) cursor=(%d,%d)", px, py, cx, cy)
}

// tbDragMove 拖动中：按屏幕坐标移动窗口；返回是否处于拖动。
func tbDragMove(cx, cy int) bool {
	tbDrag.mu.Lock()
	defer tbDrag.mu.Unlock()
	if !tbDrag.active {
		return false
	}
	if err := platform.WindowCtl.SetPosition(cx+tbDrag.offX, cy+tbDrag.offY); err != nil {
		debugf("tb drag SetPosition(%d,%d) 失败: %v", cx+tbDrag.offX, cy+tbDrag.offY, err)
	} else {
		px, py, _, _, _ := platform.WindowCtl.GetBounds()
		debugf("tb drag SetPosition(%d,%d) ok, bounds=(%d,%d)", cx+tbDrag.offX, cy+tbDrag.offY, px, py)
	}
	return true
}

// tbDragEnd 结束拖动。
func tbDragEnd() {
	tbDrag.mu.Lock()
	tbDrag.active = false
	tbDrag.mu.Unlock()
}

// ---- 设置窗子进程管理 ----

var (
	settingsMu  sync.Mutex
	settingsCmd *exec.Cmd
)

// settingsRunning 设置窗子进程是否仍在运行。
func settingsRunning() bool {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settingsCmd != nil && settingsCmd.Process != nil &&
		settingsCmd.ProcessState == nil
}

// openSettingsWindow 拉起设置窗子进程；已打开则前置（不做重复拉起）。
func openSettingsWindow() {
	settingsMu.Lock()
	alive := settingsCmd != nil && settingsCmd.Process != nil && settingsCmd.ProcessState == nil
	settingsMu.Unlock()
	if alive {
		debugf("toolbar: 设置窗已打开")
		return
	}
	cmd := exec.Command(selfBin(), "-mode=settings")
	settingsMu.Lock()
	settingsCmd = cmd
	settingsMu.Unlock()
	startDetached(cmd)
	debugf("toolbar: 已拉起设置窗")
}

var _ = os.Getenv
