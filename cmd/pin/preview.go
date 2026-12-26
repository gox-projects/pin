package main

// preview.go —— 编辑器「绘制中」实时预览的矢量渲染。
//
// 旧行为：每次拖拽 move 都把形状烙进全帧副本 → PNG 编码 → base64 dataURI →
// GX img 重新解码上屏，双重编解码让拖拽明显卡顿。
//
// 新行为：
//   - 形状（矩形/椭圆/线/箭头/画笔）走 <canvas> 矢量指令叠加层，坐标直接
//     构造 canvas.Op（零图像拷贝、零编码），commit 时才真正烙进位图。
//   - 滤镜（马赛克/模糊/聚光）必须像素级处理，走编辑器主图位图预览路径
//     （PreviewFilter + 16ms 时间节流），节流后拖拽帧率平滑。

import (
	"math"
	"strconv"

	canvas "github.com/robertpanvip/gox-core/runtime/canvas"
	gxicon "github.com/robertpanvip/gox-core/runtime/icon"
	scene "github.com/robertpanvip/gox-core/runtime/scene"
)

// previewCanvasNode 把 canvas ops 渲染成 <canvas> 节点（矢量叠加层）。
//
// 关键：ops/w/h 必须以 getter 形式挂到 OpDynAttr 动态插槽上。GX 组件函数只执行
// 一次，若把求值后的字符串烤成静态 OpAttr，信号后续变化将永远不会上屏（预览
// 冻结在起笔第一笔，只有 commit 后才出现完整笔迹）。动态插槽由 GX 叶子 effect
// 驱动：信号变化 → SetPart → ChangeSetAttr 增量帧 → 后端重绘。
func previewCanvasNode(ops, w, h any) *scene.Instance {
	// 规整为 func() any：GX props getter 可能是 func() any / func() string，
	// Go 直调也可能传常量。
	get := func(v any) func() any {
		switch g := v.(type) {
		case func() any:
			return g
		case func() string:
			return func() any { return g() }
		default:
			return func() any { return v }
		}
	}
	numStr := func(g func() any) func() any {
		return func() any { return gxicon.NumString(g()) }
	}
	wGet, hGet := get(w), get(h)
	opsGet := get(ops)
	return scene.Render(scene.Template{
		// N 必须显式声明：compile 按 t.N 分配动态插槽，缺省 0 会把全部
		// OpDynAttr 静默丢弃（getter 永不求值，预览冻结）。
		N: 3,
		Ops: []scene.Op{
			{Code: scene.OpElem, Arg: "canvas"},
			{Code: scene.OpDynAttr, Key: "width", Slot: 0},
			{Code: scene.OpDynAttr, Key: "height", Slot: 1},
			{Code: scene.OpDynAttr, Key: canvas.PropKey, Slot: 2},
			{Code: scene.OpClose},
		},
	}, numStr(wGet), numStr(hGet), opsGet)
}

// shapePreviewOps 把绘制中形状转成显示坐标的 canvas 指令。
// sx/sy 是图像→显示的缩放比；坐标 x0,y0(起点)→x1,y1(当前)，pts 为画笔轨迹（图像坐标）。
func shapePreviewOps(t, clr string, sw float64, x0, y0, x1, y1 int, pts [][2]float64, sx, sy float64) []canvas.Op {
	fw := float64(sw) * (sx + sy) / 2
	if fw < 1 {
		fw = 1
	}
	cx0, cy0, cx1, cy1 := float64(x0)*sx, float64(y0)*sy, float64(x1)*sx, float64(y1)*sy
	round2 := func(v float64) float32 { return float32(math.Round(v*100) / 100) }
	switch t {
	case "rect":
		return []canvas.Op{{
			Kind: canvas.OpRect,
			X:    round2(math.Min(cx0, cx1)), Y: round2(math.Min(cy0, cy1)),
			W: round2(math.Abs(cx1 - cx0)), H: round2(math.Abs(cy1 - cy0)),
			Stroke: clr, StrokeWidth: float32(fw),
		}}
	case "ellipse":
		// SVG 椭圆的 4 段三次贝塞尔近似（kappa 0.5523），描边不填充。
		rx, ry := math.Abs(cx1-cx0)/2, math.Abs(cy1-cy0)/2
		mx, my := math.Min(cx0, cx1)+rx, math.Min(cy0, cy1)+ry
		k := 0.5523
		d := "M " + f2s(mx+rx) + " " + f2s(my) +
			" C " + f2s(mx+rx) + " " + f2s(my-k*ry) + " " + f2s(mx+k*rx) + " " + f2s(my-ry) + " " + f2s(mx) + " " + f2s(my-ry) +
			" C " + f2s(mx-k*rx) + " " + f2s(my-ry) + " " + f2s(mx-rx) + " " + f2s(my-k*ry) + " " + f2s(mx-rx) + " " + f2s(my) +
			" C " + f2s(mx-rx) + " " + f2s(my+k*ry) + " " + f2s(mx-k*rx) + " " + f2s(my+ry) + " " + f2s(mx) + " " + f2s(my+ry) +
			" C " + f2s(mx+k*rx) + " " + f2s(my+ry) + " " + f2s(mx+rx) + " " + f2s(my+k*ry) + " " + f2s(mx+rx) + " " + f2s(my) +
			" Z"
		return []canvas.Op{{Kind: canvas.OpPath, D: d, Stroke: clr, StrokeWidth: float32(fw)}}
	case "line":
		return []canvas.Op{{
			Kind: canvas.OpLine,
			X1:   round2(cx0), Y1: round2(cy0), X2: round2(cx1), Y2: round2(cy1),
			Stroke: clr, StrokeWidth: float32(fw),
		}}
	case "arrow":
		ops := []canvas.Op{{
			Kind: canvas.OpLine,
			X1:   round2(cx0), Y1: round2(cy0), X2: round2(cx1), Y2: round2(cy1),
			Stroke: clr, StrokeWidth: float32(fw),
		}}
		// 箭头头部：两翼线段（与一次性模式 DrawAnnotations 的形状语义对齐）。
		ang := math.Atan2(cy1-cy0, cx1-cx0)
		hl := fw*3 + 9
		a1 := ang + math.Pi*0.82
		a2 := ang - math.Pi*0.82
		ops = append(ops,
			canvas.Op{Kind: canvas.OpLine,
				X1: round2(cx1), Y1: round2(cy1),
				X2: round2(cx1 + hl*math.Cos(a1)), Y2: round2(cy1 + hl*math.Sin(a1)),
				Stroke: clr, StrokeWidth: float32(fw)},
			canvas.Op{Kind: canvas.OpLine,
				X1: round2(cx1), Y1: round2(cy1),
				X2: round2(cx1 + hl*math.Cos(a2)), Y2: round2(cy1 + hl*math.Sin(a2)),
				Stroke: clr, StrokeWidth: float32(fw)},
		)
		return ops
	case "pen", "brush":
		if len(pts) < 2 {
			return nil
		}
		d := ""
		for i, p := range pts {
			if i == 0 {
				d += "M " + f2s(p[0]*sx) + " " + f2s(p[1]*sy)
			} else {
				d += " L " + f2s(p[0]*sx) + " " + f2s(p[1]*sy)
			}
		}
		return []canvas.Op{{Kind: canvas.OpPath, D: d, Stroke: clr, StrokeWidth: float32(fw)}}
	}
	return nil
}

func f2s(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}
