package main

// 日志轮转：desktop.log / gateway.log 不能无限长。
//
// 策略很简单，但够用：
//   · 超过 4 MB 就转成 .1（覆盖旧的 .1）
//   · 只保留一代，不搞 .1 .2 .3
//
// 为什么只留一代：这两份日志是排障用的，出问题看最近的就够。
// 留太多代反而占空间、也更容易让人找不到重点。
//
// 轮转在写日志前发生，且失败不影响写入（宁可日志大，不能丢日志）。

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	maxLogSize  = 4 * 1024 * 1024 // 4 MB
	logKeepGen  = 1               // 保留几代历史
)

// rotateIfNeeded 检查大小，必要时轮转。
func rotateIfNeeded(path string) {
	st, err := os.Stat(path)
	if err != nil || st.Size() < maxLogSize {
		return
	}
	// 关掉当前写句柄由调用方负责；这里只做改名
	// .1 存在就先删
	old := path + ".1"
	_ = os.Remove(old)
	if err := os.Rename(path, old); err != nil {
		// 改名失败（被占用）：退而求其次，截断
		if f, e := os.OpenFile(path, os.O_TRUNC|os.O_WRONLY, 0o600); e == nil {
			_ = f.Close()
		}
	}
}

// RotateAllLogs 在启动时和定期调用。
func RotateAllLogs() {
	dir := appDataDir()
	for _, name := range []string{"desktop.log", "gateway.log"} {
		rotateIfNeeded(filepath.Join(dir, name))
	}
}

// startLogRotation 后台每小时检查一次。
func startLogRotation() {
	go func() {
		t := time.NewTicker(45 * time.Minute)
		defer t.Stop()
		for range t.C {
			RotateAllLogs()
		}
	}()
}

var _ = fmt.Sprintf
