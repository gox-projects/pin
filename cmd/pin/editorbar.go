// editorbar.go —— 标注窗 PixPin 式悬浮工具条。
// 几何（工具条/弹出面板/图片区）全部由本文件计算并经 sig 下发，
// GX 只按 sig 渲染；命中测试与布局共用同一份数据，杜绝两边不一致。

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	rb "github.com/gox-projects/gox-backend/rust/go"
	"github.com/gox-projects/pin/internal/pin"
	"github.com/robertpanvip/gox-core/platform"
)

// editorImagePath 当前标注的落盘 PNG 路径（runEditor 设置）。
var editorImagePath string

const (
	barBtnW     = 34  // 普通按钮宽
	barBtnSepW  = 9   // 分隔条宽
	barGap      = 4   // 按钮间距
	barPadH     = 10  // 工具条左右内边距
	barHeight   = 44  // 工具条高度
	barMargin   = 12  // 工具条距窗口底边
	panelWidth  = 264 // 弹出面板宽
	panelHeight = 178 // 弹出面板高
)

// BarItem 工具条条目：btn 普通按钮 / sep 分隔条。
type BarItem struct {
	ID   string
	Kind string
	Icon string // 24×24 网格 SVG 文本（矢量，经 widgets.icon 绘制）
	X    int    // 条内偏移（由 Go 计算，渲染与命中测试共用）
	W    int
}

// barItemsList 工具条条目定义（PixPin 式：工具 | 撤销重做 | 面板 | 动作）。
func barItemsList() []BarItem {
	mk := func(id, icon string) BarItem { return BarItem{ID: id, Kind: "btn", Icon: iconSVG(icon), W: barBtnW} }
	sep := BarItem{Kind: "sep", W: barBtnSepW}
	return []BarItem{
		mk("tool_rect", "rect"), mk("tool_ellipse", "ellipse"), mk("tool_arrow", "arrow"), mk("tool_pen", "pen"),
		mk("tool_mosaic", "mosaic"), mk("tool_blur", "blur"), mk("tool_ocr_select", "text"),
		sep,
		mk("undo", "undo"), mk("redo", "redo"),
		sep,
		mk("panel_color", "palette"), mk("panel_ocr", "textlines"),
		sep,
		mk("pin", "pin"), mk("copy", "copy"), mk("save", "save"), mk("close", "close"),
	}
}

// layoutBarItems 为每个条目计算条内偏移并返回总宽。
func layoutBarItems(items []BarItem) (int, []BarItem) {
	x := barPadH
	for i := range items {
		items[i].X = x
		x += items[i].W + barGap
	}
	return x - barGap + barPadH, items
}

// editorGeom 编辑器窗口几何：图窗口与选区一致时工具条悬浮在图片底部；
// 选区太窄放不下工具条时，窗口加宽居中图片、工具条排在图片下方。
type editorGeom struct {
	WinW, WinH       int  // 窗口尺寸
	ImgX, ImgY       int  // 图片在窗口内的偏移
	ImgW, ImgH       int  // 图片显示尺寸
	BarX, BarY, BarW int  // 工具条位置（悬浮时与图片重叠）
	PanelX, PanelY   int  // 弹出面板位置（工具条上方）
	Overlay          bool // 工具条是否悬浮在图片上
}

func editorLayout(iw, ih, dispW, dispH int) editorGeom {
	bw, _ := layoutBarItems(barItemsList())
	g := editorGeom{}
	if dispW >= bw {
		g.WinW, g.WinH = dispW, dispH
		g.ImgX, g.ImgY = 0, 0
		g.ImgW, g.ImgH = dispW, dispH
		g.BarX = (dispW - bw) / 2
		g.BarY = dispH - barHeight - barMargin
		g.Overlay = true
	} else {
		g.WinW = bw
		g.WinH = dispH + barHeight + barMargin
		g.ImgX = (bw - dispW) / 2
		g.ImgY = 0
		g.ImgW, g.ImgH = dispW, dispH
		g.BarX = 0
		g.BarY = dispH + barMargin
		g.Overlay = false
	}
	g.BarW = bw
	g.PanelX = g.BarX
	g.PanelY = g.BarY - panelHeight - 6
	if g.PanelY < 2 {
		g.PanelY = 2
	}
	return g
}

// editorRef 当前标注编辑器引用（仅 editor 子进程设置），供工具条动作使用。
var editorRef struct {
	ed      *pin.Editor
	geom    editorGeom
	refresh func()
	save    func()
	close   func()
}

// publishEditorBar 把几何与条目写入 sig，供 GX 渲染。
func publishEditorBar(g editorGeom) {
	_, items := layoutBarItems(barItemsList())
	setBarItems(items)
	setBarX(g.BarX)
	setBarY(g.BarY)
	setBarW(g.BarW)
	setBarH(barHeight)
	setPanelX(g.PanelX)
	setPanelY(g.PanelY)
	setPanelW(panelWidth)
	setPanelH(panelHeight)
	setImgX(g.ImgX)
	setImgY(g.ImgY)
	setImgW(g.ImgW)
	setImgH(g.ImgH)
}

// inRect 点是否在矩形内。
func inRect(x, y, rx, ry, rw, rh int) bool {
	return x >= rx && x < rx+rw && y >= ry && y < ry+rh
}

// hitEditorBar 命中测试：点落在工具条或弹出面板上时返回 true，绘图层应忽略。
func hitEditorBar(x, y int) bool {
	g := editorRef.geom
	if g.WinW == 0 {
		return false
	}
	if inRect(x, y, g.BarX, g.BarY, g.BarW, barHeight) {
		return true
	}
	if editorPanel() != "" && inRect(x, y, g.PanelX, g.PanelY, panelWidth, panelHeight) {
		return true
	}
	return false
}

// BarAction 悬浮工具条动作派发（GX onClick 调用）。
func BarAction(id string) {
	ed := editorRef.ed
	if ed == nil {
		return
	}
	switch {
	case strings.HasPrefix(id, "tool_"):
		setTool(strings.TrimPrefix(id, "tool_"))
		setEditorTool(strings.TrimPrefix(id, "tool_"))
	case id == "undo":
		if ed.Undo() {
			editorRef.refresh()
			editorRef.save()
		}
	case id == "redo":
		if ed.Redo() {
			editorRef.refresh()
			editorRef.save()
		}
	case id == "panel_color":
		if editorPanel() == "color" {
			setEditorPanel("")
		} else {
			setEditorPanel("color")
		}
	case id == "panel_ocr":
		if editorPanel() == "ocr" {
			setEditorPanel("")
		} else {
			setEditorPanel("ocr")
		}
	case strings.HasPrefix(id, "color_"):
		setColor(strings.TrimPrefix(id, "color_"))
		setEditorPanel("")
	case strings.HasPrefix(id, "stroke_"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "stroke_")); err == nil {
			setStroke(n)
		}
	case id == "ocr_run":
		editorRunOCR()
	case strings.HasPrefix(id, "ocr_lang_"):
		setOcrLang(strings.TrimPrefix(id, "ocr_lang_"))
	case strings.HasPrefix(id, "ocr_mask_"):
		editorMaskPreset(strings.TrimPrefix(id, "ocr_mask_"))
	case id == "ocr_copy_all":
		if txt := ocrText(); txt != "" {
			_ = platform.Clipboard.SetText(txt)
			setStatusMsg("ok", "已复制 OCR 全文（%d 字）", len([]rune(txt)))
		}
	case id == "pin":
		editorPinThis()
	case id == "copy":
		editorCopyImage()
	case id == "save":
		editorRef.save()
		_ = platform.Clipboard.SetText(editorImagePath)
		setStatusMsg("ok", "已保存并复制路径: %s", editorImagePath)
	case id == "close":
		if editorRef.close != nil {
			editorRef.close()
		}
	}
}

// editorRunOCR 在标注窗内异步识别（不阻塞 UI）。
func editorRunOCR() {
	ed := editorRef.ed
	if ed == nil {
		return
	}
	if ocrBusy.Load() {
		setStatusMsg("idle", "OCR 识别中，请稍候…")
		return
	}
	if _, ok := ocrPeek(ed, ocrLang()); ok {
		finishOCR(ed, ocrLang())
		return
	}
	if !ocrBusy.CompareAndSwap(false, true) {
		return
	}
	setStatusMsg("idle", "OCR 识别中…")
	go func() {
		defer ocrBusy.Store(false)
		finishOCR(ed, ocrLang())
	}()
}

// editorMaskPreset 敏感词一键打码（手机号/身份证/银行卡/邮箱）。
func editorMaskPreset(preset string) {
	ed := editorRef.ed
	if ed == nil {
		return
	}
	res, err := pin.RecognizeEditor(ed, ocrLang())
	if err != nil {
		setStatusMsg("error", "OCR 识别失败: %v", err)
		return
	}
	applyOCRResult(res)
	rects := pin.MaskRectsByPreset(res, preset, maxInt(3, mosaic()/2))
	if len(rects) == 0 {
		setStatusMsg("idle", "未检测到该类敏感信息")
		return
	}
	applyMaskRects(ed, rects, "敏感信息")
	editorRef.refresh()
	editorRef.save()
}

// editorPinThis 把当前标注结果钉到桌面。
func editorPinThis() {
	ed := editorRef.ed
	if ed == nil {
		return
	}
	data, err := rb.EncodeCapturePNG(ed.Result())
	if err != nil {
		setStatusMsg("error", "生成贴图失败: %v", err)
		return
	}
	p := filepath.Join(os.TempDir(), fmt.Sprintf("pin-editor-%d.png", os.Getpid()))
	if err := os.WriteFile(p, data, 0o644); err != nil {
		setStatusMsg("error", "写入贴图失败: %v", err)
		return
	}
	img := ed.Result()
	b := img.Bounds()
	cmd := exec.Command(selfBin(), "-mode=pin", "-image="+p,
		"-w="+strconv.Itoa(b.Dx()), "-h="+strconv.Itoa(b.Dy()))
	startDetached(cmd)
	setStatusMsg("ok", "已贴图 %d×%d", b.Dx(), b.Dy())
}

// editorCopyImage 保存当前标注结果并复制文件路径到剪贴板。
func editorCopyImage() {
	ed := editorRef.ed
	if ed == nil {
		return
	}
	editorRef.save()
	if err := platform.Clipboard.SetText(editorImagePath); err != nil {
		setStatusMsg("error", "复制失败: %v", err)
		return
	}
	setStatusMsg("ok", "已复制截图路径: %s", editorImagePath)
}

// editorOCRLineCopy 点击面板中的识别行复制文本。
func editorOCRLineCopy(id string) {
	copyOCRLine(id)
}
