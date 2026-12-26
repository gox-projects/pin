// Package pin 是 Pin（PixPin 类工具）的核心引擎。
// 所有采集/编辑/识别/录制能力均通过 gox-backend 的真实 C ABI 或 Go 编排实现，
// 与 UI 层解耦，便于在无头/真实 X11 环境下做端到端验收。
package pin

import (
	"errors"
	"fmt"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	rb "github.com/gox-projects/gox-backend/rust/go"
	"github.com/robertpanvip/gox-core/platform"
)

// Screen 描述一台物理显示器。
type Screen = rb.CaptureScreen

// Window 描述一个系统顶层窗口。
type Window = rb.CaptureWindowInfo

// Rect 是虚拟桌面物理像素矩形。
type Rect = rb.CaptureRect

// Shot 是一次抓屏结果（含来源与时间戳）。
type Shot struct {
	Image     *image.RGBA
	Source    string // "region" / "window" / "screen" / "clipboard"
	Title     string
	Rect      Rect
	CreatedAt time.Time
	ID        string
}

// CaptureService 负责屏幕/窗口/区域采集与截图历史。
type CaptureService struct {
	mu      sync.Mutex
	history []*Shot
	seq     int
	dir     string // 截图保存目录（默认 ~/Pictures/Pin）
}

// NewCaptureService 创建采集服务；dir 为空时使用 ~/Pictures/Pin。
func NewCaptureService(dir string) *CaptureService {
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, "Pictures", "Pin")
		} else {
			dir = "PinShots"
		}
	}
	return &CaptureService{dir: dir}
}

// Screens 枚举所有显示器。
func (s *CaptureService) Screens() ([]Screen, error) { return rb.CaptureScreens() }

// PrimaryScreen 返回主显示器；无显示器时返回错误。
func (s *CaptureService) PrimaryScreen() (Screen, error) {
	all, err := rb.CaptureScreens()
	if err != nil || len(all) == 0 {
		return Screen{}, errors.New("未检测到显示器")
	}
	for _, sc := range all {
		if sc.Primary {
			return sc, nil
		}
	}
	return all[0], nil
}

// Windows 枚举系统可见顶层窗口，按面积从大到小排序（大窗口优先命中）。
func (s *CaptureService) Windows() ([]Window, error) {
	ws, err := rb.ListWindows()
	if err != nil {
		return nil, err
	}
	sort.Slice(ws, func(i, j int) bool {
		return ws[i].Width*ws[i].Height > ws[j].Width*ws[j].Height
	})
	return ws, nil
}

// WindowByPoint 找到包含虚拟桌面坐标 (x,y) 的最小顶层窗口（智能窗口选取）。
func (s *CaptureService) WindowByPoint(x, y int) (Window, bool, error) {
	ws, err := rb.ListWindows()
	if err != nil {
		return Window{}, false, err
	}
	var best Window
	found := false
	bestArea := int(^uint(0) >> 1)
	for _, w := range ws {
		if w.Width <= 0 || w.Height <= 0 {
			continue
		}
		if x >= w.X && x < w.X+w.Width && y >= w.Y && y < w.Y+w.Height {
			area := w.Width * w.Height
			if area < bestArea {
				best, bestArea, found = w, area, true
			}
		}
	}
	return best, found, nil
}

// ScreenRect 抓取虚拟桌面物理坐标区域。
func (s *CaptureService) ScreenRect(x, y, w, h int) (*Shot, error) {
	img, err := rb.CaptureScreenRect(x, y, w, h)
	if err != nil {
		return nil, err
	}
	return s.record(img, "region", "", Rect{X: x, Y: y, Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}), nil
}

// FullScreen 抓取主屏全屏。
func (s *CaptureService) FullScreen() (*Shot, error) {
	sc, err := s.PrimaryScreen()
	if err != nil {
		return nil, err
	}
	b := sc.Bounds
	img, err := rb.CaptureScreenRect(b.X, b.Y, b.Width, b.Height)
	if err != nil {
		return nil, err
	}
	return s.record(img, "screen", "", Rect{X: b.X, Y: b.Y, Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}), nil
}

// WindowShot 抓取指定窗口。
func (s *CaptureService) WindowShot(id uint64) (*Shot, error) {
	var title string
	if ws, err := rb.ListWindows(); err == nil {
		for _, w := range ws {
			if fmt.Sprint(w.ID) == fmt.Sprint(id) || parseID(w.ID) == id {
				title = w.Title
					break
			}
		}
	}
	img, err := rb.CaptureWindow(id)
	if err != nil {
		return nil, err
	}
	return s.record(img, "window", title, Rect{Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}), nil
}

// ToRGBA 把任意 image.Image 转成紧凑 RGBA。
func ToRGBA(src image.Image) *image.RGBA {
	if src == nil {
		return nil
	}
	if rgba, ok := src.(*image.RGBA); ok && rgba.Stride == rgba.Bounds().Dx()*4 {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.SetRGBA(x, y, color.RGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.RGBA))
		}
	}
	return out
}

// ClipboardShot 从剪贴板读取 PNG 图片（支持从其它程序直接贴图）。
func (s *CaptureService) ClipboardShot() (*Shot, error) {
	pngBytes, err := platform.Clipboard.Image()
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	rgba := ToRGBA(img)
	return s.record(rgba, "clipboard", "", Rect{Width: rgba.Bounds().Dx(), Height: rgba.Bounds().Dy()}), nil
}

func parseID(s string) uint64 {
	var v uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		v = v*10 + uint64(c-'0')
	}
	return v
}

func (s *CaptureService) record(img *image.RGBA, source, title string, rect Rect) *Shot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	shot := &Shot{
		Image:     img,
		Source:    source,
		Title:     title,
		Rect:      rect,
		CreatedAt: time.Now(),
		ID:        fmt.Sprintf("shot-%d", s.seq),
	}
	s.history = append(s.history, shot)
	if len(s.history) > 60 {
		s.history = s.history[len(s.history)-60:]
	}
	return shot
}

// History 返回最近截图（新到旧）。
func (s *CaptureService) History() []*Shot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Shot, len(s.history))
	for i := range s.history {
		out[i] = s.history[len(s.history)-1-i]
	}
	return out
}

// SavePNG 把截图保存到指定路径；path 为空时自动命名到截图目录。
func (s *CaptureService) SavePNG(shot *Shot, path string) (string, error) {
	if shot == nil || shot.Image == nil {
		return "", errors.New("空截图")
	}
	png, err := rb.EncodeCapturePNG(shot.Image)
	if err != nil {
		return "", err
	}
	if path == "" {
		if err := os.MkdirAll(s.dir, 0o755); err != nil {
			return "", err
		}
		path = filepath.Join(s.dir, time.Now().Format("Pin_20060102_150405.000.png"))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// CopyImageToClipboard 把图像写入系统剪贴板（PNG）。
func CopyImageToClipboard(img image.Image) error {
	pngBytes, err := rb.EncodeCapturePNG(img)
	if err != nil {
		return err
	}
	return platform.Clipboard.SetImage(pngBytes)
}
