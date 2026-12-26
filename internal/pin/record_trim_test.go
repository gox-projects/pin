package pin

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	rb "github.com/gox-projects/gox-backend/rust/go"
)

// makeClip 用帧序列编码一个 2 秒测试视频（每帧亮度随帧号变化）。
func makeClip(t *testing.T, dir string) string {
	t.Helper()
	var frames []*image.RGBA
	for i := 0; i < 30; i++ {
		img := image.NewRGBA(image.Rect(0, 0, 64, 48))
		v := uint8(20 + i*8)
		for y := 0; y < 48; y++ {
			row := img.Pix[y*img.Stride:]
			for x := 0; x < 64; x++ {
				o := x * 4
				row[o], row[o+1], row[o+2], row[o+3] = v, v, v, 255
			}
		}
		frames = append(frames, img)
	}
	out := filepath.Join(dir, "clip.mp4")
	cfg := rb.RecorderConfig{
		FPS:    15,
		Format: rb.FormatMP4,
		Output: out,
		Rect:   image.Rect(0, 0, 64, 48),
	}
	if err := rb.EncodeFrames(frames, cfg); err != nil {
		t.Fatalf("EncodeFrames: %v", err)
	}
	return out
}

func TestVideoInfoAndTrim(t *testing.T) {
	dir := t.TempDir()
	clip := makeClip(t, dir)
	dur, _, err := rb.VideoInfo(clip)
	if err != nil {
		t.Fatalf("VideoInfo: %v", err)
	}
	if dur < 1.0 || dur > 3.0 {
		t.Fatalf("时长异常: %.2fs", dur)
	}
	// 精准剪辑 [0.5, 1.5] → ~1s
	trimmed := filepath.Join(dir, "trimmed.mp4")
	if err := rb.TrimVideo(clip, 0.5, 1.5, trimmed); err != nil {
		t.Fatalf("TrimVideo: %v", err)
	}
	d2, _, err := rb.VideoInfo(trimmed)
	if err != nil {
		t.Fatalf("VideoInfo(trimmed): %v", err)
	}
	if d2 < 0.6 || d2 > 1.6 {
		t.Fatalf("剪辑后时长异常: %.2fs（期望 ~1s）", d2)
	}
	// 过短区间应报错
	if err := rb.TrimVideo(clip, 0.5, 0.5, filepath.Join(dir, "x.mp4")); err == nil {
		t.Fatal("零长度剪辑应报错")
	}
	// 海报提取
	poster := filepath.Join(dir, "poster.png")
	if err := rb.VideoPoster(clip, poster); err != nil {
		t.Fatalf("VideoPoster: %v", err)
	}
	if st, err := os.Stat(poster); err != nil || st.Size() == 0 {
		t.Fatal("海报文件缺失")
	}
	var _ = time.Now
}
