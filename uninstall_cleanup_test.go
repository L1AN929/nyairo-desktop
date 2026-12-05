package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeUninstallCleanupPreservesUnrelatedFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "安装 [files] ' quoted & path")
	owned := []string{
		"nyairo.exe", "nyairo.exe.old", "nyairo.exe.tmp", "icon.ico", "dist/bootstrap.sh",
		"unins000.exe", "unins000.dat", "unins000.msg", "wizard-large.bmp", "wizard-small.bmp",
	}
	kept := []string{"personal.sentinel", "other.exe.old", "dist/personal.sentinel", "notes/nested/personal.sentinel"}
	for _, name := range append(owned, kept...) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd, err := programDirCleanupCommand(dir)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cleanup failed: %v, %s", err, out)
	}
	for _, name := range owned {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("owned file %q survived cleanup: %v", name, err)
		}
	}
	for _, name := range kept {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(raw) != name {
			t.Errorf("unrelated file %q was damaged: %q, %v", name, raw, err)
		}
	}
}

func TestNativeUninstallCleanupRemovesEmptyDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "installed")
	if err := os.MkdirAll(filepath.Join(dir, "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "bootstrap.sh"), []byte("bootstrap"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := programDirCleanupCommand(dir)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cleanup failed: %v, %s", err, out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("empty program directory survived cleanup: %v", err)
	}
}

func TestNativeUninstallCleanupRejectsUnsafeDirectories(t *testing.T) {
	for _, dir := range []string{"", ".", `C:\`, `C:relative`, `\\server\share`} {
		if cmd, err := programDirCleanupCommand(dir); err == nil || cmd != nil {
			t.Errorf("unsafe directory %q accepted", dir)
		}
	}
	for _, marker := range []string{"main.go", "go.mod"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, marker), []byte("source"), 0600); err != nil {
			t.Fatal(err)
		}
		if cmd, err := programDirCleanupCommand(dir); err == nil || cmd != nil {
			t.Errorf("source directory with %s accepted", marker)
		}
	}
}
