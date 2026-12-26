package pin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"

	rb "github.com/gox-projects/gox-backend/rust/go"
	"github.com/robertpanvip/gox-core/platform"
)

// GlobalInputEvent 为全局鼠标/键盘事件。
type GlobalInputEvent = rb.GlobalInputEvent

// InputService 封装全局输入钩子、全局热键与系统托盘。
type InputService struct {
	mu      sync.Mutex
	handler func(GlobalInputEvent)
	started bool
	hotkeys []string
}

// NewInputService 创建输入服务。
func NewInputService() *InputService { return &InputService{} }

// SetHandler 注册全局输入回调。
func (s *InputService) SetHandler(fn func(GlobalInputEvent)) {
	s.mu.Lock()
	s.handler = fn
	s.mu.Unlock()
	rb.SetGlobalInputHandler(func(ev GlobalInputEvent) {
		s.mu.Lock()
		fn := s.handler
		s.mu.Unlock()
		if fn != nil {
			fn(ev)
		}
	})
}

// Start 启动全局输入捕获。
func (s *InputService) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	if err := rb.StartGlobalInput(); err != nil {
		return err
	}
	s.started = true
	return nil
}

// Pump 泵一轮全局输入事件（宿主主循环调用）。
func (s *InputService) Pump() { rb.PumpGlobalInput() }

// Stop 停止全局输入捕获。
func (s *InputService) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		rb.StopGlobalInput()
		s.started = false
	}
}

// RegisterHotkeys 注册全局热键（accelerator → 回调）。
func (s *InputService) RegisterHotkeys(keys map[string]func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for acc, fn := range keys {
		if err := platform.Shortcut.Register(acc, fn); err != nil {
			return err
		}
		s.hotkeys = append(s.hotkeys, acc)
	}
	return nil
}

// UnregisterHotkeys 注销全部已注册热键。
func (s *InputService) UnregisterHotkeys() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, acc := range s.hotkeys {
		_ = platform.Shortcut.Unregister(acc)
	}
	s.hotkeys = nil
}

// SetupTray 创建系统托盘图标与菜单。
func (s *InputService) SetupTray(title string, menu []platform.MenuItem, onClick func()) error {
	icon := TrayIconPNG()
	if err := platform.Tray.SetIcon(icon); err != nil {
		return err
	}
	if title != "" {
		if err := platform.Tray.SetTitle(title); err != nil {
			return err
		}
	}
	if len(menu) > 0 {
		if err := platform.Tray.SetMenu(menu); err != nil {
			return err
		}
	}
	if onClick != nil {
		return platform.Tray.OnTrayClick(onClick)
	}
	return nil
}

// DestroyTray 销毁托盘图标。
func (s *InputService) DestroyTray() { _ = platform.Tray.Destroy() }

// TrayIconPNG 生成 32x32 的 Pin 图钉图标（无外部文件依赖）。
func TrayIconPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	red := color.RGBA{0xf0, 0x43, 0x5a, 255}
	dark := color.RGBA{0x9b, 0x1c, 0x38, 255}
	metal := color.RGBA{0xd0, 0xd8, 0xe4, 255}
	// 圆形钉帽
	for y := 3; y <= 14; y++ {
		for x := 9; x <= 22; x++ {
			dx, dy := float64(x)-15.5, float64(y)-9
			if dx*dx+dy*dy <= 42 {
				img.SetRGBA(x, y, red)
			}
		}
	}
	// 钉身
	for y := 14; y <= 25; y++ {
		w := 5 - (y-14)/3
		for x := 16 - w; x <= 15+w; x++ {
			img.SetRGBA(x, y, dark)
		}
	}
	// 高光
	for y := 5; y <= 9; y++ {
		for x := 12; x <= 14; x++ {
			img.SetRGBA(x, y, metal)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
