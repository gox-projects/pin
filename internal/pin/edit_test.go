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
