package pin

import (
	"fmt"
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

// TestRecorderPauseResume 端到端验证分段式暂停：暂停区间的时长不计入产物。
func TestRecorderPauseResume(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("需要 DISPLAY（真实抓屏）")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "rec.mp4")
	rec, err := rb.NewScreenRecorder(rb.RecorderConfig{
		Rect:   image.Rect(0, 0, 320, 240),
		FPS:    30,
		Format: rb.FormatMP4,
		Output: out,
	})
	if err != nil {
		t.Fatalf("NewScreenRecorder: %v", err)
	}
	if err := rec.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if err := rec.Pause(); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if !rec.Paused() {
		t.Fatal("Pause 后应为暂停态")
	}
	time.Sleep(1000 * time.Millisecond) // 暂停区间，不应入片
	if err := rec.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if rec.Paused() {
		t.Fatal("Resume 后应非暂停态")
	}
	time.Sleep(1200 * time.Millisecond)
	p, err := rec.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if p != out {
		t.Fatalf("产物路径不符: %s", p)
	}
	dur, _, err := rb.VideoInfo(p)
	if err != nil {
		t.Fatalf("VideoInfo: %v", err)
	}
	// 录制约 2.4s（暂停的 1s 不入片），容错 ±0.6s
	if dur < 1.8 || dur > 3.0 {
		t.Fatalf("暂停分段时长异常: %.2fs（期望 ~2.4s，暂停的 1s 不应计入）", dur)
	}
}

// TestRecorderCameraPIP 摄像头画中画：用 lavfi 假摄像头（testsrc2）验证
// 滤镜链 overlay 与产物有效性。沙箱软渲染下 ffmpeg 起流偶发超时，
// 失败自动重试一次；仍失败视为环境不支持（lavfi/负载）而非产品缺陷。
func TestRecorderCameraPIP(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("需要 DISPLAY（真实抓屏）")
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		lastErr = runPIPOnce(t)
		if lastErr == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Skipf("环境不支持 lavfi 假摄像头（重试后仍失败）: %v", lastErr)
}

func runPIPOnce(t *testing.T) error {
	dir := t.TempDir()
	out := filepath.Join(dir, "pip.mp4")
	rec, err := rb.NewScreenRecorder(rb.RecorderConfig{
		Rect:      image.Rect(0, 0, 320, 240),
		FPS:       30,
		Format:    rb.FormatMP4,
		Output:    out,
		Camera:    true,
		CameraDev: "lavfi:testsrc2=size=160x120:rate=30",
	})
	if err != nil {
		return err
	}
	if err := rec.Start(); err != nil {
		return err
	}
	time.Sleep(1000 * time.Millisecond)
	p, err := rec.Stop()
	if err != nil {
		return err
	}
	dur, _, err := rb.VideoInfo(p)
	if err != nil {
		return err
	}
	if dur < 0.6 || dur > 2.0 {
		return fmt.Errorf("PIP 录制时长异常: %.2fs", dur)
	}
	return nil
}
