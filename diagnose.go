package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Only fixed field names, build metadata, normalized timestamps and typed
// status values cross the sharing boundary. UI objects contain private text.
func (d *Desktop) buildDiagnostics() (string, error) {
	dir := appDataDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	profile := d.cfg.uncProfile()
	present := func(path string) bool {
		st, err := os.Stat(path)
		return err == nil && st.Mode().IsRegular()
	}
	id := d.cfg.ReadIdentity()
	ident := map[string]bool{"has_custom_name": id.Name != defaultName, "soul_customized": d.cfg.soulIsCustomized(id)}
	summary := map[string]any{
		"generated_at": time.Now().UTC(), "version": versionLabel, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"has_model_config": present(filepath.Join(profile, "config.yaml")), "has_env": present(filepath.Join(profile, ".env")),
		"has_session_db": present(filepath.Join(profile, "state.db")), "has_runtime_status": present(filepath.Join(profile, "chiyo", "runtime-status.json")),
		"has_desktop_log": present(filepath.Join(dir, "desktop.log")), "has_gateway_log": present(filepath.Join(dir, "gateway.log")), "has_panic_log": present(filepath.Join(dir, "panic.log")),
		"autostart": ReadAutostart().Enabled,
	}
	var session sessionFile
	if readJSONFile(d.cfg.sessionPath(), &session) == nil {
		if started, err := time.Parse(time.RFC3339, session.StartedAt); err == nil {
			summary["session_started_at"] = started.UTC()
		}
	}
	if d.sup != nil {
		sup := d.sup.Snapshot()
		summary["stopping"] = sup.Stopping
		summary["service_count"] = len(sup.Services)
		states := map[string]int{}
		for _, service := range sup.Services {
			switch service.Status {
			case "stopped", "starting", "ready", "degraded", "failed":
				states[service.Status]++
			default:
				states["unknown"]++
			}
		}
		summary["service_states"] = states
	}
	if config, err := d.cfg.ReadChiyo(); err == nil {
		summary["modules"] = map[string]bool{"memory": config.Memory, "life": config.Life, "cognition_shadow": config.CognitionShadow}
		summary["bound_platforms"] = len(config.Bindings)
	}
	f, err := os.CreateTemp(dir, "diagnose-"+time.Now().Format("20060102-150405")+"-*.zip")
	if err != nil {
		return "", err
	}
	out := f.Name()
	zw := zip.NewWriter(f)
	for _, entry := range []struct {
		name  string
		value any
	}{{"summary.json", summary}, {"identity.json", ident}} {
		dest, e := zw.Create(entry.name)
		if e == nil {
			e = json.NewEncoder(dest).Encode(entry.value)
		}
		if e != nil {
			err = e
			break
		}
	}
	if err == nil {
		dest, e := zw.Create("README.txt")
		if e == nil {
			_, e = dest.Write([]byte("nyairo 诊断包\nsummary.json 包含构建版本、组件开关、服务计数、文件存在状态和可用的会话开始时间。\nidentity.json 记录是否自定义称呼与人格。分享前可解压查看这两份 JSON。\n"))
		}
		err = e
	}
	if e := zw.Close(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(out)
		return "", err
	}
	return out, nil
}
