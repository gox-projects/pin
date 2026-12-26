package pin

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"time"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

// RecordFormat 为录屏输出格式。
type RecordFormat = rb.RecordFormat

const (
	FormatMP4  = rb.FormatMP4
	FormatGIF  = rb.FormatGIF
	FormatWebP = rb.FormatWebP
)

// RecordConfig 为录屏参数。
type RecordConfig = rb.RecorderConfig

// Recorder 封装后端录屏器，带状态查询。
type Recorder struct {
	mu      sync.Mutex
	inner   *rb.ScreenRecorder
	cfg     RecordConfig
	running bool
}

// NewRecorder 创建录屏器。
func NewRecorder(cfg RecordConfig) (*Recorder, error) {
	r, err := rb.NewScreenRecorder(cfg)
	if err != nil {
		return nil, err
	}
	return &Recorder{inner: r, cfg: cfg}, nil
}

// Start 开始录制。
func (r *Recorder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return errors.New("已经在录制中")
	}
	if err := r.inner.Start(); err != nil {
		return err
	}
	r.running = true
	return nil
}

// Stop 结束录制并返回产物路径。
func (r *Recorder) Stop() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running {
		return "", errors.New("当前没有录制")
	}
	r.running = false
	return r.inner.Stop()
}

// Running 返回是否正在录制。
func (r *Recorder) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// DefaultRecordOutput 生成带时间戳的默认录屏输出文件名。
func DefaultRecordOutput(dir string, format RecordFormat) string {
	if dir == "" {
		dir = os.TempDir()
	}
	_ = os.MkdirAll(dir, 0o755)
	return filepath.Join(dir, fmt.Sprintf("Pin_Record_%s.%s", time.Now().Format("20060102_150405"), format))
}

// EncodeFrames 把已有 RGBA 帧序列编码成文件（MP4/GIF/WebP）。
func EncodeFrames(frames []*image.RGBA, cfg RecordConfig) error {
	return rb.EncodeFrames(frames, cfg)
}
