package pin

// OCR 能力：封装 gox-backend 的跨平台离线识别，并提供划选命中与敏感词定位。
// 后端按平台使用系统原生引擎（Linux tesseract / macOS Vision / Windows Media.Ocr），
// 这里只做语言归一化、几何命中与打码区域计算。

import (
	"fmt"
	"image"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

type OCRWord = rb.OCRWord
type OCRLine = rb.OCRLine
type OCRResult = rb.OCRResult

const (
	OCRLangMixed = "mixed" // 中英混合（默认）
	OCRLangZH    = "zh"    // 中文为主
	OCRLangEN    = "en"    // 英文为主
)

// ocrBackendLang 把应用层的语言选项映射到各平台后端语言标签。
func ocrBackendLang(lang string) string {
	isMac := runtime.GOOS == "darwin"
	switch lang {
	case OCRLangZH:
		if isMac {
			return "zh-Hans"
		}
		return "chi_sim"
	case OCRLangEN:
		if isMac {
			return "en-US"
		}
		return "eng"
	default: // mixed
		if isMac {
			return "zh-Hans"
		}
		return "chi_sim+eng"
	}
}

// RecognizeText 识别图中文字，返回带行/词级 bbox 与置信度的结果。
func RecognizeText(img image.Image, lang string) (OCRResult, error) {
	if img == nil || img.Bounds().Empty() {
		return OCRResult{}, fmt.Errorf("没有可识别的图像")
	}
	res, err := rb.RecognizeText(img, ocrBackendLang(lang))
	if err != nil {
		return OCRResult{}, err
	}
	return res, nil
}

// RecognizeEditor 识别编辑器当前图，命中同版本缓存时直接复用，避免重复启动 tesseract。
// 缓存键 = 编辑器指针 + 图像修订号 + 语言，编辑/撤销/重做后自动失效。
func RecognizeEditor(ed *Editor, lang string) (OCRResult, error) {
	if ed == nil {
		return OCRResult{}, fmt.Errorf("请先截图再识别")
	}
	key := fmt.Sprintf("%p|%d|%s", ed, ed.Revision(), lang)
	ocrCacheMu.Lock()
	if cached, ok := ocrCache[key]; ok {
		ocrCacheMu.Unlock()
		return cached, nil
	}
	ocrCacheMu.Unlock()
	res, err := RecognizeText(ed.Result(), lang)
	if err != nil {
		return OCRResult{}, err
	}
	ocrCacheMu.Lock()
	// 只保留最近一次结果，避免长时间运行累积内存。
	ocrCache = map[string]OCRResult{key: res}
	ocrCacheMu.Unlock()
	return res, nil
}

// CachedOCR 查询当前编辑器+语言是否已有识别结果；未命中返回 false。
func CachedOCR(ed *Editor, lang string) (OCRResult, bool) {
	if ed == nil {
		return OCRResult{}, false
	}
	key := fmt.Sprintf("%p|%d|%s", ed, ed.Revision(), lang)
	ocrCacheMu.Lock()
	res, ok := ocrCache[key]
	ocrCacheMu.Unlock()
	return res, ok
}

var (
	ocrCacheMu sync.Mutex
	ocrCache   = map[string]OCRResult{}
)

func pointInRect(x, y int, r rb.CaptureRect) bool {
	return x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height
}

func rectIntersects(a, b rb.CaptureRect) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width &&
		a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

// HitWord 返回包含 (x,y) 的词（优先置信度更高的结果）。
func HitWord(res OCRResult, x, y int) (OCRWord, bool) {
	var best OCRWord
	found := false
	for _, w := range res.Words {
		if pointInRect(x, y, w.Box) && (!found || w.Confidence > best.Confidence) {
			best, found = w, true
		}
	}
	return best, found
}

// HitLine 返回包含 (x,y) 的行。
func HitLine(res OCRResult, x, y int) (OCRLine, bool) {
	for _, l := range res.Lines {
		if pointInRect(x, y, l.Box) {
			return l, true
		}
	}
	return OCRLine{}, false
}

func isASCIIWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func joinOCRWords(words []OCRWord) string {
	if len(words) == 0 {
		return ""
	}
	sort.SliceStable(words, func(i, j int) bool { return words[i].Box.X < words[j].Box.X })
	var sb strings.Builder
	for i, w := range words {
		if i > 0 && len(w.Text) > 0 && len(words[i-1].Text) > 0 {
			prev := words[i-1].Text
			// 相邻两个 ASCII 词之间补空格；中文字符之间不加空格。
			if isASCIIWordChar(prev[len(prev)-1]) && isASCIIWordChar(w.Text[0]) {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(w.Text)
	}
	return sb.String()
}

type ocrLineGroup struct {
	centerY float64
	words   []OCRWord
}

// groupWordsByLine 将词按中心 Y 聚类成行，行内按 X 升序。
// 中文按单字分词时各字 bbox 高度不一，这种聚类比固定网格更稳。
func groupWordsByLine(words []OCRWord) []ocrLineGroup {
	if len(words) == 0 {
		return nil
	}
	sorted := append([]OCRWord(nil), words...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return float64(sorted[i].Box.Y+sorted[i].Box.Height/2) <
			float64(sorted[j].Box.Y+sorted[j].Box.Height/2)
	})
	groups := []*ocrLineGroup{}
	for _, w := range sorted {
		cy := float64(w.Box.Y + w.Box.Height/2)
		if len(groups) > 0 && absFloat(cy-groups[len(groups)-1].centerY) <= 14 {
			g := groups[len(groups)-1]
			g.words = append(g.words, w)
			g.centerY = (g.centerY*float64(len(g.words)-1) + cy) / float64(len(g.words))
		} else {
			groups = append(groups, &ocrLineGroup{centerY: cy, words: []OCRWord{w}})
		}
	}
	out := make([]ocrLineGroup, 0, len(groups))
	for _, g := range groups {
		sort.SliceStable(g.words, func(i, j int) bool { return g.words[i].Box.X < g.words[j].Box.X })
		out = append(out, *g)
	}
	return out
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// TextInRect 提取与矩形相交的所有文字，按行自上而下、行内自左向右拼接。
// 供「划选复制」使用：只需框住文字的一部分即可得到对应文本。
func TextInRect(res OCRResult, r image.Rectangle) string {
	sel := rb.CaptureRect{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy()}
	words := make([]OCRWord, 0, len(res.Words))
	for _, w := range res.Words {
		if rectIntersects(w.Box, sel) {
			words = append(words, w)
		}
	}
	groups := groupWordsByLine(words)
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if t := joinOCRWords(g.words); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

// MaskRects 定位命中任意关键词的区域，外扩 pad 后合并重叠/紧邻框，供自动打码使用。
func MaskRects(res OCRResult, keywords []string, pad int) []image.Rectangle {
	terms := make([]string, 0, len(keywords))
	for _, k := range keywords {
		k = strings.TrimSpace(k)
		if k != "" {
			terms = append(terms, strings.ToLower(k))
		}
	}
	if len(terms) == 0 {
		return nil
	}
	return maskRectsForMatches(res, func(line string) map[int]bool {
		hit := map[int]bool{}
		for _, term := range terms {
			for off := 0; off < len(line); {
				idx := strings.Index(line[off:], term)
				if idx < 0 {
					break
				}
				start := off + idx
				for c := start; c < start+len(term); c++ {
					hit[c] = true
				}
				off = start + len(term)
			}
		}
		return hit
	}, pad)
}

// maskRectsForMatches 按行拼出文本、调用 matchFn 标记命中字符，再映射回词框并合并。
// 中文按单字分词，先拼行再映射可让跨词敏感词（如「你好」）完整命中。
func maskRectsForMatches(res OCRResult, matchFn func(line string) map[int]bool, pad int) []image.Rectangle {
	rects := []image.Rectangle{}
	for _, g := range groupWordsByLine(res.Words) {
		// 构造行文本及每个词对应的字符范围（基于 rune 数，避免中文字节偏移）。
		var sb strings.Builder
		spans := make([][2]int, 0, len(g.words))
		for _, w := range g.words {
			txt := strings.TrimSpace(w.Text)
			if txt == "" {
				spans = append(spans, [2]int{sb.Len(), sb.Len()})
				continue
			}
			if sb.Len() > 0 && isASCIIWordChar(sb.String()[sb.Len()-1]) && isASCIIWordChar(txt[0]) {
				sb.WriteByte(' ')
			}
			start := sb.Len()
			sb.WriteString(txt)
			spans = append(spans, [2]int{start, sb.Len()})
		}
		line := strings.ToLower(sb.String())
		hitChars := matchFn(line)
		for i, w := range g.words {
			sp := spans[i]
			hit := false
			for c := sp[0]; c < sp[1]; c++ {
				if hitChars[c] {
					hit = true
					break
				}
			}
			if hit {
				rects = append(rects, image.Rect(
					w.Box.X-pad, w.Box.Y-pad,
					w.Box.X+w.Box.Width+pad, w.Box.Y+w.Box.Height+pad,
				))
			}
		}
	}
	// 合并重叠或紧邻（<= 8px）的打码框，避免同一片区域被重复滤镜处理。
	const gap = 8
	near := func(a, b image.Rectangle) bool {
		return a.Min.X <= b.Max.X+gap && b.Min.X <= a.Max.X+gap &&
			a.Min.Y <= b.Max.Y+gap && b.Min.Y <= a.Max.Y+gap
	}
	changed := true
	for changed {
		changed = false
		for i := 0; i < len(rects) && !changed; i++ {
			for j := i + 1; j < len(rects); j++ {
				if near(rects[i], rects[j]) {
					rects[i] = rects[i].Union(rects[j])
					rects = append(rects[:j], rects[j+1:]...)
					changed = true
					break
				}
			}
		}
	}
	return rects
}

// 预设敏感词模式（PixPin 式一键打码）。
var ocrMaskPresets = map[string]*regexp.Regexp{
	"phone":    regexp.MustCompile(`1[3-9]\d{9}`),
	"idcard":   regexp.MustCompile(`\d{17}[\dx]`),
	"bankcard": regexp.MustCompile(`\b\d{16,19}\b`),
	"email":    regexp.MustCompile(`[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`),
}

// MaskRectsByPreset 按预设（手机号/身份证/银行卡/邮箱）定位打码区域。
func MaskRectsByPreset(res OCRResult, preset string, pad int) []image.Rectangle {
	re := ocrMaskPresets[preset]
	if re == nil {
		return nil
	}
	return maskRectsForMatches(res, func(line string) map[int]bool {
		hit := map[int]bool{}
		for _, m := range re.FindAllStringIndex(line, -1) {
			for c := m[0]; c < m[1]; c++ {
				hit[c] = true
			}
		}
		return hit
	}, pad)
}
