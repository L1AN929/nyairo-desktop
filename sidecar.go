package main

// 常驻 Python 查询进程（sidecar）。
//
// 问题：每次读数据都要 `wsl.exe -d Ubuntu -- python -c ...`，
// 实测单次 100~250ms，而且**和跑什么无关**——开销全在进程启动上。
// 界面切个页就要付这个代价，用户感觉就是"慢"。
//
// 做法：在 WSL 里常驻一个 python，把脚本通过管道发过去，在同一解释器里
// exec 掉，拿回 stdout。SQL 一行都不用改。
//
// 关键设计：
//   · 脚本里的 `raise SystemExit` 必须被捕获 —— 现有脚本大量使用它，
//     不捕获的话第一条查询就会把 sidecar 打死。
//   · 每个请求有 ID，Go 侧串行发（互斥），按 ID 校验回包。
//   · 超时就杀掉重启；起不来就退回原来的 one-shot 路径，功能不受影响。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"sync"
	"time"
)

// sidecarBootstrap 是常驻进程的自身源码。
// 它从 stdin 逐行读 {"id":N,"src":"..."}，执行 src，按行回 {"id":N,"out":"..","err":".."}。
const sidecarBootstrap = `
import sys, io, json, traceback

def run_one(src):
    buf = io.StringIO()
    real = sys.stdout
    sys.stdout = buf
    err = ""
    try:
        exec(compile(src, "<nyairo-query>", "exec"), {"__name__": "__main__"})
    except SystemExit:
        pass                      # 现有脚本大量用 SystemExit 提前结束
    except BaseException as e:
        err = type(e).__name__ + ": " + str(e)
    finally:
        sys.stdout = real
    return buf.getvalue(), err

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
    except Exception:
        continue
    if req.get("op") == "quit":
        break
    out, err = run_one(req.get("src") or "")
    sys.stdout.write(json.dumps({"id": req.get("id"), "out": out, "err": err},
                                ensure_ascii=False) + "\n")
    sys.stdout.flush()
`

type pyWorker struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	next int
	cfg  Config
	isUp bool
	// 统计：本次进程生命周期里服务了多少次查询（诊断用）
	served int
}

var gWorker = &pyWorker{}

type sidecarResp struct {
	ID  int    `json:"id"`
	Out string `json:"out"`
	Err string `json:"err"`
}

// startLocked 启动常驻进程。调用方已持锁。
func (w *pyWorker) startLocked() error {
	var cmd *exec.Cmd
	if w.cfg.isNative() {
		// 原生后台：用后端自带解释器，工作目录/环境锁定在用户选定的后端根。
		py, err := w.cfg.nativePythonExe()
		if err != nil {
			return err
		}
		cmd = exec.Command(py, "-B", "-u", "-c", sidecarBootstrap)
		cmd.Dir = nativeRootDir(w.cfg.Root)
		cmd.Env = nativeEnv(w.cfg, nil)
	} else {
		py := w.cfg.Root + "/vendor/hermes/.venv/bin/python"
		cmd = exec.Command("wsl.exe", "-d", w.cfg.Distro, "--",
			py, "-B", "-u", "-c", sidecarBootstrap)
	}
	hideWindow(cmd)

	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	w.cmd = cmd
	w.in = in
	w.out = bufio.NewReaderSize(stdout, 1<<20)
	w.isUp = true
	w.served = 0
	log.Printf("sidecar: 已启动（pid %d）", cmd.Process.Pid)
	return nil
}

// stopLocked 关掉常驻进程。调用方已持锁。
func (w *pyWorker) stopLocked() {
	if w.cmd == nil {
		w.isUp = false
		return
	}
	if w.in != nil {
		// 先礼后兵：请它自己退出，1 秒不走就杀
		_, _ = fmt.Fprintln(w.in, `{"op":"quit"}`)
		_ = w.in.Close()
	}
	done := make(chan struct{})
	go func() {
		_ = w.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		if w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
		<-done
	}
	log.Printf("sidecar: 已停止（本次服务 %d 次查询）", w.served)
	w.cmd = nil
	w.in = nil
	w.out = nil
	w.isUp = false
}

// Exec 把脚本发过去执行，返回 stdout。失败返回 error，调用方走回退路径。
func (w *pyWorker) Exec(cfg Config, src string, timeout time.Duration) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.isUp && (w.cfg.Root != cfg.Root || w.cfg.Distro != cfg.Distro || w.cfg.Runtime != cfg.Runtime) {
		w.stopLocked()
	}
	w.cfg = cfg
	if !w.isUp {
		if err := w.startLocked(); err != nil {
			return "", err
		}
	}

	w.next++
	id := w.next
	req, _ := json.Marshal(map[string]any{"id": id, "src": src})

	// 写请求 + 读回包都要有超时，否则一个卡住的查询会把界面拖死
	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)

	if _, err := w.in.Write(append(req, '\n')); err != nil {
		w.stopLocked()
		return "", err
	}

	go func() {
		line, err := w.out.ReadString('\n')
		ch <- readResult{line, err}
	}()

	select {
	case <-time.After(timeout):
		w.stopLocked()
		return "", fmt.Errorf("查询超时（%s），已重启查询进程", timeout)
	case r := <-ch:
		if r.err != nil {
			w.stopLocked()
			return "", r.err
		}
		var resp sidecarResp
		if err := json.Unmarshal([]byte(r.line), &resp); err != nil {
			w.stopLocked()
			return "", fmt.Errorf("回包解析失败")
		}
		if resp.ID != id {
			w.stopLocked()
			return "", fmt.Errorf("回包 ID 不匹配（期望 %d，收到 %d）", id, resp.ID)
		}
		if resp.Err != "" {
			// 脚本自己抛错不算崩溃，不要把进程杀掉
			w.served++
			return "", fmt.Errorf("%s", resp.Err)
		}
		w.served++
		return resp.Out, nil
	}
}

// Close 供退出时调用。
func (w *pyWorker) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopLocked()
}

// Stats 给诊断用。
func (w *pyWorker) Stats() (up bool, served int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.isUp, w.served
}
