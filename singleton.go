package main

// 单实例互斥。
//
// 为什么必须有：两个 nyairo.exe 同时跑时，两个主管都在管同一个网关，
// 一个刚 ready 另一个就把它 clean 掉，表现是疯狂重启（实测踩过）。
//
// 做法：建一个命名互斥体；拿不到就说明已有实例在跑，本进程退出。

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const mutexName = `Local\nyairo-desktop-singleton-v1`

func singletonMutexName() string {
	cur := strings.ToLower(filepath.Clean(appDataDir()))
	if up := strings.TrimSpace(os.Getenv("USERPROFILE")); up != "" {
		def := strings.ToLower(filepath.Clean(filepath.Join(up, "AppData", "Local", "nyairo")))
		if cur == def {
			return mutexName
		}
	}
	sum := sha256.Sum256([]byte(cur))
	return mutexName + "-" + hex.EncodeToString(sum[:6])
}

var singletonHandle windows.Handle

// acquireSingleton 尝试成为唯一实例。
// true = 拿到了锁，可以继续；false = 已有实例，本进程应退出。
func acquireSingleton() bool {
	name, err := windows.UTF16PtrFromString(singletonMutexName())
	if err != nil {
		log.Printf("singleton: utf16 err=%v", err)
		return true
	}

	// CreateMutex 在已存在时返回 ERROR_ALREADY_EXISTS，
	// 同时句柄仍然有效（指向已有那个）。用 err 区分。
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return false
	}
	if err != nil {
		// 其他错误（权限等）：不拦用户
		log.Printf("singleton: create err=%v", err)
		return true
	}
	singletonHandle = h
	return true
}

func releaseSingleton() {
	if singletonHandle != 0 {
		windows.CloseHandle(singletonHandle)
		singletonHandle = 0
	}
}
