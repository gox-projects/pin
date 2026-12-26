package main

// windows.go —— Pin 的真实桌面窗口与多进程装配。
//
// Rust 后端每窗独立 winit EventLoop（同进程创建第二窗会 panic），
// 因此按 PixPin 的形态采用「主进程 + 独立功能窗口进程」：
//   - main（本进程）：主面板 + 全局输入（热键/取色）+ 截图历史与贴图管理；
//   - overlay 子进程：全屏透明框选覆盖层，拖拽完成把物理坐标写入 JSON 退出；
//   - editor 子进程：标注编辑器（矩形/椭圆/直线/箭头/画笔/滤镜/取色/撤销）；
//   - pin 子进程：桌面贴图（透明无边框置顶 + 区域穿透 + 拖拽移动）。
// 每个进程只渲染一扇窗口，完全符合后端单窗约束，且窗口崩溃互相隔离。

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	rb "github.com/gox-projects/gox-backend/rust/go"
	"github.com/robertpanvip/gox-core/platform"
	"github.com/robertpanvip/gox-core/runtime/app"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
	"github.com/robertpanvip/gox-core/widgets"

	"github.com/gox-projects/pin/internal/pin"
)

var (
	cursorMu       sync.Mutex
	cursorX        int
	cursorY        int
	pickArmed      bool
	overlayRunning atomic.Bool
)

func cursorPos() (int, int) {
	cursorMu.Lock()
	defer cursorMu.Unlock()
	return cursorX, cursorY
}

func selfBin() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return os.Args[0]
}

func debugf(format string, args ...any) {
	if os.Getenv("PIN_DEBUG") != "" {
		fmt.Printf("[pin] "+format+"\n", args...)
	}
}

// ---- 主进程 ----

// runToolbar 常驻桌面小工具条（主进程）：置顶无边框胶囊 + 托盘 + 全局热键。
func runToolbar() {
	e := eng()
	handle := app.Use(rb.NewBackend())
	e.host = handle
	publishToolbar()
	barW, _ := tbItemsList()
	mainApp, err := handle.Render(func() any { return Toolbar(scene.Props{}) }, app.WindowConfig{
		Title: "Pin 工具条", Width: barW, Height: tbBarH,
		Decorated: app.NoDecorations(), AlwaysOnTop: true, Transparent: true,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "工具条窗口启动失败:", err)
		os.Exit(1)
	}
	e.main = mainApp
	e.win = handle.WindowOf(mainApp).(*rb.Window)
	wireToolbarDispatcher()

	if traySupported() {
		_ = e.input.SetupTray("Pin", []platform.MenuItem{
			{ID: "pin-region", Label: "框选截图 (F1)", Accelerator: "F1", OnClick: beginRegionSelect},
			{ID: "pin-window", Label: "窗口截图 (F2)", Accelerator: "F2", OnClick: shotWindowUnderCursor},
			{ID: "pin-full", Label: "全屏截图 (F3)", Accelerator: "F3", OnClick: func() { DoAction("shot_full") }},
			{ID: "pin-picker", Label: "屏幕取色 (F4)", Accelerator: "F4", OnClick: armColorPicker},
			{ID: "pin-record", Label: "开始/停止录屏 (F5)", Accelerator: "F5", OnClick: toggleRecord},
			{ID: "pin-settings", Label: "设置…", OnClick: openSettingsWindow},
			{ID: "pin-sep", Separator: true},
			{ID: "pin-exit", Label: "退出", OnClick: func() { _ = handle.Close() }},
		}, func() { _ = e.main.DrawNow() })
	}

	startGlobalInput()
	_ = handle.Run()
	e.input.Stop()
	e.input.UnregisterHotkeys()
	e.input.DestroyTray()
}

// startGlobalInput 全局热键/取色轮询（仅常驻主进程启动一次）。
func startGlobalInput() {
	e := eng()
	e.input.SetHandler(onGlobalInput)
	if err := e.input.Start(); err == nil {
		go func() {
			for {
				e.input.Pump()
				time.Sleep(16 * time.Millisecond)
			}
		}()
	} else {
		debugf("全局输入不可用: %v", err)
	}
}

// wireToolbarDispatcher 工具条事件：按钮交给 GX onClick；空白区域交给全局输入拖动。
func wireToolbarDispatcher() {
	e := eng()
	inputHit := rb.NewHitTranslator()
	e.win.SetDispatcher(func(ev rb.InputEvent) {
		root := e.main.Instance().Root()
		if root == nil {
			return
		}
		if ev.Kind == "pointer_down" && !tbHitButton(int(ev.X), int(ev.Y)) {
			tbDragStart()
			return
		}
		if hit, ok := inputHit.ToInputHit(ev); ok {
			if widgets.ApplyInputHit(root, hit) {
				return
			}
		}
		if ev.Kind == "click" {
			if n := findNode(root, ev.NodeID); n != nil {
				widgets.Focus(n)
				n.DispatchBubble("onClick", scene.EventContext{
					Raw: "rust-pointer",
					Synthetic: &scene.SyntheticEvent{
						Type: scene.EvClick, NativeName: "onClick",
						Target: n, CurrentTarget: n,
						X: float64(ev.X), Y: float64(ev.Y),
					},
				})
			}
		}
	})
}

// runDesktop 设置窗子进程：完整设置面板（无托盘/全局热键，归常驻主进程管）。
func runDesktop(build func() any) {
	e := eng()
	handle := app.Use(rb.NewBackend())
	e.host = handle
	mainApp, err := handle.Render(build, app.WindowConfig{
		Title: "Pin 设置 · 截图 标注 贴图 OCR 录屏", Width: 1100, Height: 740,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "设置窗启动失败:", err)
		os.Exit(1)
	}
	e.main = mainApp
	e.win = handle.WindowOf(mainApp).(*rb.Window)
	wireMainDispatcher()
	_ = handle.Run()
}

func wireMainDispatcher() {
	e := eng()
	inputHit := rb.NewHitTranslator()
	e.win.SetDispatcher(func(ev rb.InputEvent) {
		if os.Getenv("PIN_DEBUG") != "" && ev.Kind == "click" {
			debugf("click node=%s x=%.1f y=%.1f", ev.NodeID, ev.X, ev.Y)
		}
		root := e.main.Instance().Root()
		if root == nil {
			return
		}
		if hit, ok := inputHit.ToInputHit(ev); ok {
			if widgets.ApplyInputHit(root, hit) {
				return
			}
		}
		if applyPinTextCommand(e.main, ev) {
			return
		}
		switch ev.Kind {
		case "focus":
			widgets.Focus(findNode(root, ev.NodeID))
		case "click":
			if n := findNode(root, ev.NodeID); n != nil {
				widgets.Focus(n)
				n.DispatchBubble("onClick", scene.EventContext{
					Raw: "rust-pointer",
					Synthetic: &scene.SyntheticEvent{
						Type: scene.EvClick, NativeName: "onClick",
						Target: n, CurrentTarget: n,
						X: float64(ev.X), Y: float64(ev.Y),
					},
				})
			}
		}
	})
}

func findNode(n *scene.Node, id string) *scene.Node {
	if n == nil {
		return nil
	}
	if n.ID.String() == id {
		return n
	}
	for _, c := range n.Children {
		if hit := findNode(c, id); hit != nil {
			return hit
		}
	}
	return nil
}

func applyPinTextCommand(a *app.App, ev rb.InputEvent) bool {
	root := a.Instance().Root()
	focused := widgets.FocusedInputIn(root)
	if focused == nil {
		return false
	}
	switch ev.Kind {
	case "ime_commit":
		if ev.Text != "" {
			for _, r := range ev.Text {
				widgets.InputChar(focused, r)
			}
			return true
		}
	case "backspace":
		widgets.InputBackspace(focused)
		return true
	case "key":
		if ev.Text == "Backspace" {
			widgets.InputBackspace(focused)
			return true
		}
		if ev.Text == "Return" || ev.Text == "Enter" {
			generateQR()
			return true
		}
	}
	return false
}

// ---- 主进程全局输入：热键 / 取色 ----

func armColorPicker() {
	cursorMu.Lock()
	pickArmed = true
	cursorMu.Unlock()
	setStatusMsg("idle", "取色模式：点击屏幕任意位置取色")
}

func onGlobalInput(ev pin.GlobalInputEvent) {
	if overlayRunning.Load() {
		return
	}
	debugf("global %s btn=%d at %d,%d key=%q", ev.Type, ev.Button, ev.X, ev.Y, ev.Key)
	cursorMu.Lock()
	// 仅鼠标事件携带真实坐标；按键事件的 X/Y 恒为 0，不能覆盖光标位置。
	if ev.Type != "key_down" && ev.Type != "key_up" && ev.X >= 0 && ev.Y >= 0 {
		cursorX, cursorY = ev.X, ev.Y
	}
	armed := pickArmed
	cursorMu.Unlock()

	switch ev.Type {
	case "mouse_move":
		// 工具条拖动跟随（屏幕坐标）。
		if tbDragMove(ev.X, ev.Y) {
			return
		}
	case "mouse_down":
		if armed && ev.Button == 0 {
			cursorMu.Lock()
			pickArmed = false
			cursorMu.Unlock()
			pickScreenColor(ev.X, ev.Y)
		}
	case "mouse_up":
		if ev.Button == 0 {
			tbDragEnd()
		}
	case "key_down":
		switch ev.Key {
		case "F1":
			beginRegionSelect()
		case "F2":
			shotWindowUnderCursor()
		case "F3":
			DoAction("shot_full")
		case "F4":
			armColorPicker()
		case "F5":
			toggleRecord()
		case "F6":
			DoAction("pin_desktop")
		case "F7":
			DoAction("ocr_run")
		}
	}
}

func pickScreenColor(x, y int) {
	shot, err := eng().capture.ScreenRect(x, y, 1, 1)
	if err != nil {
		setStatusMsg("error", "取色失败: %v", err)
		return
	}
	hex, err := pin.PickColor(shot.Image, 0, 0, rb.ColorHex)
	if err != nil {
		setStatusMsg("error", "取色失败: %v", err)
		return
	}
	val, _ := pin.PickColor(shot.Image, 0, 0, colorFmt())
	hsl, _ := pin.PickColor(shot.Image, 0, 0, rb.ColorHSL)
	hsv, _ := pin.PickColor(shot.Image, 0, 0, rb.ColorHSV)
	setPickedColor(hex)
	setPickRGB(val)
	setPickHSL(hsl)
	setPickHSV(hsv)
	_ = platform.Clipboard.SetText(hex)
	setStatusMsg("ok", "已取色 %s（已复制 HEX）", val)
}

// ---- 框选覆盖层（独立进程）----

type regionResult struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func beginRegionSelect() {
	if !overlayRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer overlayRunning.Store(false)
		out := filepath.Join(os.TempDir(), fmt.Sprintf("pin-region-%d.json", time.Now().UnixNano()))
		defer os.Remove(out)
		cmd := exec.Command(selfBin(), "-mode=overlay", "-out="+out)
		if err := cmd.Run(); err != nil {
			debugf("覆盖层进程退出: %v", err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			setStatusMsg("idle", "已取消框选")
			return
		}
		var r regionResult
		if err := json.Unmarshal(data, &r); err != nil || r.W < 4 || r.H < 4 {
			setStatusMsg("idle", "选区过小，已取消")
			return
		}
		shot, err := eng().capture.ScreenRect(r.X, r.Y, r.W, r.H)
		if err != nil {
			setStatusMsg("error", "区域抓屏失败: %v", err)
			return
		}
		loadShot(shot)
		openEditorProcess(shot, r.X, r.Y)
	}()
}

func runOverlay(outPath string) {
	sc, err := pin.NewCaptureService("").PrimaryScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "覆盖层无显示器:", err)
		os.Exit(1)
	}
	handle := app.Use(rb.NewBackend())
	_, err = handle.Render(func() any { return Overlay(scene.Props{}) }, app.WindowConfig{
		Title: "Pin 框选", Width: sc.Bounds.Width, Height: sc.Bounds.Height,
		X: sc.Bounds.X, Y: sc.Bounds.Y,
		Decorated: app.NoDecorations(), Transparent: true, AlwaysOnTop: true,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "覆盖层创建失败:", err)
		os.Exit(1)
	}
	defer handle.Close()

	var x0, y0, x1, y1 int
	var dragging bool
	setOvScreenW(sc.Bounds.Width)
	setOvScreenH(sc.Bounds.Height)

	inp := pin.NewInputService()
	inp.SetHandler(func(ev pin.GlobalInputEvent) {
		switch ev.Type {
		case "mouse_down":
			if ev.Button == 0 {
				dragging = true
				x0, y0, x1, y1 = ev.X, ev.Y, ev.X, ev.Y
				updateOv(sc.Bounds, x0, y0, x1, y1)
			}
		case "mouse_move":
			if dragging {
				x1, y1 = ev.X, ev.Y
				updateOv(sc.Bounds, x0, y0, x1, y1)
			}
		case "mouse_up":
			if dragging && ev.Button == 0 {
				dragging = false
				x1, y1 = ev.X, ev.Y
				x, y := minInt(x0, x1), minInt(y0, y1)
				w, h := absInt(x1-x0), absInt(y1-y0)
				if w >= 4 && h >= 4 {
					b, _ := json.Marshal(regionResult{X: x, Y: y, W: w, H: h})
					_ = os.WriteFile(outPath, b, 0o644)
				}
				_ = handle.Close()
			}
		case "key_down":
			if ev.Key == "Escape" {
				_ = handle.Close()
			}
		}
	})
	if err := inp.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "覆盖层全局输入失败:", err)
		os.Exit(1)
	}
	defer inp.Stop()
	go func() {
		for {
			inp.Pump()
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_ = handle.Run()
}

func updateOv(b pin.Rect, x0, y0, x1, y1 int) {
	ox, oy := x0-b.X, y0-b.Y
	cx, cy := x1-b.X, y1-b.Y
	setOvX(minInt(ox, cx))
	setOvY(minInt(oy, cy))
	setOvW(absInt(cx - ox))
	setOvH(absInt(cy - oy))
}

// ---- 标注编辑器（独立进程）----

func saveShotPNG(shot *pin.Shot) (string, error) {
	e := eng()
	p := filepath.Join(e.board.WorkDir(), fmt.Sprintf("pin_%d.png", time.Now().UnixNano()))
	return e.capture.SavePNG(shot, p)
}

func loadImageRGBA(path string) (*image.RGBA, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return pin.ToRGBA(img), nil
}

func openEditorProcess(shot *pin.Shot, px, py int) {
	p, err := saveShotPNG(shot)
	if err != nil {
		setStatusMsg("error", "保存截图失败: %v", err)
		return
	}
	cmd := exec.Command(selfBin(), "-mode=editor", "-image="+p,
		"-tool="+tool(), "-ocrlang="+ocrLang(),
		"-color="+color(), "-stroke="+fmt.Sprint(stroke()),
		"-mosaic="+fmt.Sprint(mosaic()), "-blur="+fmt.Sprint(blur()),
		"-ex="+fmt.Sprint(px), "-ey="+fmt.Sprint(py))
	startDetached(cmd)
	setStatusMsg("ok", "标注窗口已打开：拖拽绘制，Ctrl+Z 撤销，Esc 关闭")
}

func startDetached(cmd *exec.Cmd) {
	if os.Getenv("PIN_DEBUG") != "" {
		logFile, _ := os.OpenFile("/tmp/pin-child.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if logFile != nil {
			cmd.Stdout, cmd.Stderr = logFile, logFile
		}
	}
	if err := cmd.Start(); err != nil {
		debugf("启动子进程失败: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func runEditor(imagePath, toolName, clr, ocrLangStr string, sw, fmtColor, mosaicSize, blurRadius, ex, ey int) {
	img, err := loadImageRGBA(imagePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取图像失败:", err)
		os.Exit(1)
	}
	iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
	sc, err := pin.NewCaptureService("").PrimaryScreen()
	limitW, limitH := 1100, 720
	if err == nil {
		limitW, limitH = sc.Bounds.Width*85/100, sc.Bounds.Height*85/100
	}
	scale := 1.0
	if float64(iw) > float64(limitW) {
		scale = float64(limitW) / float64(iw)
	}
	if float64(ih)*scale > float64(limitH) {
		scale = float64(limitH) / float64(ih)
	}
	w := maxInt(160, int(float64(iw)*scale))
	h := maxInt(120, int(float64(ih)*scale))

	geom := editorLayout(iw, ih, w, h)
	editorImagePath = imagePath
	edGeom := geom
	ed := pin.NewEditor(img)
	// 显示图预缩放到显示尺寸再给 <img>（1:1 显示；GX <img> 自身缩放渲染会全黑）。
	initImg := img
	if geom.ImgW > 0 && geom.ImgH > 0 && (geom.ImgW != iw || geom.ImgH != ih) {
		initImg = displayResize(img, geom.ImgW, geom.ImgH)
	}
	uri, _ := rgbaToDataURI(initImg)
	setEditorURI(uri)
	setEditorW(w)
	setEditorH(h)
	setTool(toolName)
	setColor(clr)
	setStroke(sw)
	setColorFmt(fmtColor)
	setMosaic(mosaicSize)
	setBlur(blurRadius)
	if ocrLangStr != "" {
		setOcrLang(ocrLangStr)
	}
	publishEditorBar(geom)

	// 窗口位置：框选/窗口截图传来了来源坐标 → 编辑器贴着原图位置打开（PixPin 式）；
	// 全屏截图等没有明确位置 → 在屏幕内居中。
	posX, posY := 0, 0
	if ex >= 0 && ey >= 0 {
		posX, posY = ex-geom.ImgX, ey-geom.ImgY
	} else if err == nil {
		posX = sc.Bounds.X + maxInt(0, (sc.Bounds.Width-geom.WinW)/2)
		posY = sc.Bounds.Y + maxInt(0, (sc.Bounds.Height-geom.WinH)/2)
	}

	handle := app.Use(rb.NewBackend())
	a, err := handle.Render(func() any { return EditorCanvas(scene.Props{}) }, app.WindowConfig{
		Title: fmt.Sprintf("Pin 标注 · %d×%d（拖拽绘制 / Ctrl+Z 撤销 / Ctrl+S 保存 / Esc 关闭）", iw, ih),
		Width: geom.WinW, Height: geom.WinH, X: posX, Y: posY,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "标注窗口创建失败:", err)
		os.Exit(1)
	}
	defer handle.Close()
	win := handle.WindowOf(a).(*rb.Window)
	// WindowConfig 的 X/Y 在部分后端创建时不生效；创建初期 winit 还会重设默认位置，
	// 所以这里重试定位直到 GetBounds 与目标一致（最多 ~1.5s）。
	go func() {
		for i := 0; i < 30; i++ {
			time.Sleep(50 * time.Millisecond)
			bx, by, _, _, err := platform.WindowCtl.GetBounds()
			if err != nil {
				continue
			}
			if bx == posX && by == posY {
				return
			}
			if serr := platform.WindowCtl.SetPosition(posX, posY); serr != nil {
				debugf("editor SetPosition(%d,%d) 失败: %v", posX, posY, serr)
			}
		}
	}()

	var drawing bool
	var sx0, sy0 int
	var pts [][2]float64
	var lastPX, lastPY int
	// displaySrc 把编辑帧转成显示用 src：预缩放到显示尺寸的 data URI
	// （GX <img> 自身缩放渲染会全黑，必须 1:1 显示；编辑数据仍是原分辨率）。
	displaySrc := func(img *image.RGBA) (string, bool) {
		if img == nil {
			return "", false
		}
		dw, dh := edGeom.ImgW, edGeom.ImgH
		if dw > 0 && dh > 0 && (dw != img.Bounds().Dx() || dh != img.Bounds().Dy()) {
			img = displayResize(img, dw, dh)
		}
		u, err := rgbaToDataURI(img)
		return u, err == nil
	}
	refresh := func() {
		result := ed.Result()
		if result == nil {
			return
		}
		u, ok := displaySrc(result)
		if !ok {
			return
		}
		setEditorURI(u)
		_ = a.DrawNow()
	}
	// previewFromImage 实时预览：把「当前帧 + 绘制中形状」直接上屏（不进撤销栈）。
	previewFromImage := func(img *image.RGBA) {
		if img == nil {
			return
		}
		u, ok := displaySrc(img)
		if !ok {
			return
		}
		setEditorURI(u)
		_ = a.DrawNow()
	}
	// previewShape 按当前工具构造「绘制中」形状（滤镜/OCR 选取走 PreviewFilter 分支）。
	previewFilter := func(x, y int) *image.RGBA {
		r := image.Rect(minInt(sx0, x), minInt(sy0, y), maxInt(sx0, x)+1, maxInt(sy0, y)+1)
		if r.Dx() < 4 || r.Dy() < 4 {
			return nil
		}
		switch tool() {
		case "mosaic":
			return ed.PreviewFilter(r, rb.FilterMosaic, float32(mosaicSize))
		case "blur":
			return ed.PreviewFilter(r, rb.FilterBlur, float32(blurRadius))
		case "spotlight":
			return ed.PreviewFilter(r, rb.FilterSpotlight, 0.7)
		}
		return nil
	}
	previewShape := func(x, y int) *pin.Shape {
		sw := float64(stroke())
		clr := color()
		var s pin.Shape
		switch tool() {
		case "rect":
			s = pin.RectShape(float64(minInt(sx0, x)), float64(minInt(sy0, y)),
				float64(absInt(x-sx0)), float64(absInt(y-sy0)), sw, clr, false)
		case "ellipse":
			s = pin.EllipseShape(float64(minInt(sx0, x)), float64(minInt(sy0, y)),
				float64(absInt(x-sx0)), float64(absInt(y-sy0)), sw, clr, false)
		case "line", "arrow":
			s = pin.LineShape(float64(sx0), float64(sy0), float64(x), float64(y), sw, clr, tool() == "arrow")
		case "brush":
			if len(pts) < 2 {
				return nil
			}
			s = pin.BrushShape(pts, sw, clr)
		default:
			return nil
		}
		return &s
	}
	save := func() {
		if result := ed.Result(); result != nil {
			png, err := rb.EncodeCapturePNG(result)
			if err == nil {
				_ = os.WriteFile(imagePath, png, 0o644)
			}
		}
	}
	editorRef.ed = ed
	editorRef.geom = edGeom
	editorRef.refresh = refresh
	editorRef.save = save
	editorRef.close = func() { _ = handle.Close() }
	inputHit := rb.NewHitTranslator()
	win.SetDispatcher(func(ev rb.InputEvent) {
		root := a.Instance().Root()
		if root == nil {
			return
		}
		// 组件层优先：悬浮工具条/弹出面板的按钮点击交给 GX 处理。
		if hit, ok := inputHit.ToInputHit(ev); ok {
			consumed := widgets.ApplyInputHit(root, hit)
			if consumed {
				return
			}
		}
		// click 事件派发 onClick（对齐主窗口 wireMainDispatcher）。
		if ev.Kind == "click" {
			if n := findNode(root, ev.NodeID); n != nil {
				widgets.Focus(n)
				n.DispatchBubble("onClick", scene.EventContext{
					Raw: "rust-pointer",
					Synthetic: &scene.SyntheticEvent{
						Type: scene.EvClick, NativeName: "onClick",
						Target: n, CurrentTarget: n,
						X: float64(ev.X), Y: float64(ev.Y),
					},
				})
			}
			return
		}
		// 工具条/面板空白区域不进入绘图层。
		if ev.Kind == "pointer_down" && hitEditorBar(int(ev.X), int(ev.Y)) {
			return
		}
		x := int((ev.X - float32(edGeom.ImgX)) * float32(iw) / float32(maxInt(1, edGeom.ImgW)))
		y := int((ev.Y - float32(edGeom.ImgY)) * float32(ih) / float32(maxInt(1, edGeom.ImgH)))
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		switch ev.Kind {
		case "pointer_down":
			debugf("editor ptr_down ev=(%v,%v) img=(%v,%v,%v,%v) -> imgpt=(%d,%d) tool=%s", ev.X, ev.Y, edGeom.ImgX, edGeom.ImgY, edGeom.ImgW, edGeom.ImgH, x, y, tool())
			drawing, sx0, sy0 = true, x, y
			lastPX, lastPY = x, y
			pts = [][2]float64{{float64(x), float64(y)}}
		case "pointer_move":
			if drawing {
				pts = append(pts, [2]float64{float64(x), float64(y)})
				// 实时预览：位移 >= 3px 才重渲染，避免高频 move 卡顿。
				if absInt(x-lastPX)+absInt(y-lastPY) >= 3 {
					lastPX, lastPY = x, y
					switch {
					case tool() == "mosaic" || tool() == "blur" || tool() == "spotlight":
						if img := previewFilter(x, y); img != nil {
							previewFromImage(img)
						}
					default:
						if s := previewShape(x, y); s != nil {
							previewFromImage(ed.PreviewShape(*s))
						}
					}
				}
			}
		case "pointer_up":
			if !drawing {
				return
			}
			drawing = false
			debugf("editor ptr_up imgpt=(%d,%d)-(%d,%d) tool=%s pts=%d", sx0, sy0, x, y, tool(), len(pts))
			commitStroke(ed, tool(), color(), float64(stroke()), colorFmt(), mosaicSize, blurRadius,
				sx0, sy0, x, y, pts)
			refresh()
			save()
		case "key":
			if ev.Mods == "ctrl" && ev.Text == "z" {
				if ed.Undo() {
					refresh()
					save()
				}
			} else if ev.Mods == "ctrl" && ev.Text == "s" {
				save()
				_ = platform.Clipboard.SetText(imagePath)
			} else if ev.Text == "Escape" {
				_ = handle.Close()
			}
		}
	})
	_ = handle.Run()
}

func ocrSelectAndCopy(img *image.RGBA, r image.Rectangle) {
	res, err := pin.RecognizeText(img, ocrLang())
	if err != nil {
		setStatusMsg("error", "OCR 识别失败: %v", err)
		return
	}
	txt := pin.TextInRect(res, r)
	if txt == "" {
		if w, ok := pin.HitWord(res, r.Min.X+r.Dx()/2, r.Min.Y+r.Dy()/2); ok {
			txt = w.Text
		}
	}
	if txt == "" {
		setStatusMsg("idle", "选区内未识别到文字")
		return
	}
	applyOCRResult(res)
	if err := platform.Clipboard.SetText(txt); err != nil {
		setStatusMsg("error", "复制失败: %v", err)
		return
	}
	setStatusMsg("ok", "已划选复制: %s", txt)
}

func commitStroke(ed *pin.Editor, t, clr string, sw float64, fmtColor, mosaicSize, blurRadius int,
	x0, y0, x1, y1 int, pts [][2]float64) {
	if t == "ocr_select" {
		r := image.Rect(minInt(x0, x1), minInt(y0, y1), maxInt(x0, x1)+1, maxInt(y0, y1)+1)
		if r.Dx() < 8 || r.Dy() < 8 {
			r = image.Rect(x1-12, y1-12, x1+12, y1+12)
		}
		ocrSelectAndCopy(ed.Result(), r)
		return
	}
	if t == "picker" {
		if val, err := ed.ColorAt(x1, y1, fmtColor); err == nil {
			hex, _ := ed.ColorAt(x1, y1, rb.ColorHex)
			_ = platform.Clipboard.SetText(hex)
			setPickedColor(hex)
			setPickRGB(val)
			setStatusMsg("ok", "已取色 %s", val)
		}
		return
	}
	if t == "mosaic" || t == "blur" || t == "spotlight" {
		r := image.Rect(minInt(x0, x1), minInt(y0, y1), maxInt(x0, x1)+1, maxInt(y0, y1)+1)
		if r.Dx() < 4 || r.Dy() < 4 {
			return
		}
		kind, param := rb.FilterMosaic, float32(mosaicSize)
		if t == "blur" {
			kind, param = rb.FilterBlur, float32(blurRadius)
		} else if t == "spotlight" {
			kind, param = rb.FilterSpotlight, 0.7
		}
		if err := ed.ApplyFilter(r, kind, param); err != nil {
			debugf("editor ApplyFilter(%v, kind=%d, param=%v) 失败: %v", r, kind, param, err)
			setStatusMsg("error", "滤镜失败: %v", err)
		} else {
			debugf("editor ApplyFilter ok rect=%v", r)
		}
		return
	}
	var shape pin.Shape
	switch t {
	case "rect":
		shape = pin.RectShape(float64(minInt(x0, x1)), float64(minInt(y0, y1)),
			float64(absInt(x1-x0)), float64(absInt(y1-y0)), sw, clr, false)
	case "ellipse":
		shape = pin.EllipseShape(float64(minInt(x0, x1)), float64(minInt(y0, y1)),
			float64(absInt(x1-x0)), float64(absInt(y1-y0)), sw, clr, false)
	case "line", "arrow":
		shape = pin.LineShape(float64(x0), float64(y0), float64(x1), float64(y1), sw, clr, t == "arrow")
	case "brush":
		shape = pin.BrushShape(pts, sw, clr)
	default:
		return
	}
	if err := ed.DrawAnnotations([]pin.Shape{shape}); err != nil {
		setStatusMsg("error", "标注失败: %v", err)
	}
}

// ---- 桌面贴图（独立进程）----

func pinShot(shot *pin.Shot) {
	if shot == nil || shot.Image == nil {
		return
	}
	e := eng()
	uri, err := rgbaToDataURI(shot.Image)
	if err != nil {
		setStatusMsg("error", "贴图编码失败: %v", err)
		return
	}
	_ = uri
	p, err := saveShotPNG(shot)
	if err != nil {
		setStatusMsg("error", "贴图落盘失败: %v", err)
		return
	}
	w, h := shot.Image.Bounds().Dx(), shot.Image.Bounds().Dy()
	sc, err := e.capture.PrimaryScreen()
	x, y := 80, 80
	if err == nil {
		x = sc.Bounds.X + 40 + 24*(len(e.pinWins)%6)
		y = sc.Bounds.Y + 40 + 24*(len(e.pinWins)%6)
	}
	item := e.board.Add(pin.PinItem{
		Title: shot.Title, PNGPath: p, X: x, Y: y, Width: w, Height: h,
		Opacity: 0.96, AlwaysOnTop: true, Passthrough: true, Source: shot.Source,
	})
	e.pinWins[item.ID] = true
	cmd := exec.Command(selfBin(), "-mode=pin", "-image="+p,
		"-x="+strconv.Itoa(x), "-y="+strconv.Itoa(y),
		"-w="+strconv.Itoa(w), "-h="+strconv.Itoa(h), "-id="+item.ID)
	startDetached(cmd)
	syncLists()
	setStatusMsg("ok", "已贴图 %d×%d", w, h)
}

func runPinWindow(imagePath, id string, x, y, w, h int) {
	uri, err := dataURIFromFile(imagePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "贴图读取失败:", err)
		os.Exit(1)
	}
	handle := app.Use(rb.NewBackend())
	a, err := handle.Render(func() any { return PinCanvas(scene.Props{"uri": uri}) }, app.WindowConfig{
		Title: "Pin 贴图", Width: w, Height: h, X: x, Y: y,
		Decorated: app.NoDecorations(), Transparent: true, AlwaysOnTop: true,
		Opacity: 0.96,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "贴图窗口创建失败:", err)
		os.Exit(1)
	}
	defer handle.Close()
	win := handle.WindowOf(a).(*rb.Window)
	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = win.SetMousePassthroughMode(rb.PassthroughRegion)
	}()
	var dragging bool
	var dx, dy, bx, by int
	win.SetDispatcher(func(ev rb.InputEvent) {
		switch ev.Kind {
		case "pointer_down":
			px, py, _, _, err := platform.WindowCtl.GetBounds()
			if err != nil {
				return
			}
			dragging, dx, dy, bx, by = true, int(ev.X), int(ev.Y), px, py
			_ = win.SetMousePassthroughMode(rb.PassthroughOff)
		case "pointer_move":
			if dragging {
				_ = platform.WindowCtl.SetPosition(bx+int(ev.X)-dx, by+int(ev.Y)-dy)
			}
		case "pointer_up":
			if dragging {
				dragging = false
				_ = win.SetMousePassthroughMode(rb.PassthroughRegion)
			}
		}
	})
	_ = handle.Run()
}

func dataURIFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
