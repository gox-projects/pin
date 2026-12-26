// icons_gen.go —— 工具条矢量图标（24×24 网格 SVG）。
//
// 全部为线性描边风格（fill="currentColor" 的少数实心元素同色），
// 经 widgets.icon 组件解析成 canvas 矢量指令绘制：放大缩小不失真、零位图。
// 颜色由组件 color 属性注入（覆盖 currentColor），灰/白两态共用一份 SVG。
package main

import (
	"strconv"

	canvas "github.com/robertpanvip/gox-core/runtime/canvas"
	gxicon "github.com/robertpanvip/gox-core/runtime/icon"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// iconsSVG 图标名 → SVG 文本。
var iconsSVG = map[string]string{
	// ---- 标注工具 ----
	"rect":    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/></svg>`,
	"ellipse": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="12" rx="8.5" ry="6.5"/></svg>`,
	"arrow":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M5 19 L17.5 6.5"/><path d="M11.5 6 L18 6 L18 12.5"/></svg>`,
	"pen":     `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 L4 16 L15 5 L19 9 L8 20 L4 20 Z"/><path d="M13.5 6.5 L17.5 10.5"/></svg>`,
	"mosaic": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><rect x="3" y="3" width="5" height="5" fill="currentColor" stroke="none"/><rect x="16" y="3" width="5" height="5" fill="currentColor" stroke="none"/><rect x="9.5" y="9.5" width="5" height="5" fill="currentColor" stroke="none"/><rect x="3" y="16" width="5" height="5" fill="currentColor" stroke="none"/><rect x="16" y="16" width="5" height="5" fill="currentColor" stroke="none"/></svg>`,
	"blur":    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 C12 3 5.5 11 5.5 15.5 A6.5 6.5 0 0 0 18.5 15.5 C18.5 11 12 3 12 3 Z"/></svg>`,
	"text":    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M6 6 L18 6 M12 6 L12 15 M6 20 L10 20 M14 20 L18 20"/></svg>`,

	// ---- 标注三件套 / 裁剪 / 清除 ----
	"textann": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><path d="M7 9.5 L17 9.5 M12 9.5 L12 15"/></svg>`,
	"badge":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M10 8.8 L12.2 7.6 L12.2 16.2"/></svg>`,
	"eraser":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M8.5 19 L4.8 15.3 A2 2 0 0 1 4.8 13.9 L13 5.7 A2 2 0 0 1 15.8 5.7 L19.5 9.4 A2 2 0 0 1 19.5 12.2 L12.7 19 Z"/><path d="M10.5 9.5 L15.5 14.5 M8.5 19 L19.5 19"/></svg>`,
	"crop":    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M7 3 L7 17 A2 2 0 0 0 9 19 L21 19"/><path d="M3 7 L17 7 A2 2 0 0 1 19 9 L19 21"/></svg>`,
	"clear":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5 L15 5 L16 8 L8 8 Z"/><path d="M6 8 L18 8 M8.5 8 L9.5 19.5 A1.5 1.5 0 0 0 11 21 L13 21 A1.5 1.5 0 0 0 14.5 19.5 L15.5 8"/></svg>`,

	// ---- 撤销 / 重做 ----
	"undo": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M8 5 L4 9 L8 13"/><path d="M4 9 L14 9 A5 5 0 0 1 14 19 L10 19"/></svg>`,
	"redo": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M16 5 L20 9 L16 13"/><path d="M20 9 L10 9 A5 5 0 0 0 10 19 L14 19"/></svg>`,

	// ---- 面板 ----
	"palette":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><circle cx="12" cy="12" r="9"/><circle cx="8.5" cy="9" r="1.4" fill="currentColor" stroke="none"/><circle cx="10" cy="14.5" r="1.4" fill="currentColor" stroke="none"/><circle cx="15" cy="8" r="1.4" fill="currentColor" stroke="none"/></svg>`,
	"textlines": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M4 6 L20 6 M4 12 L20 12 M4 18 L14 18"/></svg>`,

	// ---- 动作 ----
	"pin":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3 L15 3"/><path d="M10.5 3 L10.5 8 L7.5 12 L16.5 12 L13.5 8 L13.5 3"/><path d="M12 12 L12 21"/></svg>`,
	"copy":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="8.5" y="8.5" width="12" height="12" rx="2.5"/><path d="M15.5 8.5 L15.5 5.5 A2 2 0 0 0 13.5 3.5 L5.5 3.5 A2 2 0 0 0 3.5 5.5 L3.5 13.5 A2 2 0 0 0 5.5 15.5 L8.5 15.5"/></svg>`,
	"save":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 L12 15 M7.5 10.5 L12 15 L16.5 10.5 M4 16.5 L4 19.5 L20 19.5 L20 16.5"/></svg>`,
	"close": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M5 5 L19 19 M19 5 L5 19"/></svg>`,

	// ---- 常驻工具条 ----
	"shot": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M8 3.5 L5 3.5 A1.5 1.5 0 0 0 3.5 5 L3.5 8 M16 3.5 L19 3.5 A1.5 1.5 0 0 1 20.5 5 L20.5 8 M8 20.5 L5 20.5 A1.5 1.5 0 0 1 3.5 19 L3.5 16 M16 20.5 L19 20.5 A1.5 1.5 0 0 0 20.5 19 L20.5 16"/><circle cx="12" cy="12" r="2" fill="currentColor" stroke="none"/></svg>`,
	"win":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4.5" width="18" height="15" rx="2"/><path d="M3 9 L21 9"/><circle cx="6" cy="6.8" r="0.9" fill="currentColor" stroke="none"/><circle cx="8.5" cy="6.8" r="0.9" fill="currentColor" stroke="none"/></svg>`,
	"clip": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="5" y="4.5" width="14" height="17" rx="2"/><rect x="9" y="2.5" width="6" height="4" rx="1.2"/></svg>`,
	"ocr":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M6 6 L18 6 M12 6 L12 15 M6 20 L10 20 M14 20 L18 20"/></svg>`,
	"rec":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><circle cx="12" cy="12" r="6.5" fill="currentColor" stroke="none"/></svg>`,
	"pick": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 L5 15.5 L14.5 6 L18 9.5 L8.5 19 L4 20 Z"/><path d="M15.5 4.5 L19.5 8.5"/></svg>`,
	"cfg":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><circle cx="12" cy="12" r="3"/><path d="M12 2 L12 5 M12 19 L12 22 M4.2 4.2 L6.4 6.4 M17.6 17.6 L19.8 19.8 M2 12 L5 12 M19 12 L22 12 M4.2 19.8 L6.4 17.6 M17.6 6.4 L19.8 4.2"/></svg>`,
}

// iconSVG 取图标 SVG 文本；未知名字回退为 close（不崩溃）。
func iconSVG(name string) string {
	if s, ok := iconsSVG[name]; ok {
		return s
	}
	return iconsSVG["close"]
}

// svgIconNode 把 SVG 文本解析成 canvas 矢量节点（widgets.gx SvgIcon 的 Go 实现）。
// 解析失败安全降级为空白画布，不崩溃。
func svgIconNode(src string, size, color, strokeWidth any) *scene.Instance {
	s := gxicon.NumString(size)
	if s == "" {
		s = "18"
	}
	sz := 18.0
	if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
		sz = v
	}
	sw := 1.9
	if v := gxicon.NumString(strokeWidth); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			sw = f
		}
	}
	c, _ := color.(string)
	var ops []canvas.Op
	if src != "" {
		if parsed, err := gxicon.IconOps("", src, gxicon.ParseOptions{
			Size: float32(sz), Color: c, StrokeWidth: float32(sw),
		}); err == nil {
			ops = parsed
		}
	}
	return scene.Render(scene.Template{Ops: []scene.Op{
		{Code: scene.OpElem, Arg: "canvas"},
		{Code: scene.OpAttr, Key: "width", Arg: s},
		{Code: scene.OpAttr, Key: "height", Arg: s},
		{Code: scene.OpAttr, Key: canvas.PropKey, Arg: canvas.Encode(ops)},
		{Code: scene.OpClose},
	}})
}
