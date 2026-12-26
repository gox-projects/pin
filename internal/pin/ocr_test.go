package pin

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

func TestOCRGeometryHelpers(t *testing.T) {
	res := OCRResult{
		Text: "张三 13800138000",
		Words: []OCRWord{
			{Text: "张三", Box: rb.CaptureRect{X: 10, Y: 10, Width: 40, Height: 20}, Confidence: 95},
			{Text: "13800138000", Box: rb.CaptureRect{X: 60, Y: 10, Width: 120, Height: 20}, Confidence: 92},
			{Text: "OK", Box: rb.CaptureRect{X: 10, Y: 40, Width: 30, Height: 20}, Confidence: 99},
		},
		Lines: []OCRLine{
			{Text: "张三 13800138000", Box: rb.CaptureRect{X: 10, Y: 10, Width: 170, Height: 20}},
			{Text: "OK", Box: rb.CaptureRect{X: 10, Y: 40, Width: 30, Height: 20}},
		},
	}
	if w, ok := HitWord(res, 20, 20); !ok || w.Text != "张三" {
		t.Fatalf("HitWord 命中错误: %+v %v", w, ok)
	}
	if _, ok := HitWord(res, 500, 500); ok {
		t.Fatal("空白区域不应命中词")
	}
	if l, ok := HitLine(res, 100, 20); !ok || !strings.Contains(l.Text, "13800138000") {
		t.Fatalf("HitLine 命中错误: %+v %v", l, ok)
	}
	got := TextInRect(res, image.Rect(0, 0, 50, 35))
	if got != "张三" {
		t.Fatalf("划选第一行左侧应为「张三」，实际 %q", got)
	}
	got2 := TextInRect(res, image.Rect(55, 0, 200, 35))
	if got2 != "13800138000" {
		t.Fatalf("划选手机号应为号码，实际 %q", got2)
	}
	masks := MaskRects(res, []string{"张三", "1380"}, 4)
	if len(masks) != 1 {
		t.Fatalf("相邻敏感词应合并为一个打码框，实际 %+v", masks)
	}
	if masks[0].Min.X != 6 || masks[0].Max.X != 184 {
		t.Fatalf("打码框外扩与合并结果异常: %+v", masks[0])
	}
	if m := MaskRects(res, []string{"OK"}, 2); len(m) != 1 || m[0].Min.Y != 38 {
		t.Fatalf("单敏感词打码框异常: %+v", m)
	}
}

// TestOCRRealChineseEnglish 用真实中英混排位图验证离线 OCR 与划选/打码链路。
func TestOCRRealChineseEnglish(t *testing.T) {
	if _, err := exec.LookPath("convert"); err != nil {
		t.Skip("无 ImageMagick convert，跳过")
	}
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("无 tesseract，跳过")
	}
	if out, err := exec.Command("fc-match", "-f", "%{family}", "Noto Serif CJK SC").CombinedOutput(); err != nil || !strings.Contains(string(out), "CJK") {
		t.Skip("无 CJK 字体，跳过中文 OCR 测试")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "ocr.png")
	cmd := exec.Command("convert", "-size", "720x160", "xc:white",
		"-font", "Noto-Serif-CJK-SC", "-pointsize", "30", "-fill", "black",
		"-annotate", "+12+52", "你好世界 PIN 2026",
		"-annotate", "+12+118", "手机号 13800138000", p)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成中文测试图失败: %v %s", err, out)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}

	res, err := RecognizeText(img, OCRLangMixed)
	if err != nil {
		t.Fatalf("中英 OCR 失败: %v", err)
	}
	if !strings.Contains(res.Text, "你好世界") {
		t.Fatalf("中文未识别: %q", res.Text)
	}
	if !strings.Contains(res.Text, "PIN") {
		t.Fatalf("英文未识别: %q", res.Text)
	}
	if len(res.Words) < 2 {
		t.Fatalf("缺少词级 bbox: %+v", res.Words)
	}
	for _, w := range res.Words {
		if w.Box.Width <= 0 || w.Box.Height <= 0 || w.Confidence <= 0 {
			t.Fatalf("词级结果异常: %+v", w)
		}
	}
	// 划选左半部分应命中「你好世界」，右半部分应命中 PIN / 2026。
	left := TextInRect(res, image.Rect(0, 0, 180, 120))
	if !strings.Contains(left, "你好") {
		t.Fatalf("划选中文失败: %q", left)
	}
	right := TextInRect(res, image.Rect(180, 0, 720, 120))
	if !strings.Contains(right, "PIN") {
		t.Fatalf("划选英文失败: %q", right)
	}
	masks := MaskRects(res, []string{"你好"}, 4)
	if len(masks) == 0 {
		t.Fatalf("敏感词「你好」未定位到打码框: %+v", res.Words)
	}
	if !strings.Contains(res.Text, "13800138000") {
		t.Fatalf("手机号未识别: %q", res.Text)
	}
	phones := MaskRectsByPreset(res, "phone", 4)
	if len(phones) == 0 {
		t.Fatalf("手机号预设未定位到打码框: %q %+v", res.Text, res.Words)
	}
	if len(MaskRectsByPreset(res, "idcard", 4)) != 0 {
		t.Fatal("图中无身份证号时不应命中 idcard 预设")
	}
}

func TestRecognizeEditorCache(t *testing.T) {
	// 用纯白图验证缓存命中：Revision 不变时两次调用返回同一结果，编辑后失效。
	ed := NewEditor(image.NewRGBA(image.Rect(0, 0, 16, 16)))
	// 直接注入缓存验证键语义（不依赖 tesseract）。
	key := fmt.Sprintf("%p|%d|%s", ed, ed.Revision(), OCRLangMixed)
	ocrCacheMu.Lock()
	ocrCache = map[string]OCRResult{key: {Text: "cached"}}
	ocrCacheMu.Unlock()
	if got, ok := CachedOCR(ed, OCRLangMixed); !ok || got.Text != "cached" {
		t.Fatalf("缓存未命中: %+v %v", got, ok)
	}
	// 语言变化应失效
	if _, ok := CachedOCR(ed, OCRLangEN); ok {
		t.Fatal("语言变化应缓存失效")
	}
	// 编辑后 Revision 变化应失效
	ed.rev.Add(1)
	if _, ok := CachedOCR(ed, OCRLangMixed); ok {
		t.Fatal("图像修订后应缓存失效")
	}
}
