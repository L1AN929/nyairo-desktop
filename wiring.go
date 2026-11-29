package main

// 记忆回溯窗口。
//
// rc1 的召回器（production_resolver）只召回"最近 N 秒内的证据"，
// N 来自 <profile>/chiyo/state/config/memory-wiring.json 的
// resolver_anchor_window_seconds，默认 900（15 分钟）。
//
// 源码里明确写了这是 "runtime knob (wiring config), not a policy constant"，
// 所以调整它是设计允许的用法，不是绕过策略。
//
// 为什么要调：产品目标是"能自己正常过一天"，15 分钟的窗口意味着
// 上午说过的话下午就想不起来。把窗口放到一天以上，才谈得上"过日子"。
//
// 只改这一个键，其它键原样保留。

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type MemoryWiring struct {
	LiveTextGate   bool  `json:"resolver_live_text_gate"`
	AnchorSeconds  int   `json:"resolver_anchor_window_seconds"`
}

func (c Config) wiringPath() string {
	return filepath.Join(c.uncProfile(), "chiyo", "state", "config", "memory-wiring.json")
}

// ReadWiring 读窗口设置；文件缺失或损坏时回落到 rc1 默认值。
func (c Config) ReadWiring() MemoryWiring {
	w := MemoryWiring{LiveTextGate: true, AnchorSeconds: 900}
	b, err := os.ReadFile(c.wiringPath())
	if err != nil {
		return w
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return w
	}
	if v, ok := raw["resolver_live_text_gate"].(bool); ok {
		w.LiveTextGate = v
	}
	if v, ok := raw["resolver_anchor_window_seconds"].(float64); ok && v > 0 {
		w.AnchorSeconds = int(v)
	}
	return w
}

// WriteWiring 只改窗口，保留文件里其它键。
func (c Config) WriteWiring(seconds int) error {
	if seconds < 60 {
		seconds = 60
	}
	if seconds > 365*24*3600 {
		seconds = 365 * 24 * 3600
	}

	path := c.wiringPath()
	raw := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &raw) // 坏了就当空对象重建
	}
	if raw == nil {
		raw = map[string]any{}
	}
	raw["resolver_anchor_window_seconds"] = seconds
	if _, ok := raw["resolver_live_text_gate"]; !ok {
		raw["resolver_live_text_gate"] = true
	}

	out, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	// 原子写：先临时文件再改名，避免半截 JSON 让她下次启动读失败
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// windowLabel 给人看的中文描述。
func windowLabel(sec int) string {
	switch {
	case sec <= 3600:
		return "1 小时内"
	case sec <= 6*3600:
		return "6 小时内"
	case sec <= 24*3600:
		return "1 天内"
	case sec <= 7*24*3600:
		return "7 天内"
	default:
		return "长期"
	}
}
