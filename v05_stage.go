package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"
)

//go:embed web/styles web/js
var v05StageAssets embed.FS

func (d *Desktop) registerV05StageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/styles/", func(w http.ResponseWriter, r *http.Request) {
		serveV05StageAsset(w, r, "/styles/", "web/styles", ".css", "text/css; charset=utf-8")
	})
	mux.HandleFunc("/js/", func(w http.ResponseWriter, r *http.Request) {
		serveV05StageAsset(w, r, "/js/", "web/js", ".js", "application/javascript; charset=utf-8")
	})
	mux.HandleFunc("/api/v05-stage/snapshot", d.handleV05StageSnapshot)
	mux.HandleFunc("/api/v05-stage/workbench-mode", d.handleV05StageWorkbenchMode)
	mux.HandleFunc("/api/v05-stage/hatch-world", d.handleV05StageHatchWorld)
	mux.HandleFunc("/api/v05-stage/co-reading", d.handleV05StageCoReading)
	mux.HandleFunc("/api/v05-stage/mini-companion", d.handleV05StageMiniCompanion)
	mux.HandleFunc("/api/v05-stage/twists", d.handleV05StageTwists)
}

func serveV05StageAsset(w http.ResponseWriter, r *http.Request, prefix, embedDir, requiredExt, contentType string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, prefix)
	if rel == "" || strings.Contains(rel, "..") || strings.Contains(rel, "\\") || strings.Contains(rel, "/") {
		http.NotFound(w, r)
		return
	}
	cleanName := path.Base(rel)
	if cleanName == "." || cleanName == "/" || !strings.HasSuffix(strings.ToLower(cleanName), requiredExt) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(v05StageAssets, embedDir+"/"+cleanName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (d *Desktop) handleV05StageSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"reason": "METHOD_NOT_ALLOWED",
		})
		return
	}

	online := portOpenTimeout(d.cfg.DayPort, 180*time.Millisecond)
	if !online {
		resp := map[string]any{
			"ok":          true,
			"online":      false,
			"reason_code": "DAY_PORT_OFFLINE",
			"elapsed_ms":  0,
			"stage":       buildV05StagePayload(false, nil, nil, nil, nil, nil, nil, nil),
		}
		writePartnerV07JSON(w, http.StatusOK, scrubStageExtraPrivacy(resp))
		return
	}

	started := time.Now()
	const callTimeout = 2500 * time.Millisecond

	var (
		livingDoc       map[string]any
		livingTracesDoc map[string]any
		microzonesDoc   map[string]any
		deskDoc         map[string]any
		neighborhoodDoc map[string]any
		ecologyDoc      map[string]any
		windowDoc       map[string]any
	)

	var wg sync.WaitGroup
	wg.Add(7)
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/living", callTimeout); err == nil && code == http.StatusOK {
			livingDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/v08/living-traces", callTimeout); err == nil && code == http.StatusOK {
			livingTracesDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/v08/microzones", callTimeout); err == nil && code == http.StatusOK {
			microzonesDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/desk/presence", callTimeout); err == nil && code == http.StatusOK {
			deskDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/v04/neighborhood", callTimeout); err == nil && code == http.StatusOK {
			neighborhoodDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/v03/ecology", callTimeout); err == nil && code == http.StatusOK {
			ecologyDoc = doc
		}
	}()
	go func() {
		defer wg.Done()
		if doc, code, err := d.phoneGetJSON("/api/phone/home/window", callTimeout); err == nil && code == http.StatusOK {
			windowDoc = doc
		}
	}()
	wg.Wait()

	livingData := extractStageDataMap(livingDoc)
	if livingData != nil {
		livingData, _ = scrubPartnerSubjectPrivacyDeep(livingData).(map[string]any)
		livingData, _ = scrubStageExtraPrivacy(livingData).(map[string]any)
	}

	livingTracesRaw := extractStageDataMap(livingTracesDoc)
	var livingTracesData map[string]any
	if livingTracesRaw != nil {
		livingTracesData = scrubPartnerV08LivingTraces(livingTracesRaw)
		livingTracesData, _ = scrubStageExtraPrivacy(livingTracesData).(map[string]any)
	}

	microzonesRaw := extractStageDataMap(microzonesDoc)
	if microzonesRaw == nil && livingTracesRaw != nil {
		if mz, ok := livingTracesRaw["microzone_ecology"].(map[string]any); ok {
			microzonesRaw = mz
		}
	}
	var microzonesData map[string]any
	if microzonesRaw != nil {
		microzonesData = scrubV08MicrozoneEcology(microzonesRaw)
		if microzonesData == nil {
			// Also check nested microzone_ecology key if upstream wrapped it inside data
			if innerMZ, ok := microzonesRaw["microzone_ecology"].(map[string]any); ok {
				microzonesData = scrubV08MicrozoneEcology(innerMZ)
			}
		}
		if microzonesData != nil {
			microzonesData, _ = scrubPartnerSubjectPrivacyDeep(microzonesData).(map[string]any)
			microzonesData, _ = scrubStageExtraPrivacy(microzonesData).(map[string]any)
		}
	}
	if microzonesData == nil && livingTracesData != nil {
		if mz, ok := livingTracesData["microzone_ecology"].(map[string]any); ok {
			microzonesData = mz
		}
	}

	deskRaw := extractStageDataMap(deskDoc)
	var deskData map[string]any
	if deskRaw != nil {
		deskData = scrubPartnerDeskNotes(deskRaw)
		if subNotes, ok := deskData["notes"].(map[string]any); ok {
			deskData["notes"] = scrubPartnerDeskNotes(subNotes)
		}
		deskData, _ = scrubPartnerSubjectPrivacyDeep(deskData).(map[string]any)
		deskData, _ = scrubStageExtraPrivacy(deskData).(map[string]any)
	}

	neighborhoodRaw := extractStageDataMap(neighborhoodDoc)
	var neighborhoodData map[string]any
	if neighborhoodRaw != nil {
		neighborhoodData = scrubPartnerV04Neighborhood(neighborhoodRaw)
		neighborhoodData, _ = scrubPartnerSubjectPrivacyDeep(neighborhoodData).(map[string]any)
		neighborhoodData, _ = scrubStageExtraPrivacy(neighborhoodData).(map[string]any)
	}

	ecologyRaw := extractStageDataMap(ecologyDoc)
	var ecologyData map[string]any
	if ecologyRaw != nil {
		ecologyData = scrubPartnerV03Ecology(ecologyRaw)
		ecologyData, _ = scrubPartnerSubjectPrivacyDeep(ecologyData).(map[string]any)
		ecologyData, _ = scrubStageExtraPrivacy(ecologyData).(map[string]any)
	}

	windowRaw := extractStageDataMap(windowDoc)
	var windowData map[string]any
	if windowRaw != nil {
		windowData, _ = scrubPartnerSubjectPrivacyDeep(windowRaw).(map[string]any)
		windowData, _ = scrubStageExtraPrivacy(windowData).(map[string]any)
	}

	stage := buildV05StagePayload(
		true,
		livingData,
		livingTracesData,
		microzonesData,
		deskData,
		neighborhoodData,
		ecologyData,
		windowData,
	)

	resp := map[string]any{
		"ok":          true,
		"online":      true,
		"reason_code": nil,
		"elapsed_ms":  time.Since(started).Milliseconds(),
		"stage":       stage,
	}
	clean := scrubStageExtraPrivacy(scrubPartnerSubjectPrivacyDeep(resp))
	writeJSON(w, http.StatusOK, clean)
}

func extractStageDataMap(doc map[string]any) map[string]any {
	if doc == nil {
		return nil
	}
	if okFlag, hasOK := doc["ok"].(bool); hasOK && !okFlag {
		return nil
	}
	if d, ok := doc["data"].(map[string]any); ok && d != nil {
		return d
	}
	return doc
}

// scrubStageExtraPrivacy 在现有 5 组脱敏器之外做纵深兜底：
//   - 剔除精确键名 "solo" 以及任何 residual private_* / diary_ref / secret_*；
//   - 保证任何名为 subject_private_drawer 的对象或边界条目绝不透传 item_count 或内容。
func scrubStageExtraPrivacy(v any) any {
	return scrubStageExtraPrivacyDepth(v, 0)
}

func scrubStageExtraPrivacyDepth(v any, depth int) any {
	if v == nil || depth > 64 {
		return v
	}
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		isPrivateDrawer := false
		if zid, _ := val["zone_id"].(string); strings.EqualFold(strings.TrimSpace(zid), "subject_private_drawer") {
			isPrivateDrawer = true
		}
		if st, _ := val["storage_status"].(string); strings.EqualFold(strings.TrimSpace(st), "PRIVATE") {
			isPrivateDrawer = true
		}
		for k, item := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "solo" || isSubjectPrivateKeyForPartner(lk) ||
				strings.HasPrefix(lk, "private_") ||
				strings.HasPrefix(lk, "secret_") ||
				strings.HasPrefix(lk, "diary_ref") ||
				lk == "unshared_count" || lk == "hidden_count" {
				continue
			}
			if lk == "subject_private_drawer" {
				if subMap, ok := item.(map[string]any); ok && subMap != nil {
					out[k] = map[string]any{
						"zone_id":        "subject_private_drawer",
						"storage_status": "PRIVATE",
						"item_count":     nil,
						"label_cn":       "私人空间 · 不对外展开",
					}
				}
				continue
			}
			if isPrivateDrawer && (lk == "item_count" || lk == "items" || lk == "objects" || lk == "entries" || lk == "contents") {
				if lk == "item_count" {
					out[k] = nil
				}
				continue
			}
			out[k] = scrubStageExtraPrivacyDepth(item, depth+1)
		}
		if isPrivateDrawer {
			out["item_count"] = nil
		}
		return out
	case []any:
		out := make([]any, 0, len(val))
		for _, elem := range val {
			out = append(out, scrubStageExtraPrivacyDepth(elem, depth+1))
		}
		return out
	default:
		return v
	}
}

func stageStr(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if s, ok := m[k].(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func stageMap(m map[string]any, keys ...string) map[string]any {
	if m == nil {
		return nil
	}
	for _, k := range keys {
		if sub, ok := m[k].(map[string]any); ok && sub != nil {
			return sub
		}
	}
	return nil
}

func stageSlice(m map[string]any, keys ...string) []any {
	if m == nil {
		return nil
	}
	for _, k := range keys {
		if sl, ok := m[k].([]any); ok {
			return sl
		}
	}
	return nil
}

func stageBool(m map[string]any, keys ...string) (bool, bool) {
	if m == nil {
		return false, false
	}
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b, true
		}
	}
	return false, false
}

func stageInt(m map[string]any, keys ...string) (int, bool) {
	if m == nil {
		return 0, false
	}
	for _, k := range keys {
		switch v := m[k].(type) {
		case int:
			return v, true
		case int64:
			return int(v), true
		case float64:
			return int(v), true
		}
	}
	return 0, false
}

func normalizeStageWindowState(raw string) (norm string, rawNorm string, label string) {
	w := strings.ToLower(strings.TrimSpace(raw))
	switch w {
	case "closed", "close", "shut":
		return "closed", "closed", "紧闭"
	case "ajar", "cracked", "crack", "slit":
		return "cracked", "ajar", "留条小缝"
	case "half", "half_open", "half-open":
		return "half", "ajar", "半开通风"
	case "open", "wide", "full":
		return "wide", "open", "敞开"
	default:
		return "closed", "", "未同步"
	}
}

func poseDisplayCN(pose string) string {
	switch strings.ToLower(strings.TrimSpace(pose)) {
	case "standing":
		return "站立"
	case "seated", "sitting":
		return "坐下"
	case "lying":
		return "躺下"
	case "transitioning", "walking":
		return "走动中"
	default:
		return "在场"
	}
}

func doorSignDisplayCN(sign, status string) string {
	switch strings.ToUpper(strings.TrimSpace(sign)) {
	case "AT_HOME_OPEN":
		return "在家 · 门虚掩着"
	case "FOCUSED_WORK":
		return "在家 · 专注手头事"
	case "RESTING":
		return "在家 · 安静歇息"
	case "OUT_IN_TOWN":
		return "外出散步中"
	}
	if strings.EqualFold(status, "ok") {
		return "在家"
	}
	return "门牌暂未挂出"
}

// ---------------------------------------------------------------------------
// v0.5 True Four-Season & 24 Solar Terms Deterministic Pulse (Zero-Write)
// Mirrors components/world/scripts/v05_season_solar_pulse.py 1:1.
// ---------------------------------------------------------------------------

const v05SeasonPulseSchema = "world.v05.season_solar_pulse.v1"

var v05SeasonTZ = time.FixedZone("CST", 8*3600)

type v05SolarTermDef struct {
	Idx             int
	TermID          string
	TermNameCN      string
	Month           int
	C21             float64
	C20             float64
	SolarSeason     string
	PhenologyNoteCN string
}

var v05SolarTerms24 = [24]v05SolarTermDef{
	{0, "xiaohan", "小寒", 1, 5.4055, 6.11, "winter", "寒气渐深，窗边泡热茶时白汽格外明显"},
	{1, "dahan", "大寒", 1, 20.12, 20.84, "winter", "岁末风紧，傍晚适合早点拧亮书桌暖灯"},
	{2, "lichun", "立春", 2, 3.87, 4.6295, "spring", "寒意初松，向阳坡角的风软了一分"},
	{3, "yushui", "雨水", 2, 18.73, 19.4599, "spring", "檐角微润，石阶缝里的青苔慢慢返青"},
	{4, "jingzhe", "惊蛰", 3, 5.63, 6.3826, "spring", "春气微动，巷口老树枝头鼓起浅绿新芽"},
	{5, "chunfen", "春分", 3, 20.646, 21.4155, "spring", "昼夜平分，午后东窗照进来的光最匀净"},
	{6, "qingming", "清明", 4, 4.81, 5.59, "spring", "风清景明，微雨刚停时坡道空气格外清爽"},
	{7, "guyu", "谷雨", 4, 20.1, 20.888, "spring", "春雨温润，窗台绿植抽新叶正快"},
	{8, "lixia", "立夏", 5, 5.52, 6.318, "summer", "树冠渐密，午后穿堂风里带了点暖意"},
	{9, "xiaoman", "小满", 5, 21.04, 21.86, "summer", "初夏风爽，小院晾晒的衣物干得利落"},
	{10, "mangzhong", "芒种", 6, 5.678, 6.5, "summer", "空气微润，出门散步自然往傍晚挪了挪"},
	{11, "xiazhi", "夏至", 6, 21.37, 22.2, "summer", "白昼最长，晚上七点半天边还留着暮光"},
	{12, "xiaoshu", "小暑", 7, 7.108, 7.928, "summer", "暑气渐盛，树荫石阶与穿堂风最解热"},
	{13, "dashu", "大暑", 7, 22.83, 23.65, "summer", "盛夏蝉声细密，冰箱里的冷麦茶最抢手"},
	{14, "liqiu", "立秋", 8, 7.5, 8.35, "autumn", "晚风初爽，傍晚路面的热气散得早了些"},
	{15, "chushu", "处暑", 8, 23.13, 23.95, "autumn", "暑意渐收，天高云淡适合顺坡走远路"},
	{16, "bailu", "白露", 9, 7.646, 8.44, "autumn", "清晨石栏微凉，夜里开窗适合只留小缝"},
	{17, "qiufen", "秋分", 9, 23.042, 23.822, "autumn", "秋光清透，书桌前最耐安安静静久坐"},
	{18, "hanlu", "寒露", 10, 8.318, 9.098, "autumn", "露水偏凉，坡道长椅边开始攒起干爽落叶"},
	{19, "shuangjiang", "霜降", 10, 23.438, 24.218, "autumn", "深秋风脆，巷口傍晚常飘来烤红薯甜香"},
	{20, "lidong", "立冬", 11, 7.438, 8.218, "winter", "初冬收风，端上桌的热茶比夏天凉得快些"},
	{21, "xiaoxue", "小雪", 11, 22.36, 23.08, "winter", "天黑明显变早，玻璃内侧容易结一层薄雾"},
	{22, "daxue", "大雪", 12, 7.18, 7.9, "winter", "寒气沉实，渡口与面包铺都温着驱寒热饮"},
	{23, "dongzhi", "冬至", 12, 21.94, 22.6, "winter", "白昼最短，屋里暖灯与一碗热汤圆最熨帖"},
}

type v05YearTermKey struct {
	Year    int
	TermIdx int
}

var v05SolarTermDayDeltas = map[v05YearTermKey]int{
	{2019, 0}: -1, {1982, 0}: 1,
	{2082, 1}:  1,
	{2026, 3}:  -1,
	{2084, 5}:  1,
	{2008, 9}:  1,
	{2016, 12}: 1,
	{2002, 14}: 1,
	{2089, 19}: 1,
	{2089, 20}: 1,
	{1978, 21}: 1,
	{1954, 22}: 1,
	{2021, 23}: -1,
}

type v05SeasonMicroclimateDef struct {
	LabelCN                string
	SunlightWindow         string
	SunriseMin             int
	SunsetMin              int
	SunArc                 string
	AmbientTempBaseC       float64
	IndoorWindowTempShiftC float64
	TeaCoolingMultiplier   float64
	FrostEase              string
	FrostTempThresholdC    float64
	FrostMeltMultiplier    float64
	SoundscapePalette      string
	SoundHintCN            string
	WindowMotif            string
	BlankGroveToneCN       string
	DinerSeasonalSpecialCN string
}

var v05SeasonMicroclimateProfiles = map[string]v05SeasonMicroclimateDef{
	"spring": {
		LabelCN:                "春日",
		SunlightWindow:         "06:30-18:00",
		SunriseMin:             390,
		SunsetMin:              1080,
		SunArc:                 "gentle_mid",
		AmbientTempBaseC:       16.5,
		IndoorWindowTempShiftC: -1.5,
		TeaCoolingMultiplier:   1.00,
		FrostEase:              "morning_cool_only",
		FrostTempThresholdC:    13.0,
		FrostMeltMultiplier:    1.15,
		SoundscapePalette:      "spring_breeze_shimmer",
		SoundHintCN:            "春风轻拂与远林清浅泛音",
		WindowMotif:            "floating_petals_pale_green_beam",
		BlankGroveToneCN:       "新抽浅绿草芽与零星落瓣",
		DinerSeasonalSpecialCN: "春笋若竹汤",
	},
	"summer": {
		LabelCN:                "夏时",
		SunlightWindow:         "05:30-19:30",
		SunriseMin:             330,
		SunsetMin:              1170,
		SunArc:                 "high_bright",
		AmbientTempBaseC:       27.5,
		IndoorWindowTempShiftC: 1.5,
		TeaCoolingMultiplier:   0.78,
		FrostEase:              "rain_mist_only",
		FrostTempThresholdC:    11.0,
		FrostMeltMultiplier:    1.65,
		SoundscapePalette:      "summer_cicada_evening_pulse",
		SoundHintCN:            "树荫穿堂风与傍晚细密虫声",
		WindowMotif:            "high_sun_swaying_leaf_shadow",
		BlankGroveToneCN:       "浓密绿荫与晚风凉石阶",
		DinerSeasonalSpecialCN: "冷麦茶配梅子冷面",
	},
	"autumn": {
		LabelCN:                "秋意",
		SunlightWindow:         "06:30-17:30",
		SunriseMin:             390,
		SunsetMin:              1050,
		SunArc:                 "low_golden_slant",
		AmbientTempBaseC:       15.0,
		IndoorWindowTempShiftC: -2.5,
		TeaCoolingMultiplier:   1.28,
		FrostEase:              "crisp_dusk_mist",
		FrostTempThresholdC:    14.5,
		FrostMeltMultiplier:    0.95,
		SoundscapePalette:      "autumn_crisp_leaf_rustle",
		SoundHintCN:            "干爽秋风与院边落叶轻响",
		WindowMotif:            "amber_slant_drifting_ginkgo_maple",
		BlankGroveToneCN:       "金黄银杏与红枫落叶铺在石阶边",
		DinerSeasonalSpecialCN: "秋刀鱼配热味增汤",
	},
	"winter": {
		LabelCN:                "冬景",
		SunlightWindow:         "07:45-16:30",
		SunriseMin:             465,
		SunsetMin:              990,
		SunArc:                 "low_pale_early_dusk",
		AmbientTempBaseC:       5.5,
		IndoorWindowTempShiftC: -4.5,
		TeaCoolingMultiplier:   1.45,
		FrostEase:              "easy_winter_condensation",
		FrostTempThresholdC:    16.5,
		FrostMeltMultiplier:    0.62,
		SoundscapePalette:      "winter_muffled_glass_hum",
		SoundHintCN:            "窗外低沉冷风与室内暖灯微静",
		WindowMotif:            "early_dusk_warm_lamp_frost_rim_snow",
		BlankGroveToneCN:       "清瘦枝影与石阶背阴处薄霜残雪",
		DinerSeasonalSpecialCN: "萝卜牛腩热锅与热玉米浓汤",
	},
}

var v05RegularSeasonalTweaks = map[string]map[string]string{
	"spring": {
		"auntie_lin":   "艾草盐卷与软餐包",
		"uncle_zhou":   "窗边晾晒植物图鉴旧册",
		"student_chen": "帆布包里插着写生铅笔",
		"feeder_su":    "矮墙根冒出新草芽、刚换净猫水碗",
		"keeper_he":    "渡口木亭泡上明前新茶",
	},
	"summer": {
		"auntie_lin":   "冰镇柠檬盐面包",
		"uncle_zhou":   "推开木格窗挂半幅竹帘引风",
		"student_chen": "烘衣房外晚风微热、手边搁着冰汽水",
		"feeder_su":    "把猫碗挪进老树浓荫底下避晒",
		"keeper_he":    "大玻璃壶里镇着解暑凉麦茶",
	},
	"autumn": {
		"auntie_lin":   "烤栗子吐司与肉桂苹果卷",
		"uncle_zhou":   "门口木箱摆出夹银杏叶的秋日诗集",
		"student_chen": "薄外套兜里揣着干爽梧桐叶",
		"feeder_su":    "落叶堆边橘猫正揣爪晒斜阳",
		"keeper_he":    "茶亭小炉换上醇厚焙茶",
	},
	"winter": {
		"auntie_lin":   "热乎红豆奶油包与厚吐司",
		"uncle_zhou":   "挂上厚棉门帘、小暖器旁烘着旧纸香",
		"student_chen": "借着烘衣机暖气烘暖微凉指尖",
		"feeder_su":    "替避风纸箱多垫了一层厚旧毛巾",
		"keeper_he":    "小炉一直温着老姜茶与热玉米浓汤",
	},
}

func floorDiv4Go(n int) int {
	if n >= 0 {
		return n / 4
	}
	return (n - 3) / 4
}

func solarTermDayOfMonthGo(year, termIdx int) int {
	if termIdx < 0 || termIdx >= len(v05SolarTerms24) {
		return 1
	}
	row := v05SolarTerms24[termIdx]
	cVal := row.C21
	if year >= 1900 && year <= 1999 {
		cVal = row.C20
	}
	y := year % 100
	if y < 0 {
		y += 100
	}
	leapAdjust := 0
	if termIdx < 4 {
		leapAdjust = 1
	}
	delta := v05SolarTermDayDeltas[v05YearTermKey{Year: year, TermIdx: termIdx}]
	day := int(float64(y)*0.2422+cVal) - floorDiv4Go(y-leapAdjust) + delta
	if day < 1 {
		return 1
	}
	if day > 28 {
		return 28
	}
	return day
}

func calendarSeasonForMonthGo(month int) string {
	switch month {
	case 3, 4, 5:
		return "spring"
	case 6, 7, 8:
		return "summer"
	case 9, 10, 11:
		return "autumn"
	default:
		return "winter"
	}
}

func normalizeSeasonCodeGo(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "spring":
		return "spring"
	case "summer":
		return "summer"
	case "autumn", "fall":
		return "autumn"
	case "winter":
		return "winter"
	default:
		return ""
	}
}

func resolveSolarTermGo(now time.Time) map[string]any {
	if now.IsZero() {
		now = time.Now()
	}
	now8 := now.In(v05SeasonTZ)
	year := now8.Year()
	month := int(now8.Month())
	day := now8.Day()

	curDate := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	idxA := (month - 1) * 2
	idxB := idxA + 1
	dateA := time.Date(year, time.Month(month), solarTermDayOfMonthGo(year, idxA), 0, 0, 0, 0, time.UTC)
	dateB := time.Date(year, time.Month(month), solarTermDayOfMonthGo(year, idxB), 0, 0, 0, 0, time.UTC)

	var (
		curIdx       int
		curTermDate  time.Time
		nextIdx      int
		nextTermDate time.Time
	)
	if curDate.Before(dateA) {
		curIdx = (idxA - 1 + 24) % 24
		curTermYear := year
		if idxA == 0 {
			curTermYear = year - 1
		}
		curRow := v05SolarTerms24[curIdx]
		curTermDate = time.Date(curTermYear, time.Month(curRow.Month), solarTermDayOfMonthGo(curTermYear, curIdx), 0, 0, 0, 0, time.UTC)
		nextIdx = idxA
		nextTermDate = dateA
	} else if curDate.Before(dateB) {
		curIdx = idxA
		curTermDate = dateA
		nextIdx = idxB
		nextTermDate = dateB
	} else {
		curIdx = idxB
		curTermDate = dateB
		nextIdx = (idxB + 1) % 24
		nextTermYear := year
		if nextIdx == 0 {
			nextTermYear = year + 1
		}
		nextRow := v05SolarTerms24[nextIdx]
		nextTermDate = time.Date(nextTermYear, time.Month(nextRow.Month), solarTermDayOfMonthGo(nextTermYear, nextIdx), 0, 0, 0, 0, time.UTC)
	}

	curRow := v05SolarTerms24[curIdx]
	nextRow := v05SolarTerms24[nextIdx]
	daysSince := int(math.Round(curDate.Sub(curTermDate).Hours() / 24.0))
	daysUntil := int(math.Round(nextTermDate.Sub(curDate).Hours() / 24.0))
	return map[string]any{
		"solar_term_idx":       curRow.Idx,
		"term_id":              curRow.TermID,
		"term_name_cn":         curRow.TermNameCN,
		"solar_season":         curRow.SolarSeason,
		"term_date":            curTermDate.Format("2006-01-02"),
		"is_term_day":          daysSince == 0,
		"days_since_term":      daysSince,
		"next_term_idx":        nextRow.Idx,
		"next_term_id":         nextRow.TermID,
		"next_term_name_cn":    nextRow.TermNameCN,
		"next_term_date":       nextTermDate.Format("2006-01-02"),
		"days_until_next_term": daysUntil,
		"phenology_note_cn":    curRow.PhenologyNoteCN,
	}
}

func computeSeasonSolarPulseGo(now time.Time, explicitSeason, weather string) map[string]any {
	if now.IsZero() {
		now = time.Now()
	}
	now8 := now.In(v05SeasonTZ)
	calSeason := calendarSeasonForMonthGo(int(now8.Month()))
	st := resolveSolarTermGo(now8)
	season := normalizeSeasonCodeGo(explicitSeason)
	seasonSource := "world_state_override"
	if season == "" {
		if solarSeason := normalizeSeasonCodeGo(stageStr(st, "solar_season")); solarSeason != "" {
			season = solarSeason
		} else {
			season = calSeason
		}
		seasonSource = "calendar_live"
	}

	prof := v05SeasonMicroclimateProfiles[season]
	nowMin := now8.Hour()*60 + now8.Minute()
	isDaylightNow := nowMin >= prof.SunriseMin && nowMin < prof.SunsetMin
	isEarlyDuskNow := nowMin >= prof.SunsetMin-60 && nowMin < prof.SunsetMin+45

	wClean := strings.ToLower(strings.TrimSpace(weather))
	if wClean == "" {
		wClean = "clear"
	}

	tweaks := make(map[string]any, 5)
	for k, v := range v05RegularSeasonalTweaks[season] {
		tweaks[k] = v
	}

	termName := stageStr(st, "term_name_cn")
	nextName := stageStr(st, "next_term_name_cn")
	daysUntil, _ := stageInt(st, "days_until_next_term")
	isTermDay, _ := stageBool(st, "is_term_day")
	var compactCue string
	if isTermDay {
		coolHint := "日照平稳"
		if season == "winter" {
			coolHint = "茶凉略快"
		} else if season == "summer" {
			coolHint = "白昼偏长"
		}
		compactCue = fmt.Sprintf("时令:今日%s·%s(%s日照,%s)", termName, prof.LabelCN, prof.SunlightWindow, coolHint)
	} else {
		compactCue = fmt.Sprintf("时令:%s后·%s(%s日照,离%s%d天)", termName, prof.LabelCN, prof.SunlightWindow, nextName, daysUntil)
	}
	compactCue = truncateRunes(compactCue, 56)

	return map[string]any{
		"schema_version":  v05SeasonPulseSchema,
		"season":          season,
		"season_label_cn": prof.LabelCN,
		"season_source":   seasonSource,
		"calendar_season": calSeason,
		"weather":         wClean,
		"solar_term":      st,
		"microclimate": map[string]any{
			"sunlight_window":            prof.SunlightWindow,
			"sunrise_min":                prof.SunriseMin,
			"sunset_min":                 prof.SunsetMin,
			"is_daylight_now":            isDaylightNow,
			"is_early_dusk_now":          isEarlyDuskNow,
			"sun_arc":                    prof.SunArc,
			"ambient_temp_base_c":        prof.AmbientTempBaseC,
			"indoor_window_temp_shift_c": prof.IndoorWindowTempShiftC,
			"tea_cooling_multiplier":     prof.TeaCoolingMultiplier,
			"frost_ease":                 prof.FrostEase,
			"frost_temp_threshold_c":     prof.FrostTempThresholdC,
			"frost_melt_multiplier":      prof.FrostMeltMultiplier,
			"soundscape_palette":         prof.SoundscapePalette,
			"sound_hint_cn":              prof.SoundHintCN,
			"window_motif":               prof.WindowMotif,
			"blank_grove_tone_cn":        prof.BlankGroveToneCN,
			"diner_seasonal_special_cn":  prof.DinerSeasonalSpecialCN,
		},
		"regular_seasonal_tweaks": tweaks,
		"compact_context_cue_cn":  compactCue,
		"anti_chore_contract": map[string]any{
			"check_in_debt":    false,
			"forced_greeting":  false,
			"affection_points": false,
		},
		"llm_calls":  0,
		"zero_write": true,
	}
}

func isNeighborhoodSeasonPersisted(neighborhood map[string]any) bool {
	if neighborhood == nil {
		return false
	}
	envMap := stageMap(neighborhood, "environment")
	// 优先尊重后端显式标记 season_explicit（日常运行与天气推进会增长 revision 并刷新 updated_at，
	// 只要 season_explicit == false 即表示未手动钉死季节，必须跟随实时节气季节）。
	if envMap != nil {
		if explicit, ok := stageBool(envMap, "season_explicit"); ok {
			return explicit
		}
	}
	if explicit, ok := stageBool(neighborhood, "season_explicit"); ok {
		return explicit
	}
	if strings.EqualFold(strings.TrimSpace(stageStr(neighborhood, "season_source")), "calendar_live") {
		return false
	}
	if envMap != nil && strings.EqualFold(strings.TrimSpace(stageStr(envMap, "season_source")), "calendar_live") {
		return false
	}
	// 旧版兼容：未提供 season_explicit 字段时，仅当存在持久化非空季节且 revision > 0 或 updated_at 非空时视为覆盖。
	hasExplicitSeasonVal := normalizeSeasonCodeGo(stageStr(neighborhood, "season")) != "" ||
		(envMap != nil && normalizeSeasonCodeGo(stageStr(envMap, "season")) != "")
	if !hasExplicitSeasonVal {
		return false
	}
	if rev, ok := stageInt(neighborhood, "revision"); ok && rev > 0 {
		return true
	}
	if envMap != nil && stageStr(envMap, "updated_at") != "" {
		return true
	}
	return false
}

func resolveStageSeasonPulse(now time.Time, neighborhood map[string]any, weatherVal string) map[string]any {
	var envMap map[string]any
	var upstreamEco map[string]any
	if neighborhood != nil {
		envMap = stageMap(neighborhood, "environment")
		if envMap != nil {
			upstreamEco = stageMap(envMap, "season_ecology")
		}
		if upstreamEco == nil {
			upstreamEco = stageMap(neighborhood, "season_ecology")
		}
	}

	explicitSeason := ""
	if isNeighborhoodSeasonPersisted(neighborhood) {
		explicitSeason = normalizeSeasonCodeGo(stageStr(neighborhood, "season"))
		if explicitSeason == "" && envMap != nil {
			explicitSeason = normalizeSeasonCodeGo(stageStr(envMap, "season"))
		}
		if explicitSeason == "" && upstreamEco != nil {
			explicitSeason = normalizeSeasonCodeGo(stageStr(upstreamEco, "season"))
		}
	}

	pulse := computeSeasonSolarPulseGo(now, explicitSeason, weatherVal)
	if upstreamEco == nil {
		return pulse
	}
	// Safely overlay clean upstream season_ecology solar_term fields if present.
	if upTerm := stageMap(upstreamEco, "solar_term"); upTerm != nil {
		if curTerm, ok := pulse["solar_term"].(map[string]any); ok {
			if idx, okIdx := stageInt(upTerm, "solar_term_idx"); okIdx && idx >= 0 && idx < 24 {
				curTerm["solar_term_idx"] = idx
			}
			for _, sk := range []string{"term_id", "term_name_cn", "solar_season", "term_date", "next_term_id", "next_term_name_cn", "next_term_date", "phenology_note_cn"} {
				if sv := stageStr(upTerm, sk); sv != "" {
					curTerm[sk] = sv
				}
			}
			if b, okB := stageBool(upTerm, "is_term_day"); okB {
				curTerm["is_term_day"] = b
			}
			if du, okU := stageInt(upTerm, "days_until_next_term"); okU && du >= 0 {
				curTerm["days_until_next_term"] = du
			}
			if ds, okS := stageInt(upTerm, "days_since_term"); okS && ds >= 0 {
				curTerm["days_since_term"] = ds
			}
		}
	}
	// Keep pulse.microclimate.sunlight_window authoritative from v05SeasonMicroclimateProfiles
	// so it never contradicts sunrise_min/sunset_min/compact_context_cue_cn.
	// Only overlay matching-season palette/motif/tea_cooling_multiplier from upstream.
	pulseSeason := stageStr(pulse, "season")
	ecoSeason := normalizeSeasonCodeGo(stageStr(upstreamEco, "season"))
	if ecoSeason == "" || ecoSeason == pulseSeason {
		if mc, ok := pulse["microclimate"].(map[string]any); ok {
			for _, mk := range []string{"soundscape_palette", "window_motif"} {
				if mv := stageStr(upstreamEco, mk); mv != "" {
					mc[mk] = mv
				}
			}
			if f, okF := upstreamEco["tea_cooling_multiplier"].(float64); okF && f > 0.1 && f < 5.0 {
				mc["tea_cooling_multiplier"] = f
			}
		}
	}
	return pulse
}

func stageFloat(m map[string]any, keys ...string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v, true
		case float32:
			return float64(v), true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		}
	}
	return 0, false
}

func enrichWeatherWithSeasonPulse(weatherMap, pulse map[string]any) {
	if weatherMap == nil || pulse == nil {
		return
	}
	if s := stageStr(pulse, "season"); s != "" {
		weatherMap["season"] = s
	}
	st := stageMap(pulse, "solar_term")
	mc := stageMap(pulse, "microclimate")
	if st != nil {
		if idx, ok := stageInt(st, "solar_term_idx"); ok {
			weatherMap["solar_term_idx"] = idx
		}
		if name := stageStr(st, "term_name_cn"); name != "" {
			weatherMap["solar_term_name_cn"] = name
		}
		if note := stageStr(st, "phenology_note_cn"); note != "" {
			weatherMap["solar_term_phenology_cn"] = note
		}
	}
	if mc != nil {
		if sw := stageStr(mc, "sunlight_window"); sw != "" {
			weatherMap["sunlight_window"] = sw
		}
		if sp := stageStr(mc, "soundscape_palette"); sp != "" {
			weatherMap["soundscape_palette"] = sp
		}
		if wm := stageStr(mc, "window_motif"); wm != "" {
			weatherMap["window_motif"] = wm
		}
		if tm, ok := stageFloat(mc, "tea_cooling_multiplier"); ok {
			weatherMap["tea_cooling_multiplier"] = tm
		}
	}
}

func shortwaveWeatherIdxGo(weatherRaw string, fallbackDay int) int {
	w := strings.ToLower(strings.TrimSpace(weatherRaw))
	switch {
	case w == "clear" || w == "sunny":
		return 0
	case strings.Contains(w, "cloud") || w == "overcast":
		return 1
	case strings.Contains(w, "rain") || strings.Contains(w, "drizzle") || strings.Contains(w, "shower"):
		return 2
	case strings.Contains(w, "snow") || strings.Contains(w, "fog") || strings.Contains(w, "mist"):
		return 3
	default:
		return fallbackDay % 4
	}
}

func buildV05StagePayload(
	online bool,
	living map[string]any,
	livingTraces map[string]any,
	microzones map[string]any,
	desk map[string]any,
	neighborhood map[string]any,
	ecology map[string]any,
	homeWindow map[string]any,
) map[string]any {
	now := time.Now()
	if !online {
		offPulse := computeSeasonSolarPulseGo(now, "", "")
		offWeather := map[string]any{
			"weather":      "",
			"season":       stageStr(offPulse, "season"),
			"window_state": "closed",
			"window_raw":   "",
			"window_label": "未同步",
			"sound_cue":    "",
			"aroma_cue":    "",
			"orientation":  "",
			"window_view":  "",
		}
		enrichWeatherWithSeasonPulse(offWeather, offPulse)
		return map[string]any{
			"location": map[string]any{
				"at_home":      false,
				"place_id":     "",
				"place_label":  "日常服务尚未就绪",
				"pose":         "",
				"pose_cn":      "待连接",
				"outdoor_walk": nil,
			},
			"lighting": map[string]any{
				"mode":       "daylight",
				"lamp_on":    false,
				"lamp_angle": "",
				"clock_hhmm": "",
			},
			"weather":      offWeather,
			"season_solar": offPulse,
			"hotspots": map[string]any{
				"desk":     map[string]any{"id": "desk", "label": "双人书桌与手稿", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeStanceDeskDrawer"},
				"bed":      map[string]any{"id": "bed", "label": "卧榻与东窗床头", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeKeepsakeDrawer"},
				"kitchen":  map[string]any{"id": "kitchen", "label": "小餐厨与冷藏格", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeV03EmbodiedDrawer"},
				"entrance": map[string]any{"id": "entrance", "label": "玄关门牌与包裹角", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeKeepsakeDrawer"},
				"wardrobe": map[string]any{"id": "wardrobe", "label": "衣柜、置物架与边界", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeWardrobePocketDrawer"},
				"cushion":  map[string]any{"id": "cushion", "label": "座垫与在场状态", "status": "离线", "detail": "日常服务尚未就绪", "drawer_id": "homeSomaticDrawer"},
			},
			"pocket_phone": map[string]any{
				"mailbox_rhythm":    map[string]any{"id": "mailbox", "label": "信箱节律", "badge": "离线", "summary": "连接后同步"},
				"notes_concerns":    map[string]any{"id": "memo", "label": "备忘心事", "badge": "离线", "summary": "连接后同步"},
				"sketch_swatches":   map[string]any{"id": "sketch", "label": "速写色板", "badge": "离线", "summary": "连接后同步"},
				"memories_suitcase": map[string]any{"id": "memories", "label": "时光回忆", "badge": "离线", "summary": "连接后同步"},
			},
			"surfaces": map[string]any{},
		}
	}

	// 1. Location & Pose & Outdoor Walk
	worldMap := stageMap(living, "world")
	if worldMap == nil {
		worldMap = living
	}
	locMap := stageMap(worldMap, "location")
	bodyMap := stageMap(worldMap, "body")
	deskEv := stageMap(desk, "evidence")
	deskLoc := stageMap(deskEv, "location")

	placeID := stageStr(locMap, "place_id", "node")
	if placeID == "" {
		placeID = stageStr(deskLoc, "place_id")
	}
	placeLabel := stageStr(locMap, "name", "place_name", "label_cn")
	if placeLabel == "" {
		placeLabel = stageStr(deskLoc, "name")
	}
	if placeLabel == "" {
		if placeID == "home" {
			placeLabel = "家里"
		} else if placeID != "" {
			placeLabel = placeID
		} else {
			placeLabel = "屋里"
		}
	}

	doorSign := stageStr(desk, "door_sign")
	doorStatus := stageStr(desk, "door_status")
	atHome := placeID == "home" || placeID == ""
	if ah, ok := stageBool(homeWindow, "at_home"); ok {
		atHome = ah
	}
	if strings.EqualFold(doorSign, "OUT_IN_TOWN") {
		atHome = false
	}

	pose := stageStr(bodyMap, "pose")
	poseCN := poseDisplayCN(pose)

	msMap := stageMap(livingTraces, "matter_space")
	transitMap := stageMap(livingTraces, "transit")
	if transitMap == nil && msMap != nil {
		transitMap = stageMap(msMap, "transit")
	}
	if transitMap == nil {
		transitMap = stageMap(neighborhood, "journey", "outdoor_transit", "transit")
	}

	walkActive := false
	if transitMap != nil {
		if act, ok := stageBool(transitMap, "active", "in_transit", "walking"); ok {
			walkActive = act
		} else if stageStr(transitMap, "target_label", "target_place_id", "status") != "" {
			walkActive = true
		}
	}
	if !atHome && strings.EqualFold(doorSign, "OUT_IN_TOWN") {
		walkActive = true
	}
	progressPct := 0
	if p, ok := stageInt(transitMap, "progress_pct", "progress"); ok {
		if p < 0 {
			p = 0
		} else if p > 100 {
			p = 100
		}
		progressPct = p
	} else if walkActive {
		progressPct = 50
	}
	sheltered, _ := stageBool(transitMap, "sheltered", "under_eaves")
	originLabel := stageStr(transitMap, "origin_label", "from_label")
	targetLabel := stageStr(transitMap, "target_label", "to_label")
	if targetLabel == "" && !atHome {
		targetLabel = placeLabel
	}
	transitSummary := stageStr(transitMap, "summary_cn", "transit_summary")
	if transitSummary == "" && walkActive {
		if targetLabel != "" {
			transitSummary = "正在前往「" + targetLabel + "」途中"
		} else {
			transitSummary = "正在门外街巷散步途中"
		}
	}

	outdoorWalk := map[string]any{
		"active":          walkActive,
		"progress_pct":    progressPct,
		"current_stop":    placeID,
		"origin_label":    originLabel,
		"target_label":    targetLabel,
		"sheltered":       sheltered,
		"transit_summary": transitSummary,
	}

	// 2. Clock & Lighting & Weather / Window
	clockMap := stageMap(living, "clock")
	clockHHMM := stageStr(clockMap, "hhmm", "time_hhmm")
	if clockHHMM == "" {
		clockHHMM = stageStr(living, "clock_hhmm", "local_time")
	}
	clockHour := -1
	if len(clockHHMM) >= 2 {
		if h, err := strconv.Atoi(clockHHMM[:2]); err == nil {
			clockHour = h
		}
	}

	weatherVal := stageStr(microzones, "weather")
	if weatherVal == "" {
		weatherVal = stageStr(neighborhood, "weather")
	}
	seasonPulse := resolveStageSeasonPulse(now, neighborhood, weatherVal)
	seasonVal := stageStr(seasonPulse, "season")

	winRawIn := stageStr(microzones, "window_state")
	winNorm, winRaw, winLabel := normalizeStageWindowState(winRawIn)

	lampOn, hasLampOn := stageBool(microzones, "lamp_on")
	lampAngle := stageStr(microzones, "lamp_angle")
	if !hasLampOn {
		// Check living fixtures if microzones omitted lamp_on
		if envMap := stageMap(worldMap, "local_environment"); envMap != nil {
			lQual := strings.ToLower(stageStr(envMap, "lighting", "light_level"))
			if lQual == "dim" || lQual == "dark" {
				lampOn = true
			}
		}
	}

	lightMode := "daylight"
	wLower := strings.ToLower(weatherVal)
	isEveningOrNight := clockHour >= 18 || (clockHour >= 0 && clockHour < 6)
	if lampOn && (isEveningOrNight || wLower == "rain" || wLower == "drizzle" || lampAngle != "") {
		lightMode = "night_lamp"
	} else if (wLower == "clear" || wLower == "sunny") && !isEveningOrNight {
		lightMode = "sunbeam_spot"
	} else if lampOn {
		lightMode = "night_lamp"
	}

	soundCue := stageStr(microzones, "sound_cue_cn")
	if soundCue == "" {
		if scMap := stageMap(homeWindow, "soundscape"); scMap != nil {
			if evs := stageSlice(scMap, "events"); len(evs) > 0 {
				if ev0, ok := evs[0].(map[string]any); ok {
					soundCue = stageStr(ev0, "summary", "text")
				}
			}
		}
	}
	aromaCue := stageStr(microzones, "aroma_cue_cn")

	var winOrientation, winView string
	if hwOuter := stageMap(homeWindow, "window"); hwOuter != nil {
		hwInner := stageMap(hwOuter, "window")
		if hwInner == nil {
			hwInner = hwOuter
		}
		if ori := stageMap(hwInner, "orientation"); ori != nil {
			winOrientation = stageStr(ori, "value")
		}
		if vw := stageMap(hwInner, "view"); vw != nil {
			winView = stageStr(vw, "value")
		}
	}

	// 3. Hotspots (6 indoor object hotspots)
	deskSection := stageMap(desk, "desk")
	cw := stageMap(deskSection, "current_work")
	bw := stageMap(deskSection, "bound_work")
	rd := stageMap(deskSection, "reading")

	workTitle := stageStr(cw, "title")
	if workTitle == "" {
		workTitle = stageStr(bw, "title")
	}
	workVer, _ := stageInt(cw, "version_number")
	if workVer == 0 {
		workVer, _ = stageInt(bw, "version_number")
	}
	rdTitle := stageStr(rd, "title")
	rdPage, _ := stageInt(rd, "page")
	rdPages, _ := stageInt(rd, "pages")
	rdBookmark, _ := stageInt(rd, "bookmark_page")
	rdUnclear, _ := stageInt(rd, "unclear_count")

	deskStatus := "桌面整洁"
	deskDetail := "可并肩共坐、泡热茶或查看手稿与书签"
	if workTitle != "" {
		deskStatus = "正摊开《" + truncateRunes(workTitle, 18) + "》"
		if workVer > 0 {
			deskStatus += fmt.Sprintf(" v%d", workVer)
		}
		deskDetail = "桌角留着当前手稿"
		if rdTitle != "" {
			deskDetail += fmt.Sprintf(" · 共读《%s》第 %d/%d 页", truncateRunes(rdTitle, 16), maxInt(rdBookmark, rdPage), maxInt(rdPages, 1))
		}
	} else if rdTitle != "" {
		deskStatus = fmt.Sprintf("《%s》第 %d/%d 页", truncateRunes(rdTitle, 18), maxInt(rdBookmark, rdPage), maxInt(rdPages, 1))
		deskDetail = "月亮书签停在当前页"
		if rdUnclear > 0 {
			deskDetail += fmt.Sprintf(" · %d 处折角疑问", rdUnclear)
		}
	}

	// Plants & bedside/window
	plants := stageSlice(homeWindow, "plants")
	plantSummary := "暂无窗台盆栽记录"
	if len(plants) > 0 {
		if p0, ok := plants[0].(map[string]any); ok {
			pName := stageStr(p0, "name")
			if pName == "" {
				pName = "窗台盆栽"
			}
			plantSummary = fmt.Sprintf("%s (%d 盆)", pName, len(plants))
		}
	}
	notesMap := stageMap(desk, "notes")
	tomMap := stageMap(notesMap, "tomorrow")
	tomCount, _ := stageInt(tomMap, "count")

	bedStatus := "窗扇" + winLabel
	if lampOn {
		bedStatus += " · 柔光灯亮着"
	}
	bedDetail := plantSummary
	if winView != "" {
		bedDetail = winView + " · " + plantSummary
	}
	if tomCount > 0 {
		bedDetail += fmt.Sprintf(" · 明日便签 %d 张", tomCount)
	}

	// Traces, Objects & Zone Boundaries
	activeTraces := stageSlice(livingTraces, "active_traces")
	routines := stageSlice(livingTraces, "routines")
	msZones := stageSlice(msMap, "zones")
	msObjs := stageSlice(msMap, "objects")
	zoneBounds := livingTraces["zone_boundary_states"]
	if zoneBounds == nil && msMap != nil {
		zoneBounds = msMap["zone_boundary_states"]
	}

	kitchenStatus := "餐厨与冷藏格"
	kitchenDetail := "空间整洁，可放入带进屋的点心与饮品"
	if len(msZones) > 0 {
		kitchenStatus = fmt.Sprintf("可见 %d 处共享区域", len(msZones))
		if len(msObjs) > 0 {
			kitchenDetail = fmt.Sprintf("当前摆放 %d 件公开物件（私密抽屉隔离）", len(msObjs))
		}
	}

	doorLabel := doorSignDisplayCN(doorSign, doorStatus)
	entranceDetail := doorLabel
	if len(activeTraces) > 0 {
		entranceDetail += fmt.Sprintf(" · 屋里留有 %d 条动态贴纸", len(activeTraces))
	}

	wardrobeDetail := "衣物换季软装与置物架 · 私人空间不对外展开"
	if len(msObjs) > 0 {
		wardrobeDetail = fmt.Sprintf("可见 %d 件共享小物 · 私人抽屉已隔离", len(msObjs))
	}

	cushionStatus := placeLabel + " · " + poseCN
	cushionDetail := "可调节姿态、垫坐垫或切换户外散步"
	if actMap := stageMap(deskEv, "activity"); actMap != nil {
		if fg := stageStr(actMap, "foreground_kind"); fg != "" {
			cushionDetail = "当前节奏：" + fg
		}
	}

	// 4. Pocket Phone 4 Summary Chips
	slowLetters := stageSlice(ecology, "slow_letters")
	if len(slowLetters) == 0 {
		if rb := stageMap(ecology, "reality_bridge"); rb != nil {
			slowLetters = stageSlice(rb, "slow_letters")
		}
	}
	ecoMap := stageMap(ecology, "economy")
	var giftEscrowItems []any
	if ige := stageMap(ecology, "item_gift_escrow"); ige != nil {
		giftEscrowItems = stageSlice(ige, "items")
	} else if ecoMap != nil {
		giftEscrowItems = stageSlice(ecoMap, "item_gift_escrow")
	}

	walletSummary := "双钱包独立分账"
	if ecoMap != nil {
		if bal, ok := stageInt(ecoMap, "subject_balance_jpy", "gift_balance_jpy"); ok {
			walletSummary = fmt.Sprintf("零花账本 %d 日元", bal)
		}
	}

	healthStatus := "日常平稳"
	if ill := stageMap(ecology, "illness", "health"); ill != nil {
		if hs := stageStr(ill, "status_cn", "stage", "status"); hs != "" {
			healthStatus = hs
		}
	}

	sharesCounts := stageMap(stageMap(notesMap, "shares"), "counts")
	retainedCount := 0
	if sharesCounts != nil {
		d1, _ := stageInt(sharesCounts, "DRAFT")
		d2, _ := stageInt(sharesCounts, "DEFERRED")
		retainedCount = d1 + d2
	}

	mailboxBadge := fmt.Sprintf("%d 封慢信", len(slowLetters))
	if doorSign == "FOCUSED_WORK" || doorSign == "OUT_IN_TOWN" {
		mailboxBadge = "异步待回"
	}

	memoBadge := walletSummary
	if len(giftEscrowItems) > 0 {
		memoBadge = fmt.Sprintf("%d 件待收小礼", len(giftEscrowItems))
	}

	sketchBadge := winLabel
	if weatherVal != "" {
		sketchBadge = weatherVal
	}

	memoriesBadge := fmt.Sprintf("%d 条痕迹", len(activeTraces)+len(routines))

	surfaces := map[string]any{
		"living":        living,
		"living_traces": livingTraces,
		"microzones":    microzones,
		"desk_presence": desk,
		"neighborhood":  neighborhood,
		"ecology":       ecology,
		"home_window":   homeWindow,
	}

	weatherOut := map[string]any{
		"weather":      weatherVal,
		"season":       seasonVal,
		"window_state": winNorm,
		"window_raw":   winRaw,
		"window_label": winLabel,
		"sound_cue":    soundCue,
		"aroma_cue":    aromaCue,
		"orientation":  winOrientation,
		"window_view":  winView,
	}
	enrichWeatherWithSeasonPulse(weatherOut, seasonPulse)

	return map[string]any{
		"location": map[string]any{
			"at_home":      atHome,
			"place_id":     placeID,
			"place_label":  placeLabel,
			"pose":         pose,
			"pose_cn":      poseCN,
			"outdoor_walk": outdoorWalk,
		},
		"lighting": map[string]any{
			"mode":       lightMode,
			"lamp_on":    lampOn,
			"lamp_angle": lampAngle,
			"clock_hhmm": clockHHMM,
		},
		"weather":      weatherOut,
		"season_solar": seasonPulse,
		"hotspots": map[string]any{
			"desk": map[string]any{
				"id":            "desk",
				"label":         "双人书桌与手稿",
				"status":        deskStatus,
				"detail":        deskDetail,
				"work_title":    workTitle,
				"work_version":  workVer,
				"reading_title": rdTitle,
				"reading_page":  rdPage,
				"reading_pages": rdPages,
				"bookmark_page": rdBookmark,
				"unclear_count": rdUnclear,
				"drawer_id":     "homeStanceDeskDrawer",
			},
			"bed": map[string]any{
				"id":             "bed",
				"label":          "卧榻与东窗床头",
				"status":         bedStatus,
				"detail":         bedDetail,
				"window_state":   winNorm,
				"window_label":   winLabel,
				"nightlight_on":  lampOn,
				"plant_summary":  plantSummary,
				"tomorrow_count": tomCount,
				"drawer_id":      "homeKeepsakeDrawer",
			},
			"kitchen": map[string]any{
				"id":        "kitchen",
				"label":     "小餐厨与冷藏格",
				"status":    kitchenStatus,
				"detail":    kitchenDetail,
				"drawer_id": "homeV03EmbodiedDrawer",
			},
			"entrance": map[string]any{
				"id":           "entrance",
				"label":        "玄关门牌与包裹角",
				"status":       doorLabel,
				"detail":       entranceDetail,
				"door_sign":    doorSign,
				"door_status":  doorStatus,
				"traces_count": len(activeTraces),
				"drawer_id":    "homeKeepsakeDrawer",
			},
			"wardrobe": map[string]any{
				"id":                      "wardrobe",
				"label":                   "衣柜、置物架与边界",
				"status":                  "边界隔离清晰",
				"detail":                  wardrobeDetail,
				"zone_boundaries":         zoneBounds,
				"private_boundary_hidden": true,
				"drawer_id":               "homeWardrobePocketDrawer",
			},
			"cushion": map[string]any{
				"id":        "cushion",
				"label":     "座垫与在场状态",
				"status":    cushionStatus,
				"detail":    cushionDetail,
				"pose":      pose,
				"pose_cn":   poseCN,
				"drawer_id": "homeSomaticDrawer",
			},
		},
		"pocket_phone": map[string]any{
			"mailbox_rhythm": map[string]any{
				"id":                 "mailbox",
				"label":              "信箱节律",
				"badge":              mailboxBadge,
				"summary":            doorLabel,
				"slow_letters_count": len(slowLetters),
				"retained_count":     retainedCount,
				"door_sign":          doorSign,
			},
			"notes_concerns": map[string]any{
				"id":                "memo",
				"label":             "备忘心事",
				"badge":             memoBadge,
				"summary":           healthStatus + " · " + walletSummary,
				"gift_escrow_count": len(giftEscrowItems),
				"wallet_summary":    walletSummary,
				"health_status":     healthStatus,
			},
			"sketch_swatches": map[string]any{
				"id":               "sketch",
				"label":            "速写色板",
				"badge":            sketchBadge,
				"summary":          nonEmptyStr(soundCue, "窗光与阅读书签"),
				"weather":          weatherVal,
				"sound_cue":        soundCue,
				"bookmark_summary": rdTitle,
			},
			"memories_suitcase": map[string]any{
				"id":             "memories",
				"label":          "时光回忆",
				"badge":          memoriesBadge,
				"summary":        nonEmptyStr(seasonVal, "双层回忆灯与行李箱"),
				"traces_count":   len(activeTraces),
				"routines_count": len(routines),
				"season":         seasonVal,
			},
		},
		"surfaces": surfaces,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func nonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// ---------------------------------------------------------------------------
// v0.5 Step 4 & Step 5 Runtime State, Routes, Pagination & Mini Bar Geometry
// ---------------------------------------------------------------------------

type v05WorkbenchState struct {
	WorkbenchMode     bool            `json:"workbench_mode"`
	ActiveBookTitle   string          `json:"active_book_title"`
	ActiveBookPage    int             `json:"active_book_page"`
	ParkedBookTitle   string          `json:"parked_book_title,omitempty"`
	ParkedBookPage    int             `json:"parked_book_page,omitempty"`
	DeferredHours     bool            `json:"deferred_hours_active"`
	RefusedFirmTopics map[string]bool `json:"refused_firm_topics"`
	LastSummaryCN     string          `json:"last_summary_cn,omitempty"`
}

type v05CoReadingNote struct {
	TargetPage int    `json:"target_page"`
	Kind       string `json:"kind"`
	NoteCN     string `json:"note_cn"`
}

type v05CoReadingState struct {
	Title       string             `json:"title"`
	Pages       []string           `json:"pages"`
	CurrentPage int                `json:"current_page"`
	Notes       []v05CoReadingNote `json:"notes"`
}

var (
	v05StageExtraMu  sync.Mutex
	v05WorkbenchByD  = map[*Desktop]*v05WorkbenchState{}
	v05CoReadingByD  = map[*Desktop]*v05CoReadingState{}
	miniModeMu       sync.Mutex
	miniModeActive   bool
	miniModePreState WindowState
)

func getMiniModePreState() (bool, WindowState) {
	miniModeMu.Lock()
	defer miniModeMu.Unlock()
	return miniModeActive, miniModePreState
}

func IsMiniCompanionMode() bool {
	miniModeMu.Lock()
	defer miniModeMu.Unlock()
	return miniModeActive
}

func EnterMiniCompanionMode(hwnd unsafe.Pointer, fallback WindowState) WindowState {
	miniModeMu.Lock()
	defer miniModeMu.Unlock()
	if !miniModeActive {
		var saved WindowState
		if hwnd != nil {
			saved = captureWindowState(hwnd)
		}
		if !saved.Valid {
			saved = fallback
		}
		if !saved.Valid {
			saved = WindowState{W: 1180, H: 760, X: 120, Y: 80, Valid: true}
		}
		miniModePreState = saved
		miniModeActive = true
	}
	if hwnd != nil {
		// Resize to 280x64 floating corner bar while keeping preMiniState intact
		const (
			hwndTopmost   = ^uintptr(0)
			swpShowWindow = 0x0040
		)
		procSetWindowPosW.Call(uintptr(hwnd), hwndTopmost, 48, 48, 280, 64, swpShowWindow)
	}
	return miniModePreState
}

func ExitMiniCompanionMode(hwnd unsafe.Pointer) WindowState {
	miniModeMu.Lock()
	defer miniModeMu.Unlock()
	prev := miniModePreState
	miniModeActive = false
	miniModePreState = WindowState{}
	if hwnd != nil && prev.Valid {
		const (
			hwndNotopmost = ^uintptr(1)
			swpShowWindow = 0x0040
		)
		procSetWindowPosW.Call(
			uintptr(hwnd),
			hwndNotopmost,
			uintptr(int32(prev.X)),
			uintptr(int32(prev.Y)),
			uintptr(int32(prev.W)),
			uintptr(int32(prev.H)),
			swpShowWindow,
		)
	}
	return prev
}

func (d *Desktop) getWorkbenchStateLocked() *v05WorkbenchState {
	st, ok := v05WorkbenchByD[d]
	if !ok {
		st = &v05WorkbenchState{
			ActiveBookTitle:   "《海堤风物记》",
			ActiveBookPage:    4,
			RefusedFirmTopics: map[string]bool{},
		}
		v05WorkbenchByD[d] = st
	}
	if st.RefusedFirmTopics == nil {
		st.RefusedFirmTopics = map[string]bool{}
	}
	return st
}

func classifyDesktopChannel(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(low, "weixin") || strings.Contains(low, "qqbot") ||
		strings.Contains(low, "telegram") || strings.Contains(low, "wechat") ||
		strings.Contains(low, "remote") {
		return "REMOTE_PHONE_MESSAGE"
	}
	return "IN_ROOM_TOGETHER"
}

func (d *Desktop) handleV05StageWorkbenchMode(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		v05StageExtraMu.Lock()
		st := d.getWorkbenchStateLocked()
		snap := map[string]any{
			"ok":                    true,
			"workbench_mode":        st.WorkbenchMode,
			"active_book_title":     st.ActiveBookTitle,
			"active_book_page":      st.ActiveBookPage,
			"parked_book_title":     st.ParkedBookTitle,
			"parked_book_page":      st.ParkedBookPage,
			"deferred_hours_active": st.DeferredHours,
			"last_summary_cn":       st.LastSummaryCN,
		}
		v05StageExtraMu.Unlock()
		writePartnerV07JSON(w, http.StatusOK, snap)
		return
	}
	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	var req struct {
		Action            string   `json:"action"`
		BookTitle         string   `json:"book_title"`
		BookPage          int      `json:"book_page"`
		SummaryCN         string   `json:"summary_cn"`
		TopicID           string   `json:"topic_id"`
		Channel           string   `json:"channel"`
		RequiresInRoom    bool     `json:"requires_in_room"`
		DeferredHours     *bool    `json:"deferred_hours_active"`
		RefusedFirmTopics []string `json:"refused_firm_topics"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_JSON"})
		return
	}

	v05StageExtraMu.Lock()
	defer v05StageExtraMu.Unlock()
	st := d.getWorkbenchStateLocked()
	for _, topic := range req.RefusedFirmTopics {
		if trimmed := strings.TrimSpace(topic); trimmed != "" {
			st.RefusedFirmTopics[trimmed] = true
		}
	}
	if req.DeferredHours != nil {
		st.DeferredHours = *req.DeferredHours
	}

	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "enter":
		if strings.TrimSpace(req.BookTitle) != "" {
			st.ActiveBookTitle = strings.TrimSpace(req.BookTitle)
		}
		if req.BookPage > 0 {
			st.ActiveBookPage = req.BookPage
		}
		st.ParkedBookTitle = st.ActiveBookTitle
		st.ParkedBookPage = st.ActiveBookPage
		st.WorkbenchMode = true
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                     true,
			"workbench_mode":         true,
			"parked_bookmark":        map[string]any{"title": st.ParkedBookTitle, "page": st.ParkedBookPage},
			"bypass_idle_deferral":   true,
			"private_drafts_exposed": false,
		})
	case "exit":
		sum := strings.TrimSpace(req.SummaryCN)
		if strings.Contains(sum, "/") || strings.Contains(sum, `\`) || strings.Contains(strings.ToUpper(sum), "SECRET") {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"reason": "SENSITIVE_WORKSPACE_PATH_OR_SECRET_FORBIDDEN",
			})
			return
		}
		st.WorkbenchMode = false
		resumedTitle := st.ParkedBookTitle
		resumedPage := st.ParkedBookPage
		st.ParkedBookTitle = ""
		st.ParkedBookPage = 0
		if sum != "" {
			st.LastSummaryCN = sum
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"workbench_mode":    false,
			"resumed_bookmark":  map[string]any{"title": resumedTitle, "page": resumedPage},
			"logged_summary_cn": sum,
		})
	case "check":
		tid := strings.TrimSpace(req.TopicID)
		if st.RefusedFirmTopics[tid] {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"allowed": false,
				"reason":  "REFUSED_FIRM_NON_CAPITULATION",
			})
			return
		}
		ch := classifyDesktopChannel(req.Channel)
		if ch == "REMOTE_PHONE_MESSAGE" && req.RequiresInRoom {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"allowed": false,
				"reason":  "REQUIRES_IN_ROOM_PRESENCE",
			})
			return
		}
		if st.DeferredHours && !st.WorkbenchMode {
			writePartnerV07JSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"allowed": false,
				"reason":  "DEFERRED_IN_PHONE_BOX",
			})
			return
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"allowed": true,
			"reason":  "OK",
			"channel": ch,
		})
	default:
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_ACTION"})
	}
}

func (d *Desktop) handleV05StageHatchWorld(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	var req struct {
		OpeningSentenceCN string   `json:"opening_sentence_cn"`
		StarterObjects    []string `json:"starter_objects"`
		IsLegacyUpgrade   bool     `json:"is_legacy_upgrade"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_JSON"})
		return
	}
	s := strings.TrimSpace(req.OpeningSentenceCN)
	terrain := "residential_town"
	switch {
	case strings.Contains(s, "公寓") || strings.Contains(s, "高楼") || strings.Contains(s, "电梯") || strings.Contains(s, "高架"):
		terrain = "urban_apartment"
	case strings.Contains(s, "海") || strings.Contains(s, "港") || strings.Contains(s, "礁石") || strings.Contains(s, "潮"):
		terrain = "coastal_town"
	case strings.Contains(s, "山") || strings.Contains(s, "雾") || strings.Contains(s, "温泉") || strings.Contains(s, "石阶"):
		terrain = "mountain_town"
	case strings.Contains(s, "稻") || strings.Contains(s, "田") || strings.Contains(s, "村") || strings.Contains(s, "水渠"):
		terrain = "rural_farming"
	}
	climate := "mild_clear"
	if strings.Contains(s, "雨") || strings.Contains(s, "潮") || strings.Contains(s, "梅雨") {
		climate = "humid_breezy"
	} else if strings.Contains(s, "雾") || strings.Contains(s, "凉") || strings.Contains(s, "雪") {
		climate = "misty_cool"
	}
	dryingZone := "courtyard"
	dryingLabel := "门外小院"
	if terrain == "urban_apartment" {
		dryingZone = "balcony"
		dryingLabel = "封窗向阳小阳台"
	}
	objs := make([]string, 0, 2)
	for _, o := range req.StarterObjects {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			objs = append(objs, trimmed)
			if len(objs) >= 2 {
				break
			}
		}
	}
	if len(objs) == 0 {
		objs = []string{"暖黄旧台灯", "空白速写本"}
	}
	ring23 := req.IsLegacyUpgrade
	promenadeName := "河堤散步道"
	lookoutName := "山坡展望台"
	if terrain == "coastal_town" {
		promenadeName = "海堤散步道"
		lookoutName = "退潮灯塔礁石滩"
	}
	places := []map[string]any{
		{"place_id": "home", "name_cn": "自己的小家", "ring_tier": 1, "unlocked": true, "edge_hint_cn": ""},
		{"place_id": dryingZone, "name_cn": dryingLabel, "ring_tier": 1, "unlocked": true, "edge_hint_cn": ""},
		{"place_id": "convenience_store", "name_cn": "街角便利店", "ring_tier": 1, "unlocked": true, "edge_hint_cn": ""},
		{"place_id": "old_bookstore", "name_cn": "温井旧书店", "ring_tier": 1, "unlocked": true, "edge_hint_cn": ""},
		{"place_id": "promenade", "name_cn": promenadeName, "ring_tier": 2, "unlocked": ring23, "edge_hint_cn": map[bool]string{true: "", false: "往西延伸的石板路（还没去逛过）"}[ring23]},
		{"place_id": "flower_craft_shop", "name_cn": "巷口花店与手作铺", "ring_tier": 2, "unlocked": ring23, "edge_hint_cn": map[bool]string{true: "", false: "拐角飘来花草味的小巷（还没去逛过）"}[ring23]},
		{"place_id": "far_lookout", "name_cn": lookoutName, "ring_tier": 3, "unlocked": ring23, "edge_hint_cn": map[bool]string{true: "", false: "更远处的坡道尽头（留待周末去走走）"}[ring23]},
	}
	unlockedCount := 0
	for _, p := range places {
		if p["unlocked"] == true {
			unlockedCount++
		}
	}
	writePartnerV07JSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"terrain_base":        terrain,
		"climate_bias":        climate,
		"outdoor_drying_zone": dryingZone,
		"starter_objects":     objs,
		"places":              places,
		"unlocked_count":      unlockedCount,
		"llm_calls":           0,
	})
}

func paginateCoReadingRunes(raw string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = 1000
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{""}
	}
	runes := []rune(trimmed)
	var pages []string
	for i := 0; i < len(runes); i += maxRunes {
		end := i + maxRunes
		if end > len(runes) {
			end = len(runes)
		}
		pages = append(pages, string(runes[i:end]))
	}
	return pages
}

func defaultCoReadingPages() []string {
	return []string{
		"清晨的防波堤还沾着夜里的露水。沿着旧石阶往下走几步，就能听见潮水拍打消波块的细碎声音。旧书店的木门通常十一点才拉开，门檐下吊着一盏风干橘皮色的小玻璃灯。",
		"穿过街角便利店和烘干房的狭窄连廊，午后的光线会斜着照进东窗台。桌角摊开的册子里还留着上回夹进去的铜书签，旁边半盏乌龙茶已经晾成微温。",
		"傍晚退潮以后，礁石缝里偶尔能捡到被海浪打磨成雾面圆润的蓝绿色海玻璃。天黑前拎着两袋温热烤红薯走回楼梯口，屋里的台灯正好透出一点橙光。",
	}
}

func (d *Desktop) getCoReadingStateLocked() *v05CoReadingState {
	st, ok := v05CoReadingByD[d]
	if !ok {
		st = &v05CoReadingState{
			Title:       "《海堤风物记》",
			Pages:       defaultCoReadingPages(),
			CurrentPage: 1,
			Notes: []v05CoReadingNote{
				{TargetPage: 1, Kind: "note", NoteCN: "石阶潮湿，慢点走。"},
				{TargetPage: 3, Kind: "leaf", NoteCN: "第3页伏笔：退潮后的海玻璃。"},
			},
		}
		v05CoReadingByD[d] = st
	}
	if len(st.Pages) == 0 {
		st.Pages = defaultCoReadingPages()
	}
	if st.CurrentPage < 1 {
		st.CurrentPage = 1
	}
	if st.CurrentPage > len(st.Pages) {
		st.CurrentPage = len(st.Pages)
	}
	return st
}

func buildZeroSpoilerCoReadingView(st *v05CoReadingState) map[string]any {
	curIdx := st.CurrentPage - 1
	visibleNotes := make([]v05CoReadingNote, 0)
	hiddenFutureCount := 0
	for _, n := range st.Notes {
		if n.TargetPage <= st.CurrentPage {
			visibleNotes = append(visibleNotes, n)
		} else {
			hiddenFutureCount++
		}
	}
	curText := st.Pages[curIdx]
	return map[string]any{
		"ok":                  true,
		"title":               st.Title,
		"current_page":        st.CurrentPage,
		"total_pages":         len(st.Pages),
		"page_rune_count":     utf8.RuneCountInString(curText),
		"max_runes_per_page":  1000,
		"current_text":        curText,
		"visible_notes":       visibleNotes,
		"hidden_future_notes": hiddenFutureCount,
		"spoiler_free":        true,
	}
}

func (d *Desktop) handleV05StageCoReading(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		v05StageExtraMu.Lock()
		st := d.getCoReadingStateLocked()
		view := buildZeroSpoilerCoReadingView(st)
		v05StageExtraMu.Unlock()
		writePartnerV07JSON(w, http.StatusOK, view)
		return
	}
	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	var req struct {
		Action     string `json:"action"`
		Title      string `json:"title"`
		Text       string `json:"text"`
		Page       int    `json:"page"`
		TargetPage int    `json:"target_page"`
		Kind       string `json:"kind"`
		NoteCN     string `json:"note_cn"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<18)).Decode(&req); err != nil {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_JSON"})
		return
	}

	v05StageExtraMu.Lock()
	defer v05StageExtraMu.Unlock()
	st := d.getCoReadingStateLocked()

	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "load":
		if strings.TrimSpace(req.Title) != "" {
			st.Title = strings.TrimSpace(req.Title)
		}
		if strings.TrimSpace(req.Text) != "" {
			st.Pages = paginateCoReadingRunes(req.Text, 1000)
			st.CurrentPage = 1
			st.Notes = nil
		}
	case "turn", "prev", "next":
		act := strings.ToLower(strings.TrimSpace(req.Action))
		if act == "prev" {
			st.CurrentPage--
		} else if act == "next" {
			st.CurrentPage++
		} else if req.Page > 0 {
			st.CurrentPage = req.Page
		}
		if st.CurrentPage < 1 {
			st.CurrentPage = 1
		}
		if st.CurrentPage > len(st.Pages) {
			st.CurrentPage = len(st.Pages)
		}
	case "tuck_note":
		tp := req.TargetPage
		if tp < 1 {
			tp = st.CurrentPage + 1
		}
		kind := strings.TrimSpace(req.Kind)
		if kind == "" {
			kind = "leaf"
		}
		if strings.TrimSpace(req.NoteCN) != "" {
			st.Notes = append(st.Notes, v05CoReadingNote{
				TargetPage: tp,
				Kind:       kind,
				NoteCN:     strings.TrimSpace(req.NoteCN),
			})
		}
	default:
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_ACTION"})
		return
	}
	writePartnerV07JSON(w, http.StatusOK, buildZeroSpoilerCoReadingView(st))
}

func (d *Desktop) handleV05StageMiniCompanion(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		active, saved := getMiniModePreState()
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"active":         active,
			"window_size":    map[string]int{"w": 280, "h": 64},
			"pre_mini_valid": saved.Valid,
		})
		return
	}
	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	var req struct {
		Active bool `json:"active"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_JSON"})
		return
	}
	var hwnd unsafe.Pointer
	if gWin != nil {
		hwnd = gWin.Window()
	}
	var saved WindowState
	if req.Active {
		saved = EnterMiniCompanionMode(hwnd, WindowState{})
	} else {
		saved = ExitMiniCompanionMode(hwnd)
	}
	writePartnerV07JSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"active":         IsMiniCompanionMode(),
		"window_size":    map[string]int{"w": 280, "h": 64},
		"pre_mini_state": saved,
	})
}

var (
	v05InkDialMu   sync.Mutex
	v05InkDialMode = "offline_zero"
)

func v05InkDialConfigPath() string {
	return filepath.Join(appDataDir(), ".nyairo-v05-ink-dial.json")
}

func isValidV05InkDialMode(mode string) bool {
	return mode == "offline_zero" || mode == "micro_amber" || mode == "local_small_model"
}

func loadV05InkDialMode() string {
	v05InkDialMu.Lock()
	defer v05InkDialMu.Unlock()
	if raw, err := os.ReadFile(v05InkDialConfigPath()); err == nil {
		var saved struct {
			Mode string `json:"mode"`
		}
		if json.Unmarshal(raw, &saved) == nil && isValidV05InkDialMode(strings.TrimSpace(saved.Mode)) {
			v05InkDialMode = strings.TrimSpace(saved.Mode)
			return v05InkDialMode
		}
	}
	if !isValidV05InkDialMode(v05InkDialMode) {
		v05InkDialMode = "offline_zero"
	}
	return v05InkDialMode
}

func saveV05InkDialMode(mode string) error {
	m := strings.TrimSpace(mode)
	if !isValidV05InkDialMode(m) {
		return fmt.Errorf("invalid ink dial mode: %s", m)
	}
	v05InkDialMu.Lock()
	defer v05InkDialMu.Unlock()
	v05InkDialMode = m
	_ = os.MkdirAll(appDataDir(), 0o700)
	payload, err := json.MarshalIndent(map[string]any{
		"mode":       m,
		"updated_at": time.Now().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(v05InkDialConfigPath(), payload, 0o600)
}

func extractPlainChineseReceipt(doc map[string]any) string {
	if doc == nil {
		return ""
	}
	for _, holder := range []map[string]any{doc} {
		if sc, ok := holder["antipuppet_scorecard"].(map[string]any); ok {
			if txt, ok2 := sc["plain_chinese_receipt"].(string); ok2 && strings.TrimSpace(txt) != "" {
				return strings.TrimSpace(txt)
			}
		}
	}
	if data, ok := doc["data"].(map[string]any); ok {
		if sc, ok2 := data["antipuppet_scorecard"].(map[string]any); ok2 {
			if txt, ok3 := sc["plain_chinese_receipt"].(string); ok3 && strings.TrimSpace(txt) != "" {
				return strings.TrimSpace(txt)
			}
		}
	}
	return ""
}

func guardChalkboardInk(candidate string, lockedPriceJPY int, fallbackCN string) string {
	txt := strings.TrimSpace(candidate)
	if txt == "" || utf8.RuneCountInString(txt) > 32 {
		return fallbackCN
	}
	for _, bad := range []string{"免费", "白送", "免单", "龙虾", "为您", "好的"} {
		if strings.Contains(txt, bad) {
			return fallbackCN
		}
	}
	if lockedPriceJPY > 0 {
		var numStr strings.Builder
		var foundBad bool
		flushNum := func() {
			if numStr.Len() == 0 {
				return
			}
			if n, err := strconv.Atoi(numStr.String()); err != nil || n != lockedPriceJPY {
				foundBad = true
			}
			numStr.Reset()
		}
		for _, r := range txt {
			if r >= '0' && r <= '9' {
				numStr.WriteRune(r)
			} else {
				flushNum()
			}
		}
		flushNum()
		if foundBad {
			return fallbackCN
		}
	}
	return txt
}

func validateSVGRoomSkinGo(svg string) (bool, string) {
	low := strings.ToLower(svg)
	for _, bad := range []string{"<script", "onload=", "onerror=", "onclick=", "javascript:", "<foreignobject"} {
		if strings.Contains(low, bad) {
			return false, "FORBIDDEN_SVG_SCRIPT_OR_EVENT"
		}
	}
	for _, layer := range []string{"sky-outside", "window-glass", "room-base", "lamp-glow", "spots"} {
		if !strings.Contains(svg, layer) {
			return false, "MISSING_LAYER:" + layer
		}
	}
	return true, "OK"
}

func computeShortwaveCallsignGo(themeIdx, solarIdx, weatherIdx, spotIdx int) string {
	packed := ((themeIdx & 0x07) << 13) | ((solarIdx & 0x1F) << 8) | ((weatherIdx & 0x0F) << 4) | (spotIdx & 0x0F)
	raw := []byte{byte((packed >> 8) & 0xFF), byte(packed & 0xFF)}
	chk := crc32.ChecksumIEEE(raw) & 0xFF
	return fmt.Sprintf("NYR-%02X%02X-%02X", raw[0], raw[1], chk)
}

func decodeShortwaveCallsignGo(code string) (map[string]int, bool) {
	clean := strings.TrimSpace(strings.ToUpper(code))
	if !strings.HasPrefix(clean, "NYR-") || len(clean) != 11 || clean[8] != '-' {
		return nil, false
	}
	b0, err0 := strconv.ParseUint(clean[4:6], 16, 8)
	b1, err1 := strconv.ParseUint(clean[6:8], 16, 8)
	chk, err2 := strconv.ParseUint(clean[9:11], 16, 8)
	if err0 != nil || err1 != nil || err2 != nil {
		return nil, false
	}
	raw := []byte{byte(b0), byte(b1)}
	if (crc32.ChecksumIEEE(raw) & 0xFF) != uint32(chk) {
		return nil, false
	}
	packed := (int(b0) << 8) | int(b1)
	return map[string]int{
		"theme_idx":      (packed >> 13) & 0x07,
		"solar_term_idx": (packed >> 8) & 0x1F,
		"weather_idx":    (packed >> 4) & 0x0F,
		"spot_idx":       packed & 0x0F,
	}, true
}

var v05PaperLotsMu sync.Mutex

type v05PaperLotEntry struct {
	DrawnOption    string `json:"drawn_option"`
	OtherOption    string `json:"other_option"`
	Chosen         string `json:"chosen"`
	Mode           string `json:"mode"`
	UserToreTicket bool   `json:"user_tore_ticket"`
	DrawnAt        string `json:"drawn_at"`
}

func v05PaperLotsPath() string {
	return filepath.Join(appDataDir(), ".nyairo-v05-paper-lots.json")
}

func appendV05PaperLotLog(entry v05PaperLotEntry) bool {
	v05PaperLotsMu.Lock()
	defer v05PaperLotsMu.Unlock()
	const maxDraws = 20
	var doc struct {
		Draws     []v05PaperLotEntry `json:"draws"`
		UpdatedAt string             `json:"updated_at"`
	}
	if raw, err := os.ReadFile(v05PaperLotsPath()); err == nil {
		if json.Unmarshal(raw, &doc) != nil {
			var legacy []v05PaperLotEntry
			if json.Unmarshal(raw, &legacy) == nil {
				doc.Draws = legacy
			}
		}
	}
	doc.Draws = append(doc.Draws, entry)
	if len(doc.Draws) > maxDraws {
		doc.Draws = doc.Draws[len(doc.Draws)-maxDraws:]
	}
	doc.UpdatedAt = time.Now().Format(time.RFC3339)
	_ = os.MkdirAll(appDataDir(), 0o700)
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(v05PaperLotsPath(), payload, 0o600) == nil
}

func twistWeatherLabelCN(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "clear", "sunny":
		return "晴朗"
	case "rain", "rainy":
		return "落雨"
	case "drizzle", "light_rain":
		return "微雨"
	case "cloudy", "partly_cloudy":
		return "多云"
	case "overcast":
		return "阴天"
	case "snow", "snowy":
		return "小雪"
	case "windy", "breezy":
		return "微风"
	case "fog", "foggy", "mist":
		return "薄雾"
	default:
		return s
	}
}

func deriveLiveStreetSceneCN(worldData, neighData, homeData map[string]any) string {
	direct := stageStr(neighData, "street_scene_cn", "ambient_cn", "scene_cn")
	if direct == "" {
		direct = stageStr(worldData, "street_scene_cn", "ambient_cn", "scene_cn", "ambient")
	}
	if direct == "" {
		if env := stageMap(worldData, "local_environment", "environment", "ambient"); env != nil {
			direct = stageStr(env, "street_scene_cn", "scene_cn", "ambient_cn", "summary_cn", "description_cn")
		}
	}

	weatherRaw := stageStr(worldData, "weather_cn", "weather")
	if weatherRaw == "" {
		if env := stageMap(worldData, "local_environment", "environment", "climate"); env != nil {
			weatherRaw = stageStr(env, "weather_cn", "weather")
		}
	}
	if weatherRaw == "" {
		weatherRaw = stageStr(neighData, "weather_cn", "weather")
	}
	if weatherRaw == "" {
		weatherRaw = stageStr(homeData, "weather_cn", "weather")
	}
	weatherCN := twistWeatherLabelCN(weatherRaw)

	timeLabel := stageStr(worldData, "period_cn", "time_of_day_cn", "time_of_day", "part_of_day", "clock_hhmm", "local_time")
	if timeLabel == "" {
		if ck := stageMap(worldData, "clock", "time"); ck != nil {
			timeLabel = stageStr(ck, "period_cn", "label_cn", "hhmm", "time_hhmm")
		}
	}
	if timeLabel == "" {
		timeLabel = stageStr(homeData, "period_cn", "clock_hhmm")
	}

	placeLabel := stageStr(worldData, "place_label", "world_name", "town_name")
	if loc := stageMap(worldData, "location", "current_place"); loc != nil {
		if p := stageStr(loc, "label_cn", "name", "place_name"); p != "" {
			placeLabel = p
		}
	}
	if placeLabel == "" {
		placeLabel = stageStr(neighData, "town_name", "place_label")
	}

	detail := direct
	if detail == "" {
		if res := stageMap(neighData, "second_resident"); res != nil {
			rName := stageStr(res, "name_cn", "name")
			rRole := stageStr(res, "role_cn", "role")
			rStat := stageStr(res, "public_status_cn", "status_cn")
			if rName != "" && rStat != "" {
				if rRole != "" {
					detail = rRole + rName + "：" + rStat
				} else {
					detail = rName + "：" + rStat
				}
			}
		}
	}
	if detail == "" {
		if shelf := stageMap(neighData, "concern_tinted_shelf"); shelf != nil {
			detail = stageStr(shelf, "shelf_note_cn", "summary_cn")
		}
	}
	if detail == "" {
		if sc := stageMap(homeData, "soundscape"); sc != nil {
			if evs := stageSlice(sc, "events"); len(evs) > 0 {
				if ev0, ok := evs[0].(map[string]any); ok {
					detail = stageStr(ev0, "summary", "text")
				}
			}
		}
	}
	if detail == "" {
		if hwOuter := stageMap(homeData, "window"); hwOuter != nil {
			hwInner := stageMap(hwOuter, "window")
			if hwInner == nil {
				hwInner = hwOuter
			}
			if vw := stageMap(hwInner, "view"); vw != nil {
				detail = stageStr(vw, "value")
			}
		}
	}

	parts := make([]string, 0, 4)
	if timeLabel != "" {
		parts = append(parts, timeLabel)
	}
	if placeLabel != "" {
		parts = append(parts, placeLabel)
	}
	if weatherCN != "" {
		parts = append(parts, "天气"+weatherCN)
	}
	if detail != "" {
		parts = append(parts, detail)
	}
	if len(parts) == 0 {
		return "已连接生活后台，当前暂未读取到实时街景。"
	}
	return strings.Join(parts, " · ")
}

func deriveLiveDinerChalkboard(worldData, neighData, homeData map[string]any) map[string]any {
	const (
		onlineEmptyBoard = "街角餐馆今日黑板待更新"
		defaultMilkNote  = "以街角店铺实际供应为准"
	)

	var (
		candidate string
		price     int
		milkPack  string
	)

	// 1) Explicit diner_chalkboard / diner object from neighborhood or world
	for _, src := range []map[string]any{neighData, worldData, homeData} {
		if src == nil {
			continue
		}
		if cb := stageMap(src, "diner_chalkboard", "chalkboard", "diner"); cb != nil {
			if candidate == "" {
				candidate = stageStr(cb, "chalkboard_text", "special_cn", "today_special_cn", "menu_line_cn", "item_cn", "title_cn", "name")
			}
			if price <= 0 {
				if p, ok := stageInt(cb, "locked_price", "price_jpy", "price"); ok && p > 0 {
					price = p
				}
			}
			if milkPack == "" {
				milkPack = stageStr(cb, "milk_packaging", "drink_note_cn", "packaging_cn", "note_cn")
			}
		}
	}

	// 2) Scan menu / daily_specials / food_items / shops / stores / storefronts
	extractFromList := func(items []any) {
		for _, raw := range items {
			if candidate != "" {
				return
			}
			m, ok := raw.(map[string]any)
			if !ok || m == nil {
				continue
			}
			// Nested shop menu/items
			if subMenu := stageSlice(m, "menu", "specials", "daily_specials", "items", "food_items"); len(subMenu) > 0 {
				shopName := stageStr(m, "name_cn", "name", "title_cn", "shop_name")
				for _, subRaw := range subMenu {
					sm, ok2 := subRaw.(map[string]any)
					if !ok2 || sm == nil {
						continue
					}
					itemName := stageStr(sm, "chalkboard_text", "name_cn", "title_cn", "item_cn", "name", "title")
					if itemName == "" {
						continue
					}
					if p, okP := stageInt(sm, "locked_price", "price_jpy", "price"); okP && p > 0 {
						price = p
					}
					if shopName != "" && !strings.Contains(itemName, shopName) && utf8.RuneCountInString(shopName)+utf8.RuneCountInString(itemName) <= 22 {
						candidate = shopName + "：" + itemName
					} else {
						candidate = itemName
					}
					if price > 0 && !strings.Contains(candidate, strconv.Itoa(price)) {
						candidate = fmt.Sprintf("%s %d", candidate, price)
					}
					if mp := stageStr(sm, "milk_packaging", "packaging_cn", "note_cn"); mp != "" && milkPack == "" {
						milkPack = mp
					} else if mp := stageStr(m, "milk_packaging", "packaging_cn", "note_cn"); mp != "" && milkPack == "" {
						milkPack = mp
					}
					return
				}
			}
			itemName := stageStr(m, "chalkboard_text", "special_cn", "today_special_cn", "name_cn", "title_cn", "item_cn", "name", "title")
			if itemName == "" {
				continue
			}
			if p, okP := stageInt(m, "locked_price", "price_jpy", "price"); okP && p > 0 {
				price = p
			}
			candidate = itemName
			if price > 0 && !strings.Contains(candidate, strconv.Itoa(price)) {
				candidate = fmt.Sprintf("%s %d", candidate, price)
			}
			if mp := stageStr(m, "milk_packaging", "packaging_cn", "drink_note_cn"); mp != "" && milkPack == "" {
				milkPack = mp
			}
			return
		}
	}

	for _, src := range []map[string]any{neighData, worldData} {
		if src == nil || candidate != "" {
			continue
		}
		for _, listKey := range []string{"daily_specials", "menu", "food_items", "shops", "stores", "storefronts"} {
			if sl := stageSlice(src, listKey); len(sl) > 0 {
				extractFromList(sl)
				if candidate != "" {
					break
				}
			}
		}
	}

	// 3) Fallback to real neighborhood resident shop status (e.g. cafe owner)
	if candidate == "" {
		if res := stageMap(neighData, "second_resident"); res != nil {
			rName := stageStr(res, "name_cn", "name")
			rRole := stageStr(res, "role_cn", "role")
			rStat := stageStr(res, "public_status_cn", "status_cn")
			if rName != "" && rStat != "" {
				if rRole != "" {
					candidate = rRole + rName + "：" + rStat
				} else {
					candidate = rName + "：" + rStat
				}
			}
			if milkPack == "" && rRole != "" {
				milkPack = rRole + "当日供应以柜台为准"
			}
		}
	}

	if milkPack == "" {
		milkPack = defaultMilkNote
	}
	if candidate == "" {
		return map[string]any{
			"chalkboard_text": guardChalkboardInk(onlineEmptyBoard, 0, onlineEmptyBoard),
			"locked_price":    0,
			"milk_packaging":  milkPack,
		}
	}
	fallback := onlineEmptyBoard
	if price > 0 {
		fallback = fmt.Sprintf("今日供应 %d", price)
	}
	guarded := guardChalkboardInk(truncateRunes(candidate, 32), price, fallback)
	return map[string]any{
		"chalkboard_text": guarded,
		"locked_price":    price,
		"milk_packaging":  milkPack,
	}
}

func (d *Desktop) handleV05StageTwists(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		now := time.Now()
		const synodicDays = 29.530588853
		refUnix := float64(time.Date(2000, 1, 6, 18, 14, 0, 0, time.UTC).Unix())
		daysSince := (float64(now.Unix()) - refUnix) / 86400.0
		cycle := math.Mod(math.Mod(daysSince, synodicDays)+synodicDays, synodicDays) / synodicDays
		seasonPulse := computeSeasonSolarPulseGo(now, "", "")
		solarIdx, _ := stageInt(stageMap(seasonPulse, "solar_term"), "solar_term_idx")
		weatherIdx := now.Day() % 4
		callsign := computeShortwaveCallsignGo(1, solarIdx, weatherIdx, now.Hour()%6)

		dial := loadV05InkDialMode()
		receipt := "当前未连接本地生活后台，暂无法核对真实度回执。"
		streetScene := "离线模式：未连接生活后台，暂无法读取实时街景。"
		dinerChalkboard := map[string]any{
			"chalkboard_text": "离线模式：街角餐馆黑板待联网同步",
			"locked_price":    0,
			"milk_packaging":  "离线模式：待连接生活后台后同步",
		}
		if d != nil && portOpen(d.cfg.DayPort) {
			const twistTimeout = 1500 * time.Millisecond
			var (
				rmDoc    map[string]any
				worldDoc map[string]any
				neighDoc map[string]any
				homeDoc  map[string]any
				wg       sync.WaitGroup
			)
			wg.Add(4)
			go func() {
				defer wg.Done()
				if upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v02/runtime-migration", twistTimeout); upErr == nil && upCode == http.StatusOK && upDoc != nil {
					rmDoc = upDoc
				}
			}()
			go func() {
				defer wg.Done()
				if upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/world", twistTimeout); upErr == nil && upCode == http.StatusOK && upDoc != nil {
					worldDoc = upDoc
				}
			}()
			go func() {
				defer wg.Done()
				if upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/v04/neighborhood", twistTimeout); upErr == nil && upCode == http.StatusOK && upDoc != nil {
					neighDoc = upDoc
				}
			}()
			go func() {
				defer wg.Done()
				if upDoc, upCode, upErr := d.phoneGetJSON("/api/phone/home/window", twistTimeout); upErr == nil && upCode == http.StatusOK && upDoc != nil {
					homeDoc = upDoc
				}
			}()
			wg.Wait()

			if liveReceipt := extractPlainChineseReceipt(rmDoc); liveReceipt != "" {
				receipt = liveReceipt
			} else {
				receipt = "真实度回执读取超时，请稍后再试"
			}
			worldData := extractStageDataMap(worldDoc)
			neighData := extractStageDataMap(neighDoc)
			homeData := extractStageDataMap(homeDoc)
			if neighData != nil {
				neighData = scrubPartnerV04Neighborhood(neighData)
				neighData, _ = scrubPartnerSubjectPrivacyDeep(neighData).(map[string]any)
				neighData, _ = scrubStageExtraPrivacy(neighData).(map[string]any)
			}
			liveWeather := stageStr(neighData, "weather")
			if liveWeather == "" {
				liveWeather = stageStr(worldData, "weather")
			}
			seasonPulse = resolveStageSeasonPulse(now, neighData, liveWeather)
			if idx, ok := stageInt(stageMap(seasonPulse, "solar_term"), "solar_term_idx"); ok {
				solarIdx = idx
			}
			weatherIdx = shortwaveWeatherIdxGo(liveWeather, now.Day())
			callsign = computeShortwaveCallsignGo(1, solarIdx, weatherIdx, now.Hour()%6)
			streetScene = deriveLiveStreetSceneCN(worldData, neighData, homeData)
			dinerChalkboard = deriveLiveDinerChalkboard(worldData, neighData, homeData)
		}

		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"lunar_phase": map[string]any{
				"cycle":                math.Round(cycle*1000) / 1000,
				"floor_moonbeam_night": now.Hour() >= 20 || now.Hour() < 5,
			},
			"season_solar":       seasonPulse,
			"diner_chalkboard":   dinerChalkboard,
			"street_scene_cn":    streetScene,
			"shortwave_callsign": callsign,
			"scorecard_receipt":  receipt,
			"ink_dial_mode":      dial,
			"llm_calls":          0,
		})
		return
	}
	if r.Method != http.MethodPost {
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "reason": "METHOD_NOT_ALLOWED"})
		return
	}
	var req struct {
		Action         string `json:"action"`
		DrawnOption    string `json:"drawn_option"`
		OtherOption    string `json:"other_option"`
		UserToreTicket bool   `json:"user_tore_ticket"`
		SvgText        string `json:"svg_text"`
		Mode           string `json:"mode"`
		Callsign       string `json:"callsign"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<17)).Decode(&req); err != nil {
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_JSON"})
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "paper_lot":
		drawnOpt := strings.TrimSpace(req.DrawnOption)
		otherOpt := strings.TrimSpace(req.OtherOption)
		chosen := drawnOpt
		mode := "ACCEPTED_LOT"
		if req.UserToreTicket {
			chosen = otherOpt
			mode = "TORN_TICKET_TRUE_WISH"
		}
		recorded := appendV05PaperLotLog(v05PaperLotEntry{
			DrawnOption:    drawnOpt,
			OtherOption:    otherOpt,
			Chosen:         chosen,
			Mode:           mode,
			UserToreTicket: req.UserToreTicket,
			DrawnAt:        time.Now().Format(time.RFC3339),
		})
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"chosen":   chosen,
			"mode":     mode,
			"recorded": recorded,
		})
	case "validate_svg_skin":
		ok, reason := validateSVGRoomSkinGo(req.SvgText)
		writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": ok, "valid": ok, "reason": reason})
	case "set_ink_dial":
		m := strings.TrimSpace(req.Mode)
		if !isValidV05InkDialMode(m) {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "INVALID_INK_DIAL"})
			return
		}
		_ = saveV05InkDialMode(m)
		budgetMode := "DORMANT_NO_COGNITION"
		switch m {
		case "micro_amber":
			budgetMode = "LOW_BUDGET_CONSERVATION"
		case "local_small_model":
			budgetMode = "NORMAL"
		}
		budgetSynced := false
		if d != nil && portOpen(d.cfg.DayPort) {
			if upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON("/api/phone/v02/runtime-migration", map[string]any{
				"action":        "set_budget_mode",
				"mode":          budgetMode,
				"operation_key": mintOpKey("desk-v05dial"),
			}, 2*time.Second); upErr == nil && upCode == http.StatusOK && upDoc != nil && upDoc["ok"] == true {
				budgetSynced = true
			}
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"ink_dial_mode": m,
			"budget_mode":   budgetMode,
			"budget_synced": budgetSynced,
		})
	case "decode_callsign":
		dec, ok := decodeShortwaveCallsignGo(req.Callsign)
		if !ok {
			writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "CALLSIGN_CRC_OR_FORMAT_ERROR"})
			return
		}
		writePartnerV07JSON(w, http.StatusOK, map[string]any{"ok": true, "decoded": dec})
	default:
		writePartnerV07JSON(w, http.StatusBadRequest, map[string]any{"ok": false, "reason": "UNKNOWN_ACTION"})
	}
}
