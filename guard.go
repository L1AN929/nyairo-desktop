package main

// panic 兜底。
//
// 背景：Go 里任何 goroutine panic 都会让整个进程直接死掉，不留痕迹。
// 对一个托盘常驻程序来说，这等于"用户发现图标突然没了，不知道为什么"。
//
// 这里做两层：
//   1. guard()：包住可能 panic 的 goroutine，捕获后写日志、不退出
//   2. Handler 包装：HTTP 处理里 panic 只影响那一个请求，返回 500
//
// 不做的是：把 panic 当正常流程。抓到就是异常，一定写日志。

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

// guard 包住一个函数，panic 时记录完整堆栈。
func guard(name string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			writePanic(name, r, debug.Stack())
		}
	}()
	fn()
}

// guardedHandler 包 HTTP handler。
func guardedHandler(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writePanic("http:"+name, rec, debug.Stack())
				// 尽量给客户端一个明确的失败，而不是断开连接
				defer func() { _ = recover() }() // 头可能已经发出去了
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"internal error"}`))
			}
		}()
		h(w, r)
	}
}

// guardMux 给整个 mux 套一层兜底。
func guardMux(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writePanic("http "+r.URL.Path, rec, debug.Stack())
				defer func() { _ = recover() }()
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"ok":false,"reason":"internal error"}`))
			}
		}()
		mux.ServeHTTP(w, r)
	})
}

// secureDesktopMux 在 panic 恢复之上叠加本机控制面四层边界防护：
//  1. 严格比对 Host == 127.0.0.1:<port>，阻断 DNS Rebinding；
//  2. 拦截跨站与跨端口浏览器请求（Sec-Fetch-Site 仅允许 same-origin / none，Origin 必须精确匹配当前监听地址）；
//  3. 除一次性引导端点 /__nyairo_boot 外，全部路由必须携带本进程签发的 HttpOnly 会话 Cookie 或 Bearer 令牌；
//  4. 所有非 GET/HEAD 写操作必须携带与页面 <meta name="nyairo-csrf"> 一致的 X-Nyairo-CSRF 请求头。
func secureDesktopMux(d *Desktop, mux http.Handler) http.Handler {
	inner := guardMux(mux)
	deny := func(w http.ResponseWriter, code int, reason string) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"ok":false,"reason":"` + reason + `"}`))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.addr == "" || (r.Host != d.addr && !d.isAllowedTailscaleHost(r.Host)) {
			deny(w, http.StatusForbidden, "FORBIDDEN_HOST")
			return
		}
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
			deny(w, http.StatusForbidden, "FORBIDDEN_FETCH_SITE")
			return
		}
		if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
			allowedOrigin := false
			if r.Host == d.addr {
				allowedOrigin = (orig == "http://"+d.addr)
			} else if d.isAllowedTailscaleHost(r.Host) {
				allowedOrigin = (orig == "https://"+r.Host || orig == "http://"+r.Host)
			}
			if !allowedOrigin {
				deny(w, http.StatusForbidden, "FORBIDDEN_ORIGIN")
				return
			}
		}
		if r.URL.Path == "/__nyairo_boot" || r.URL.Path == "/__nyairo_pair" {
			inner.ServeHTTP(w, r)
			return
		}

		authed := false
		if ck, err := r.Cookie("nyairo_session"); err == nil && ck != nil && constantTimeEq(ck.Value, d.sessionToken) {
			authed = true
		}
		if !authed {
			if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
				tok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
				if constantTimeEq(tok, d.sessionToken) {
					authed = true
				}
			}
		}
		if !authed {
			deny(w, http.StatusForbidden, "UNAUTHORIZED_LOCAL_SESSION")
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrf := strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF"))
			if !constantTimeEq(csrf, d.csrfToken) {
				deny(w, http.StatusForbidden, "FORBIDDEN_CSRF")
				return
			}
		}

		inner.ServeHTTP(w, r)
	})
}

// writePanic 把 panic 落到独立文件，便于事后定位。
func writePanic(where string, rec any, stack []byte) {
	log.Printf("PANIC in %s: %v", where, rec)

	path := filepath.Join(appDataDir(), "panic.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	fmt.Fprintf(f, "\n=== %s  %s ===\n%v\n\n%s\n",
		time.Now().Format("2006-01-02 15:04:05"), where, rec, stack)
}
