package main

// warm.go —— 预热常驻子进程池：托盘触发 → 待命窗口立即上屏。
//
// 旧行为：每次托盘点「框选截图/窗口截图」都冷启动一个子进程，
// 子进程要完整走「进程加载 → Rust 后端初始化（winit/图形/字体扫描）→
// 建窗 → 首帧渲染」，真机上常被杀毒扫描与 DX12 初始化放大到数秒，
// 用户感知「点半天才弹出来」。
//
// 新行为：常驻主进程在启动后预孵化 standby 子进程，子进程以 Hidden
// 窗口创建后进入待命（surface/事件循环全部就绪）；触发时主进程经
// stdin 管道下发会话参数，子进程 SetVisible(true) 立即上屏（毫秒级）。
// 会话结束后子进程隐藏窗口复用（不退出）；stdin EOF（主进程退出）
// 自动跟随退出。任一环节失败回退旧的冷启动路径。

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// 预热池槽位类型（与 -mode 一致）。
const (
	warmOverlay = "overlay"
	warmEditor  = "editor"
)

// warmChild 一个待命子进程：stdin 管道下发触发 JSON，stdout 读状态行
// （ready=窗口就绪可触发 / done=会话结束回到待命）。
type warmChild struct {
	kind  string
	cmd   *exec.Cmd
	stdin io.WriteCloser
	ready chan struct{}
	once  sync.Once
	idle  atomic.Bool
	dead  atomic.Bool
}

var (
	warmMu    sync.Mutex
	warmSlots = map[string]*warmChild{}
)

// spawnWarm 孵化一个 standby 子进程。子进程以隐藏窗口启动，
// stdout 输出 ready/done 状态行；stdin EOF 即退出。
func spawnWarm(kind string) *warmChild {
	cmd := exec.Command(selfBin(), "-mode="+kind, "-standby=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		debugf("warm %s stdin 管道失败: %v", kind, err)
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		debugf("warm %s stdout 管道失败: %v", kind, err)
		return nil
	}
	if os.Getenv("PIN_DEBUG") != "" {
		cmd.Stderr = os.Stderr
	}
	if err := cmd.Start(); err != nil {
		debugf("warm %s 启动失败: %v", kind, err)
		return nil
	}
	wc := &warmChild{kind: kind, cmd: cmd, stdin: stdin, ready: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			switch sc.Text() {
			case "ready":
				wc.idle.Store(true)
				wc.once.Do(func() { close(wc.ready) })
			case "done":
				// 会话结束（窗口已隐藏），回到待命可复用。
				wc.idle.Store(true)
			}
		}
		// stdout 关闭 = 进程退出（X 关窗 / 崩溃 / 主进程 EOF）。
		wc.dead.Store(true)
	}()
	go func() { _ = cmd.Wait() }()
	debugf("warm %s spawned pid=%d", kind, cmd.Process.Pid)
	return wc
}

// getWarm 取一个就绪且空闲的待命子进程；槽位为空/死亡则现场孵化并
// 等待就绪（后台预热时也会走到这里兜底）。拿不到返回 nil，调用方回退冷启动。
func getWarm(kind string, timeout time.Duration) *warmChild {
	warmMu.Lock()
	wc := warmSlots[kind]
	warmMu.Unlock()
	if wc == nil || wc.dead.Load() {
		wc = spawnWarm(kind)
		if wc == nil {
			return nil
		}
		warmMu.Lock()
		warmSlots[kind] = wc
		warmMu.Unlock()
	}
	select {
	case <-wc.ready:
	case <-time.After(timeout):
		debugf("warm %s 等待就绪超时(%v)", kind, timeout)
		return nil
	}
	if !wc.idle.Load() || wc.dead.Load() {
		debugf("warm %s 忙碌/死亡，回退冷启动", kind)
		return nil
	}
	return wc
}

// trigger 下发一条会话触发 JSON（换行结尾）；写失败视为子进程死亡。
func (wc *warmChild) trigger(v any) bool {
	if wc == nil || wc.dead.Load() {
		return false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	wc.idle.Store(false)
	if _, err := wc.stdin.Write(append(b, '\n')); err != nil {
		debugf("warm %s 触发写入失败: %v", wc.kind, err)
		wc.dead.Store(true)
		return false
	}
	return true
}

// prewarmStandbys 常驻主进程启动后异步孵化待命子进程。
//
// 仅 Windows/macOS 启用：winit 的 X11 后端对「创建后隐藏、再 set_visible」
// 的窗口 map 会 BadMatch panic（Xvfb/无 WM 环境必现），而 Linux 冷启动
// 实测 ~50ms（原生 X11 覆盖层 + 快路径），无需待命。Windows/macOS 上
// winit ShowWindow 语义可靠，冷启动又常被杀毒扫描与 DX12 初始化放大到
// 数秒，待命收益最大。
func prewarmStandbys() {
	if runtime.GOOS == "linux" {
		return
	}
	// 稍等工具条窗口稳定，避免与主窗口初始化抢资源。
	time.Sleep(600 * time.Millisecond)
	getWarm(warmOverlay, 20*time.Second)
	getWarm(warmEditor, 20*time.Second)
	debugf("warm 预热完成")
}
