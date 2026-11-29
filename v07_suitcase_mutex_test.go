package main

// v07_suitcase_mutex_test.go：行李箱导出/导入网关级单飞互斥与 restore 预检的回归测试
//   1. 两 goroutine 并发请求 /api/v07/suitcase export，恰一成功一 409 忙碌（不排队阻塞）
//   2. export 持锁期间 import 同样被拒（export/import 共用同一把行李箱资源域锁）
//   3. unsafeTarMemberName 纯函数与 backup restore 预检 fail-closed 接线

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newMutexTestDesktop(t *testing.T) (*Desktop, *http.ServeMux, *httptest.Server, func() chan struct{}, chan struct{}) {
	t.Helper()
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)

	cfg := defaultConfig()
	cfg.Distro = ""
	cfg.Profile = filepath.Join(tmpAppData, "profile")

	// 门控上游：runtime-migration POST 先发信号（持锁请求已到达上游），再阻塞等待测试放行。
	// 这样持锁请求会一直握着 suitcaseMu，另一个并发请求必然撞 409，测试完全确定、不靠时序运气。
	postSeen := make(chan struct{}, 8)
	gate := make(chan struct{})
	gateMu := sync.Mutex{}
	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "tok_mutex"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v02/runtime-migration":
			select {
			case postSeen <- struct{}{}:
			default:
			}
			gateMu.Lock()
			g := gate
			gateMu.Unlock()
			<-g
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":              true,
				"suitcase_bundle": map[string]any{"schema": "nyairo.suitcase.bundle.v1", "shared_memories": []any{}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	t.Cleanup(phoneSrv.Close)
	cfg.DayPort = phoneSrv.Listener.Addr().(*net.TCPAddr).Port

	d := &Desktop{cfg: cfg}
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	setGate := func() chan struct{} {
		gateMu.Lock()
		defer gateMu.Unlock()
		gate = make(chan struct{})
		return gate
	}
	return d, mux, phoneSrv, setGate, postSeen
}

func fireSuitcase(mux *http.ServeMux, method, body string) (int, string) {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/v07/suitcase", strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

func TestV07SuitcaseConcurrentExportSingleFlight(t *testing.T) {
	_, mux, _, setGate, _ := newMutexTestDesktop(t)
	gate := setGate()

	// 两 goroutine 同时开跑：持锁者在上游门控处阻塞，后来者 TryLock 失败立即 409
	start := make(chan struct{})
	type result struct {
		code int
		body string
	}
	resCh := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			code, body := fireSuitcase(mux, http.MethodPost, `{"action":"export","profile_mode":"full_companion","keep_practice":true}`)
			resCh <- result{code, body}
		}()
	}
	close(start)

	// 持锁者不到 gate 放行不可能返回 200，所以先到的必是撞锁的 409
	first := <-resCh
	if first.code != http.StatusConflict {
		close(gate)
		t.Fatalf("expected first concurrent response to be 409 busy, got %d %s", first.code, first.body)
	}
	if !strings.Contains(first.body, "SUITCASE_BUSY") {
		t.Fatalf("busy response missing SUITCASE_BUSY: %s", first.body)
	}
	close(gate) // 放行持锁请求
	second := <-resCh
	if second.code != http.StatusOK {
		t.Fatalf("expected lock holder to succeed with 200, got %d %s", second.code, second.body)
	}
}

func TestV07SuitcaseImportBlockedWhileExportInFlight(t *testing.T) {
	_, mux, _, setGate, postSeen := newMutexTestDesktop(t)
	gate := setGate()

	// export 先行并持锁（等上游门控放行）
	expRes := make(chan resultShape, 1)
	go func() {
		code, body := fireSuitcase(mux, http.MethodPost, `{"action":"export","profile_mode":"full_companion","keep_practice":true}`)
		expRes <- resultShape{code, body}
	}()
	select {
	case <-postSeen:
	case <-time.After(8 * time.Second):
		t.Fatalf("export never reached upstream (lock not held?)")
	}

	// export 尚未完成时发起 import：共用同一把锁，必须 409 而不是排队
	code, body := fireSuitcase(mux, http.MethodPost, `{"action":"import","bundle_json":{"schema":"nyairo.suitcase.bundle.v1"}}`)
	if code != http.StatusConflict || !strings.Contains(body, "SUITCASE_BUSY") {
		t.Fatalf("expected import to be rejected 409 SUITCASE_BUSY while export in flight, got %d %s", code, body)
	}

	close(gate)
	select {
	case r := <-expRes:
		if r.code != http.StatusOK {
			t.Fatalf("expected in-flight export to finish with 200, got %d %s", r.code, r.body)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("export did not finish after gate release")
	}
}

type resultShape struct {
	code int
	body string
}

func TestV07UnsafeTarMemberName(t *testing.T) {
	safe := []string{
		"root/.nyairo-rc1/profile.yaml",
		"./root/.nyairo-day/memories.md",
		"root/.nyairo day/with space.txt",
		"root/",
	}
	for _, m := range safe {
		if reason := unsafeTarMemberName(m); reason != "" {
			t.Fatalf("expected %q to be safe, got %s", m, reason)
		}
	}
	unsafe := map[string]string{
		"/etc/passwd":         "绝对路径",
		"/absolute/dir/":      "绝对路径",
		"C:/Users/evil":       "盘符",
		"c:/windows/system32": "盘符",
		"root/../etc/shadow":  "目录穿越",
		"..":                  "目录穿越",
		"root/dir/..":         "目录穿越",
		"root\\..\\evil":      "目录穿越",
		"../escape":           "目录穿越",
	}
	for m, want := range unsafe {
		reason := unsafeTarMemberName(m)
		if reason == "" || !strings.Contains(reason, want) {
			t.Fatalf("expected %q to be rejected as %q, got %q", m, want, reason)
		}
	}
}

func TestV07BackupRestorePrecheckFailsClosed(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)

	cfg := defaultConfig()
	cfg.Distro = "NyairoUnitNonExistentDistro" // runBash 必然失败 → 预检必须 fail closed，绝不解包
	cfg.Profile = filepath.Join(tmpAppData, "profile")
	d := &Desktop{cfg: cfg}
	mux := http.NewServeMux()
	d.registerV07Routes(mux)

	backupDir := filepath.Join(appDataDir(), "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatalf("mkdir backups: %v", err)
	}
	fake := filepath.Join(backupDir, "nyairo-backup-20261114-000000.tar.gz")
	if err := os.WriteFile(fake, []byte("not-a-real-archive"), 0o600); err != nil {
		t.Fatalf("write fake backup: %v", err)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v07/backup", strings.NewReader(`{"action":"restore","name":"nyairo-backup-20261114-000000.tar.gz"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore returned %d: %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	if okFlag, _ := doc["ok"].(bool); okFlag {
		t.Fatalf("restore must not report ok when precheck cannot run: %s", rec.Body.String())
	}
	reason, _ := doc["reason"].(string)
	if !strings.Contains(reason, "预检") {
		t.Fatalf("expected precheck failure reason, got: %s", rec.Body.String())
	}
}
