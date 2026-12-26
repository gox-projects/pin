package pin

import (
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"sync"
	"sync/atomic"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

// Shape 是一条几何标注，字段与 Rust gx_annotate_draw 的 JSON 对齐。
type Shape struct {
	Type   string       `json:"type"` // rect / ellipse / line / arrow / brush
	X      *float64     `json:"x,omitempty"`
	Y      *float64     `json:"y,omitempty"`
	Width  *float64     `json:"width,omitempty"`
	Height *float64     `json:"height,omitempty"`
	X1     *float64     `json:"x1,omitempty"`
	Y1     *float64     `json:"y1,omitempty"`
	X2     *float64     `json:"x2,omitempty"`
	Y2     *float64     `json:"y2,omitempty"`
	Stroke *float64     `json:"stroke,omitempty"`
	Color  string       `json:"color,omitempty"` // #RRGGBB
	Fill   bool         `json:"fill,omitempty"`
	Points [][2]float64 `json:"points,omitempty"` // brush 折线
}

// FilterOp 是一次滤镜操作。
type FilterOp struct {
	Rect  image.Rectangle
	Kind  int // rb.FilterMosaic / FilterBlur / FilterSpotlight
	Param float32
}

// Editor 是标注/滤镜编辑器，支持撤销重做。
// 每次编辑前把当前帧快照压入 undo 栈，保证撤销精确回到上一步像素。
type Editor struct {
	mu      sync.Mutex
	current *image.RGBA
	undo    []*image.RGBA
	redo    []*image.RGBA
	shapes  []Shape
	filters []FilterOp
	rev     atomic.Uint64 // 每次编辑成功自增，供 OCR 缓存判定图像是否变化
}

// Revision 返回当前工作图版本号；图像未变时 OCR 结果可直接复用。
func (e *Editor) Revision() uint64 { return e.rev.Load() }

// NewEditor 用源图创建编辑器（内部复制一份，不修改源图）。
func NewEditor(src *image.RGBA) *Editor {
	if src == nil {
		return &Editor{}
	}
	return &Editor{current: cloneRGBA(src)}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+b.Dx()*4], src.Pix[y*src.Stride:y*src.Stride+b.Dx()*4])
	}
	return out
}

func (e *Editor) pushUndo() {
	if e.current == nil {
		return
	}
	e.undo = append(e.undo, cloneRGBA(e.current))
	if len(e.undo) > 40 {
		e.undo = e.undo[1:]
	}
	e.redo = nil
}

// DrawAnnotations 追加一批标注并渲染到当前工作图。
func (e *Editor) DrawAnnotations(shapes []Shape) error {
	if len(shapes) == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return errors.New("编辑器无图像")
	}
	data, err := json.Marshal(shapes)
	if err != nil {
		return err
	}
	e.pushUndo()
	if err := rb.DrawAnnotations(e.current, string(data)); err != nil {
		// 渲染失败时回滚
		e.current = e.undo[len(e.undo)-1]
		e.undo = e.undo[:len(e.undo)-1]
		return err
	}
	e.shapes = append(e.shapes, shapes...)
	e.rev.Add(1)
	return nil
}

// ApplyFilter 对指定区域应用滤镜（马赛克/模糊/聚光灯）。
func (e *Editor) ApplyFilter(rect image.Rectangle, kind int, param float32) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return errors.New("编辑器无图像")
	}
	e.pushUndo()
	if err := rb.ApplyFilter(e.current, rect, kind, param); err != nil {
		e.current = e.undo[len(e.undo)-1]
		e.undo = e.undo[:len(e.undo)-1]
		return err
	}
	e.filters = append(e.filters, FilterOp{Rect: rect, Kind: kind, Param: param})
	e.rev.Add(1)
	return nil
}

// PreviewFilter 返回「当前帧 + 指定区域滤镜」的预览副本，不进撤销栈、不改编辑器状态
// （供拖拽马赛克/模糊时的实时跟手上屏）。
func (e *Editor) PreviewFilter(rect image.Rectangle, kind int, param float32) *image.RGBA {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return nil
	}
	out := cloneRGBA(e.current)
	if err := rb.ApplyFilter(out, rect, kind, param); err != nil {
		return nil
	}
	return out
}

// Undo 撤销一步编辑。
func (e *Editor) Undo() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.undo) == 0 {
		return false
	}
	e.redo = append(e.redo, cloneRGBA(e.current))
	e.current = e.undo[len(e.undo)-1]
	e.undo = e.undo[:len(e.undo)-1]
	if len(e.shapes) > 0 {
		e.shapes = e.shapes[:len(e.shapes)-1]
	}
	if len(e.filters) > 0 {
		e.filters = e.filters[:len(e.filters)-1]
	}
	e.rev.Add(1)
	return true
}

// Redo 重做一步编辑。
func (e *Editor) Redo() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.redo) == 0 {
		return false
	}
	e.undo = append(e.undo, cloneRGBA(e.current))
	e.current = e.redo[len(e.redo)-1]
	e.redo = e.redo[:len(e.redo)-1]
	e.rev.Add(1)
	return true
}

// CanUndo / CanRedo 返回撤销/重做可用状态。
func (e *Editor) CanUndo() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.undo) > 0 }
func (e *Editor) CanRedo() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.redo) > 0 }

// Result 返回当前编辑结果（副本）。
func (e *Editor) Result() *image.RGBA {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneRGBA(e.current)
}

// PreviewShape 返回叠加了一个「绘制中」形状的工作图副本——只用于拖拽实时
// 预览，不修改编辑器状态、不进撤销栈（形状由 DrawAnnotations 临时渲染）。
func (e *Editor) PreviewShape(s Shape) *image.RGBA {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return nil
	}
	out := cloneRGBA(e.current)
	if data, err := json.Marshal([]Shape{s}); err == nil {
		_ = rb.DrawAnnotations(out, string(data))
	}
	return out
}

// ColorAt 从当前工作图取色并按 fmt 格式化（HEX/RGB/HSL/HSV/RGBA）。
func (e *Editor) ColorAt(x, y, fmt int) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return "", errors.New("编辑器无图像")
	}
	return rb.ColorAt(e.current, x, y, fmt)
}

// PickColor 从任意图像取色。
func PickColor(img *image.RGBA, x, y, fmt int) (string, error) {
	return rb.ColorAt(img, x, y, fmt)
}

// ParseColor 解析颜色字符串。
func ParseColor(s string) (color.RGBA, error) { return rb.ParseColor(s) }

// Magnifier 生成以 (cx,cy) 为中心、半径 radius、放大 scale 倍的像素放大镜图。
// 同时返回中心像素颜色字符串（HEX）。
func Magnifier(img *image.RGBA, cx, cy, radius, scale int) (*image.RGBA, string, error) {
	if img == nil {
		return nil, "", errors.New("nil image")
	}
	if radius <= 0 {
		radius = 8
	}
	if scale <= 0 {
		scale = 8
	}
	hex, err := rb.ColorAt(img, cx, cy, rb.ColorHex)
	if err != nil {
		return nil, "", err
	}
	size := radius*2 + 1
	out := image.NewRGBA(image.Rect(0, 0, size*scale, size*scale))
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			p := image.Pt(cx+dx, cy+dy)
			if !p.In(img.Bounds()) {
				continue
			}
			c := img.RGBAAt(p.X, p.Y)
			ox, oy := (dx+radius)*scale, (dy+radius)*scale
			for yy := 0; yy < scale; yy++ {
				for xx := 0; xx < scale; xx++ {
					out.SetRGBA(ox+xx, oy+yy, c)
				}
			}
		}
	}
	// 中心十字准星（反色）
	mid := radius * scale
	for k := -scale; k <= scale; k++ {
		if mid+k >= 0 && mid+k < out.Bounds().Dy() {
			c := out.RGBAAt(mid, mid+k)
			out.SetRGBA(mid, mid+k, color.RGBA{255 - c.R, 255 - c.G, 255 - c.B, 255})
		}
		if mid+k >= 0 && mid+k < out.Bounds().Dx() {
			c := out.RGBAAt(mid+k, mid)
			out.SetRGBA(mid+k, mid, color.RGBA{255 - c.R, 255 - c.G, 255 - c.B, 255})
		}
	}
	return out, hex, nil
}

// 便捷构造函数（GX 桥接与 UI 直接调用）。
func F(x float64) *float64 { return &x }

func RectShape(x, y, w, h, stroke float64, hex string, fill bool) Shape {
	return Shape{Type: "rect", X: F(x), Y: F(y), Width: F(w), Height: F(h), Stroke: F(stroke), Color: hex, Fill: fill}
}

func EllipseShape(x, y, w, h, stroke float64, hex string, fill bool) Shape {
	return Shape{Type: "ellipse", X: F(x), Y: F(y), Width: F(w), Height: F(h), Stroke: F(stroke), Color: hex, Fill: fill}
}

func LineShape(x1, y1, x2, y2, stroke float64, hex string, arrow bool) Shape {
	t := "line"
	if arrow {
		t = "arrow"
	}
	return Shape{Type: t, X1: F(x1), Y1: F(y1), X2: F(x2), Y2: F(y2), Stroke: F(stroke), Color: hex}
}

func BrushShape(pts [][2]float64, stroke float64, hex string) Shape {
	return Shape{Type: "brush", Points: pts, Stroke: F(stroke), Color: hex}
}
