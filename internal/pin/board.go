package pin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// PinItem 是一张贴图的持久化元数据（窗口本身由 UI 层按此创建）。
type PinItem struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	PNGPath     string    `json:"png_path"`
	X           int       `json:"x"`
	Y           int       `json:"y"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	Opacity     float32   `json:"opacity"`
	AlwaysOnTop bool      `json:"always_on_top"`
	Passthrough bool      `json:"passthrough"`
	Z           int       `json:"z"`
	CreatedAt   time.Time `json:"created_at"`
	Source      string    `json:"source"`
}

// AlignMode 为贴图自动对齐方式。
type AlignMode string

const (
	AlignLeft   AlignMode = "left"
	AlignRight  AlignMode = "right"
	AlignTop    AlignMode = "top"
	AlignBottom AlignMode = "bottom"
	AlignCenter AlignMode = "center"
	AlignSnap   AlignMode = "snap" // 智能吸附到其它贴图的边/角
)

// Board 管理多张贴图的 Z 序、对齐和历史恢复。
type Board struct {
	mu      sync.Mutex
	items   map[string]*PinItem
	seq     int
	path    string
	workDir string
}

// NewBoard 创建贴图板；statePath 为空时落在 ~/.config/pin/pins.json。
func NewBoard(statePath, workDir string) *Board {
	if statePath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			statePath = filepath.Join(home, ".config", "pin", "pins.json")
		} else {
			statePath = "pins.json"
		}
	}
	if workDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			workDir = filepath.Join(home, ".config", "pin", "images")
		} else {
			workDir = "pin-images"
		}
	}
	_ = os.MkdirAll(workDir, 0o755)
	b := &Board{items: make(map[string]*PinItem), path: statePath, workDir: workDir}
	_ = b.Load()
	return b
}

// Add 新增一张贴图并置顶 Z 序。
func (b *Board) Add(item PinItem) *PinItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	if item.ID == "" {
		item.ID = "pin-" + time.Now().Format("150405") + "-" + itoa(b.seq)
	}
	if item.Opacity <= 0 || item.Opacity > 1 {
		item.Opacity = 0.95
	}
	item.CreatedAt = time.Now()
	item.Z = b.maxZ() + 1
	cp := item
	b.items[cp.ID] = &cp
	_ = b.saveLocked()
	return &cp
}

func (b *Board) maxZ() int {
	z := 0
	for _, it := range b.items {
		if it.Z > z {
			z = it.Z
		}
	}
	return z
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// Get 获取贴图元数据。
func (b *Board) Get(id string) (PinItem, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it, ok := b.items[id]
	if !ok {
		return PinItem{}, false
	}
	return *it, true
}

// List 返回全部贴图，按 Z 序升序（底层在前）。
func (b *Board) List() []PinItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]PinItem, 0, len(b.items))
	for _, it := range b.items {
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Z < out[j].Z })
	return out
}

// Update 更新贴图位置/透明度/穿透等属性。
func (b *Board) Update(id string, fn func(*PinItem)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	it, ok := b.items[id]
	if !ok {
		return errors.New("贴图不存在: " + id)
	}
	fn(it)
	_ = b.saveLocked()
	return nil
}

// BringToFront 把贴图提到最前。
func (b *Board) BringToFront(id string) error {
	return b.Update(id, func(it *PinItem) { it.Z = b.maxZ() + 1 })
}

// Remove 移除一张贴图。
func (b *Board) Remove(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.items[id]; !ok {
		return false
	}
	delete(b.items, id)
	_ = b.saveLocked()
	return true
}

// Clear 清空贴图历史。
func (b *Board) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = make(map[string]*PinItem)
	_ = b.saveLocked()
}

// Align 计算贴图按 mode 对齐后的坐标（不直接修改，便于调用方施加到窗口）。
func (b *Board) Align(id string, mode AlignMode, bounds Rect) (int, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it, ok := b.items[id]
	if !ok {
		return 0, 0, errors.New("贴图不存在: " + id)
	}
	switch mode {
	case AlignLeft:
		return bounds.X, it.Y, nil
	case AlignRight:
		return bounds.X + bounds.Width - it.Width, it.Y, nil
	case AlignTop:
		return it.X, bounds.Y, nil
	case AlignBottom:
		return it.X, bounds.Y + bounds.Height - it.Height, nil
	case AlignCenter:
		return bounds.X + (bounds.Width-it.Width)/2, bounds.Y + (bounds.Height-it.Height)/2, nil
	case AlignSnap:
		// 吸附到其它贴图的边或角（阈值 10px）
		const tol = 10
		x, y := it.X, it.Y
		edgesX := []int{bounds.X, bounds.X + bounds.Width - it.Width, bounds.X + (bounds.Width-it.Width)/2}
		edgesY := []int{bounds.Y, bounds.Y + bounds.Height - it.Height, bounds.Y + (bounds.Height-it.Height)/2}
		for _, other := range b.items {
			if other.ID == id {
				continue
			}
			edgesX = append(edgesX, other.X, other.X+other.Width-it.Width, other.X+other.Width)
			edgesY = append(edgesY, other.Y, other.Y+other.Height-it.Height, other.Y+other.Height)
		}
		for _, ex := range edgesX {
			if absInt(ex-x) <= tol {
				x = ex
				break
			}
		}
		for _, ey := range edgesY {
			if absInt(ey-y) <= tol {
				y = ey
				break
			}
		}
		return x, y, nil
	default:
		return it.X, it.Y, nil
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// WorkDir 返回贴图 PNG 存储目录。
func (b *Board) WorkDir() string { return b.workDir }

func (b *Board) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	items := make([]PinItem, 0, len(b.items))
	for _, it := range b.items {
		items = append(items, *it)
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(b.path, data, 0o644)
}

// Load 从磁盘恢复贴图历史。
func (b *Board) Load() error {
	data, err := os.ReadFile(b.path)
	if err != nil {
		return err
	}
	var items []PinItem
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = make(map[string]*PinItem, len(items))
	for i := range items {
		it := items[i]
		b.items[it.ID] = &it
		if it.Z > b.maxZ() {
			b.seq = it.Z
		}
	}
	return nil
}
