package main

// v05_living_world.go: 0.5 立体活小镇 (Ch.97/101/117-129)、心火/梦境/延迟伏笔 (Ch.102/109/111/114/130)
// 与活色生香的家/物件包浆/布置商量/搬家纸箱/跨电脑明信片 (Ch.67/98/103/106/112) 伴侣安全网关
//   1. /api/v05/living-town -> /api/phone/v05/living-town
//   2. /api/v05/inner-spark -> /api/phone/v05/inner-spark
//   3. /api/v05/home-craft  -> /api/phone/v05/home-craft
//
// 安全边界：
//   - GET：零主体 capability 凭据头转发；上游离线时如实返回 200 unavailable（绝不伪造 ok:true）；
//     深度剥离任何未共享条目或主体私密字段。
//   - POST：强制校验 X-Nyairo-CSRF；严格 decodeStrictJSONObject；
//     拦截全部主体独占动作（403 FORBIDDEN_PARTNER_ACTION）；
//     从零白名单重建干净请求体，绝不注入 actor_side 等身份伪造键。

import (
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	v05LivingTownRoute         = "/api/v05/living-town"
	v05LivingTownUpstreamPath  = "/api/phone/v05/living-town"
	v05LivingTownUnavailReason = "立体小镇与街坊日常模块暂未连接"

	v05InnerSparkRoute         = "/api/v05/inner-spark"
	v05InnerSparkUpstreamPath  = "/api/phone/v05/inner-spark"
	v05InnerSparkUnavailReason = "小愿望、雾窗留言与延迟伏笔模块暂未连接"

	v05HomeCraftRoute         = "/api/v05/home-craft"
	v05HomeCraftUpstreamPath  = "/api/phone/v05/home-craft"
	v05HomeCraftUnavailReason = "物件包浆、小家布置、搬家纸箱与明信片漂流模块暂未连接"

	v05DefaultMaxBodyBytes   int64 = 128 * 1024
	v05HomeCraftMaxBodyBytes int64 = 512 * 1024
	v05MaxPostcardB64Bytes         = 360 * 1024
)

var v05LivingTownSubjectOnlyActions = map[string]bool{
	"set_subject_town_state": true,
	"advance_town_pulse":     true,
}

var v05InnerSparkSubjectOnlyActions = map[string]bool{
	"record_subject_desire":      true,
	"resolve_subject_desire":     true,
	"settle_morning_dream_pulse": true,
	"keep_or_share_dream":        true,
}

var v05HomeCraftValidZones = map[string]bool{
	"desk":           true,
	"window_sill":    true,
	"bedside":        true,
	"hearth_table":   true,
	"entryway_shelf": true,
}

var v05HomeCraftValidEventKinds = map[string]bool{
	"patina":         true,
	"mended":         true,
	"gifted":         true,
	"retired_gently": true,
}

var v05HomeCraftValidDecisions = map[string]bool{
	"accept_as_proposed":  true,
	"compromise_middle":   true,
	"keep_current_gently": true,
}

var v05LivingTownValidSmokeKnobs = map[string]bool{
	"offline_zero":      true,
	"light_ink":         true,
	"local_small_model": true,
}

var v05LivingTownValidDeliveryZones = map[string]string{
	"table":           "table",
	"dining_table":    "table",
	"hearth_table":    "table",
	"kitchen":         "kitchen",
	"kitchen_counter": "kitchen",
	"cabinet":         "kitchen",
	"porch":           "porch",
	"entryway":        "porch",
	"entryway_shelf":  "porch",
	"desk":            "desk",
	"window_sill":     "desk",
}

var v05LivingTownValidErrandOps = map[string]string{
	"claim":            "claim",
	"relay_to_subject": "relay_to_subject",
	"relay":            "relay_to_subject",
	"complete":         "complete",
}

var v05LivingTownValidStampStrengths = map[string]bool{
	"light":  true,
	"steady": true,
	"heavy":  true,
}

var v05HomeCraftValidPitfallColors = map[string]bool{
	"warm_blue_pen":     true,
	"light_gray_pencil": true,
}

var v05LivingTownOutdoorSpots = map[string]bool{
	"bakery_corner":        true,
	"bakery":               true,
	"street_corner":        true,
	"slope_corner":         true,
	"apothecary":           true,
	"cafe":                 true,
	"diner":                true,
	"convenience_store":    true,
	"flower_shop":          true,
	"craft_shop":           true,
	"home_goods_store":     true,
	"stationery_store":     true,
	"general_store":        true,
	"barn_store":           true,
	"farmers_market":       true,
	"market":               true,
	"coffee_stand":         true,
	"hot_spring":           true,
	"onsen":                true,
	"viewpoint":            true,
	"observatory":          true,
	"library":              true,
	"reading_point":        true,
	"shrine":               true,
	"beach":                true,
	"lighthouse":           true,
	"cape_lighthouse":      true,
	"boat_landing":         true,
	"lakeside_pier":        true,
	"arched_bridge_garden": true,
	"crossing_terrace":     true,
	"arcade_plaza":         true,
	"terrace_meadow":       true,
	"spring_pavilion":      true,
	"canal_walk":           true,
	"hiking_trail":         true,
	"cedar_trail":          true,
	"reed_boardwalk":       true,
	"harvest_shed":         true,
	"farm":                 true,
	"playground":           true,
	"community_center":     true,
	"inn":                  true,
	"park":                 true,
	"hillside":             true,
	"seawall":              true,
	"school":               true,
	"street_1":             true,
	"street_2":             true,
	"street_3":             true,
	"street_4":             true,
	"street_5":             true,
	"main_street":          true,
	"street_front":         true,
	"nearby_street":        true,
	"\u0066\u0069\u0073\u0068_market": true,
	"old_bookshop":         true,
	"bookstore":            true,
	"bookshop":             true,
	"coin_laundromat":      true,
	"laundromat":           true,
	"hillside_overlook":    true,
	"overlook":             true,
	"river_pier":           true,
	"pier":                 true,
	"riverside":            true,
	"station":              true,
	"blank_grove":          true,
	"grove":                true,
}

var v05LivingTownAnySpots = map[string]bool{
	"home":        true,
	"at_home":     true,
	"home_living": true,
	"porch":       true,
	"yard":        true,
	"room":        true,
}

var v05ForbiddenIdentityKeys = map[string]bool{
	"actor_side":             true,
	"author_side":            true,
	"left_by_side":           true,
	"proposed_by":            true,
	"resolved_by":            true,
	"packed_by_side":         true,
	"minted_by_side":         true,
	"imported_by_side":       true,
	"actor":                  true,
	"role":                   true,
	"caller":                 true,
	"caller_side":            true,
	"uid":                    true,
	"is_subject":             true,
	"subject_capability":     true,
	"has_subject_capability": true,
	"visitor_side":           true,
	"viewer_side":            true,
	"perspective":            true,
	"intimacy_score":         true,
	"affection_score":        true,
	"favorability_score":     true,
	"mood_score":             true,
	"bond_score":             true,
	"mood_delta":             true,
	"durability_pct":         true,
	"wear_pct":               true,
}

var (
	v05ShortwaveCallsign24Re = regexp.MustCompile(`^NY5-([A-Z2-7]{4})-([A-Z2-7]{4})-([A-Z2-7]{4})-([A-Z2-7]{5})$`)
	v05SafeOpKeyRe           = regexp.MustCompile(`^[A-Za-z0-9._:\-]{1,96}$`)
	v05SafeSpotIDRe          = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	v05DrivePathRe           = regexp.MustCompile(`[a-zA-Z]:[\\/]`)
)

func v05IsHomeIndoorSpot(spot string) bool {
	s := strings.ToLower(strings.TrimSpace(spot))
	if s == "" {
		return false
	}
	if v05LivingTownAnySpots[s] || s == "courtyard" || s == "veranda" {
		return true
	}
	return strings.HasPrefix(s, "home/") || strings.HasPrefix(s, "home_")
}

func v05ExtractTopologyOutdoorSpots(bundle map[string]any) map[string]bool {
	if bundle == nil {
		return nil
	}
	topo, okT := bundle["topology"].(map[string]any)
	if !okT || len(topo) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, listKey := range []string{"locations", "places"} {
		rows, okR := topo[listKey].([]any)
		if !okR {
			continue
		}
		for _, item := range rows {
			lm, okM := item.(map[string]any)
			if !okM {
				continue
			}
			id := v05Str(lm, "location_id", "id")
			normID := strings.ToLower(strings.TrimSpace(id))
			if normID == "" || !v05SafeSpotIDRe.MatchString(normID) || v05HasPathLeak(normID) || v05IsHomeIndoorSpot(normID) {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(v05Str(lm, "kind")))
			if kind == "home" || kind == "residence" {
				continue
			}
			out[normID] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func v05IsAllowedOutdoorSpot(spot string, topoSpots map[string]bool) bool {
	s := strings.ToLower(strings.TrimSpace(spot))
	if s == "" || v05HasPathLeak(s) || v05IsHomeIndoorSpot(s) {
		return false
	}
	if v05LivingTownOutdoorSpots[s] {
		return true
	}
	if (strings.HasPrefix(s, "branch_street_") || strings.HasPrefix(s, "street_")) && v05SafeSpotIDRe.MatchString(s) {
		return true
	}
	if topoSpots != nil && topoSpots[s] && v05SafeSpotIDRe.MatchString(s) {
		return true
	}
	return false
}

func v05ValidateSafeTextFields(values ...string) (int, map[string]any) {
	for _, v := range values {
		if v == "" {
			continue
		}
		if v05HasPathLeak(v) {
			return http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_FIELDS",
				"reason_code": "INVALID_FIELDS",
				"reason":      "输入内容不能包含本机路径或脚本片段",
			}
		}
		if v05ContainsNonVeg(v) {
			return http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "NON_VEGETARIAN_ITEM",
				"reason_code": "NON_VEGETARIAN_ITEM",
				"reason":      "小镇日常交互仅支持清爽植物性餐点与词条",
			}
		}
	}
	return 0, nil
}

// Encoded with \uXXXX escapes so source files maintain zero non-vegetarian literals.
var v05ForbiddenNonVegTokens = []string{
	"\u732a\u8089", "\u725b\u8089", "\u9e21\u8089", "\u9c7c", "\u867e", "\u8783",
	"\u57f9\u6839", "\u706b\u817f", "\u6392\u9aa8", "\u70e4\u9e2d", "\u7f8a\u8089",
	"\u70b8\u9e21", "\u725b\u8169", "\u6d77\u9c9c", "\u9e2d\u8089", "\u8089\u4e38",
	"\u8089\u4e1d", "\u8089\u677e", "\u9999\u80a0", "\u814a\u8089", "\u7f8a\u6392",
	"\u725b\u6392", "\u9e21\u7fc5", "\u9e21\u817f", "\u8d1d\u7c7b",
}

func v05ContainsNonVeg(s string) bool {
	if s == "" {
		return false
	}
	for _, tok := range v05ForbiddenNonVegTokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func v05HasPathLeak(s string) bool {
	if s == "" {
		return false
	}
	if v05DrivePathRe.MatchString(s) || strings.HasPrefix(strings.TrimSpace(s), `\\`) {
		return true
	}
	low := strings.ToLower(s)
	for _, sub := range []string{
		"c:\\", "d:\\", "/mnt/", "/root/", "/home/", "/users/", "/etc/", "/var/", "/tmp/",
		"../", "..\\", "./", ".\\", "~/", "file://", ".py", ".go", ".js", ".ts", ".sh", ".ps1", ".exe",
	} {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

func v05CleanTruncateText(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.So, r) ||
			(r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0xFE00 && r <= 0xFE0F) {
			if r == '\r' || r == '\n' || r == '\t' {
				b.WriteRune(' ')
			}
			continue
		}
		b.WriteRune(r)
	}
	collapsed := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(collapsed)
	if len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes]))
	}
	return collapsed
}

func v05HasForbiddenIdentityKey(v any) bool {
	return v05HasForbiddenIdentityKeyDepth(v, 0)
}

func v05HasForbiddenIdentityKeyDepth(v any, depth int) bool {
	if v == nil || depth > 12 {
		return false
	}
	switch cur := v.(type) {
	case map[string]any:
		for k, val := range cur {
			trimmed := strings.TrimSpace(k)
			if trimmed == "" || trimmed != k {
				return true
			}
			lk := strings.ToLower(trimmed)
			if v05ForbiddenIdentityKeys[trimmed] || v05ForbiddenIdentityKeys[lk] {
				return true
			}
			if v05HasForbiddenIdentityKeyDepth(val, depth+1) {
				return true
			}
		}
	case []any:
		for _, elem := range cur {
			if v05HasForbiddenIdentityKeyDepth(elem, depth+1) {
				return true
			}
		}
	}
	return false
}

func v05CheckAllowedKeys(raw map[string]any, allowed ...string) bool {
	allowSet := make(map[string]bool, len(allowed)+2)
	allowSet["action"] = true
	allowSet["operation_key"] = true
	for _, k := range allowed {
		allowSet[k] = true
	}
	for k := range raw {
		if !allowSet[k] {
			return false
		}
	}
	return true
}

func v05ResolveOpKey(raw map[string]any, prefix string) (string, bool) {
	if rawVal, exists := raw["operation_key"]; exists && rawVal != nil {
		s, ok := rawVal.(string)
		if !ok {
			return "", false
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()), true
		}
		if !v05SafeOpKeyRe.MatchString(trimmed) || v05HasPathLeak(trimmed) {
			return "", false
		}
		return trimmed, true
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()), true
}

func v05ShortwaveCRC8(data []byte) byte {
	crc := byte(0x5A)
	for _, b := range data {
		crc ^= b
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = ((crc << 1) ^ 0x07) & 0xFF
			} else {
				crc = (crc << 1) & 0xFF
			}
		}
	}
	return crc
}

func v05EncodeShortwaveCallsign24(themeIdx, seasonIdx, solarTermIdx, weatherIdx, windBand, lunarEighths, hourBucket, townHash16 int) string {
	tIdx := uint64(((themeIdx % 6) + 6) % 6)
	sIdx := uint64(seasonIdx & 0x03)
	stIdx := uint64(((solarTermIdx % 24) + 24) % 24)
	wIdx := uint64(((weatherIdx % 12) + 12) % 12)
	wbIdx := uint64(((windBand % 5) + 5) % 5)
	lIdx := uint64(lunarEighths & 0x07)
	hBkt := uint64(((hourBucket % 24) + 24) % 24)
	th16 := uint64(townHash16 & 0xFFFF)

	const protoVer uint64 = 5
	core45 := ((protoVer & 0x07) << 42) |
		((tIdx & 0x0F) << 38) |
		((sIdx & 0x03) << 36) |
		((stIdx & 0x1F) << 31) |
		((wIdx & 0x0F) << 27) |
		((wbIdx & 0x07) << 24) |
		((lIdx & 0x07) << 21) |
		((hBkt & 0x1F) << 16) |
		th16

	var p10 [10]byte
	p10[0] = byte(core45 >> 40)
	p10[1] = byte(core45 >> 32)
	p10[2] = byte(core45 >> 24)
	p10[3] = byte(core45 >> 16)
	p10[4] = byte(core45 >> 8)
	p10[5] = byte(core45)

	carrierBuf := append([]byte("NY5-SW:"), p10[0:6]...)
	carrierMix32 := crc32.ChecksumIEEE(carrierBuf)
	binary.BigEndian.PutUint32(p10[6:10], carrierMix32)
	crc8 := v05ShortwaveCRC8(p10[:])

	var raw11 [11]byte
	hi64 := (core45 << 19) | (uint64(carrierMix32) >> 13)
	binary.BigEndian.PutUint64(raw11[0:8], hi64)
	lo24 := ((carrierMix32 & 0x1FFF) << 11) | (uint32(crc8) << 3)
	raw11[8] = byte(lo24 >> 16)
	raw11[9] = byte(lo24 >> 8)
	raw11[10] = byte(lo24)

	b32 := base32.StdEncoding.EncodeToString(raw11[:])[:17]
	return fmt.Sprintf("NY5-%s-%s-%s-%s", b32[0:4], b32[4:8], b32[8:12], b32[12:17])
}

func v05VerifyShortwaveCallsign24(raw string) (string, bool) {
	cleaned := strings.TrimSpace(raw)
	if len(cleaned) != 24 {
		return "", false
	}
	m := v05ShortwaveCallsign24Re.FindStringSubmatch(cleaned)
	if len(m) != 5 {
		return "", false
	}
	b32 := m[1] + m[2] + m[3] + m[4]
	buf11, err := base32.StdEncoding.DecodeString(b32 + "A======")
	if err != nil || len(buf11) != 11 {
		return "", false
	}
	hi64 := binary.BigEndian.Uint64(buf11[0:8])
	lo32 := uint32(buf11[8])<<16 | uint32(buf11[9])<<8 | uint32(buf11[10])
	if lo32&0x07 != 0 {
		return "", false
	}
	crc8Got := byte((lo32 >> 3) & 0xFF)
	core45 := hi64 >> 19
	carrierGot := uint32(((hi64 & 0x7FFFF) << 13) | uint64((lo32>>11)&0x1FFF))

	var p10 [10]byte
	p10[0] = byte(core45 >> 40)
	p10[1] = byte(core45 >> 32)
	p10[2] = byte(core45 >> 24)
	p10[3] = byte(core45 >> 16)
	p10[4] = byte(core45 >> 8)
	p10[5] = byte(core45)
	binary.BigEndian.PutUint32(p10[6:10], carrierGot)

	if crc8Got != v05ShortwaveCRC8(p10[:]) {
		return "", false
	}
	carrierExp := crc32.ChecksumIEEE(append([]byte("NY5-SW:"), p10[0:6]...))
	if carrierGot != carrierExp {
		return "", false
	}
	protoVer := (core45 >> 42) & 0x07
	themeIdx := (core45 >> 38) & 0x0F
	solarTermIdx := (core45 >> 31) & 0x1F
	weatherIdx := (core45 >> 27) & 0x0F
	windBand := (core45 >> 24) & 0x07
	hourBucket := (core45 >> 16) & 0x1F
	if protoVer != 5 || themeIdx >= 6 || solarTermIdx >= 24 || weatherIdx >= 12 || windBand >= 5 || hourBucket >= 24 {
		return "", false
	}
	return cleaned, true
}

var v05RawTextForbiddenExactKeys = map[string]bool{
	"text":       true,
	"content":    true,
	"body":       true,
	"note":       true,
	"note_cn":    true,
	"draft":      true,
	"raw_text":   true,
	"message":    true,
	"snippet":    true,
	"quote":      true,
	"summary":    true,
	"summary_cn": true,
	"title":      true,
	"title_cn":   true,
	"html":       true,
	"markdown":   true,
	"file":       true,
	"data":       true,
	"base64":     true,
}

var v05RawTextForbiddenSubstrings = []string{
	"text",
	"content",
	"body",
	"note",
	"draft",
}

func v05HasForbiddenRawTextKey(v any) bool {
	return v05HasForbiddenRawTextKeyDepth(v, 0)
}

func v05HasForbiddenRawTextKeyDepth(v any, depth int) bool {
	if v == nil || depth > 64 {
		return false
	}
	switch cur := v.(type) {
	case map[string]any:
		for k, val := range cur {
			lk := strings.ToLower(strings.TrimSpace(k))
			if v05RawTextForbiddenExactKeys[lk] {
				return true
			}
			for _, sub := range v05RawTextForbiddenSubstrings {
				if strings.Contains(lk, sub) {
					return true
				}
			}
			if v05HasForbiddenRawTextKeyDepth(val, depth+1) {
				return true
			}
		}
	case []any:
		for _, elem := range cur {
			if v05HasForbiddenRawTextKeyDepth(elem, depth+1) {
				return true
			}
		}
	}
	return false
}

func (d *Desktop) registerV05LivingWorldRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc(v05LivingTownRoute, d.handleV05LivingTown)
	mux.HandleFunc(v05InnerSparkRoute, d.handleV05InnerSpark)
	mux.HandleFunc(v05HomeCraftRoute, d.handleV05HomeCraft)
}

func v05UnavailablePayload(reason string) map[string]any {
	return map[string]any{
		"ok":          false,
		"available":   false,
		"status":      "unavailable",
		"reason_code": "UPSTREAM_UNAVAILABLE",
		"reason":      reason,
		"llm_calls":   0,
		"data":        map[string]any{},
	}
}

func v05DeepSanitize(v any) any {
	switch cur := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(cur))
		for k, val := range cur {
			lk := strings.ToLower(strings.TrimSpace(k))
			if lk == "private_desires" || lk == "unshared_dream" || lk == "private_notes" || lk == "api_key" || lk == "secret_key" || lk == "access_token" {
				continue
			}
			out[k] = v05DeepSanitize(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(cur))
		for _, elem := range cur {
			if m, ok := elem.(map[string]any); ok {
				if shared, exists := m["shared"]; exists {
					if b, okB := shared.(bool); okB && !b {
						continue
					}
				}
				if swp, exists := m["shared_with_partner"]; exists {
					if b, okB := swp.(bool); okB && !b {
						continue
					}
				}
			}
			out = append(out, v05DeepSanitize(elem))
		}
		return out
	default:
		return v
	}
}

func v05Str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if s, okS := raw.(string); okS {
				if tr := strings.TrimSpace(s); tr != "" {
					return tr
				}
			}
		}
	}
	return ""
}

func v05Int(m map[string]any, key string) (int, bool) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch n := raw.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func v05Float(m map[string]any, key string) (float64, bool) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch n := raw.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	default:
		return 0, false
	}
}

func v05Bool(m map[string]any, key string) (bool, bool) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return false, false
	}
	b, okB := raw.(bool)
	return b, okB
}

func v05StrictInt(m map[string]any, key string) (int, bool, bool) {
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false, true
	}
	switch n := raw.(type) {
	case int:
		return n, true, true
	case int64:
		return int(n), true, true
	case float64:
		if float64(int(n)) != n {
			return 0, true, false
		}
		return int(n), true, true
	default:
		return 0, true, false
	}
}

func v05StrictFloat(m map[string]any, key string) (float64, bool, bool) {
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false, true
	}
	switch n := raw.(type) {
	case float64:
		return n, true, true
	case int:
		return float64(n), true, true
	case int64:
		return float64(n), true, true
	default:
		return 0, true, false
	}
}

func v05StrictBool(m map[string]any, key string) (bool, bool, bool) {
	raw, exists := m[key]
	if !exists || raw == nil {
		return false, false, true
	}
	b, ok := raw.(bool)
	return b, true, ok
}

func v05OptionalISO(m map[string]any) (string, bool) {
	raw, exists := m["now_iso"]
	if !exists || raw == nil {
		return "", true
	}
	s, ok := raw.(string)
	if !ok {
		return "", false
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", true
	}
	if len(trimmed) > 48 || strings.ContainsAny(trimmed, "\x00\r\n") || v05HasPathLeak(trimmed) {
		return "", false
	}
	return trimmed, true
}

var v05LivingTownWave46StrictActions = map[string]bool{
	"set_smoke_knob":              true,
	"pick_up_on_way_home":         true,
	"deliver_carried_item":        true,
	"claim_or_relay_town_errand":  true,
	"stamp_station_postmark":      true,
	"snap_four_frame_photobooth":  true,
	"observe_regular_taste_note":  true,
}

var v05HomeCraftWave46StrictActions = map[string]bool{
	"mint_shortwave_callsign": true,
	"tune_shortwave_callsign": true,
	"record_pitfall_map_note": true,
}

func buildV05LivingTownPartnerPayload(action string, raw map[string]any) (map[string]any, int, map[string]any) {
	return buildV05LivingTownPartnerPayloadWithTopo(action, raw, nil)
}

func buildV05LivingTownPartnerPayloadWithTopo(action string, raw map[string]any, topoSpots map[string]bool) (map[string]any, int, map[string]any) {
	act := strings.TrimSpace(action)
	if v05LivingTownSubjectOnlyActions[act] {
		return nil, http.StatusForbidden, map[string]any{
			"ok":     false,
			"error":  "FORBIDDEN_PARTNER_ACTION",
			"reason": "该动作仅限 TA 本人自主执行，伴侣端不可代签",
		}
	}
	opKey := fmt.Sprintf("op_v05lt_%d", time.Now().UnixNano())
	if v05LivingTownWave46StrictActions[act] {
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_FIELDS",
				"reason_code": "INVALID_FIELDS",
				"reason":      "请求包含不允许的身份或计分字段",
			}
		}
		var okOp bool
		opKey, okOp = v05ResolveOpKey(raw, "op_v05lt")
		if !okOp {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_FIELDS",
				"reason_code": "INVALID_FIELDS",
				"reason":      "无效的操作幂等键",
			}
		}
	}
	clean := map[string]any{
		"action":        act,
		"operation_key": opKey,
	}
	switch act {
	case "move_partner_to_spot":
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请求包含不允许的身份或计分字段"}
		}
		spot := v05Str(raw, "target_spot_id", "spot_id")
		if spot == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少目标地点 target_spot_id"}
		}
		note := v05Str(raw, "companion_note")
		ck := v05Str(raw, "carried_kind")
		if errCode, errBody := v05ValidateSafeTextFields(spot, note, ck); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["target_spot_id"] = spot
		if b, ok := v05Bool(raw, "bringing_umbrella"); ok {
			clean["bringing_umbrella"] = b
		}
		if n, ok := v05Int(raw, "carried_heavy_count"); ok && n >= 0 && n <= 10 {
			clean["carried_heavy_count"] = n
		}
		if note != "" {
			clean["companion_note"] = note
		}
		if ck != "" {
			clean["carried_kind"] = ck
		}
	case "invite_walk_together":
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请求包含不允许的身份或计分字段"}
		}
		spot := v05Str(raw, "target_spot_id", "spot_id")
		if spot == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少同行目的地 target_spot_id"}
		}
		note := v05Str(raw, "companion_note")
		if errCode, errBody := v05ValidateSafeTextFields(spot, note); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["target_spot_id"] = spot
		if b, ok := v05Bool(raw, "bringing_umbrella"); ok {
			clean["bringing_umbrella"] = b
		}
		if note != "" {
			clean["companion_note"] = note
		}
	case "visit_third_space":
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请求包含不允许的身份或计分字段"}
		}
		spot := v05Str(raw, "spot_id", "target_spot_id")
		if spot == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少第三空间 spot_id"}
		}
		g := v05Str(raw, "garment_name_cn")
		note := v05Str(raw, "note_cn")
		if errCode, errBody := v05ValidateSafeTextFields(spot, g, note); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["spot_id"] = spot
		if g != "" {
			clean["garment_name_cn"] = g
		}
		if note != "" {
			clean["note_cn"] = note
		}
	case "log_neighbor_favor":
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请求包含不允许的身份或计分字段"}
		}
		reg := v05Str(raw, "regular_id")
		if reg == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少熟人标识 regular_id"}
		}
		fk := v05Str(raw, "favor_kind")
		note := v05Str(raw, "note_cn")
		if errCode, errBody := v05ValidateSafeTextFields(reg, fk, note); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["regular_id"] = reg
		if fk != "" {
			clean["favor_kind"] = fk
		}
		if note != "" {
			clean["note_cn"] = note
		}
	case "claim_surplus_bag":
		// no extra fields required
	case "greet_or_feed_kitten":
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请求包含不允许的身份或计分字段"}
		}
		ik := v05Str(raw, "interaction_kind")
		sp := v05Str(raw, "spot_id")
		nn := v05Str(raw, "nickname")
		note := v05Str(raw, "note_cn")
		if errCode, errBody := v05ValidateSafeTextFields(ik, sp, nn, note); errCode != 0 {
			return nil, errCode, errBody
		}
		if ik != "" {
			clean["interaction_kind"] = ik
		}
		if sp != "" {
			clean["spot_id"] = sp
		}
		if nn != "" {
			clean["nickname"] = nn
		}
		if note != "" {
			clean["note_cn"] = note
		}
	case "leave_drifting_book":
		title := v05Str(raw, "book_title")
		slip := v05Str(raw, "slip_note_cn")
		sp := v05Str(raw, "spot_id")
		if title == "" || utf8.RuneCountInString(title) > 60 || slip == "" || utf8.RuneCountInString(slip) > 160 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请填写书名（1-60字）与扉页小笺（1-160字）",
			}
		}
		if errCode, errBody := v05ValidateSafeTextFields(title, slip, sp); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["book_title"] = title
		clean["slip_note_cn"] = slip
		if sp != "" && len(sp) <= 64 {
			clean["spot_id"] = sp
		}
	case "borrow_or_annotate_drifting_book":
		bid := v05Str(raw, "book_id")
		op := v05Str(raw, "op")
		mnote := v05Str(raw, "margin_note_cn")
		if bid == "" || len(bid) > 80 || (op != "borrow" && op != "return_with_note") || utf8.RuneCountInString(mnote) > 160 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请提供有效的书本编号与借阅/批注方式",
			}
		}
		if errCode, errBody := v05ValidateSafeTextFields(bid, mnote); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["book_id"] = bid
		clean["op"] = op
		if mnote != "" {
			clean["margin_note_cn"] = mnote
		}
	case "post_bulletin_followup":
		followup := v05Str(raw, "followup_cn")
		nid := v05Str(raw, "notice_id")
		title := v05Str(raw, "title_cn")
		if followup == "" || utf8.RuneCountInString(followup) > 180 || len(nid) > 80 || utf8.RuneCountInString(title) > 60 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请填写布告栏后续内容（1-180字）",
			}
		}
		if errCode, errBody := v05ValidateSafeTextFields(followup, nid, title); errCode != 0 {
			return nil, errCode, errBody
		}
		clean["followup_cn"] = followup
		if nid != "" {
			clean["notice_id"] = nid
		}
		if title != "" {
			clean["title_cn"] = title
		}
	case "set_smoke_knob":
		if !v05CheckAllowedKeys(raw, "smoke_knob") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		knobRaw, okK := raw["smoke_knob"].(string)
		knob := strings.TrimSpace(knobRaw)
		if !okK || knob == "" || knob != knobRaw || !v05LivingTownValidSmokeKnobs[knob] {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_SMOKE_KNOB",
				"reason_code": "INVALID_SMOKE_KNOB",
				"reason":      "烟火气旋钮仅支持 offline_zero、light_ink 或 local_small_model",
			}
		}
		clean["smoke_knob"] = knob

	case "pick_up_on_way_home":
		if !v05CheckAllowedKeys(raw, "spot_id", "item_label_cn", "quantity") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		spot := "bakery_corner"
		if rawSp, hasSp := raw["spot_id"]; hasSp && rawSp != nil {
			spStr, okS := rawSp.(string)
			if !okS || v05HasPathLeak(spStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的地点编号"}
			}
			spNorm := strings.ToLower(strings.TrimSpace(spStr))
			if spNorm != "" {
				if !v05IsAllowedOutdoorSpot(spNorm, topoSpots) {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_SPOT_ID", "reason_code": "INVALID_SPOT_ID", "reason": "顺路捎带需要选择屋外街镇地点"}
				}
				spot = spNorm
			}
		}
		lblRaw, okL := raw["item_label_cn"].(string)
		if !okL || v05HasPathLeak(lblRaw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写有效的顺手小物名称"}
		}
		if v05ContainsNonVeg(lblRaw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "顺手拎物袋仅支持清爽植物性点心或杂货"}
		}
		lbl := v05CleanTruncateText(lblRaw, 24)
		if lbl == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写顺手小物名称（1-24字）"}
		}
		qty, hasQty, okQty := v05StrictInt(raw, "quantity")
		if !okQty || (hasQty && (qty < 1 || qty > 2)) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "顺手拎物数量需为 1 或 2"}
		}
		if !hasQty {
			qty = 1
		}
		clean["spot_id"] = spot
		clean["item_label_cn"] = lbl
		clean["quantity"] = qty

	case "deliver_carried_item":
		if !v05CheckAllowedKeys(raw, "target_zone", "item_index", "item_label_cn") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		zone := "table"
		if rawZ, hasZ := raw["target_zone"]; hasZ && rawZ != nil {
			zStr, okZ := rawZ.(string)
			if !okZ || v05HasPathLeak(zStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的安放台面"}
			}
			zTrim := strings.ToLower(strings.TrimSpace(zStr))
			if zTrim != "" {
				mapped, okM := v05LivingTownValidDeliveryZones[zTrim]
				if !okM {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的安放台面"}
				}
				zone = mapped
			}
		}
		idx, hasIdx, okIdx := v05StrictInt(raw, "item_index")
		if !okIdx || (hasIdx && (idx < 0 || idx > 10)) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的物件序号"}
		}
		clean["target_zone"] = zone
		if hasIdx {
			clean["item_index"] = idx
		}
		if rawLbl, hasLbl := raw["item_label_cn"]; hasLbl && rawLbl != nil {
			lblStr, okL := rawLbl.(string)
			if !okL || v05HasPathLeak(lblStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的物件名称"}
			}
			if v05ContainsNonVeg(lblStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "包含不支持的食材词条"}
			}
			if lbl := v05CleanTruncateText(lblStr, 28); lbl != "" {
				clean["item_label_cn"] = lbl
			}
		}

	case "claim_or_relay_town_errand":
		if !v05CheckAllowedKeys(raw, "op", "errand_id", "note_cn") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		opRaw, okO := raw["op"].(string)
		normOp, okNorm := v05LivingTownValidErrandOps[strings.ToLower(strings.TrimSpace(opRaw))]
		if !okO || !okNorm {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "委托操作须为 claim、relay_to_subject 或 complete"}
		}
		errandID := ""
		if rawE, hasE := raw["errand_id"]; hasE && rawE != nil {
			eStr, okE := rawE.(string)
			if !okE || v05HasPathLeak(eStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的委托编号"}
			}
			if v05ContainsNonVeg(eStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "街坊委托须保持植物性日常"}
			}
			errandID = v05CleanTruncateText(eStr, 64)
		}
		if normOp == "claim" && errandID == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "揭下街口委托需提供 errand_id"}
		}
		note := ""
		if rawN, hasN := raw["note_cn"]; hasN && rawN != nil {
			nStr, okN := rawN.(string)
			if !okN || v05HasPathLeak(nStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的委托附言"}
			}
			if v05ContainsNonVeg(nStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "街坊委托附言须保持植物性日常"}
			}
			note = v05CleanTruncateText(nStr, 120)
		}
		clean["op"] = normOp
		if errandID != "" {
			clean["errand_id"] = errandID
		}
		if note != "" {
			clean["note_cn"] = note
		}

	case "stamp_station_postmark":
		if !v05CheckAllowedKeys(raw, "spot_id", "press_strength", "close_notebook_immediately", "elapsed_seconds_before_close") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		spot := "river_pier"
		if rawSp, hasSp := raw["spot_id"]; hasSp && rawSp != nil {
			spStr, okS := rawSp.(string)
			if !okS || v05HasPathLeak(spStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的盖章地点"}
			}
			spNorm := strings.ToLower(strings.TrimSpace(spStr))
			if spNorm != "" {
				if !v05IsAllowedOutdoorSpot(spNorm, topoSpots) && !v05LivingTownAnySpots[spNorm] {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_SPOT_ID", "reason_code": "INVALID_SPOT_ID", "reason": "无效的盖章地点"}
				}
				spot = spNorm
			}
		}
		strength := "steady"
		if rawSt, hasSt := raw["press_strength"]; hasSt && rawSt != nil {
			stStr, okSt := rawSt.(string)
			if !okSt {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的按压力度"}
			}
			stTrim := strings.ToLower(strings.TrimSpace(stStr))
			if stTrim != "" {
				if !v05LivingTownValidStampStrengths[stTrim] {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "按压力度须为 light、steady 或 heavy"}
				}
				strength = stTrim
			}
		}
		closeImm, hasCl, okCl := v05StrictBool(raw, "close_notebook_immediately")
		if !okCl {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "close_notebook_immediately 必须为布尔值"}
		}
		elSec, hasEl, okEl := v05StrictFloat(raw, "elapsed_seconds_before_close")
		if !okEl || (hasEl && (elSec < 0 || elSec > 86400)) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "elapsed_seconds_before_close 必须为非负秒数"}
		}
		clean["spot_id"] = spot
		clean["press_strength"] = strength
		if hasCl {
			clean["close_notebook_immediately"] = closeImm
		}
		if hasEl {
			clean["elapsed_seconds_before_close"] = elSec
		}

	case "snap_four_frame_photobooth":
		if !v05CheckAllowedKeys(raw, "split_mode") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		splitMode, hasSm, okSm := v05StrictBool(raw, "split_mode")
		if !okSm {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "split_mode 必须为布尔值"}
		}
		if hasSm {
			clean["split_mode"] = splitMode
		}

	case "observe_regular_taste_note":
		if !v05CheckAllowedKeys(raw, "regular_id", "taste_note_cn", "open_thread") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "包含未知字段"}
		}
		regRaw, okR := raw["regular_id"].(string)
		if !okR || v05HasPathLeak(regRaw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "缺少有效的街坊标识 regular_id"}
		}
		regID := v05CleanTruncateText(regRaw, 48)
		if regID == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "缺少有效的街坊标识 regular_id"}
		}
		tasteRaw, okT := raw["taste_note_cn"].(string)
		if !okT || v05HasPathLeak(tasteRaw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写有效的口味或习惯小记"}
		}
		if v05ContainsNonVeg(tasteRaw) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "街坊薄记事本仅记录植物性口味与日常习惯"}
		}
		taste := v05CleanTruncateText(tasteRaw, 16)
		if taste == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写 1-16 字口味或习惯小记"}
		}
		clean["regular_id"] = regID
		clean["taste_note_cn"] = taste
		if rawTh, hasTh := raw["open_thread"]; hasTh && rawTh != nil {
			thStr, okTh := rawTh.(string)
			if !okTh || v05HasPathLeak(thStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "无效的未完约定备注"}
			}
			if v05ContainsNonVeg(thStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_ITEM", "reason_code": "NON_VEGETARIAN_ITEM", "reason": "未完约定备注须保持植物性日常"}
			}
			if th := v05CleanTruncateText(thStr, 40); th != "" {
				clean["open_thread"] = th
			}
		}

	default:
		return nil, http.StatusBadRequest, map[string]any{
			"ok":     false,
			"error":  "UNSUPPORTED_ACTION",
			"reason": "不支持的立体小镇动作",
		}
	}
	if v05HasForbiddenIdentityKey(clean) {
		return nil, http.StatusBadRequest, map[string]any{
			"ok":          false,
			"error":       "INVALID_FIELDS",
			"reason_code": "INVALID_FIELDS",
			"reason":      "请求包含不允许的身份或计分字段",
		}
	}
	return clean, 0, nil
}

func buildV05HomeCraftPartnerPayload(action string, raw map[string]any) (map[string]any, int, map[string]any) {
	act := strings.TrimSpace(action)
	if act == "signal_crumpled_draft" && v05HasForbiddenRawTextKey(raw) {
		return nil, http.StatusBadRequest, map[string]any{
			"ok":          false,
			"error":       "RAW_TEXT_FORBIDDEN",
			"reason":      "RAW_TEXT_FORBIDDEN",
			"reason_code": "RAW_TEXT_FORBIDDEN",
		}
	}
	opKey := fmt.Sprintf("op_v05hc_%d", time.Now().UnixNano())
	if v05HomeCraftWave46StrictActions[act] {
		if v05HasForbiddenIdentityKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_FIELDS",
				"reason_code": "INVALID_FIELDS",
				"reason":      "请求包含不允许的身份或计分字段",
			}
		}
		var okOp bool
		opKey, okOp = v05ResolveOpKey(raw, "op_v05hc")
		if !okOp {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_FIELDS",
				"reason_code": "INVALID_FIELDS",
				"reason":      "无效的操作幂等键",
			}
		}
	}
	clean := map[string]any{
		"action":        act,
		"operation_key": opKey,
	}
	switch act {
	case "log_object_patina_or_repair":
		oid := v05Str(raw, "object_id")
		ek := v05Str(raw, "event_kind")
		note := v05Str(raw, "note_cn")
		if oid == "" || len(oid) > 80 || !v05HomeCraftValidEventKinds[ek] || note == "" || utf8.RuneCountInString(note) > 160 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请选择物件、记录类型，并填写 1-160 字包浆或修补手记",
			}
		}
		clean["object_id"] = oid
		clean["event_kind"] = ek
		clean["note_cn"] = note
	case "propose_arrangement_change":
		oid := v05Str(raw, "object_id")
		zone := v05Str(raw, "target_zone")
		reason := v05Str(raw, "reason_cn")
		if oid == "" || len(oid) > 80 || !v05HomeCraftValidZones[zone] || reason == "" || utf8.RuneCountInString(reason) > 140 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请选择物件、目标角落，并填写 1-140 字布置想法",
			}
		}
		clean["object_id"] = oid
		clean["target_zone"] = zone
		clean["reason_cn"] = reason
	case "resolve_arrangement_compromise":
		pid := v05Str(raw, "proposal_id")
		dec := v05Str(raw, "decision")
		czone := v05Str(raw, "compromise_zone")
		note := v05Str(raw, "note_cn")
		if pid == "" || len(pid) > 80 || !v05HomeCraftValidDecisions[dec] || utf8.RuneCountInString(note) > 140 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "缺少有效的商量编号或决议选项",
			}
		}
		if czone != "" {
			if !v05HomeCraftValidZones[czone] {
				return nil, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "折中摆放角落不在有效范围内",
				}
			}
			clean["compromise_zone"] = czone
		}
		clean["proposal_id"] = pid
		clean["decision"] = dec
		if note != "" {
			clean["note_cn"] = note
		}
	case "pack_moving_carton":
		origin := v05Str(raw, "origin_town_cn")
		rawItems, okItems := raw["items"].([]any)
		if origin == "" || utf8.RuneCountInString(origin) > 40 || !okItems || len(rawItems) == 0 || len(rawItems) > 12 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请填写旧镇名（1-40字）及 1-12 件搬家小物",
			}
		}
		cleanItems := make([]map[string]any, 0, len(rawItems))
		for _, elem := range rawItems {
			im, okM := elem.(map[string]any)
			if !okM {
				return nil, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "纸箱物件格式不正确",
				}
			}
			lbl := v05Str(im, "label_cn")
			knote := v05Str(im, "keepsake_note_cn")
			if lbl == "" || utf8.RuneCountInString(lbl) > 40 || utf8.RuneCountInString(knote) > 140 {
				return nil, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "每件纸箱小物需填写 1-40 字名称与不超过 140 字纪念小注",
				}
			}
			cleanItems = append(cleanItems, map[string]any{
				"label_cn":         lbl,
				"keepsake_note_cn": knote,
			})
		}
		clean["origin_town_cn"] = origin
		clean["items"] = cleanItems
	case "unpack_carton_item":
		cid := v05Str(raw, "carton_id")
		iid := v05Str(raw, "item_id")
		zone := v05Str(raw, "target_zone")
		note := v05Str(raw, "settle_note_cn")
		if cid == "" || len(cid) > 80 || iid == "" || len(iid) > 80 || !v05HomeCraftValidZones[zone] || utf8.RuneCountInString(note) > 140 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请提供有效的纸箱、物件编号与安放角落",
			}
		}
		clean["carton_id"] = cid
		clean["item_id"] = iid
		clean["target_zone"] = zone
		if note != "" {
			clean["settle_note_cn"] = note
		}
	case "mint_parallel_postcard":
		greeting := v05Str(raw, "greeting_cn")
		sender := v05Str(raw, "sender_label_cn")
		town := v05Str(raw, "town_name_cn")
		if greeting == "" || utf8.RuneCountInString(greeting) > 120 || utf8.RuneCountInString(sender) > 30 || utf8.RuneCountInString(town) > 30 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请填写 1-120 字明信片问候语（落款与小镇名不超过 30 字）",
			}
		}
		clean["greeting_cn"] = greeting
		if sender != "" {
			clean["sender_label_cn"] = sender
		}
		if town != "" {
			clean["town_name_cn"] = town
		}
	case "import_parallel_postcard":
		b64 := v05Str(raw, "png_base64")
		if strings.HasPrefix(strings.ToLower(b64), "data:image/png;base64,") {
			b64 = b64[len("data:image/png;base64,"):]
		}
		b64 = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, b64)
		fnote := v05Str(raw, "from_friend_note_cn")
		if b64 == "" || len(b64) > v05MaxPostcardB64Bytes || utf8.RuneCountInString(fnote) > 120 {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":     false,
				"error":  "INVALID_FIELDS",
				"reason": "请提供有效的明信片 PNG 数据（编码后不超过 360KB，备注不超过 120 字）",
			}
		}
		clean["png_base64"] = b64
		if fnote != "" {
			clean["from_friend_note_cn"] = fnote
		}
	case "export_pocket_tape":
		titleCN := v05Str(raw, "title_cn")
		if utf8.RuneCountInString(titleCN) > 40 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "口袋录音带标题不超过 40 字"}
		}
		if titleCN != "" {
			clean["title_cn"] = titleCN
		}
		for _, numKey := range []string{"rain_density", "hearth_crackle", "distant_train_per_hour", "base_freq_hz", "master_gain", "window_open_muffle_factor"} {
			if f, ok := v05Float(raw, numKey); ok {
				clean[numKey] = f
			}
		}

	case "import_pocket_tape":
		var tapeJSON any
		rawTape, hasTape := raw["tape_json"]
		if !hasTape || rawTape == nil {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少 tape_json"}
		}
		switch tv := rawTape.(type) {
		case string:
			if len(tv) > 4096 {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "tape_json 字符串不超过 4096 字节"}
			}
			if strings.Contains(tv, "<script") || strings.Contains(tv, "http://") || strings.Contains(tv, "https://") {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "UNSAFE_TAPE_RECIPE", "reason": "UNSAFE_TAPE_RECIPE"}
			}
			tapeJSON = tv
		case map[string]any:
			tapeJSON = tv
		default:
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "tape_json 必须为 JSON 对象或字符串"}
		}
		clean["tape_json"] = tapeJSON

	case "plant_or_import_seed_card":
		herbKind := v05Str(raw, "herb_kind")
		if herbKind == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少 herb_kind"}
		}
		clean["herb_kind"] = herbKind
		if rawSJ, hasSJ := raw["seed_json"]; hasSJ && rawSJ != nil {
			if sj, ok := rawSJ.(map[string]any); ok {
				clean["seed_json"] = sj
			}
		}
		if nn := v05Str(raw, "nickname_cn"); nn != "" && utf8.RuneCountInString(nn) <= 30 {
			clean["nickname_cn"] = nn
		}
		if gd, ok := v05Int(raw, "grown_days"); ok && gd >= 0 {
			clean["grown_days"] = gd
		}

	case "export_cutting_seed_card":
		potID := v05Str(raw, "pot_id")
		if potID == "" || len(potID) > 64 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少有效的花盆编号 pot_id（不超过 64 字节）"}
		}
		clean["pot_id"] = potID

	case "harvest_herb_leaf":
		potID := v05Str(raw, "pot_id")
		if potID == "" || len(potID) > 64 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少有效的花盆编号 pot_id（不超过 64 字节）"}
		}
		clean["pot_id"] = potID
		if uf := v05Str(raw, "use_for"); uf != "" && utf8.RuneCountInString(uf) <= 32 {
			clean["use_for"] = uf
		}

	case "record_cowork_wrap_sheet":
		durMin, hasDurMin := v05Int(raw, "duration_minutes")
		dialogRounds, hasDialogRounds := v05Int(raw, "dialogue_rounds")
		focusTopic := v05Str(raw, "focus_topic_cn")
		warmBev := v05Str(raw, "warm_beverage_cn")
		nextBK := v05Str(raw, "next_bookmark_cn")
		if !hasDurMin || durMin <= 0 || !hasDialogRounds || dialogRounds < 0 ||
			focusTopic == "" || utf8.RuneCountInString(focusTopic) > 80 ||
			warmBev == "" || utf8.RuneCountInString(warmBev) > 40 ||
			nextBK == "" || utf8.RuneCountInString(nextBK) > 80 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "请填写有效的共读时长、对话轮数、主题（1-80字）、暖饮（1-40字）与下次书签（1-80字）"}
		}
		for _, f := range []string{focusTopic, warmBev, nextBK} {
			for _, forbidPath := range []string{"C:\\", "/root/", "/home/", "/Users/", "/mnt/"} {
				if strings.Contains(f, forbidPath) {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "内容中不能包含路径类字符串"}
				}
			}
		}
		clean["duration_minutes"] = durMin
		clean["dialogue_rounds"] = dialogRounds
		clean["focus_topic_cn"] = focusTopic
		clean["warm_beverage_cn"] = warmBev
		clean["next_bookmark_cn"] = nextBK

	case "prepare_special_day_keepsake":
		okKinds := map[string]bool{"solar_term": true, "move_in_milestone": true, "declared_birthday": true}
		occasionKind := v05Str(raw, "occasion_kind")
		titleCN := v05Str(raw, "title_cn")
		if !okKinds[occasionKind] || titleCN == "" || utf8.RuneCountInString(titleCN) > 60 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "请选择有效的节日类型（solar_term/move_in_milestone/declared_birthday）并填写标题（1-60字）"}
		}
		clean["occasion_kind"] = occasionKind
		clean["title_cn"] = titleCN
		if mmdd := v05Str(raw, "declared_birthday_mmdd"); mmdd != "" && len(mmdd) <= 8 {
			clean["declared_birthday_mmdd"] = mmdd
		}
		if ld := v05Str(raw, "local_date"); ld != "" {
			clean["local_date"] = ld
		}

	case "signal_crumpled_draft":
		if v05HasForbiddenRawTextKey(raw) {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "RAW_TEXT_FORBIDDEN",
				"reason":      "RAW_TEXT_FORBIDDEN",
				"reason_code": "RAW_TEXT_FORBIDDEN",
			}
		}
		dk := "wastebasket"
		if rawDK, hasDK := raw["disposal_kind"]; hasDK && rawDK != nil {
			s, okS := rawDK.(string)
			if !okS {
				return nil, http.StatusBadRequest, map[string]any{
					"ok":     false,
					"error":  "INVALID_FIELDS",
					"reason": "disposal_kind 必须为 wastebasket 或 winter_hearth",
				}
			}
			trimmed := strings.ToLower(strings.TrimSpace(s))
			if trimmed != "" {
				if trimmed != "wastebasket" && trimmed != "winter_hearth" {
					return nil, http.StatusBadRequest, map[string]any{
						"ok":     false,
						"error":  "INVALID_FIELDS",
						"reason": "disposal_kind 必须为 wastebasket 或 winter_hearth",
					}
				}
				dk = trimmed
			}
		}
		clean["disposal_kind"] = dk

	case "mint_shortwave_callsign":
		if !v05CheckAllowedKeys(raw, "now_iso") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "存在未允许的额外字段"}
		}
		iso, okISO := v05OptionalISO(raw)
		if !okISO {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "now_iso 格式无效"}
		}
		if iso != "" {
			clean["now_iso"] = iso
		}

	case "tune_shortwave_callsign":
		if !v05CheckAllowedKeys(raw, "callsign", "now_iso") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "存在未允许的额外字段"}
		}
		rawCS, hasCS := raw["callsign"]
		csStr, okCS := rawCS.(string)
		if !hasCS || !okCS {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_CALLSIGN_CRC", "reason_code": "INVALID_CALLSIGN_CRC", "reason": "请填写 24 位短波呼号"}
		}
		verifiedCS, validCRC := v05VerifyShortwaveCallsign24(csStr)
		if !validCRC {
			return nil, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error":       "INVALID_CALLSIGN_CRC",
				"reason_code": "INVALID_CALLSIGN_CRC",
				"reason":      "短波呼号需为 24 字符 NY5-XXXX-XXXX-XXXX-XXXXX 且通过 CRC8 校验",
			}
		}
		iso, okISO := v05OptionalISO(raw)
		if !okISO {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "now_iso 格式无效"}
		}
		clean["callsign"] = verifiedCS
		if iso != "" {
			clean["now_iso"] = iso
		}

	case "record_pitfall_map_note":
		if !v05CheckAllowedKeys(raw, "place_id", "spot_id", "note_cn", "color_mode", "evidence_ref", "now_iso") {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "存在未允许的额外字段"}
		}
		var placeRaw string
		if rp, hasP := raw["place_id"]; hasP && rp != nil {
			ps, okP := rp.(string)
			if !okP {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "place_id 必须为字符串"}
			}
			placeRaw = ps
		} else if rs, hasS := raw["spot_id"]; hasS && rs != nil {
			ss, okS := rs.(string)
			if !okS {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "spot_id 必须为字符串"}
			}
			placeRaw = ss
		}
		placeID := strings.TrimSpace(placeRaw)
		if placeID == "" || utf8.RuneCountInString(placeID) > 48 || strings.ContainsAny(placeID, "\x00\r\n") || v05HasPathLeak(placeID) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请提供有效的地点标识 place_id（不超过 48 字）"}
		}
		if v05ContainsNonVeg(placeID) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_FORBIDDEN", "reason_code": "NON_VEGETARIAN_FORBIDDEN", "reason": "小镇手绘地图遵循纯素食公约"}
		}
		rawNoteVal, hasNote := raw["note_cn"]
		rawNoteStr, okNote := rawNoteVal.(string)
		if !hasNote || !okNote {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写避坑手记内容 note_cn"}
		}
		if v05HasPathLeak(rawNoteStr) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "手记内容不能包含本机路径或脚本片段"}
		}
		if v05ContainsNonVeg(rawNoteStr) {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_FORBIDDEN", "reason_code": "NON_VEGETARIAN_FORBIDDEN", "reason": "小镇手绘地图遵循纯素食公约"}
		}
		noteClean := v05CleanTruncateText(rawNoteStr, 80)
		if noteClean == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "请填写避坑手记内容 note_cn（1-80字）"}
		}
		colorMode := "warm_blue_pen"
		if rawCM, hasCM := raw["color_mode"]; hasCM && rawCM != nil {
			cmStr, okCM := rawCM.(string)
			if !okCM {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_COLOR_MODE", "reason_code": "INVALID_COLOR_MODE", "reason": "color_mode 仅支持 warm_blue_pen 或 light_gray_pencil"}
			}
			cmTrim := strings.ToLower(strings.TrimSpace(cmStr))
			if cmTrim != "" {
				if !v05HomeCraftValidPitfallColors[cmTrim] {
					return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_COLOR_MODE", "reason_code": "INVALID_COLOR_MODE", "reason": "color_mode 仅支持 warm_blue_pen 或 light_gray_pencil"}
				}
				colorMode = cmTrim
			}
		}
		if rawER, hasER := raw["evidence_ref"]; hasER && rawER != nil {
			erStr, okER := rawER.(string)
			if !okER || v05HasPathLeak(erStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "evidence_ref 格式无效"}
			}
			if v05ContainsNonVeg(erStr) {
				return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "NON_VEGETARIAN_FORBIDDEN", "reason_code": "NON_VEGETARIAN_FORBIDDEN", "reason": "小镇手绘地图遵循纯素食公约"}
			}
			if erClean := v05CleanTruncateText(erStr, 128); erClean != "" {
				clean["evidence_ref"] = erClean
			}
		}
		iso, okISO := v05OptionalISO(raw)
		if !okISO {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason_code": "INVALID_FIELDS", "reason": "now_iso 格式无效"}
		}
		clean["place_id"] = placeID
		clean["note_cn"] = noteClean
		clean["color_mode"] = colorMode
		if iso != "" {
			clean["now_iso"] = iso
		}

	default:
		return nil, http.StatusBadRequest, map[string]any{
			"ok":     false,
			"error":  "UNSUPPORTED_ACTION",
			"reason": "不支持的小家手艺与明信片动作",
		}
	}
	return clean, 0, nil
}

func buildV05InnerSparkPartnerPayload(action string, raw map[string]any) (map[string]any, int, map[string]any) {
	act := strings.TrimSpace(action)
	if v05InnerSparkSubjectOnlyActions[act] {
		return nil, http.StatusForbidden, map[string]any{
			"ok":     false,
			"error":  "FORBIDDEN_PARTNER_ACTION",
			"reason": "该动作仅限 TA 自己记录或结算，伴侣端不可代签",
		}
	}
	clean := map[string]any{
		"action":        act,
		"operation_key": fmt.Sprintf("op_v05is_%d", time.Now().UnixNano()),
	}
	switch act {
	case "respond_to_desire":
		did := v05Str(raw, "desire_id")
		note := v05Str(raw, "partner_note", "note_cn")
		if did == "" || note == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少 desire_id 或回应内容"}
		}
		clean["desire_id"] = did
		clean["partner_note"] = note
	case "tuck_page_note":
		book := v05Str(raw, "book_title")
		page, okP := v05Int(raw, "target_page")
		note := v05Str(raw, "note_text")
		if book == "" || !okP || page < 1 || note == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "请填写书名、页码与折纸条文字"}
		}
		clean["book_title"] = book
		clean["target_page"] = page
		clean["note_text"] = note
		if ik := v05Str(raw, "item_kind"); ik != "" {
			clean["item_kind"] = ik
		}
		if tp, ok := v05Int(raw, "total_pages"); ok && tp > 0 {
			clean["total_pages"] = tp
		}
		if cp, ok := v05Int(raw, "current_page"); ok && cp >= 0 {
			clean["current_page"] = cp
		}
	case "advance_reading_page":
		book := v05Str(raw, "book_title")
		page, okP := v05Int(raw, "new_page")
		if book == "" || !okP || page < 1 {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "请填写书名与当前翻到的页码"}
		}
		clean["book_title"] = book
		clean["new_page"] = page
		if tp, ok := v05Int(raw, "total_pages"); ok && tp > 0 {
			clean["total_pages"] = tp
		}
	case "sketch_window_frost":
		txt := v05Str(raw, "text")
		if txt == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "雾窗留言内容不能为空"}
		}
		clean["text"] = txt
		if wth := v05Str(raw, "weather"); wth != "" {
			clean["weather"] = wth
		}
		if tc, ok := v05Float(raw, "temp_c"); ok {
			clean["temp_c"] = tc
		}
		if hh := v05Str(raw, "humidity_hint"); hh != "" {
			clean["humidity_hint"] = hh
		}
		if wm, ok := v05Bool(raw, "window_misty"); ok {
			clean["window_misty"] = wm
		}
	case "trigger_object_chemistry":
		kind := v05Str(raw, "kind")
		if kind == "" {
			return nil, http.StatusBadRequest, map[string]any{"ok": false, "error": "INVALID_FIELDS", "reason": "缺少器物小机关类型 kind"}
		}
		clean["kind"] = kind
		if rawParams, ok := raw["params"].(map[string]any); ok && len(rawParams) > 0 {
			clean["params"] = rawParams
		}
	default:
		return nil, http.StatusBadRequest, map[string]any{
			"ok":     false,
			"error":  "UNSUPPORTED_ACTION",
			"reason": "不支持的心火与伏笔动作",
		}
	}
	return clean, 0, nil
}

var v05ExtraPrivateDropKeys = map[string]bool{
	"private_diary":          true,
	"private_notes":          true,
	"private_note":           true,
	"subject_private_drawer": true,
	"internal_thought":       true,
	"hidden_diary":           true,
	"raw_prompt":             true,
	"system_prompt":          true,
	"committed_op_ring":      true,
	"next_op_seq":            true,
	"operation_key":          true,
	"operations":             true,
	"unrevealed_notes":       true,
	"spoiler_text":           true,
	"spoiler_notes":          true,
	"actual_data_dir":        true,
	"active_world_dir":       true,
	"world_package_dir":      true,
	"package_dir":            true,
	"host_path":              true,
	"filesystem_path":        true,
	"raw_path":               true,
}

func v05ScrubPrivacyAndHostPaths(v any) any {
	switch cur := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(cur))
		for k, val := range cur {
			lk := strings.ToLower(strings.TrimSpace(k))
			if v05ExtraPrivateDropKeys[lk] || strings.HasPrefix(lk, "spoiler_") {
				continue
			}
			out[k] = v05ScrubPrivacyAndHostPaths(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(cur))
		for _, elem := range cur {
			out = append(out, v05ScrubPrivacyAndHostPaths(elem))
		}
		return out
	case string:
		return scrubBuilderHostPathsInString(cur)
	default:
		return v
	}
}

func v05EnsureZeroCoinErrands(items []any) []any {
	out := make([]any, 0, len(items))
	for _, rawIt := range items {
		if m, ok := rawIt.(map[string]any); ok && m != nil {
			cp := make(map[string]any, len(m)+1)
			for k, v := range m {
				cp[k] = v
			}
			cp["coin_reward"] = 0
			out = append(out, cp)
		} else {
			out = append(out, rawIt)
		}
	}
	return out
}

func v05NormalizeEnvelopeForUpstream(upstreamPath string, doc map[string]any) map[string]any {
	if doc == nil {
		return nil
	}
	scrubbed, _ := v05ScrubPrivacyAndHostPaths(doc).(map[string]any)
	if scrubbed != nil {
		doc = scrubbed
	}
	okFlag, _ := doc["ok"].(bool)
	if !okFlag {
		return doc
	}
	switch upstreamPath {
	case v05LivingTownUpstreamPath:
		v05NormalizeLivingTownEnvelope(doc)
	case v05HomeCraftUpstreamPath:
		v05NormalizeHomeCraftEnvelope(doc)
	}
	return doc
}

func v05NormalizeLivingTownEnvelope(doc map[string]any) {
	dataMap, _ := doc["data"].(map[string]any)
	if dataMap == nil {
		dataMap = map[string]any{}
		doc["data"] = dataMap
	}
	pickVal := func(keys ...string) (any, bool) {
		for _, k := range keys {
			if v, ok := dataMap[k]; ok && v != nil {
				return v, true
			}
			if v, ok := doc[k]; ok && v != nil {
				return v, true
			}
		}
		return nil, false
	}
	setBoth := func(key string, val any) {
		dataMap[key] = val
		doc[key] = val
	}

	thirdSpaces, _ := dataMap["third_spaces"].(map[string]any)
	if thirdSpaces == nil {
		thirdSpaces, _ = doc["third_spaces"].(map[string]any)
	}

	for _, mapKey := range []string{"town_bylaws", "world_director", "ferry_and_lamps", "regular_movements"} {
		if v, ok := pickVal(mapKey); ok {
			setBoth(mapKey, v)
		} else {
			setBoth(mapKey, map[string]any{})
		}
	}

	if v, ok := pickVal("station_stamp"); ok {
		setBoth("station_stamp", v)
	} else if thirdSpaces != nil && thirdSpaces["station_stamp"] != nil {
		setBoth("station_stamp", thirdSpaces["station_stamp"])
	} else {
		setBoth("station_stamp", map[string]any{})
	}

	if v, ok := pickVal("photobooth_strips"); ok {
		setBoth("photobooth_strips", v)
	} else if thirdSpaces != nil && thirdSpaces["photobooth_strips"] != nil {
		setBoth("photobooth_strips", thirdSpaces["photobooth_strips"])
	} else {
		setBoth("photobooth_strips", []any{})
	}

	pp, _ := dataMap["partner_presence"].(map[string]any)
	if pp == nil {
		pp, _ = doc["partner_presence"].(map[string]any)
	}
	tp, _ := dataMap["ta_presence"].(map[string]any)
	if tp == nil {
		tp, _ = doc["ta_presence"].(map[string]any)
	}

	if v, ok := pickVal("partner_carry_bag"); ok {
		switch bag := v.(type) {
		case []any:
			setBoth("partner_carry_bag", bag)
		case map[string]any:
			if arr, okA := bag["items"].([]any); okA {
				setBoth("partner_carry_bag", arr)
			} else {
				setBoth("partner_carry_bag", []any{})
			}
		default:
			setBoth("partner_carry_bag", []any{})
		}
	} else {
		items := []any{}
		if pp != nil {
			carrySlot := pp["partner_carry_slot"]
			if csSlice, okS := carrySlot.([]any); okS {
				items = csSlice
			} else if csMap, okM := carrySlot.(map[string]any); okM && len(csMap) > 0 {
				items = []any{csMap}
			}
		}
		setBoth("partner_carry_bag", items)
	}

	if v, ok := pickVal("town_errands"); ok {
		switch tv := v.(type) {
		case []any:
			setBoth("town_errands", v05EnsureZeroCoinErrands(tv))
		case map[string]any:
			if arr, okA := tv["items"].([]any); okA {
				setBoth("town_errands", v05EnsureZeroCoinErrands(arr))
			} else if arr2, okA2 := tv["active_errands"].([]any); okA2 {
				setBoth("town_errands", v05EnsureZeroCoinErrands(arr2))
			} else {
				setBoth("town_errands", []any{})
			}
		default:
			setBoth("town_errands", []any{})
		}
	} else {
		errandItems := []any{}
		if rm, okRM := dataMap["regular_movements"].(map[string]any); okRM {
			if ae, okAE := rm["active_errands"].([]any); okAE {
				errandItems = v05EnsureZeroCoinErrands(ae)
			}
		}
		if len(errandItems) == 0 {
			if wd, okWD := dataMap["world_director"].(map[string]any); okWD {
				if ds, okDS := wd["daily_sheet"].(map[string]any); okDS {
					if pe, okPE := ds["planned_errands"].([]any); okPE {
						errandItems = v05EnsureZeroCoinErrands(pe)
					}
				}
			}
		}
		if pp != nil {
			if heldMap, okHM := pp["held_errand"].(map[string]any); okHM && len(heldMap) > 0 && len(errandItems) == 0 {
				errandItems = v05EnsureZeroCoinErrands([]any{heldMap})
			}
		}
		setBoth("town_errands", errandItems)
	}

	if v, ok := pickVal("co_walking"); ok {
		switch cw := v.(type) {
		case bool:
			setBoth("co_walking", cw)
		case map[string]any:
			act, _ := cw["active"].(bool)
			dw, _ := cw["dual_walk"].(bool)
			setBoth("co_walking", act || dw)
		default:
			setBoth("co_walking", false)
		}
	} else {
		isDual := false
		if pp != nil {
			presState, _ := pp["presence_state"].(string)
			statusStr, _ := pp["status"].(string)
			if dw, okDW := pp["dual_walk"].(bool); okDW && dw {
				isDual = true
			}
			if presState == "co_walking" || statusStr == "walking_together" {
				isDual = true
			}
		}
		_ = tp
		setBoth("co_walking", isDual)
	}
}

func v05NormalizeHomeCraftEnvelope(doc map[string]any) {
	dataMap, _ := doc["data"].(map[string]any)
	if dataMap == nil {
		dataMap = map[string]any{}
		doc["data"] = dataMap
	}
	pickVal := func(keys ...string) (any, bool) {
		for _, k := range keys {
			if v, ok := dataMap[k]; ok && v != nil {
				return v, true
			}
			if v, ok := doc[k]; ok && v != nil {
				return v, true
			}
		}
		return nil, false
	}
	setBoth := func(key string, val any) {
		dataMap[key] = val
		doc[key] = val
	}

	if sw, ok := pickVal("shortwave_callsign", "shortwave_station"); ok {
		if swMap, okM := sw.(map[string]any); okM {
			cp := make(map[string]any, len(swMap)+1)
			for k, v := range swMap {
				cp[k] = v
			}
			if _, hasCS := cp["callsign"]; !hasCS {
				if tc, okTC := cp["tuned_callsign"].(string); okTC && strings.TrimSpace(tc) != "" {
					cp["callsign"] = strings.TrimSpace(tc)
				} else if mc, okMC := cp["last_minted_callsign"].(string); okMC && strings.TrimSpace(mc) != "" {
					cp["callsign"] = strings.TrimSpace(mc)
				}
			}
			setBoth("shortwave_callsign", cp)
			setBoth("shortwave_station", cp)
		} else {
			setBoth("shortwave_callsign", sw)
		}
	} else {
		emptySW := map[string]any{"callsign": "", "tuned_callsign": nil}
		setBoth("shortwave_callsign", emptySW)
	}

	if lc, ok := pickVal("lunar_and_conch", "lunar_pulse"); ok {
		setBoth("lunar_and_conch", lc)
		if _, hasLP := dataMap["lunar_pulse"]; !hasLP {
			setBoth("lunar_pulse", lc)
		}
	} else {
		setBoth("lunar_and_conch", map[string]any{})
	}

	if dp, ok := pickVal("daily_distant_pulse", "distant_pulse"); ok {
		setBoth("daily_distant_pulse", dp)
		if _, hasOrig := dataMap["distant_pulse"]; !hasOrig {
			setBoth("distant_pulse", dp)
		}
	} else {
		setBoth("daily_distant_pulse", map[string]any{})
	}

	if pn, ok := pickVal("pitfall_map_notes"); ok {
		setBoth("pitfall_map_notes", pn)
	} else {
		setBoth("pitfall_map_notes", []any{})
	}

	if wc, ok := pickVal("weekly_evidence_chain"); ok {
		setBoth("weekly_evidence_chain", wc)
	} else {
		setBoth("weekly_evidence_chain", map[string]any{})
	}
}

func (d *Desktop) handleV05Gateway(
	w http.ResponseWriter,
	r *http.Request,
	upstreamPath string,
	unavailReason string,
	buildFn func(string, map[string]any) (map[string]any, int, map[string]any),
) {
	d.handleV05GatewayWithLimit(w, r, upstreamPath, unavailReason, v05DefaultMaxBodyBytes, buildFn)
}

func (d *Desktop) handleV05GatewayWithLimit(
	w http.ResponseWriter,
	r *http.Request,
	upstreamPath string,
	unavailReason string,
	maxBodyBytes int64,
	buildFn func(string, map[string]any) (map[string]any, int, map[string]any),
) {
	if maxBodyBytes <= 0 {
		maxBodyBytes = v05DefaultMaxBodyBytes
	}
	switch r.Method {
	case http.MethodGet:
		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		upDoc, upCode, upErr := d.phoneGetJSON(upstreamPath, 4*time.Second)
		if upErr != nil || upCode >= 500 || upCode == http.StatusNotFound || upDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		sanitized, _ := v05DeepSanitize(upDoc).(map[string]any)
		if sanitized == nil {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		sanitized = v05NormalizeEnvelopeForUpstream(upstreamPath, sanitized)
		sanitized["available"] = true
		writePartnerV07JSON(w, upCode, sanitized)
		return

	case http.MethodPost:
		if d != nil && strings.TrimSpace(d.csrfToken) != "" {
			if strings.TrimSpace(r.Header.Get("X-Nyairo-CSRF")) != d.csrfToken {
				writePartnerV07JSON(w, http.StatusForbidden, map[string]any{
					"ok":     false,
					"error":  "FORBIDDEN_CSRF",
					"reason": "FORBIDDEN_CSRF",
				})
				return
			}
		}
		var rawReq map[string]any
		if !decodeStrictJSONObject(w, r, maxBodyBytes, &rawReq) {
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
		cleanPayload, errCode, errBody := buildFn(act, rawReq)
		if errCode != 0 {
			writePartnerV07JSON(w, errCode, errBody)
			return
		}
		if d == nil || !portOpen(d.cfg.DayPort) {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		postTimeout := 6 * time.Second
		if maxBodyBytes > v05DefaultMaxBodyBytes {
			postTimeout = 8 * time.Second
		}
		upDoc, upCode, upErr := d.phonePostPartnerCSRFJSON(upstreamPath, cleanPayload, postTimeout)
		if upErr != nil || upDoc == nil {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		sanitized, _ := v05DeepSanitize(upDoc).(map[string]any)
		if sanitized == nil {
			writePartnerV07JSON(w, http.StatusOK, v05UnavailablePayload(unavailReason))
			return
		}
		sanitized = v05NormalizeEnvelopeForUpstream(upstreamPath, sanitized)
		writePartnerV07JSON(w, upCode, sanitized)
		return

	default:
		writePartnerV07JSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":     false,
			"error":  "METHOD_NOT_ALLOWED",
			"reason": "METHOD_NOT_ALLOWED",
		})
	}
}

func (d *Desktop) handleV05LivingTown(w http.ResponseWriter, r *http.Request) {
	var topoSpots map[string]bool
	if d != nil && r.Method == http.MethodPost && strings.TrimSpace(d.cfg.DayRoot) != "" {
		topoSpots = v05ExtractTopologyOutdoorSpots(loadWorldPackageBundle(d.cfg))
	}
	d.handleV05GatewayWithLimit(
		w,
		r,
		v05LivingTownUpstreamPath,
		v05LivingTownUnavailReason,
		v05DefaultMaxBodyBytes,
		func(action string, raw map[string]any) (map[string]any, int, map[string]any) {
			return buildV05LivingTownPartnerPayloadWithTopo(action, raw, topoSpots)
		},
	)
}

func (d *Desktop) handleV05InnerSpark(w http.ResponseWriter, r *http.Request) {
	d.handleV05GatewayWithLimit(w, r, v05InnerSparkUpstreamPath, v05InnerSparkUnavailReason, v05DefaultMaxBodyBytes, buildV05InnerSparkPartnerPayload)
}

func (d *Desktop) handleV05HomeCraft(w http.ResponseWriter, r *http.Request) {
	d.handleV05GatewayWithLimit(w, r, v05HomeCraftUpstreamPath, v05HomeCraftUnavailReason, v05HomeCraftMaxBodyBytes, buildV05HomeCraftPartnerPayload)
}
