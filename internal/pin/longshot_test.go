package pin

import (
	"image"
	"testing"
)

// makePage 生成合成「网页」：每行颜色由行号唯一编码（保证对齐唯一解），
// 每 100 行叠一条稍亮的横带便于肉眼观察。
func makePage(w, pageH int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, pageH))
	for y := 0; y < pageH; y++ {
		r := uint8((y * 7) % 251)
		g := uint8((y * 13) % 247)
		b := uint8(120 + (y/100)%4*30)
		row := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			o := x * 4
			row[o], row[o+1], row[o+2], row[o+3] = r, g, b, 255
		}
	}
	return img
}

// windowAt 从长页截取 [yOff, yOff+winH) 窗口帧。
func windowAt(page *image.RGBA, yOff, winH int) *image.RGBA {
	w := page.Bounds().Dx()
	out := image.NewRGBA(image.Rect(0, 0, w, winH))
	copyRows(out, 0, page, yOff, winH)
	return out
}

func TestStitchSyntheticPage(t *testing.T) {
	page := makePage(300, 800) // 800 行长页
	winH := 200
	// 模拟用户分 4 次滚到底：位移 0/150/300/450/600（最后窗口不足 200，补齐边界）
	offsets := []int{0, 150, 300, 450}
	var frames []*image.RGBA
	for _, off := range offsets {
		frames = append(frames, windowAt(page, off, winH))
	}
	out := Stitch(frames)
	if out == nil {
		t.Fatal("Stitch 返回 nil")
	}
	// 期望高度：最后窗口 [450, 650)，页面 800 行还有 [650,800) 未覆盖——
	// 拼接只覆盖帧内容，总高 = 450+200 = 650
	if got := out.Bounds().Dy(); got != 650 {
		t.Fatalf("拼接高度 = %d，期望 650", got)
	}
	// 内容校验：拼接图每行应与原页对应行一致（抽查）
	for _, y := range []int{0, 100, 250, 410, 649} {
		src := windowAt(page, y, 1)
		if !rowsEqual(out, y, src, 0) {
			t.Fatalf("行 %d 内容不一致", y)
		}
	}
}

func TestStitchSingleAndNoScroll(t *testing.T) {
	page := makePage(200, 400)
	one := Stitch([]*image.RGBA{windowAt(page, 0, 200)})
	if one == nil || one.Bounds().Dy() != 200 {
		t.Fatalf("单帧拼接应原样返回，实得 %v", one)
	}
	// 全部未滚动（dy=0 连续两帧）→ 只保留首帧内容
	f := windowAt(page, 50, 200)
	out := Stitch([]*image.RGBA{f, f, f})
	if out == nil || out.Bounds().Dy() != 200 {
		t.Fatalf("未滚动拼接应止于首帧，实得高 %v", out)
	}
}

func TestStitchNilAndTiny(t *testing.T) {
	if Stitch(nil) != nil {
		t.Fatal("nil 帧应返回 nil")
	}
	if Stitch([]*image.RGBA{nil, image.NewRGBA(image.Rect(0, 0, 10, 10))}) == nil {
		t.Fatal("有效单帧不应返回 nil")
	}
	// 过小窗口（无足够重叠）应安全返回
	small := makePage(10, 30)
	out := Stitch([]*image.RGBA{windowAt(small, 0, 10), windowAt(small, 5, 10)})
	if out == nil {
		t.Fatal("小窗口应能至少返回首帧")
	}
}

func rowsEqual(a *image.RGBA, ay int, b *image.RGBA, by int) bool {
	w := a.Bounds().Dx()
	if by >= b.Bounds().Dy() || ay >= a.Bounds().Dy() {
		return false
	}
	ar := a.Pix[ay*a.Stride : ay*a.Stride+w*4]
	br := b.Pix[by*b.Stride : by*b.Stride+w*4]
	for i := 0; i < w*4; i += 4 {
		d := int(ar[i]) - int(br[i])
		if d < -8 || d > 8 {
			return false
		}
	}
	return true
}
