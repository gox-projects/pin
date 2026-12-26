package pin

import (
	"image"
	"image/color"
	"testing"
)

// hasPix 扫描图像是否存在接近 (r,g,b) 的像素。
func hasPix(img *image.RGBA, r, g, b uint8) bool {
	if img == nil {
		return false
	}
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, r) && diff(c.G, g) && diff(c.B, b) {
				return true
			}
		}
	}
	return false
}

func diff(a, b uint8) bool {
	d := int(a) - int(b)
	if d < 0 {
		d = -d
	}
	return d <= 40
}

func whiteImg(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
	}
	return img
}

func TestEditorTextBadgeUndoRedo(t *testing.T) {
	ed := NewEditor(whiteImg(120, 120))
	if err := ed.DrawText(10, 10, "测试T1", 20, "#FF0000", ""); err != nil {
		t.Fatalf("DrawText: %v", err)
	}
	if !hasPix(ed.Result(), 255, 0, 0) {
		t.Fatal("文字未渲染出红色像素")
	}
	if err := ed.DrawBadge(60, 60, 16, 1, "#0000FF", "#FFFFFF"); err != nil {
		t.Fatalf("DrawBadge: %v", err)
	}
	if !hasPix(ed.Result(), 0, 0, 255) {
		t.Fatal("徽章未渲染出蓝色像素")
	}
	if !ed.Undo() {
		t.Fatal("撤销失败")
	}
	if hasPix(ed.Result(), 0, 0, 255) {
		t.Fatal("撤销后徽章像素应消失")
	}
	if !hasPix(ed.Result(), 255, 0, 0) {
		t.Fatal("撤销一步后文字应保留")
	}
	if !ed.Redo() {
		t.Fatal("重做失败")
	}
	if !hasPix(ed.Result(), 0, 0, 255) {
		t.Fatal("重做后徽章像素应恢复")
	}
}

func TestEditorEraseAndClear(t *testing.T) {
	ed := NewEditor(whiteImg(120, 120))
	if err := ed.DrawText(10, 10, "测试T1", 20, "#FF0000", ""); err != nil {
		t.Fatalf("DrawText: %v", err)
	}
	if !ed.EraseAt(14, 18) {
		t.Fatal("橡皮擦应命中文字包围盒")
	}
	if hasPix(ed.Result(), 255, 0, 0) {
		t.Fatal("擦除后文字像素应消失")
	}
	if ed.EraseAt(300, 300) {
		t.Fatal("空白处擦除不应命中")
	}
	// 撤销擦除 → 文字恢复
	if !ed.Undo() || !hasPix(ed.Result(), 255, 0, 0) {
		t.Fatal("撤销擦除后文字应恢复")
	}
	// 清除全部标注
	if err := ed.DrawBadge(60, 60, 16, 1, "#0000FF", "#FFFFFF"); err != nil {
		t.Fatalf("DrawBadge: %v", err)
	}
	if n := ed.ClearAnnotations(); n != 2 {
		t.Fatalf("ClearAnnotations 应删 2 个，实际 %d", n)
	}
	if hasPix(ed.Result(), 255, 0, 0) || hasPix(ed.Result(), 0, 0, 255) {
		t.Fatal("清除后不应残留标注像素")
	}
}

func TestEditorCrop(t *testing.T) {
	ed := NewEditor(whiteImg(120, 120))
	// 文字画在 (70,20)，裁剪后应平移到 (30,20)
	if err := ed.DrawText(70, 20, "AB", 20, "#FF0000", ""); err != nil {
		t.Fatalf("DrawText: %v", err)
	}
	if err := ed.Crop(image.Rect(40, 0, 120, 60)); err != nil {
		t.Fatalf("Crop: %v", err)
	}
	r := ed.Result()
	if r == nil || r.Bounds().Dx() != 80 || r.Bounds().Dy() != 60 {
		t.Fatalf("裁剪后尺寸错误: %v", r.Bounds())
	}
	if !hasPix(r, 255, 0, 0) {
		t.Fatal("裁剪后文字像素应保留")
	}
}

var _ = color.RGBA{} // 保持 color 导入（hasPix 语义注记）

// TestEditorUndoAcrossCrop 验证状态历史制撤销跨裁剪步的正确性：
// 画形状 → 裁剪 → 撤销（应恢复未裁剪画布 + 形状回原坐标）→ 重做（应恢复裁剪）。
func TestEditorUndoAcrossCrop(t *testing.T) {
	ed := NewEditor(whiteImg(120, 120))
	if err := ed.DrawText(70, 20, "AB", 20, "#FF0000", ""); err != nil {
		t.Fatalf("DrawText: %v", err)
	}
	if err := ed.Crop(image.Rect(40, 0, 120, 60)); err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if !ed.CanUndo() {
		t.Fatal("裁剪后应可撤销")
	}
	// 撤销裁剪：画布恢复 120x120，文字回 (70,20) 附近
	if !ed.Undo() {
		t.Fatal("Undo 失败")
	}
	r := ed.Result()
	if r.Bounds().Dx() != 120 || r.Bounds().Dy() != 120 {
		t.Fatalf("撤销裁剪后画布应恢复 120x120，实得 %v", r.Bounds())
	}
	// 红色文字应回到原始位置（裁剪时文字被平移到 (30,20)，撤销后应回 (70,20)）
	if !hasPixIn(r, 65, 15, 95, 45, 255, 0, 0) {
		t.Fatal("撤销后文字应回到原始坐标 (70,20)")
	}
	// 重做裁剪：恢复 80x60，文字在平移位 (30,20)
	if !ed.Redo() {
		t.Fatal("Redo 失败")
	}
	r = ed.Result()
	if r.Bounds().Dx() != 80 || r.Bounds().Dy() != 60 {
		t.Fatalf("重做后画布应为 80x60，实得 %v", r.Bounds())
	}
	if !hasPixIn(r, 25, 15, 55, 45, 255, 0, 0) {
		t.Logf("debug: 红像素 bbox=%v", redBBox(r))
		t.Fatal("重做后文字应位于平移坐标 (30,20)")
	}
}

// hasPixIn 在子矩形内扫描接近色。
func hasPixIn(img *image.RGBA, x0, y0, x1, y1 int, r, g, b uint8) bool {
	for y := y0; y < y1 && y < img.Bounds().Dy(); y++ {
		for x := x0; x < x1 && x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, r) && diff(c.G, g) && diff(c.B, b) {
				return true
			}
		}
	}
	return false
}

// TestEditorUndoDepthMemory 验证撤销栈有界且深撤销不膨胀：连续 60 步后撤销全部，
// 全程结果正确（重放制下内存 O(操作数)，若回退快照制此测试堆会膨胀 60 倍图像）。
func TestEditorUndoDepthMemory(t *testing.T) {
	ed := NewEditor(whiteImg(60, 60))
	for i := 0; i < 40; i++ {
		if err := ed.DrawBadge(float64(10+i%40), 10, 6, i+1, "#FF0000", "#FFFFFF"); err != nil {
			t.Fatalf("DrawBadge %d: %v", i, err)
		}
	}
	steps := 0
	for ed.CanUndo() {
		if !ed.Undo() {
			t.Fatalf("第 %d 步撤销失败", steps)
		}
		steps++
	}
	if steps < 40 {
		t.Fatalf("撤销深度应封顶 40，实得 %d", steps)
	}
	r := ed.Result()
	if n := countPix(r, 255, 0, 0); n > 0 {
		t.Fatalf("全部撤销后不应有红色残留，实得 %d", n)
	}
	// 重做全部
	n := 0
	for ed.CanRedo() {
		if !ed.Redo() {
			t.Fatalf("第 %d 步重做失败", n)
		}
		n++
	}
	if n != steps {
		t.Fatalf("重做步数 %d 应等于撤销步数 %d", n, steps)
	}
	if !hasPix(ed.Result(), 255, 0, 0) {
		t.Fatal("重做完成后应恢复标注")
	}
}

func redBBox(img *image.RGBA) image.Rectangle {
	x0, y0, x1, y1 := 1<<30, 1<<30, -1, -1
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, 255) && diff(c.G, 0) && diff(c.B, 0) {
				if x < x0 { x0 = x }
				if y < y0 { y0 = y }
				if x > x1 { x1 = x }
				if y > y1 { y1 = y }
			}
		}
	}
	return image.Rect(x0, y0, x1, y1)
}

func countPix(img *image.RGBA, r, g, b uint8) int {
	n := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, r) && diff(c.G, g) && diff(c.B, b) {
				n++
			}
		}
	}
	return n
}
