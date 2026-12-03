package main

// 候选安装器打包契约的静态测试。
//
// 这些断言只读仓库里的打包文件，不运行安装器、不访问网络、不读取任何
// 用户档案或密钥。目的是防止候选安装器悄悄退回“必须自备后端”的旧形态，
// 或误用正式版身份。

import (
	"os"
	"strings"
	"testing"
)

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func requireContains(t *testing.T, name, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s missing %q", name, want)
		}
	}
}

func TestNativeCandidatePackagingContract(t *testing.T) {
	iss := readRepoFile(t, "installer-native-candidate.iss")
	requireContains(t, "candidate installer",
		iss,
		"#ifndef BundleSource",
		`dist-native-candidate\backend-src\*`,
		`dist-native-candidate\toolchain\uv\*`,
		`backend-src\scripts\bootstrap_windows.ps1`,
		"B5E4C2A9-7D31-4F08-9A6E-2C8F1D4E7A63",
	)
	// 独立身份：候选安装器的 AppId 不能用正式版值（注释里提及生产前缀不算）。
	for _, line := range strings.Split(iss, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "AppId=") && strings.Contains(line, "8F3A2C71") {
			t.Fatalf("candidate installer AppId must not use the production value")
		}
	}

	launcher := readRepoFile(t, `tools\native-candidate\Start-Nyairo-Native-Candidate.ps1`)
	requireContains(t, "candidate launcher",
		launcher,
		"UV_PYTHON_INSTALL_DIR",
		"UV_PYTHON_BIN_DIR",
		"UV_CACHE_DIR",
		"UV_TOOL_DIR",
		"Join-Path $dataRoot 'backend'",
		"uvshim",
		"uv.cmd",
		"NoAutoPrepare",
		// 首次依赖准备被打断后，打包自动准备路径必须让 bootstrap 按需补跑
		// 幂等的 pinned 同步，而不是只凭 python.exe 判定就绪。
		"-EnsureDeps",
		".nyairo-deps-complete",
	)

	build := readRepoFile(t, "tools/build-native-candidate.ps1")
	requireContains(t, "candidate build script",
		build,
		".git",
		".venv",
		"tests",
		"0.11.6",
		"NoBundleSource",
		".candidate-payload.json",
	)

	readme := readRepoFile(t, `tools\native-candidate\README-CANDIDATE.txt`)
	requireContains(t, "candidate readme",
		readme,
		"首次启动",
		"backend-src",
		"toolchain\\uv",
	)
}
