package main

// v05_window_roof.go: Ch. 110 第四面墙木头屋顶直觉与本机双面折角便签 API
//   1. GET/POST /api/v05/window-roof     -> %LOCALAPPDATA%\nyairo\window_roof.json (0600, GET 100% 零写入)
//   2. GET/POST /api/v05/window-roof/pad -> %LOCALAPPDATA%\nyairo\window_pad.json  (0600, 仅限本机部署者, 朝外平铺零上传)
//
// 安全与边界承诺：
//   - 严禁后台轮询窗口坐标或扫描其他进程；仅在 WM_EXITSIZEMOVE / 标题栏拖拽松手时查询自身 HWND 几何；
//   - GET 绝对零写入：文件或目录不存在时只返回内存默认值，不调用 os.MkdirAll 或 os.WriteFile；
//   - /api/v05/window-roof/pad 的 GET/POST 与 /api/v05/window-roof 的 DWM 边框写操作均受 d.requireLocalDeployer 保护，
//     远程 LAN / Tailscale 配对会话一律返回 403 DEPLOYER_LOCAL_ONLY；
//   - 便签折进书桌镇纸下时仅使用合法 fade_mode ("until_touched") 与可达物件 ID，绝不注入 actor_side 等身份键。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	v05WindowRoofRoute        = "/api/v05/window-roof"
	v05WindowRoofPadRoute     = "/api/v05/window-roof/pad"
	v05WindowRoofMaxBodyBytes = int64(16 * 1024)
	v05WindowRoofMaxTinMemos  = 12
	v05WindowRoofMaxMemoRunes = 160
	v05WindowPadMaxOuterRunes = 600
	v05WindowPadMaxFoldRunes  = 80
)

type v05WindowRoofOptics struct {
	DockSide            string `json:"dock_side"`
	EffectiveLightSide  string `json:"effective_light_side"`
	LockDefaultLight    bool   `json:"lock_default_light"`
	IsSecondaryMonitor  bool   `json:"is_secondary_monitor"`
	CorridorTransitAtMs int64  `json:"corridor_transit_at_ms"`
	IsNarrowPeep        bool   `json:"is_narrow_peep"`
	WindowW             int    `json:"window_w"`
	WindowH             int    `json:"window_h"`
}

type v05BedtimeAlarmState struct {
	Enabled               bool   `json:"enabled"`
	BedtimeHHMM           string `json:"bedtime_hhmm"`
	TonightOverrideBright bool   `json:"tonight_override_bright"`
	OverrideDate          string `json:"override_date"`
	DWMTintActive         bool   `json:"dwm_tint_active"`
	LastBedtimeWaterDate  string `json:"last_bedtime_water_date"`
}

type v05TinBoxMemo struct {
	MemoID    string `json:"memo_id"`
	Text      string `json:"text"`
	DueHHMM   string `json:"due_hhmm"`
	DueAtISO  string `json:"due_at_iso"`
	IsDue     bool   `json:"is_due"`
	CreatedAt string `json:"created_at"`
}

type v05TinBoxState struct {
	Memos []v05TinBoxMemo `json:"memos"`
}

type v05ReunionCupState struct {
	LastSippedSig        string `json:"last_sipped_sig"`
	LastReunionCupAtMs   int64  `json:"last_reunion_cup_at_ms"`
	WaterRingStartedAtMs int64  `json:"water_ring_started_at_ms"`
}

type v05WindowRoofPersisted struct {
	LockDefaultLight bool                 `json:"lock_default_light"`
	BedtimeAlarm     v05BedtimeAlarmState `json:"bedtime_alarm"`
	TinBox           v05TinBoxState       `json:"tin_box"`
	ReunionCup       v05ReunionCupState   `json:"reunion_cup"`
	NextMemoSeq      int                  `json:"next_memo_seq,omitempty"`
	UpdatedAt        string               `json:"updated_at,omitempty"`
}

type v05WindowPadState struct {
	OuterText      string `json:"outer_text"`
	FoldedIn       bool   `json:"folded_in"`
	FoldedTraceID  string `json:"folded_trace_id"`
	FoldedObjectID string `json:"folded_object_id,omitempty"`
	FoldedAt       string `json:"folded_at"`
	UpdatedAt      string `json:"updated_at"`
}

var (
	v05RoofStateMu  sync.Mutex
	v05PadStateMu   sync.Mutex
	v05RoofOpticsMu sync.Mutex

	v05LastMonitorHandle     uintptr
	v05LastCorridorTransitMs int64
	v05LastKnownOptics       v05WindowRoofOptics
	v05HasKnownOptics        bool
)

func (d *Desktop) registerV05WindowRoofRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v05WindowRoofRoute, d.handleV05WindowRoof)
	mux.HandleFunc(v05WindowRoofPadRoute, d.handleV05WindowRoofPad)
}

func windowRoofPath() string {
	return filepath.Join(appDataDir(), "window_roof.json")
}

func windowPadPath() string {
	return filepath.Join(appDataDir(), "window_pad.json")
}

func defaultWindowRoofPersisted() v05WindowRoofPersisted {
	return v05WindowRoofPersisted{
		LockDefaultLight: false,
		BedtimeAlarm: v05BedtimeAlarmState{
			Enabled:     false,
			BedtimeHHMM: "01:00",
		},
		TinBox: v05TinBoxState{
			Memos: []v05TinBoxMemo{},
		},
		ReunionCup: v05ReunionCupState{},
	}
}

func normalizeWindowRoofPersisted(st v05WindowRoofPersisted, now time.Time) v05WindowRoofPersisted {
	if !isValidHHMM(st.BedtimeAlarm.BedtimeHHMM) {
		st.BedtimeAlarm.BedtimeHHMM = "01:00"
	}
	if st.TinBox.Memos == nil {
		st.TinBox.Memos = []v05TinBoxMemo{}
	}
	for i := range st.TinBox.Memos {
		if st.TinBox.Memos[i].DueAtISO != "" {
			if dueDt, err := time.Parse(time.RFC3339, st.TinBox.Memos[i].DueAtISO); err == nil {
				st.TinBox.Memos[i].IsDue = !now.Before(dueDt)
			}
		} else {
			st.TinBox.Memos[i].IsDue = false
		}
	}
	return st
}

// loadWindowRoofStateZeroWrite 只读读取 window_roof.json，文件不存在时绝不创建目录或文件。
func loadWindowRoofStateZeroWrite(now time.Time) v05WindowRoofPersisted {
	st := defaultWindowRoofPersisted()
	b, err := os.ReadFile(windowRoofPath())
	if err != nil {
		return st
	}
	b = stripUTF8BOM(b)
	if err := json.Unmarshal(b, &st); err != nil {
		return defaultWindowRoofPersisted()
	}
	return normalizeWindowRoofPersisted(st, now)
}

func saveWindowRoofStateAtomic(st v05WindowRoofPersisted) error {
	path := windowRoofPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if st.TinBox.Memos == nil {
		st.TinBox.Memos = []v05TinBoxMemo{}
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// loadWindowPadStateZeroWrite 只读读取 window_pad.json，文件不存在时绝不创建目录或文件。
func loadWindowPadStateZeroWrite() v05WindowPadState {
	var st v05WindowPadState
	b, err := os.ReadFile(windowPadPath())
	if err != nil {
		return st
	}
	b = stripUTF8BOM(b)
	if err := json.Unmarshal(b, &st); err != nil {
		return v05WindowPadState{}
	}
	return st
}

func saveWindowPadStateAtomic(st v05WindowPadState) error {
	path := windowPadPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ResetWindowRoofOpticsForTest 供单测清空内存中的显示器与光学缓存。
func ResetWindowRoofOpticsForTest() {
	v05RoofOpticsMu.Lock()
	v05LastMonitorHandle = 0
	v05LastCorridorTransitMs = 0
	v05LastKnownOptics = v05WindowRoofOptics{}
	v05HasKnownOptics = false
	v05RoofOpticsMu.Unlock()
}

// classifyWindowRoofOptics 根据自身窗口矩形与所在屏幕工作区纯确定性计算贴边采光与跨屏穿廊状态。
func classifyWindowRoofOptics(
	winRc rectT,
	workRc rectT,
	hMon uintptr,
	isPrimary bool,
	lockDefaultLight bool,
	lastMon uintptr,
	prevTransitMs int64,
	nowMs int64,
) (optics v05WindowRoofOptics, nextMon uintptr, transitTriggered bool) {
	w := int(winRc.R - winRc.L)
	h := int(winRc.B - winRc.T)
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	snapMargin := int32(px(28))
	nearLeft := (winRc.L - workRc.L) <= snapMargin && (workRc.R - winRc.R) > snapMargin
	nearRight := (workRc.R - winRc.R) <= snapMargin && (winRc.L - workRc.L) > snapMargin

	dockSide := "center"
	if nearLeft {
		dockSide = "left"
	} else if nearRight {
		dockSide = "right"
	}

	effectiveSide := dockSide
	if lockDefaultLight {
		effectiveSide = "center"
	}

	transitMs := prevTransitMs
	nextMon = hMon
	if lastMon != 0 && hMon != 0 && hMon != lastMon {
		transitMs = nowMs
		transitTriggered = true
	} else if hMon == 0 {
		nextMon = lastMon
	}

	optics = v05WindowRoofOptics{
		DockSide:            dockSide,
		EffectiveLightSide:  effectiveSide,
		LockDefaultLight:    lockDefaultLight,
		IsSecondaryMonitor:  !isPrimary,
		CorridorTransitAtMs: transitMs,
		IsNarrowPeep:        w > 0 && w <= px(normalDesktopMinW),
		WindowW:             w,
		WindowH:             h,
	}
	return optics, nextMon, transitTriggered
}

// ObserveWindowRoofMoveResize 仅读取自身 HWND 的位置与显示器信息，同步记忆正常桌面尺寸并计算光学状态。
func ObserveWindowRoofMoveResize(hwnd uintptr) v05WindowRoofOptics {
	lockLight := loadWindowRoofStateZeroWrite(time.Now()).LockDefaultLight
	if hwnd == 0 {
		return computeOwnWindowRoofOptics(lockLight)
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return computeOwnWindowRoofOptics(lockLight)
	}
	winRc, workRc, hMon, isPrimary, ok := queryOwnWindowMonitorRect(hwnd)
	if !ok {
		return computeOwnWindowRoofOptics(lockLight)
	}

	zoomed, _, _ := procIsZoomed.Call(hwnd)
	w := int(winRc.R - winRc.L)
	h := int(winRc.B - winRc.T)
	if zoomed == 0 && w >= px(normalDesktopMinW) && h >= px(minWinH) {
		recordNormalDesktopState(WindowState{
			X:         int(winRc.L),
			Y:         int(winRc.T),
			W:         w,
			H:         h,
			Maximized: false,
			Valid:     true,
		})
	}

	v05RoofOpticsMu.Lock()
	optics, nextMon, _ := classifyWindowRoofOptics(
		winRc,
		workRc,
		hMon,
		isPrimary,
		lockLight,
		v05LastMonitorHandle,
		v05LastCorridorTransitMs,
		time.Now().UnixMilli(),
	)
	v05LastMonitorHandle = nextMon
	v05LastCorridorTransitMs = optics.CorridorTransitAtMs
	v05LastKnownOptics = optics
	v05HasKnownOptics = true
	v05RoofOpticsMu.Unlock()
	return optics
}

func dispatchWindowOpticsToWebView(optics v05WindowRoofOptics) {
	gWinMu.Lock()
	wv := gWin
	gWinMu.Unlock()
	if wv == nil {
		return
	}
	raw, err := json.Marshal(optics)
	if err != nil {
		return
	}
	js := "try{window.dispatchEvent(new CustomEvent('nyairo:window-optics',{detail:" + string(raw) + "}));}catch(e){}"
	wv.Dispatch(func() { wv.Eval(js) })
}

func notifyWindowRoofGeometryChanged(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	optics := ObserveWindowRoofMoveResize(hwnd)
	dispatchWindowOpticsToWebView(optics)
}

func computeOwnWindowRoofOptics(lockDefaultLight bool) v05WindowRoofOptics {
	gWinMu.Lock()
	wv := gWin
	gWinMu.Unlock()
	if wv != nil {
		if h := uintptr(wv.Window()); h != 0 {
			if iconic, _, _ := procIsIconic.Call(h); iconic == 0 {
				if winRc, workRc, hMon, isPrimary, ok := queryOwnWindowMonitorRect(h); ok {
					v05RoofOpticsMu.Lock()
					optics, nextMon, _ := classifyWindowRoofOptics(
						winRc,
						workRc,
						hMon,
						isPrimary,
						lockDefaultLight,
						v05LastMonitorHandle,
						v05LastCorridorTransitMs,
						time.Now().UnixMilli(),
					)
					v05LastMonitorHandle = nextMon
					v05LastCorridorTransitMs = optics.CorridorTransitAtMs
					v05LastKnownOptics = optics
					v05HasKnownOptics = true
					v05RoofOpticsMu.Unlock()
					return optics
				}
			}
		}
	}

	v05RoofOpticsMu.Lock()
	defer v05RoofOpticsMu.Unlock()
	if v05HasKnownOptics {
		out := v05LastKnownOptics
		out.LockDefaultLight = lockDefaultLight
		if lockDefaultLight {
			out.EffectiveLightSide = "center"
		} else {
			out.EffectiveLightSide = out.DockSide
		}
		return out
	}
	return v05WindowRoofOptics{
		DockSide:            "center",
		EffectiveLightSide:  "center",
		LockDefaultLight:    lockDefaultLight,
		IsSecondaryMonitor:  false,
		CorridorTransitAtMs: 0,
		IsNarrowPeep:        false,
		WindowW:             1180,
		WindowH:             830,
	}
}

func applyBedtimeTintSafe(active bool) {
	gWinMu.Lock()
	wv := gWin
	gWinMu.Unlock()
	if wv != nil {
		h := wv.Window()
		wv.Dispatch(func() { setWindowBedtimeTint(h, active) })
		return
	}
	setWindowBedtimeTint(nil, active)
}

func isValidHHMM(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	hh, err1 := strconv.Atoi(s[0:2])
	mm, err2 := strconv.Atoi(s[3:5])
	if err1 != nil || err2 != nil {
		return false
	}
	return hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59
}

func isValidISODate(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func containsDisallowedEmojiOrControl(s string, allowNewlineTab bool) bool {
	for _, r := range s {
		if unicode.Is(unicode.So, r) ||
			(r >= 0x1F000 && r <= 0x1FAFF) ||
			(r >= 0x2600 && r <= 0x27BF) ||
			(r >= 0xFE00 && r <= 0xFE0F) {
			return true
		}
		if unicode.IsControl(r) {
			if allowNewlineTab && (r == '\n' || r == '\t' || r == '\r') {
				continue
			}
			return true
		}
	}
	return false
}

var (
	tinColonTimeRe = regexp.MustCompile(`(\d{1,2})\s*[:：]\s*(\d{2})`)
	tinCNTimeRe    = regexp.MustCompile(`(2[0-3]|1[0-9]|0?[0-9]|二十[一二三]?|十[一二三四五六七八九]?|[零一二两兩三四五六七八九])\s*[点點时時]\s*(半|一刻|三刻|[0-5]?[0-9]\s*分?|[零一二两兩三四五六七八九十]{1,3}\s*分?)?`)
)

func parseChineseSmallNum(raw string) (int, bool) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "分"))
	if s == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	digitVal := func(r rune) (int, bool) {
		switch r {
		case '零':
			return 0, true
		case '一':
			return 1, true
		case '二', '两', '兩':
			return 2, true
		case '三':
			return 3, true
		case '四':
			return 4, true
		case '五':
			return 5, true
		case '六':
			return 6, true
		case '七':
			return 7, true
		case '八':
			return 8, true
		case '九':
			return 9, true
		default:
			return 0, false
		}
	}
	rs := []rune(s)
	if len(rs) == 1 {
		if rs[0] == '十' {
			return 10, true
		}
		return digitVal(rs[0])
	}
	if len(rs) == 2 {
		if rs[0] == '零' {
			return digitVal(rs[1])
		}
		if rs[0] == '十' {
			v, ok := digitVal(rs[1])
			if !ok {
				return 0, false
			}
			return 10 + v, true
		}
		if rs[1] == '十' {
			v, ok := digitVal(rs[0])
			if !ok {
				return 0, false
			}
			return v * 10, true
		}
	}
	if len(rs) == 3 && rs[1] == '十' {
		v1, ok1 := digitVal(rs[0])
		v2, ok2 := digitVal(rs[2])
		if ok1 && ok2 {
			return v1*10 + v2, true
		}
	}
	return 0, false
}

// parseTinMemoDueTime 纯 Go 确定性解析中文与 24 小时制时间提示（零 LLM 调用）。
func parseTinMemoDueTime(text string, now time.Time) (dueHHMM string, dueAtISO string, isDue bool) {
	if strings.TrimSpace(text) == "" {
		return "", "", false
	}

	targetDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	// 1. 解析日期偏移（明天/后天/周几）
	switch {
	case strings.Contains(text, "后天") || strings.Contains(text, "後天"):
		targetDay = targetDay.AddDate(0, 0, 2)
	case strings.Contains(text, "明天") || strings.Contains(text, "明早") || strings.Contains(text, "明晚") || strings.Contains(text, "明日"):
		targetDay = targetDay.AddDate(0, 0, 1)
	default:
		weekdays := []struct {
			tokens []string
			wd     time.Weekday
		}{
			{[]string{"周一", "星期一", "礼拜一"}, time.Monday},
			{[]string{"周二", "星期二", "礼拜二"}, time.Tuesday},
			{[]string{"周三", "星期三", "礼拜三"}, time.Wednesday},
			{[]string{"周四", "星期四", "礼拜四"}, time.Thursday},
			{[]string{"周五", "星期五", "礼拜五"}, time.Friday},
			{[]string{"周六", "星期六", "礼拜六"}, time.Saturday},
			{[]string{"周日", "周天", "星期日", "星期天", "礼拜日", "礼拜天"}, time.Sunday},
		}
		isNextWeek := strings.Contains(text, "下周") || strings.Contains(text, "下星期") || strings.Contains(text, "下礼拜")
		for _, item := range weekdays {
			matched := false
			for _, tok := range item.tokens {
				if strings.Contains(text, tok) {
					matched = true
					break
				}
			}
			if matched {
				delta := (int(item.wd) - int(now.Weekday()) + 7) % 7
				if isNextWeek {
					if delta == 0 {
						delta = 7
					} else {
						delta += 7
					}
				}
				targetDay = targetDay.AddDate(0, 0, delta)
				break
			}
		}
	}

	// 2. 时段线索
	isDawn := strings.Contains(text, "凌晨") || strings.Contains(text, "半夜")
	isMorning := strings.Contains(text, "明早") || strings.Contains(text, "今早") ||
		strings.Contains(text, "早上") || strings.Contains(text, "早晨") ||
		strings.Contains(text, "上午") || strings.Contains(text, "清晨")
	isNoon := strings.Contains(text, "中午")
	isAfternoon := strings.Contains(text, "下午") || strings.Contains(text, "午后") || strings.Contains(text, "傍晚")
	isEvening := strings.Contains(text, "晚上") || strings.Contains(text, "今晚") ||
		strings.Contains(text, "明晚") || strings.Contains(text, "夜里") || strings.Contains(text, "夜间")

	hour := -1
	minute := 0
	fromCNClock := false

	// 3. 优先匹配 HH:MM / 24h 格式，其次匹配中文 X点(半/一刻/X分)
	if m := tinColonTimeRe.FindStringSubmatch(text); len(m) == 3 {
		h, err1 := strconv.Atoi(m[1])
		mm, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && h >= 0 && h <= 23 && mm >= 0 && mm <= 59 {
			hour = h
			minute = mm
		}
	} else if m := tinCNTimeRe.FindStringSubmatch(text); len(m) >= 2 {
		if h, ok := parseChineseSmallNum(m[1]); ok && h >= 0 && h <= 23 {
			hour = h
			fromCNClock = true
			if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
				minTok := strings.TrimSpace(m[2])
				switch minTok {
				case "半":
					minute = 30
				case "一刻":
					minute = 15
				case "三刻":
					minute = 45
				default:
					if mv, okM := parseChineseSmallNum(minTok); okM && mv >= 0 && mv <= 59 {
						minute = mv
					}
				}
			}
		}
	}

	if hour < 0 {
		return "", "", false
	}

	if isAfternoon || isEvening {
		if hour >= 1 && hour <= 11 {
			hour += 12
		}
	} else if isNoon {
		if hour >= 1 && hour <= 5 {
			hour += 12
		}
	} else if isMorning {
		if hour == 12 {
			hour = 0
		}
	} else if !isDawn && fromCNClock && hour >= 1 && hour <= 6 {
		// 日常口语中未注“凌晨/早上”的“一点~六点”（如“周五四点拿干洗大衣”、“四点半”）指午后 13:00~18:00
		hour += 12
	}

	dueDt := time.Date(targetDay.Year(), targetDay.Month(), targetDay.Day(), hour, minute, 0, 0, now.Location())
	return fmt.Sprintf("%02d:%02d", hour, minute), dueDt.Format(time.RFC3339), !now.Before(dueDt)
}

func (d *Desktop) checkRoofCSRF(w http.ResponseWriter, r *http.Request) bool {
	if d != nil && strings.TrimSpace(d.csrfToken) != "" {
		if strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF")) != d.csrfToken {
			writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
				"ok":          false,
				"error":       "FORBIDDEN_CSRF",
				"reason":      "FORBIDDEN_CSRF",
				"reason_code": "FORBIDDEN_CSRF",
			})
			return false
		}
	}
	return true
}

func buildWindowRoofResponse(st v05WindowRoofPersisted, optics v05WindowRoofOptics, zeroWrite bool) map[string]any {
	if st.TinBox.Memos == nil {
		st.TinBox.Memos = []v05TinBoxMemo{}
	}
	return map[string]any{
		"ok":            true,
		"zero_write":    zeroWrite,
		"llm_calls":     0,
		"optics":        optics,
		"bedtime_alarm": st.BedtimeAlarm,
		"tin_box":       st.TinBox,
		"reunion_cup":   st.ReunionCup,
	}
}

func (d *Desktop) handleV05WindowRoof(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		now := time.Now()
		v05RoofStateMu.Lock()
		st := loadWindowRoofStateZeroWrite(now)
		v05RoofStateMu.Unlock()
		optics := computeOwnWindowRoofOptics(st.LockDefaultLight)
		writePartnerV07JSON(w, http.StatusOK, buildWindowRoofResponse(st, optics, true))
		return

	case http.MethodPost:
		if !d.checkRoofCSRF(w, r) {
			return
		}
		var rawReq map[string]any
		if !decodeStrictJSONObject(w, r, v05WindowRoofMaxBodyBytes, &rawReq) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "BAD_JSON",
				"reason": "BAD_JSON",
			})
			return
		}
		act, typeOK := v02ExtractAction(rawReq)
		if !typeOK || act == "" {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "MISSING_ACTION",
				"reason": "MISSING_ACTION",
			})
			return
		}

		// DWM 窗口边框与熄灯闹钟写操作仅限本机部署者
		switch act {
		case "set_bedtime_alarm", "toggle_ceiling_cord", "sync_bedtime_dwm":
			if !d.requireLocalDeployer(w, r) {
				return
			}
		}

		now := time.Now()
		v05RoofStateMu.Lock()
		st := loadWindowRoofStateZeroWrite(now)

		var (
			needBroadcastOptics bool
			applyTint           *bool
		)

		switch act {
		case "set_light_lock":
			lockVal, okB := v05Bool(rawReq, "lock_default_light")
			if !okB {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少布尔字段 lock_default_light",
				})
				return
			}
			st.LockDefaultLight = lockVal
			needBroadcastOptics = true

		case "set_bedtime_alarm":
			enabled, okB := v05Bool(rawReq, "enabled")
			if !okB {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少布尔字段 enabled",
				})
				return
			}
			hhmm := strings.TrimSpace(v05Str(rawReq, "bedtime_hhmm"))
			if rawHH, hasHH := rawReq["bedtime_hhmm"]; hasHH && rawHH != nil {
				s, okS := rawHH.(string)
				if !okS || !isValidHHMM(s) {
					v05RoofStateMu.Unlock()
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":          false,
						"error":       "INVALID_TIME_HHMM",
						"reason_code": "INVALID_TIME_HHMM",
						"reason":      "bedtime_hhmm 必须为 00:00 至 23:59 的 HH:MM 格式",
					})
					return
				}
				hhmm = strings.TrimSpace(s)
			}
			if hhmm == "" {
				hhmm = st.BedtimeAlarm.BedtimeHHMM
				if !isValidHHMM(hhmm) {
					hhmm = "01:00"
				}
			}
			st.BedtimeAlarm.Enabled = enabled
			st.BedtimeAlarm.BedtimeHHMM = hhmm
			st.BedtimeAlarm.TonightOverrideBright = false
			st.BedtimeAlarm.OverrideDate = ""
			if !enabled {
				st.BedtimeAlarm.DWMTintActive = false
				f := false
				applyTint = &f
			}

		case "toggle_ceiling_cord":
			overrideBright, hasOverride := v05Bool(rawReq, "override_bright")
			if !hasOverride {
				overrideBright = !st.BedtimeAlarm.TonightOverrideBright
			}
			st.BedtimeAlarm.TonightOverrideBright = overrideBright
			if overrideBright {
				st.BedtimeAlarm.OverrideDate = now.Format("2006-01-02")
				st.BedtimeAlarm.DWMTintActive = false
				f := false
				applyTint = &f
			} else {
				st.BedtimeAlarm.OverrideDate = ""
				if st.BedtimeAlarm.Enabled {
					st.BedtimeAlarm.DWMTintActive = true
					t := true
					applyTint = &t
				} else {
					st.BedtimeAlarm.DWMTintActive = false
					f := false
					applyTint = &f
				}
			}

		case "sync_bedtime_dwm":
			active, okB := v05Bool(rawReq, "active")
			if !okB {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少布尔字段 active",
				})
				return
			}
			if rawDate, hasDate := rawReq["mark_water_date"]; hasDate && rawDate != nil {
				ds, okS := rawDate.(string)
				if !okS || (strings.TrimSpace(ds) != "" && !isValidISODate(ds)) {
					v05RoofStateMu.Unlock()
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":     false,
						"error":  "INVALID_FIELDS",
						"reason": "mark_water_date 必须为 YYYY-MM-DD",
					})
					return
				}
				if strings.TrimSpace(ds) != "" {
					st.BedtimeAlarm.LastBedtimeWaterDate = strings.TrimSpace(ds)
				}
			}
			st.BedtimeAlarm.DWMTintActive = active
			a := active
			applyTint = &a

		case "store_tin_memo":
			rawText, hasText := rawReq["text"].(string)
			if !hasText {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_MEMO_TEXT",
					"reason": "请填写 1-160 字的短事备忘",
				})
				return
			}
			cleanText := strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(rawText))
			rc := utf8.RuneCountInString(cleanText)
			if rc < 1 || rc > v05WindowRoofMaxMemoRunes || containsDisallowedEmojiOrControl(cleanText, false) {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_MEMO_TEXT",
					"reason": "铁皮盒短事需为 1-160 字纯文本，且不包含表情符号或控制字符",
				})
				return
			}
			st.NextMemoSeq++
			if st.NextMemoSeq <= len(st.TinBox.Memos) {
				st.NextMemoSeq = len(st.TinBox.Memos) + 1
			}
			dueHHMM, dueAtISO, isDue := parseTinMemoDueTime(cleanText, now)
			memo := v05TinBoxMemo{
				MemoID:    fmt.Sprintf("tm_%d", st.NextMemoSeq),
				Text:      cleanText,
				DueHHMM:   dueHHMM,
				DueAtISO:  dueAtISO,
				IsDue:     isDue,
				CreatedAt: now.Format(time.RFC3339),
			}
			st.TinBox.Memos = append(st.TinBox.Memos, memo)
			if len(st.TinBox.Memos) > v05WindowRoofMaxTinMemos {
				st.TinBox.Memos = st.TinBox.Memos[len(st.TinBox.Memos)-v05WindowRoofMaxTinMemos:]
			}

		case "dismiss_tin_memo":
			mid := strings.TrimSpace(v05Str(rawReq, "memo_id"))
			if mid == "" {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少 memo_id",
				})
				return
			}
			kept := make([]v05TinBoxMemo, 0, len(st.TinBox.Memos))
			for _, m := range st.TinBox.Memos {
				if m.MemoID != mid {
					kept = append(kept, m)
				}
			}
			st.TinBox.Memos = kept

		case "sip_sill_cup":
			sig := strings.TrimSpace(v05Str(rawReq, "drink_sig"))
			if sig == "" || utf8.RuneCountInString(sig) > 160 {
				v05RoofStateMu.Unlock()
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少有效的 drink_sig",
				})
				return
			}
			nowMs := now.UnixMilli()
			st.ReunionCup.LastSippedSig = sig
			st.ReunionCup.LastReunionCupAtMs = nowMs
			st.ReunionCup.WaterRingStartedAtMs = nowMs

		default:
			v05RoofStateMu.Unlock()
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "UNSUPPORTED_ACTION",
				"reason": "不支持的屋顶状态动作",
			})
			return
		}

		st.UpdatedAt = now.Format(time.RFC3339)
		if err := saveWindowRoofStateAtomic(st); err != nil {
			v05RoofStateMu.Unlock()
			writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{
				"ok":     false,
				"error":  "PERSIST_FAILED",
				"reason": err.Error(),
			})
			return
		}
		v05RoofStateMu.Unlock()

		if applyTint != nil {
			applyBedtimeTintSafe(*applyTint)
		}
		optics := computeOwnWindowRoofOptics(st.LockDefaultLight)
		if needBroadcastOptics {
			dispatchWindowOpticsToWebView(optics)
		}
		writePartnerV07JSON(w, http.StatusOK, buildWindowRoofResponse(st, optics, false))
		return

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"error":  "METHOD_NOT_ALLOWED",
			"reason": "METHOD_NOT_ALLOWED",
		})
	}
}

// resolveWindowPadTraceObjectID 优先选取真实可达的书桌物件 ID（绝不硬编码会 404 的虚构 ID）。
func (d *Desktop) resolveWindowPadTraceObjectID() string {
	const fallbackDeskID = "home_desk"
	if d == nil || !portOpen(d.cfg.DayPort) {
		return fallbackDeskID
	}
	doc, code, err := d.phoneGetJSON("/api/phone/v08/living-traces", 3*time.Second)
	if err != nil || code != http.StatusOK || doc == nil {
		return fallbackDeskID
	}
	var rawList []any
	if sl, ok := doc["reachable_objects"].([]any); ok && len(sl) > 0 {
		rawList = sl
	} else if data, ok := doc["data"].(map[string]any); ok && data != nil {
		if sl, ok2 := data["reachable_objects"].([]any); ok2 && len(sl) > 0 {
			rawList = sl
		}
	}
	if len(rawList) == 0 {
		return fallbackDeskID
	}

	present := make(map[string]bool, len(rawList))
	var firstDeskLike, firstIndoor, firstAny string
	for _, entry := range rawList {
		m, ok := entry.(map[string]any)
		if !ok || m == nil {
			continue
		}
		oid := strings.TrimSpace(v05Str(m, "object_id"))
		if oid == "" {
			continue
		}
		present[oid] = true
		if firstAny == "" {
			firstAny = oid
		}
		isOutdoor, _ := m["is_outdoor"].(bool)
		if !isOutdoor && firstIndoor == "" {
			firstIndoor = oid
		}
		low := strings.ToLower(oid)
		if firstDeskLike == "" && (strings.Contains(low, "paperweight") || strings.Contains(low, "desk") || strings.Contains(low, "table")) {
			firstDeskLike = oid
		}
	}
	for _, preferred := range []string{"desk_paperweight", "home_desk", "home_shelf", "home_window"} {
		if present[preferred] {
			return preferred
		}
	}
	if firstDeskLike != "" {
		return firstDeskLike
	}
	if firstIndoor != "" {
		return firstIndoor
	}
	if firstAny != "" {
		return firstAny
	}
	return fallbackDeskID
}

func extractLivingTraceID(doc map[string]any) string {
	if doc == nil {
		return ""
	}
	if tid := v05Str(doc, "trace_id"); tid != "" {
		return tid
	}
	if data, ok := doc["data"].(map[string]any); ok && data != nil {
		if tid := v05Str(data, "trace_id"); tid != "" {
			return tid
		}
	}
	return ""
}

func (d *Desktop) handleV05WindowRoofPad(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !d.requireLocalDeployer(w, r) {
			return
		}
		v05PadStateMu.Lock()
		st := loadWindowPadStateZeroWrite()
		v05PadStateMu.Unlock()
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"zero_write": true,
			"llm_calls":  0,
			"pad":        st,
		})
		return

	case http.MethodPost:
		if !d.checkRoofCSRF(w, r) {
			return
		}
		if !d.requireLocalDeployer(w, r) {
			return
		}
		var rawReq map[string]any
		if !decodeStrictJSONObject(w, r, v05WindowRoofMaxBodyBytes, &rawReq) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "BAD_JSON",
				"reason": "BAD_JSON",
			})
			return
		}
		act, typeOK := v02ExtractAction(rawReq)
		if !typeOK || act == "" {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "MISSING_ACTION",
				"reason": "MISSING_ACTION",
			})
			return
		}

		nowISO := time.Now().Format(time.RFC3339)

		switch act {
		case "save_outer_draft":
			rawText, hasText := rawReq["text"].(string)
			if !hasText {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "缺少字符串字段 text",
				})
				return
			}
			cleanText := strings.ReplaceAll(rawText, "\r\n", "\n")
			cleanText = strings.ReplaceAll(cleanText, "\r", "\n")
			if utf8.RuneCountInString(cleanText) > v05WindowPadMaxOuterRunes {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":          false,
					"error":       "PAD_DRAFT_TOO_LONG",
					"reason_code": "PAD_DRAFT_TOO_LONG",
					"reason":      "窗沿草稿最多保留 600 字",
				})
				return
			}
			if containsDisallowedEmojiOrControl(cleanText, true) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "窗沿便签仅支持纯文本内容",
				})
				return
			}
			// 朝外平铺草稿绝不触发任何上游网络请求，仅存本机 window_pad.json (0600)
			v05PadStateMu.Lock()
			st := loadWindowPadStateZeroWrite()
			st.OuterText = cleanText
			st.UpdatedAt = nowISO
			err := saveWindowPadStateAtomic(st)
			v05PadStateMu.Unlock()
			if err != nil {
				writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{
					"ok":     false,
					"error":  "PERSIST_FAILED",
					"reason": err.Error(),
				})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"zero_write": false,
				"llm_calls":  0,
				"pad":        st,
			})
			return

		case "fold_into_room":
			v05PadStateMu.Lock()
			curPad := loadWindowPadStateZeroWrite()
			v05PadStateMu.Unlock()

			rawText := curPad.OuterText
			if provided, hasText := rawReq["text"]; hasText && provided != nil {
				s, okS := provided.(string)
				if !okS {
					writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
						"ok":     false,
						"error":  "INVALID_FIELDS",
						"reason": "text 必须为字符串",
					})
					return
				}
				rawText = s
			}
			cleanText := strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(rawText))
			rc := utf8.RuneCountInString(cleanText)
			if rc == 0 {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "请先写一句简短留话，再折角压进书桌镇纸下",
				})
				return
			}
			if rc > v05WindowPadMaxFoldRunes {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":          false,
					"error":       "PAD_NOTE_TOO_LONG_FOR_PAPERWEIGHT",
					"reason_code": "PAD_NOTE_TOO_LONG_FOR_PAPERWEIGHT",
					"reason":      "折进镇纸下的留话请精简在 80 字以内；长草稿可继续朝外平铺保存在本机",
				})
				return
			}
			if containsDisallowedEmojiOrControl(cleanText, false) {
				writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "留话内容不支持表情符号或控制字符",
				})
				return
			}
			if d == nil || !portOpen(d.cfg.DayPort) {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"available":   false,
					"status":      "unavailable",
					"reason_code": "UPSTREAM_UNAVAILABLE",
					"reason":      "本地生活后台暂未连接，便签暂保留在本机窗沿",
					"llm_calls":   0,
					"pad":         curPad,
				})
				return
			}

			targetObjID := d.resolveWindowPadTraceObjectID()
			upPayload := map[string]any{
				"action":           "leave_partner_trace",
				"object_id":        targetObjID,
				"gesture_cn":       "把窗沿便签折角压进书桌镇纸底下",
				"state_sticker_cn": cleanText,
				"fade_mode":        "until_touched",
				"operation_key":    fmt.Sprintf("op_v05pad_fold_%d", time.Now().UnixNano()),
			}
			upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v08/living-traces", upPayload, 5*time.Second)
			if upErr != nil || upDoc == nil {
				writePartnerV07JSON(w, http.StatusOK, map[string]any{
					"ok":          false,
					"available":   false,
					"status":      "unavailable",
					"reason_code": "UPSTREAM_UNAVAILABLE",
					"reason":      "生活后台响应超时，便签暂保留在本机窗沿",
					"llm_calls":   0,
					"pad":         curPad,
				})
				return
			}
			if upCode != http.StatusOK || upDoc["ok"] != true {
				rcCode := v05Str(upDoc, "reason_code", "error_code", "reason")
				if rcCode == "" {
					rcCode = "UPSTREAM_REJECTED"
				}
				writePartnerV07JSON(w, upCode, map[string]any{
					"ok":          false,
					"error":       rcCode,
					"reason_code": rcCode,
					"reason":      v05Str(upDoc, "detail", "reason", "reason_code"),
					"llm_calls":   0,
					"pad":         curPad,
				})
				return
			}

			traceID := extractLivingTraceID(upDoc)
			v05PadStateMu.Lock()
			st := loadWindowPadStateZeroWrite()
			st.OuterText = cleanText
			st.FoldedIn = true
			st.FoldedTraceID = traceID
			st.FoldedObjectID = targetObjID
			st.FoldedAt = nowISO
			st.UpdatedAt = nowISO
			err := saveWindowPadStateAtomic(st)
			v05PadStateMu.Unlock()
			if err != nil {
				writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{
					"ok":     false,
					"error":  "PERSIST_FAILED",
					"reason": err.Error(),
				})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"zero_write": false,
				"llm_calls":  0,
				"trace_id":   traceID,
				"object_id":  targetObjID,
				"pad":        st,
			})
			return

		case "retract_from_room":
			v05PadStateMu.Lock()
			curPad := loadWindowPadStateZeroWrite()
			traceID := strings.TrimSpace(curPad.FoldedTraceID)
			v05PadStateMu.Unlock()

			upstreamCleared := false
			if traceID != "" && d != nil && portOpen(d.cfg.DayPort) {
				clearPayload := map[string]any{
					"action":        "clear_partner_trace",
					"trace_id":      traceID,
					"operation_key": fmt.Sprintf("op_v05pad_retract_%d", time.Now().UnixNano()),
				}
				if upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v08/living-traces", clearPayload, 5*time.Second); upErr == nil && upCode == http.StatusOK && upDoc != nil && upDoc["ok"] == true {
					upstreamCleared = true
				}
			}

			v05PadStateMu.Lock()
			st := loadWindowPadStateZeroWrite()
			// 原样抽回：保留 OuterText 一字不丢
			st.FoldedIn = false
			st.FoldedTraceID = ""
			st.FoldedObjectID = ""
			st.FoldedAt = ""
			st.UpdatedAt = nowISO
			err := saveWindowPadStateAtomic(st)
			v05PadStateMu.Unlock()
			if err != nil {
				writePartnerV07JSON(w, http.StatusInternalServerError, map[string]any{
					"ok":     false,
					"error":  "PERSIST_FAILED",
					"reason": err.Error(),
				})
				return
			}
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":               true,
				"zero_write":       false,
				"llm_calls":        0,
				"upstream_cleared": upstreamCleared,
				"pad":              st,
			})
			return

		default:
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "UNSUPPORTED_ACTION",
				"reason": "不支持的窗沿便签动作",
			})
			return
		}

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"error":  "METHOD_NOT_ALLOWED",
			"reason": "METHOD_NOT_ALLOWED",
		})
	}
}
