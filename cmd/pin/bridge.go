package main

// bridge.go —— Pin 的 Go 侧装配与 GX 桥接。
// GX 真源（*.gx）负责界面与响应式信号；本文件负责：
//  1. 引擎单例（internal/pin）与 signal setter；
//  2. 按钮动作派发 DoAction；
//  3. 窗口装配、全局热键/托盘、真实输入接线与唯一主循环（见 windows.go）。

import (
	"encoding/base64"
	"flag"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	rb "github.com/gox-projects/gox-backend/rust/go"
	"github.com/robertpanvip/gox-core/platform"
	"github.com/robertpanvip/gox-core/runtime/app"
	"github.com/robertpanvip/gox-core/runtime/probe"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/runtime/signal"
	"github.com/robertpanvip/gox-core/widgets"

	"github.com/gox-projects/pin/internal/pin"
)

// ---- GX 侧列表项类型 ----

type ShotInfo struct {
	ID     string
	Source string
	Width  int
	Height int
	Time   string
}

type PinInfo struct {
	ID     string
	Title  string
	Z      int
	Width  int
	Height int
}

type OCRLineView struct {
	ID   string
	Text string
	Conf string
}

// ---- signal setter（GX sig 生成同名函数：读 foo()，写 foo(v)）----

func setTool(v string)            { tool(v) }
func setStroke(v int)             { stroke(v) }
func setColor(v string)           { color(v) }
func setColorFmt(v int)           { colorFmt(v) }
func setMosaic(v int)             { mosaic(v) }
func setBlur(v int)               { blur(v) }
func setShotURI(v string)         { shotURI(v) }
func setShotInfo(v string)        { shotInfo(v) }
func setShotW(v int)              { shotW(v) }
func setShotH(v int)              { shotH(v) }
func setShotCount(v int)          { shotCount(v) }
func setPinCount(v int)           { pinCount(v) }
func setPickedColor(v string)     { pickedColor(v) }
func setPickRGB(v string)         { pickRGB(v) }
func setPickHSL(v string)         { pickHSL(v) }
func setPickHSV(v string)         { pickHSV(v) }
func setQrText(v string)          { qrText(v) }
func setQrInput(v string)         { qrInput(v) }
func setQrURI(v string)           { qrURI(v) }
func setOcrLang(v string)         { ocrLang(v) }
func setOcrText(v string)         { ocrText(v) }
func setOcrLines(v []OCRLineView) { ocrLines(v) }
func setOcrMaskWords(v string)    { ocrMaskWords(v) }
func setRecFormat(v string)       { recFormat(v) }
func setRecFPS(v int)             { recFPS(v) }
func setRecording(v bool)         { recording(v) }
func setRecPath(v string)         { recPath(v) }
func setStatus(v string)          { status(v) }
func setStatusKind(v string)      { statusKind(v) }
func setHistory(v []ShotInfo)     { history(v) }
func setPins(v []PinInfo)         { pins(v) }

func setOvX(v int)            { ovX(v) }
func setOvY(v int)            { ovY(v) }
func setOvW(v int)            { ovW(v) }
func setOvH(v int)            { ovH(v) }
func setOvScreenW(v int)      { ovScreenW(v) }
func setOvScreenH(v int)      { ovScreenH(v) }
func setEditorURI(v string)   { editorURI(v) }
func setEditorW(v int)        { editorW(v) }
func setEditorH(v int)        { editorH(v) }
func setEditorTool(v string)  { editorTool(v) }
func setEditorPanel(v string) { editorPanel(v) }
func setPreviewOps(v string)  { previewOps(v) }
func setBarItems(v []BarItem) { barItems(v) }
func setTbItems(v []TbItem)   { tbItems(v) }
func setBarX(v int)           { barX(v) }
func setBarY(v int)           { barY(v) }
func setBarW(v int)           { barW(v) }
func setBarH(v int)           { barH(v) }
func setPanelX(v int)         { panelX(v) }
func setPanelY(v int)         { panelY(v) }
func setPanelW(v int)         { panelW(v) }
func setPanelH(v int)         { panelH(v) }
func setImgX(v int)           { imgX(v) }
func setImgY(v int)           { imgY(v) }
func setImgW(v int)           { imgW(v) }
func setImgH(v int)           { imgH(v) }

// PickStr 是 GX 三元选择的 Go 桥接（与 gox-core 语义一致）。
func PickStr[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

// QrInput 是二维码内容输入框（手写 Go 装配，避免 GX 复合字面量边界）。
func QrInput() *scene.Instance {
	return widgets.Input(widgets.InputProps{
		Id:          signal.New("pin-qr-input"),
		Value:       signal.Computed(func() string { return qrInput() }),
		Placeholder: signal.New("输入二维码内容…"),
		Width:       signal.New("100%"),
		Tone:        signal.New(""),
		Icon:        signal.New(""),
		OnInput:     widgets.BindInput(func(s string) { setQrInput(s) }),
	})
}

// OCRMaskInput 是敏感词输入框（逗号/空格分隔）。
func OCRMaskInput() *scene.Instance {
	return widgets.Input(widgets.InputProps{
		Id:          signal.New("pin-ocr-mask-input"),
		Value:       signal.Computed(func() string { return ocrMaskWords() }),
		Placeholder: signal.New("敏感词，逗号分隔…"),
		Width:       signal.New("100%"),
		Tone:        signal.New(""),
		Icon:        signal.New(""),
		OnInput:     widgets.BindInput(func(s string) { setOcrMaskWords(s) }),
	})
}

// ---- 引擎单例 ----

var (
	engine  *pinEngine
	ocrBusy atomic.Bool
)

// ocrPeek 只查缓存，不触发识别，用于决定是否需要闪「识别中」。
func ocrPeek(ed *pin.Editor, lang string) (pin.OCRResult, bool) {
	if ed == nil {
		return pin.OCRResult{}, false
	}
	return pin.CachedOCR(ed, lang)
}

type pinEngine struct {
	capture  *pin.CaptureService
	board    *pin.Board
	input    *pin.InputService
	editor   *pin.Editor
	recorder *pin.Recorder

	host    *app.Handle
	main    *app.App
	win     *rb.Window
	pinWins map[string]bool
}

func newEngine() *pinEngine {
	return &pinEngine{
		capture: pin.NewCaptureService(""),
		board:   pin.NewBoard("", ""),
		input:   pin.NewInputService(),
		pinWins: make(map[string]bool),
	}
}

func eng() *pinEngine {
	if engine == nil {
		engine = newEngine()
	}
	return engine
}

func setStatusMsg(kind, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	setStatus(msg)
	setStatusKind(kind)
}

func rgbaToDataURI(img *image.RGBA) (string, error) {
	pngBytes, err := rb.EncodeCapturePNG(img)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

// displayResize 缩放到显示尺寸（走 gox-backend 的 ResizeImage 纯 Go 实现）。
func displayResize(src *image.RGBA, dw, dh int) *image.RGBA {
	return rb.ResizeImage(src, dw, dh)
}

// syncLists 把引擎中的历史/贴图列表同步到 GX 信号。
func syncLists() {
	shots := eng().capture.History()
	infos := make([]ShotInfo, 0, len(shots))
	for _, s := range shots {
		infos = append(infos, ShotInfo{
			ID:     s.ID,
			Source: s.Source,
			Width:  s.Image.Bounds().Dx(),
			Height: s.Image.Bounds().Dy(),
			Time:   s.CreatedAt.Format("15:04:05"),
		})
	}
	setShotCount(len(infos))
	if len(infos) > 12 {
		infos = infos[:12]
	}
	setHistory(infos)

	items := eng().board.List()
	pinfos := make([]PinInfo, 0, len(items))
	for _, it := range items {
		pinfos = append(pinfos, PinInfo{
			ID: it.ID, Title: it.Title, Z: it.Z, Width: it.Width, Height: it.Height,
		})
	}
	setPinCount(len(pinfos))
	if len(pinfos) > 12 {
		pinfos = pinfos[len(pinfos)-12:]
	}
	setPins(pinfos)
}

// loadShot 把截图设为当前编辑图、更新预览与取色信息。
func loadShot(shot *pin.Shot) {
	if shot == nil || shot.Image == nil {
		return
	}
	e := eng()
	e.editor = pin.NewEditor(shot.Image)
	uri, err := rgbaToDataURI(shot.Image)
	if err == nil {
		setShotURI(uri)
	}
	w, h := shot.Image.Bounds().Dx(), shot.Image.Bounds().Dy()
	setShotW(w)
	setShotH(h)
	src := map[string]string{
		"region": "框选", "window": "窗口", "screen": "全屏", "clipboard": "剪贴板",
	}[shot.Source]
	if src == "" {
		src = shot.Source
	}
	if shot.Title != "" {
		src += " · " + shot.Title
	}
	setShotInfo(fmt.Sprintf("%s · %d×%d", src, w, h))
	setStatusMsg("ok", "已截取 %s %d×%d", src, w, h)
	RefreshColor()
	syncLists()
}

// RefreshColor 按当前取色格式刷新取色显示（取当前工作图中心点）。
func RefreshColor() {
	e := eng()
	if e.editor == nil || e.editor.Result() == nil {
		return
	}
	img := e.editor.Result()
	x, y := img.Bounds().Dx()/2, img.Bounds().Dy()/2
	hex, err := e.editor.ColorAt(x, y, rb.ColorHex)
	if err != nil {
		return
	}
	hexVal, _ := pin.PickColor(img, x, y, rb.ColorHex)
	f := colorFmt()
	val, err := pin.PickColor(img, x, y, f)
	if err != nil {
		val = hexVal
	}
	_ = hex
	setPickedColor(hexVal)
	setPickRGB(val)
	rgb, _ := pin.PickColor(img, x, y, rb.ColorRGB)
	hsl, _ := pin.PickColor(img, x, y, rb.ColorHSL)
	hsv, _ := pin.PickColor(img, x, y, rb.ColorHSV)
	setPickHSL(hsl)
	setPickHSV(hsv)
	_ = rgb
}

// RestoreHistory 按 ID 从历史恢复截图到编辑器。
func RestoreHistory(id string) {
	for _, s := range eng().capture.History() {
		if s.ID == id {
			loadShot(s)
			return
		}
	}
}

// refreshMainPreview 把当前编辑器结果同步到主窗口预览。
func refreshMainPreview() {
	e := eng()
	if e.editor == nil || e.editor.Result() == nil {
		return
	}
	uri, err := rgbaToDataURI(e.editor.Result())
	if err == nil {
		setShotURI(uri)
		if e.main != nil {
			_ = e.main.DrawNow()
		}
	}
}

// BringPinFront 置顶指定贴图（更新 Z 序，贴图窗口本身已置顶）。
func BringPinFront(id string) {
	e := eng()
	_ = e.board.BringToFront(id)
	syncLists()
}

// ---- 动作派发 ----

func RunAction(act string) { DoAction(act) }

func DoAction(act string) {
	if os.Getenv("PIN_DEBUG") != "" {
		fmt.Println("[pin] action:", act)
	}
	e := eng()
	switch act {
	case "shot_region":
		beginRegionSelect()
	case "shot_window":
		shotWindowUnderCursor()
	case "shot_full":
		if shot, err := e.capture.FullScreen(); err == nil {
			loadShot(shot)
			openEditorProcess(shot, -1, -1)
		} else {
			setStatusMsg("error", "全屏截图失败: %v", err)
		}
	case "shot_clipboard":
		if shot, err := e.capture.ClipboardShot(); err == nil {
			loadShot(shot)
			pinShot(shot)
		} else {
			setStatusMsg("error", "剪贴板无图片: %v", err)
		}
	case "stroke_2", "stroke_3", "stroke_5", "stroke_8":
		setStroke(atoi(act[len("stroke_"):len(act)]))
		setStatusMsg("idle", "笔宽 %d", stroke())
	case "color_red", "color_green", "color_blue", "color_yellow", "color_white":
		colors := map[string]string{
			"color_red": "#FF3B30", "color_green": "#30D158", "color_blue": "#0A84FF",
			"color_yellow": "#FFD60A", "color_white": "#FFFFFF",
		}
		setColor(colors[act])
		setStatusMsg("idle", "标注颜色 %s", color())
	case "save_png":
		if e.editor == nil || e.editor.Result() == nil {
			setStatusMsg("error", "没有可保存的图像")
			return
		}
		p, err := e.capture.SavePNG(&pin.Shot{Image: e.editor.Result()}, "")
		if err != nil {
			setStatusMsg("error", "保存失败: %v", err)
		} else {
			setStatusMsg("ok", "已保存 %s", p)
		}
	case "copy_clip":
		if e.editor == nil || e.editor.Result() == nil {
			setStatusMsg("error", "没有可复制的图像")
			return
		}
		if err := pin.CopyImageToClipboard(e.editor.Result()); err != nil {
			setStatusMsg("error", "复制失败: %v", err)
		} else {
			setStatusMsg("ok", "已复制图片到剪贴板")
		}
	case "pin_desktop":
		if e.editor == nil || e.editor.Result() == nil {
			setStatusMsg("error", "没有可贴图的图像")
			return
		}
		pinShot(&pin.Shot{Image: e.editor.Result(), Source: "editor"})
	case "undo":
		if e.editor != nil && e.editor.Undo() {
			refreshMainPreview()
			setStatusMsg("ok", "已撤销")
		} else {
			setStatusMsg("idle", "无可撤销操作")
		}
	case "redo":
		if e.editor != nil && e.editor.Redo() {
			refreshMainPreview()
			setStatusMsg("ok", "已重做")
		} else {
			setStatusMsg("idle", "无可重做操作")
		}
	case "ocr_run":
		runOCR()
	case "ocr_copy":
		copyOCRText()
	case "ocr_mask":
		autoMaskOCR()
	case "qr_scan":
		scanQR()
	case "qr_gen":
		generateQR()
	case "record_toggle":
		toggleRecord()
	default:
		if strings.HasPrefix(act, "ocr_copy_line:") {
			copyOCRLine(strings.TrimPrefix(act, "ocr_copy_line:"))
			return
		}
		if strings.HasPrefix(act, "ocr_mask_preset:") {
			autoMaskPreset(strings.TrimPrefix(act, "ocr_mask_preset:"))
			return
		}
		setStatusMsg("error", "未知动作: %s", act)
	}
}

func currentImage() (*pin.Editor, error) {
	e := eng()
	if e.editor == nil || e.editor.Result() == nil {
		return nil, fmt.Errorf("请先截图再识别")
	}
	return e.editor, nil
}

func applyOCRResult(res pin.OCRResult) {
	views := make([]OCRLineView, 0, len(res.Lines))
	for i, l := range res.Lines {
		conf := ""
		if len(l.Words) > 0 {
			conf = fmt.Sprintf("%.0f%%", l.Words[0].Confidence)
		}
		views = append(views, OCRLineView{
			ID:   fmt.Sprintf("ocr-line-%d", i),
			Text: l.Text,
			Conf: conf,
		})
	}
	setOcrText(res.Text)
	setOcrLines(views)
	debugf("OCR views=%d: %+v", len(views), views)
}

func runOCR() {
	ed, err := currentImage()
	if err != nil {
		setStatusMsg("error", "%v", err)
		return
	}
	if ocrBusy.Load() {
		setStatusMsg("idle", "OCR 识别中，请稍候…")
		return
	}
	// 命中缓存同步返回，不闪「识别中」；未命中则后台识别，避免阻塞 UI 主线程。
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

func finishOCR(ed *pin.Editor, lang string) {
	res, err := pin.RecognizeEditor(ed, lang)
	if err != nil {
		setStatusMsg("error", "OCR 识别失败: %v", err)
		return
	}
	applyOCRResult(res)
	debugf("OCR result: lines=%d words=%d text=%q", len(res.Lines), len(res.Words), truncateStr(res.Text, 200))
	if res.Text == "" {
		setStatusMsg("idle", "未识别到文字")
		return
	}
	setStatusMsg("ok", "OCR 识别到 %d 行 / %d 词", len(res.Lines), len(res.Words))
}

func copyOCRText() {
	txt := ocrText()
	if txt == "" {
		setStatusMsg("idle", "请先识别文字")
		return
	}
	if err := platform.Clipboard.SetText(txt); err != nil {
		setStatusMsg("error", "复制失败: %v", err)
		return
	}
	setStatusMsg("ok", "已复制 OCR 全文（%d 字）", len([]rune(txt)))
}

func copyOCRLine(id string) {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "ocr-line-"))
	if err != nil || n < 0 || n >= len(ocrLines()) {
		setStatusMsg("error", "未找到该行")
		return
	}
	txt := ocrLines()[n].Text
	if err := platform.Clipboard.SetText(txt); err != nil {
		setStatusMsg("error", "复制失败: %v", err)
		return
	}
	setStatusMsg("ok", "已复制: %s", txt)
}

func autoMaskOCR() {
	ed, err := currentImage()
	if err != nil {
		setStatusMsg("error", "%v", err)
		return
	}
	raw := ocrMaskWords()
	keywords := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ' ' || r == ';' || r == '；' || r == '\n'
	})
	if len(keywords) == 0 {
		setStatusMsg("error", "请先输入要打码的关键词（逗号分隔）")
		return
	}
	res, err := pin.RecognizeEditor(ed, ocrLang())
	if err != nil {
		setStatusMsg("error", "OCR 识别失败: %v", err)
		return
	}
	applyOCRResult(res)
	rects := pin.MaskRects(res, keywords, maxInt(3, mosaic()/2))
	if len(rects) == 0 {
		setStatusMsg("idle", "未命中敏感词: %s", strings.Join(keywords, " / "))
		return
	}
	applyMaskRects(ed, rects, "敏感词")
}

func autoMaskPreset(preset string) {
	names := map[string]string{
		"phone": "手机号", "idcard": "身份证号", "bankcard": "银行卡号", "email": "邮箱",
	}
	label, ok := names[preset]
	if !ok {
		setStatusMsg("error", "未知打码预设: %s", preset)
		return
	}
	ed, err := currentImage()
	if err != nil {
		setStatusMsg("error", "%v", err)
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
		setStatusMsg("idle", "未识别到需打码的%s", label)
		return
	}
	applyMaskRects(ed, rects, label)
}

func applyMaskRects(ed *pin.Editor, rects []image.Rectangle, label string) {
	for _, r := range rects {
		if err := ed.ApplyFilter(r, rb.FilterMosaic, float32(mosaic())); err != nil {
			setStatusMsg("error", "打码失败: %v", err)
			return
		}
	}
	refreshMainPreview()
	setStatusMsg("ok", "已对 %d 处%s打码", len(rects), label)
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return n
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func shotWindowUnderCursor() {
	e := eng()
	x, y := cursorPos()
	debugf("F2 cursor=(%d,%d)", x, y)
	w, found, err := e.capture.WindowByPoint(x, y)
	debugf("F2 pick window id=%s title=%q rect=%d,%d %dx%d found=%v err=%v", w.ID, w.Title, w.X, w.Y, w.Width, w.Height, found, err)
	if err == nil && found {
		if id, perr := parseUint64(w.ID); perr == nil {
			if shot, serr := e.capture.WindowShot(id); serr == nil {
				loadShot(shot)
				openEditorProcess(shot, w.X, w.Y)
				return
			}
		}
	}
	// 兜底：抓面积最大的可见窗口
	ws, err := e.capture.Windows()
	if err == nil && len(ws) > 0 {
		if id, perr := parseUint64(ws[0].ID); perr == nil {
			if shot, serr := e.capture.WindowShot(id); serr == nil {
				loadShot(shot)
				openEditorProcess(shot, ws[0].X, ws[0].Y)
				return
			}
		}
	}
	setStatusMsg("error", "未找到可抓取的窗口")
}

func parseUint64(s string) (uint64, error) {
	var v uint64
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not numeric: %s", s)
		}
		v = v*10 + uint64(c-'0')
	}
	return v, nil
}

func scanQR() {
	e := eng()
	if e.editor == nil || e.editor.Result() == nil {
		setStatusMsg("error", "请先截图再识别二维码")
		return
	}
	codes, err := pin.ScanBarcodes(e.editor.Result())
	if err != nil {
		setStatusMsg("error", "二维码识别失败: %v", err)
		return
	}
	if len(codes) == 0 {
		setQrText("")
		setStatusMsg("idle", "未识别到二维码")
		return
	}
	texts := make([]string, 0, len(codes))
	for _, c := range codes {
		texts = append(texts, c.Text)
	}
	setQrText(strings.Join(texts, "\n"))
	setStatusMsg("ok", "识别到 %d 个二维码", len(codes))
}

func generateQR() {
	content := qrInput()
	if content == "" {
		if txt, err := platform.Clipboard.Text(); err == nil {
			content = strings.TrimSpace(txt)
		}
	}
	if content == "" {
		setStatusMsg("error", "请先输入二维码内容")
		return
	}
	img, err := pin.GenerateQRCode(content, 256)
	if err != nil {
		setStatusMsg("error", "二维码生成失败: %v", err)
		return
	}
	uri, err := rgbaToDataURI(img)
	if err != nil {
		setStatusMsg("error", "二维码编码失败: %v", err)
		return
	}
	setQrURI(uri)
	setQrText(content)
	setStatusMsg("ok", "已生成二维码")
}

func toggleRecord() {
	e := eng()
	if e.recorder != nil && e.recorder.Running() {
		out, err := e.recorder.Stop()
		e.recorder = nil
		setRecording(false)
		if err != nil {
			setStatusMsg("error", "录屏停止失败: %v", err)
		} else {
			setRecPath(out)
			setStatusMsg("ok", "录屏已保存: %s", out)
		}
		return
	}
	sc, err := e.capture.PrimaryScreen()
	if err != nil {
		setStatusMsg("error", "无显示器，无法录屏: %v", err)
		return
	}
	b := sc.Bounds
	out := pin.DefaultRecordOutput("", pin.RecordFormat(recFormat()))
	cfg := pin.RecordConfig{
		Rect:   image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height),
		FPS:    recFPS(),
		Format: pin.RecordFormat(recFormat()),
		Output: out,
	}
	r, err := pin.NewRecorder(cfg)
	if err != nil {
		setStatusMsg("error", "无法启动录屏: %v", err)
		return
	}
	if err := r.Start(); err != nil {
		setStatusMsg("error", "录屏启动失败: %v", err)
		return
	}
	e.recorder = r
	setRecording(true)
	setRecPath("")
	setStatusMsg("ok", "开始录制 %s（按 F5 停止）", recFormat())
}

// ---- 离屏与自检 ----

func runOffscreen(build func() any, outDir string) error {
	_ = os.MkdirAll(outDir, 0o755)
	p := rb.NewGPUProbeDriver()
	defer p.Close()
	if err := p.LoadApp(&probe.AppBlueprint{
		Name: "pin", Title: "Pin", Width: 1100, Height: 740, Kind: "gx", Build: build,
	}, probe.OffscreenConfig{
		Mode: probe.RenderModeGPUOffscreen, Width: 1100, Height: 740, App: "pin",
		Determinism: probe.DeterminismConfig{FixedClockUnixNano: 1700000000000000000, DPR: 1},
	}); err != nil {
		return err
	}
	snap, err := p.Snapshot(probe.SnapshotOpts{
		Screenshot: true, PNGPath: filepath.Join(outDir, "pin.png"), WithTree: true,
	})
	if err != nil {
		return err
	}
	fmt.Printf("offscreen: png=%s sha256=%s nodes=%d\n",
		filepath.Join(outDir, "pin.png"), snap.PNGSha256, len(snap.Tree))
	return nil
}

// runSelfTest 在真实显示服务下逐项验证引擎能力（供 CI/无头验收）。
func runSelfTest() error {
	rb.RegisterPlatform()
	e := newEngine()
	engine = e
	sc, err := e.capture.Screens()
	if err != nil || len(sc) == 0 {
		return fmt.Errorf("屏幕枚举失败: %v", err)
	}
	fmt.Printf("screens=%d\n", len(sc))
	shot, err := e.capture.FullScreen()
	if err != nil {
		return fmt.Errorf("全屏抓屏失败: %v", err)
	}
	w, h := shot.Image.Bounds().Dx(), shot.Image.Bounds().Dy()
	fmt.Printf("fullscreen=%dx%d\n", w, h)

	// 取色（HEX/RGB/HSL/HSV）
	for _, f := range []int{rb.ColorHex, rb.ColorRGB, rb.ColorHSL, rb.ColorHSV} {
		v, err := pin.PickColor(shot.Image, w/2, h/2, f)
		if err != nil {
			return fmt.Errorf("取色格式 %d 失败: %v", f, err)
		}
		fmt.Printf("color[%d]=%s\n", f, v)
	}

	// 放大镜
	_, hex, err := pin.Magnifier(shot.Image, w/2, h/2, 8, 6)
	if err != nil {
		return fmt.Errorf("放大镜失败: %v", err)
	}
	fmt.Printf("magnifier_center=%s\n", hex)

	// 标注 + 滤镜 + 撤销/重做
	ed := pin.NewEditor(shot.Image)
	if err := ed.DrawAnnotations([]pin.Shape{
		pin.RectShape(10, 10, 80, 60, 3, "#FF3B30", false),
		pin.LineShape(10, 10, 90, 70, 3, "#30D158", true),
	}); err != nil {
		return fmt.Errorf("标注失败: %v", err)
	}
	if err := ed.ApplyFilter(image.Rect(100, 10, 180, 70), rb.FilterMosaic, 8); err != nil {
		return fmt.Errorf("滤镜失败: %v", err)
	}
	if !ed.Undo() || !ed.Redo() {
		return fmt.Errorf("撤销/重做失败")
	}
	fmt.Println("annotations+filters+undo+redo=ok")

	// 二维码生成 + 识别
	qr, err := pin.GenerateQRCode("https://github.com/gox-projects/pin", 256)
	if err != nil {
		return fmt.Errorf("二维码生成失败: %v", err)
	}
	codes, err := pin.ScanBarcodes(qr)
	if err != nil || len(codes) == 0 || codes[0].Text != "https://github.com/gox-projects/pin" {
		return fmt.Errorf("二维码识别失败: %v / %+v", err, codes)
	}
	fmt.Printf("qrcode=%s\n", codes[0].Text)

	// 贴图板持久化
	b := pin.NewBoard(filepath.Join(os.TempDir(), "pin-selftest.json"), "")
	b.Clear()
	it := b.Add(pin.PinItem{Title: "selftest", Width: 100, Height: 80, X: 5, Y: 5})
	ax, ay, err := b.Align(it.ID, pin.AlignCenter, pin.Rect{X: 0, Y: 0, Width: 400, Height: 300})
	if err != nil || ax != 150 || ay != 110 {
		return fmt.Errorf("贴图对齐失败: %d,%d %v", ax, ay, err)
	}
	b.Clear()
	fmt.Println("board+align=ok")

	// 录屏编码（MP4/GIF/WebP，用生成帧）
	frames := []*image.RGBA{qr}
	for _, format := range []pin.RecordFormat{pin.FormatMP4, pin.FormatGIF, pin.FormatWebP} {
		out := pin.DefaultRecordOutput("", format)
		if err := pin.EncodeFrames(frames, pin.RecordConfig{FPS: 5, Format: format, Output: out}); err != nil {
			return fmt.Errorf("录屏编码 %s 失败: %v", format, err)
		}
		st, _ := os.Stat(out)
		fmt.Printf("encode[%s]=%s (%d bytes)\n", format, out, st.Size())
		_ = os.Remove(out)
	}
	fmt.Println("SELFTEST PASS")
	return nil
}

// Launch 是 GX main 的入口。
func Launch(build func() any) {
	bootStage("launch: begin")
	mode := flag.String("mode", "main", "运行模式：main(常驻工具条) / settings / overlay / editor / pin")
	standby := flag.Bool("standby", false, "预热待命模式：隐藏窗口创建后经 stdin 等触发（见 warm.go）")
	offscreen := flag.Bool("offscreen", false, "离屏渲染真实场景树并输出截图")
	outDir := flag.String("out", ".", "离屏输出目录或框选结果路径")
	selfTest := flag.Bool("selftest", false, "在真实显示服务下逐项验证引擎能力")
	imagePath := flag.String("image", "", "editor/pin 模式加载的 PNG 路径")
	winX := flag.Int("x", 80, "贴图窗口 X")
	winY := flag.Int("y", 80, "贴图窗口 Y")
	winW := flag.Int("w", 0, "贴图窗口宽（0=图片宽）")
	winH := flag.Int("h", 0, "贴图窗口高（0=图片高）")
	pinID := flag.String("id", "", "贴图 ID")
	toolName := flag.String("tool", "", "editor 初始工具")
	colorHex := flag.String("color", "", "editor 初始颜色")
	strokeW := flag.Int("stroke", 0, "editor 初始笔宽")
	colorFmtInt := flag.Int("colorfmt", 0, "editor 取色格式")
	mosaicSize := flag.Int("mosaic", 0, "editor 马赛克块大小")
	blurSize := flag.Int("blur", 0, "editor 模糊半径")
	ocrLangFlag := flag.String("ocrlang", "", "editor OCR 语言：mixed / zh / en")
	editX := flag.Int("ex", -1, "editor 窗口 X（选区/窗口来源位置；-1 屏幕居中）")
	editY := flag.Int("ey", -1, "editor 窗口 Y")
	flag.Parse()
	bootStage("launch: flags parsed")

	if *selfTest {
		if err := runSelfTest(); err != nil {
			fmt.Fprintln(os.Stderr, "selftest 失败:", err)
			os.Exit(1)
		}
		return
	}
	if *offscreen {
		if err := runOffscreen(build, *outDir); err != nil {
			fmt.Fprintln(os.Stderr, "offscreen 失败:", err)
			os.Exit(1)
		}
		return
	}
	switch *mode {
	case "overlay":
		// 待命模式强制走 GX 覆盖层（原生 X11 层不支持隐藏复用，本身已够快）。
		if !*standby && os.Getenv("PIN_OVERLAY_GX") == "" && runOverlayNative(*outDir) {
			break
		}
		runOverlay(*outDir, *standby)
	case "editor":
		if *standby {
			runEditorStandby()
			break
		}
		if *imagePath == "" {
			fmt.Fprintln(os.Stderr, "editor 模式需 -image")
			os.Exit(1)
		}
		t, c, s, f, m, b := *toolName, *colorHex, *strokeW, *colorFmtInt, *mosaicSize, *blurSize
		if t == "" {
			t = tool()
		}
		if c == "" {
			c = color()
		}
		if s <= 0 {
			s = stroke()
		}
		if m <= 0 {
			m = mosaic()
		}
		if b <= 0 {
			b = blur()
		}
		runEditor(*imagePath, t, c, *ocrLangFlag, s, f, m, b, *editX, *editY)
	case "pin":
		if *imagePath == "" {
			fmt.Fprintln(os.Stderr, "pin 模式需 -image")
			os.Exit(1)
		}
		w, h := *winW, *winH
		if w <= 0 || h <= 0 {
			if img, err := loadImageRGBA(*imagePath); err == nil {
				if w <= 0 {
					w = img.Bounds().Dx()
				}
				if h <= 0 {
					h = img.Bounds().Dy()
				}
			}
		}
		runPinWindow(*imagePath, *pinID, *winX, *winY, w, h)
	case "settings":
		// 设置窗子进程：完整设置面板（由常驻工具条的「设」按钮拉起）。
		runDesktop(build)
	default:
		// 常驻桌面小工具条（PixPin 式）。
		runToolbar()
	}
}

// 供窗口模块排序使用。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var _ = time.Now
