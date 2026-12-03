package main

// 原生 Windows 日常服务的桌面入口回归测试。
//
// 背景：核心的 `nyairo_day.py init` 在 Windows 原生上仍按 POSIX 拒绝
// （PLATFORM_UNSUPPORTED），但 `start` 自带的 _ensure_instance 会幂等准备
// 新实例。桌面原先先跑 init，导致正常入口永远到不了 start。这里锁定：
//   · 原生模式跳过单独的 init；
//   · 首次启动时把创建选项交给 start；
//   · 已有实例 / WSL 模式不夹带创建选项。

import (
	"strings"
	"testing"
)

func argPresent(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestNativeDayStartArgs(t *testing.T) {
	native := Config{Runtime: "native", DayRoot: `C:\candidate\day`, DayPort: 13831}

	if !v05SkipLegacyInit(native) {
		t.Fatal("native mode must skip the POSIX-only init subcommand")
	}

	first := v05DayStartArgs(native, true)
	joined := strings.Join(first, " ")
	for _, want := range []string{
		"start", "--root", `C:\candidate\day`, "--port", "13831",
		"--room-living", "--world-actions", "--ambient-events", "--json",
		"--world-package", "nagiura", "--lived-needs",
	} {
		if !strings.Contains(joined, want) || (strings.HasPrefix(want, "--") && !argPresent(first, want)) {
			t.Fatalf("native first start args missing %q: %v", want, first)
		}
	}

	existing := v05DayStartArgs(native, false)
	for _, bad := range []string{"--world-package", "--lived-needs"} {
		if argPresent(existing, bad) {
			t.Fatalf("existing native instance must not repeat creation option %q: %v", bad, existing)
		}
	}

	wsl := Config{DayRoot: "/root/.nyairo-day", DayPort: 3831}
	if v05SkipLegacyInit(wsl) {
		t.Fatal("WSL mode must keep the explicit init step")
	}
	wslFirst := v05DayStartArgs(wsl, true)
	for _, bad := range []string{"--world-package", "--lived-needs"} {
		if argPresent(wslFirst, bad) {
			t.Fatalf("WSL start must not carry native creation options %q: %v", bad, wslFirst)
		}
	}
}
