package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV05StageOfflineAndMethodGuard(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dOff, baseOff, sessOff, clientOff := startAuthedTestDesktop(t, closedPort)

	code, raw, doc := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, http.MethodGet, "/api/v05-stage/snapshot", "")
	if code != http.StatusOK || doc["ok"] != true || doc["online"] != false {
		t.Fatalf("offline stage snapshot expected 200 ok:true online:false, got %d %s", code, raw)
	}
	if doc["reason_code"] != "DAY_PORT_OFFLINE" {
		t.Fatalf("expected DAY_PORT_OFFLINE, got %v", doc["reason_code"])
	}
	stage, ok := doc["stage"].(map[string]any)
	if !ok || stage == nil {
		t.Fatalf("expected non-nil stage object, got %s", raw)
	}
	hotspots, ok := stage["hotspots"].(map[string]any)
	if !ok || len(hotspots) != 6 {
		t.Fatalf("expected 6 indoor hotspots on offline snapshot, got %+v", stage["hotspots"])
	}
	phone, ok := stage["pocket_phone"].(map[string]any)
	if !ok || len(phone) != 4 {
		t.Fatalf("expected 4 pocket phone books on offline snapshot, got %+v", stage["pocket_phone"])
	}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		mCode, _, _ := doAuthedDesktopReq(t, clientOff, baseOff, sessOff, dOff.csrfToken, method, "/api/v05-stage/snapshot", `{}`)
		if mCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/v05-stage/snapshot expected 405, got %d", method, mCode)
		}
	}
}

func TestV05StageSnapshotAggregationAndDeepPrivacyScrub(t *testing.T) {
	var mu sync.Mutex
	seenPaths := map[string]int{}
	sawSecretHeader := false

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Phone-Capability") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Phone-Actor") != "" {
			sawSecretHeader = true
		}
		mu.Lock()
		seenPaths[r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/living":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"clock": {"hhmm": "17:40"},
					"world": {
						"location": {"place_id": "home", "name": "家里"},
						"body": {"pose": "seated"},
						"local_environment": {"lighting": "dim"}
					},
					"solo": "LEAK_SOLO_LITERAL",
					"private_thought": "LEAK_LIVING_PRIVATE",
					"diary_ref": "LEAK_LIVING_DIARY_REF"
				}
			}`))
		case "/api/phone/v08/living-traces":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"active_traces": [
						{"trace_id": "tr_pub", "object_id": "desk_cup", "object_label_cn": "粗陶杯", "state_sticker_cn": "热茶还温着", "visibility": "shared", "shared": true},
						{"trace_id": "tr_priv", "object_id": "secret_box", "state_sticker_cn": "LEAK_PRIVATE_TRACE", "visibility": "private", "shared": false}
					],
					"routines": [{"routine_id": "rt_1", "title": "清晨推窗", "visibility": "shared", "shared": true}],
					"zone_boundary_states": [
						{"zone_id": "home_desk", "storage_status": "OCCUPIED", "item_count": 2},
						{"zone_id": "subject_private_drawer", "storage_status": "PRIVATE", "visibility": "private", "item_count": 9, "private_items": ["LEAK_DRAWER_SECRET"]}
					],
					"matter_space": {
						"zones": [
							{"zone_id": "home_kitchen", "label_cn": "餐厨台面", "capacity": 6, "occupied_count": 2},
							{"zone_id": "subject_private_drawer", "label_cn": "私人抽屉", "item_count": 9, "visibility": "private"}
						],
						"objects": [
							{"object_id": "obj_cup", "label_cn": "金缮粗陶杯", "visibility": "shared", "shared": true}
						]
					},
					"secret_internal_flag": "LEAK_SECRET_FLAG"
				}
			}`))
		case "/api/phone/v08/microzones":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"weather": "rain",
					"window_state": "ajar",
					"lamp_on": true,
					"lamp_angle": "soft_side",
					"sound_cue_cn": "细雨敲打东窗檐",
					"aroma_cue_cn": "微弱红茶香",
					"preserved_work_ref": "LEAK_UNSHARED_WORK_REF",
					"preserved_breakpoint_cn": "LEAK_UNSHARED_BREAKPOINT",
					"solo_inclination": "LEAK_SOLO_INCLINATION"
				}
			}`))
		case "/api/phone/desk/presence":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"door_sign": "FOCUSED_WORK",
					"door_status": "ok",
					"desk": {
						"current_work": {"available": true, "title": "海堤风物记", "version_number": 4},
						"reading": {"available": true, "title": "港町风物诗", "page": 3, "pages": 8, "bookmark_page": 3, "unclear_count": 1}
					},
					"notes": {
						"shares": {"counts": {"DRAFT": 1, "DEFERRED": 1}, "retained": [{"share_id": "sh1", "state": "DRAFT", "text": "LEAK_RETAINED_DRAFT_TEXT", "title": "LEAK_RETAINED_TITLE"}]},
						"tomorrow": {"available": true, "count": 1, "items": [{"item_ref": "tm1", "title": "LEAK_TOMORROW_TITLE"}]}
					}
				}
			}`))
		case "/api/phone/v04/neighborhood":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"season": "autumn",
					"weather": "rain",
					"moisture_pct": 63.4,
					"active_concerns": ["LEAK_NEIGHBORHOOD_CONCERN"],
					"journey": {"active": true, "progress_pct": 65, "target_label": "旧书店", "sheltered": true, "summary_cn": "正打伞穿过有檐长廊"},
					"second_resident": {"name_cn": "佐伯葵", "role_cn": "咖啡屋店主", "public_status_cn": "烘豆中", "private_diary_cn": "LEAK_AOI_DIARY"}
				}
			}`))
		case "/api/phone/v03/ecology":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"economy": {"subject_balance_jpy": 1820, "draft_revisions": ["LEAK_ECO_DRAFT_REV"]},
					"illness": {"status_cn": "日常平稳"},
					"slow_letters": [
						{"share_id": "sl_ok", "delivered": true, "status": "delivered", "text": "海堤风很凉，注意添衣。"},
						{"share_id": "sl_draft", "delivered": false, "status": "draft", "text": "LEAK_UNSENT_SLOW_LETTER"}
					],
					"item_gift_escrow": {"items": [{"gift_id": "g1", "label_cn": "海玻璃镇纸", "status": "OFFERED", "private_reason": "LEAK_GIFT_PRIVATE"}]},
					"raw_claim_payload": "LEAK_RAW_CLAIM"
				}
			}`))
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"at_home": true,
					"plants": [{"object_id": "plant_mint", "name": "东窗薄荷", "kind": "plant"}],
					"window": {"window": {"orientation": {"value": "east"}, "view": {"value": "看得见防波堤与灯塔"}}},
					"soundscape": {"events": [{"summary": "窗外有海风与雨声"}]},
					"secret_plant_note": "LEAK_SECRET_PLANT"
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v05-stage/snapshot", "")
	if code != http.StatusOK || doc["ok"] != true || doc["online"] != true {
		t.Fatalf("expected 200 ok:true online:true, got %d %s", code, raw)
	}
	if sawSecretHeader {
		t.Fatalf("v05-stage snapshot must never forward capability or actor headers")
	}

	requiredUpstream := []string{
		"/api/phone/living",
		"/api/phone/v08/living-traces",
		"/api/phone/v08/microzones",
		"/api/phone/desk/presence",
		"/api/phone/v04/neighborhood",
		"/api/phone/v03/ecology",
		"/api/phone/home/window",
	}
	mu.Lock()
	for _, ep := range requiredUpstream {
		if seenPaths[ep] == 0 {
			mu.Unlock()
			t.Fatalf("expected snapshot to query upstream endpoint %s, seen=%+v", ep, seenPaths)
		}
	}
	mu.Unlock()

	leaks := []string{
		"LEAK_SOLO_LITERAL",
		"LEAK_LIVING_PRIVATE",
		"LEAK_LIVING_DIARY_REF",
		"LEAK_PRIVATE_TRACE",
		"LEAK_DRAWER_SECRET",
		"LEAK_SECRET_FLAG",
		"LEAK_UNSHARED_WORK_REF",
		"LEAK_UNSHARED_BREAKPOINT",
		"LEAK_SOLO_INCLINATION",
		"LEAK_RETAINED_DRAFT_TEXT",
		"LEAK_RETAINED_TITLE",
		"LEAK_TOMORROW_TITLE",
		"LEAK_NEIGHBORHOOD_CONCERN",
		"LEAK_AOI_DIARY",
		"LEAK_ECO_DRAFT_REV",
		"LEAK_UNSENT_SLOW_LETTER",
		"LEAK_GIFT_PRIVATE",
		"LEAK_RAW_CLAIM",
		"LEAK_SECRET_PLANT",
		"moisture_pct",
		"diary_ref",
		"preserved_work_ref",
	}
	for _, lk := range leaks {
		if strings.Contains(raw, lk) {
			t.Fatalf("v05-stage snapshot leaked poisoned field/value %q in %s", lk, raw)
		}
	}

	stage := doc["stage"].(map[string]any)
	lighting := stage["lighting"].(map[string]any)
	if lighting["mode"] != "night_lamp" {
		t.Fatalf("expected night_lamp lighting when lamp_on=true & rain, got %+v", lighting)
	}
	weather := stage["weather"].(map[string]any)
	if weather["window_state"] != "cracked" {
		t.Fatalf("expected ajar normalized to cracked, got %+v", weather)
	}
	loc := stage["location"].(map[string]any)
	walk := loc["outdoor_walk"].(map[string]any)
	if walk["active"] != true || walk["sheltered"] != true {
		t.Fatalf("expected outdoor_walk active+sheltered, got %+v", walk)
	}

	hotspots := stage["hotspots"].(map[string]any)
	for _, key := range []string{"desk", "bed", "kitchen", "entrance", "wardrobe", "cushion"} {
		if _, exists := hotspots[key]; !exists {
			t.Fatalf("missing hotspot %q", key)
		}
	}
	wardrobe := hotspots["wardrobe"].(map[string]any)
	bounds, ok := wardrobe["zone_boundaries"].([]any)
	if !ok || len(bounds) == 0 {
		t.Fatalf("expected scrubbed zone_boundaries in wardrobe hotspot, got %+v", wardrobe["zone_boundaries"])
	}
	for _, b := range bounds {
		bm, _ := b.(map[string]any)
		if bm != nil && bm["zone_id"] == "subject_private_drawer" {
			if bm["item_count"] != nil {
				t.Fatalf("subject_private_drawer.item_count must be nil, got %+v", bm["item_count"])
			}
		}
	}

	pp := stage["pocket_phone"].(map[string]any)
	for _, key := range []string{"mailbox_rhythm", "notes_concerns", "sketch_swatches", "memories_suitcase"} {
		if _, exists := pp[key]; !exists {
			t.Fatalf("missing pocket_phone book %q", key)
		}
	}
}

func TestV05StageAssetsServingAndHeaders(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	_, baseURL, sess, client := startAuthedTestDesktop(t, closedPort)

	assets := []struct {
		path        string
		contentType string
		mustContain string
	}{
		{"/styles/matte-apple.css", "text/css; charset=utf-8", ".v05-stage-workspace"},
		{"/js/room-stage.js", "application/javascript; charset=utf-8", "nyairo_home_mode"},
		{"/js/pocket-phone.js", "application/javascript; charset=utf-8", "v05PocketPhoneModal"},
		{"/js/talk-workbench.js", "application/javascript; charset=utf-8", "v05TalkMsgList"},
	}

	for _, a := range assets {
		req, _ := http.NewRequest(http.MethodGet, baseURL+a.path, nil)
		req.AddCookie(sess)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", a.path, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", a.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != a.contentType {
			t.Fatalf("GET %s expected Content-Type %q, got %q", a.path, a.contentType, ct)
		}
		if nosniff := resp.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
			t.Fatalf("GET %s expected X-Content-Type-Options nosniff, got %q", a.path, nosniff)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET %s expected Cache-Control no-store, got %q", a.path, cc)
		}
		if !strings.Contains(string(bodyBytes), a.mustContain) {
			t.Fatalf("GET %s missing expected content %q", a.path, a.mustContain)
		}
	}

	// Path traversal, missing asset, and method rejection
	for _, bad := range []string{"/styles/%2e%2e/index.html", "/js/%2e%2e/index.html", "/js/nonexistent.js", "/styles/bad.txt"} {
		req, _ := http.NewRequest(http.MethodGet, baseURL+bad, nil)
		req.AddCookie(sess)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", bad, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s expected 404, got %d", bad, resp.StatusCode)
		}
	}

	// Direct handler traversal & method guard verification
	recTrav := httptest.NewRecorder()
	serveV05StageAsset(recTrav, httptest.NewRequest(http.MethodGet, "/styles/../index.html", nil), "/styles/", "web/styles", ".css", "text/css; charset=utf-8")
	if recTrav.Code != http.StatusNotFound {
		t.Fatalf("direct traversal expected 404, got %d", recTrav.Code)
	}
	recPost := httptest.NewRecorder()
	serveV05StageAsset(recPost, httptest.NewRequest(http.MethodPost, "/styles/matte-apple.css", nil), "/styles/", "web/styles", ".css", "text/css; charset=utf-8")
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /styles/matte-apple.css expected 405, got %d", recPost.Code)
	}
}

func TestV05StageHTMLAndJSNeutralityAndWiring(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredHTMLMarkers := []string{
		`href="/styles/matte-apple.css"`,
		`src="/js/room-stage.js"`,
		`src="/js/pocket-phone.js"`,
		`src="/js/talk-workbench.js"`,
		`id="viewHome"`,
		`id="v05RoomLiveStage"`,
		`id="v05PocketPhone"`,
		`id="v05TalkWorkbench"`,
		`id="btnToggleClassicHomeView"`,
		`id="homeClassicDrawersWrap"`,
		`id="v05WorkshopModal"`,
		// Ensure ALL 25 legacy drawers are preserved intact
		`id="homeKeepsakeDrawer"`,
		`id="homeSomaticDrawer"`,
		`id="homeStanceDeskDrawer"`,
		`id="homeCurioTrioDrawer"`,
		`id="homeHearthDrawer"`,
		`id="homeWardrobePocketDrawer"`,
		`id="homeLivingTracesDrawer"`,
		`id="homeV03EmbodiedDrawer"`,
		`id="homeSensoryPackDrawer"`,
		`id="homeAdultIntimacyDrawer"`,
		`id="homeV04YardDrawer"`,
		`id="homeV04PublicDrawer"`,
		`id="homeOutingDrawer"`,
		`id="homeV03EncountersDrawer"`,
		`id="homeAutonomyRhythmDrawer"`,
		`id="homeEmotionTensionDrawer"`,
		`id="homeV04PlayDrawer"`,
		`id="homeEmergentEchoesDrawer"`,
		`id="homeLongtermDrawer"`,
		`id="homeV02CrossmodalDrawer"`,
		`id="homeV02AgencyDepthDrawer"`,
		`id="homeV03EcologyDrawer"`,
		`id="homeV03TownBridgeDrawer"`,
		`id="homeV02RuntimeMigrationDrawer"`,
		`id="worldEditorDrawer"`,
	}
	for _, m := range requiredHTMLMarkers {
		if !strings.Contains(html, m) {
			t.Fatalf("expected marker %q in web/index.html", m)
		}
	}

	if strings.Contains(html, "千代") {
		t.Fatalf("web/index.html must contain zero hardcoded 千代")
	}
	if sheCount := strings.Count(html, "她"); sheCount != 7 {
		t.Fatalf("web/index.html must not introduce new hardcoded 她 (got %d, want 7)", sheCount)
	}

	// Scan all newly added CSS/JS files for zero hardcoded name/pronoun and zero emojis
	newFiles := []string{
		filepath.Join("web", "styles", "matte-apple.css"),
		filepath.Join("web", "js", "room-stage.js"),
		filepath.Join("web", "js", "pocket-phone.js"),
		filepath.Join("web", "js", "talk-workbench.js"),
	}
	for _, fp := range newFiles {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatalf("read %s: %v", fp, err)
		}
		txt := string(b)
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(txt, banned) {
				t.Fatalf("%s must stay pronoun-neutral, found %q", fp, banned)
			}
		}
		for _, r := range txt {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("%s must contain zero emojis/symbols, found %q (U+%04X)", fp, string(r), r)
			}
		}
	}

	// Syntax check new JS files with node --check
	nodeBin := ""
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	} else if _, err := os.Stat(`D:\RUANJIAN\node.exe`); err == nil {
		nodeBin = `D:\RUANJIAN\node.exe`
	}
	if nodeBin == "" {
		t.Fatalf("node executable not found")
	}
	for _, jsFile := range newFiles[1:] {
		out, err := exec.Command(nodeBin, "--check", jsFile).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check failed on %s: %v\n%s", jsFile, err, string(out))
		}
	}

	// Also syntax-check inline <script> inside web/index.html
	scriptRe := regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)
	matches := scriptRe.FindAllStringSubmatch(html, -1)
	tmpDir := t.TempDir()
	for i, m := range matches {
		if strings.Contains(strings.ToLower(m[1]), "src=") {
			continue
		}
		jsPath := filepath.Join(tmpDir, "inline_"+strconv.Itoa(i+1)+".js")
		if err := os.WriteFile(jsPath, []byte(m[2]), 0o600); err != nil {
			t.Fatalf("write extracted script: %v", err)
		}
		out, err := exec.Command(nodeBin, "--check", jsPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check failed on inline script #%d: %v\n%s", i+1, err, string(out))
		}
	}
}

func TestV05StageHeadlessChromeUI(t *testing.T) {
	if os.Getenv("NYAIRO_STAGE_CHROME_E2E") != "1" {
		t.Skip("skipping real Headless Chrome stage UI E2E (set NYAIRO_STAGE_CHROME_E2E=1 to run)")
	}
	auditScript := strings.TrimSpace(os.Getenv("NYAIRO_STAGE_AUDIT_MJS"))
	if auditScript == "" {
		t.Fatal("NYAIRO_STAGE_AUDIT_MJS must be set")
	}
	nodeBin := `D:\RUANJIAN\node.exe`
	if p, err := exec.LookPath("node"); err == nil {
		nodeBin = p
	}

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/living":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"clock":{"hhmm":"17:40"},"world":{"location":{"place_id":"home","name":"家里"},"body":{"pose":"seated"},"destinations":{"places":[{"place_id":"home","name":"家里","reachable":true},{"place_id":"bookstore","name":"旧书店","reachable":true},{"place_id":"cafe","name":"咖啡屋","reachable":true}]}}}}`))
		case "/api/phone/v08/living-traces":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"active_traces":[{"trace_id":"t1","object_id":"desk_cup","object_label_cn":"粗陶杯","state_sticker_cn":"热茶温热","visibility":"shared","shared":true}],"zone_boundary_states":[{"zone_id":"home_desk","storage_status":"OCCUPIED","item_count":2},{"zone_id":"subject_private_drawer","storage_status":"PRIVATE","item_count":9}],"matter_space":{"zones":[{"zone_id":"home_kitchen","label_cn":"餐厨台面","capacity":6,"occupied_count":2}],"objects":[{"object_id":"desk_cup","label_cn":"粗陶杯","visibility":"shared","shared":true}]}}}`))
		case "/api/phone/v08/microzones":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"weather":"rain","window_state":"ajar","lamp_on":true,"lamp_angle":"soft_side","sound_cue_cn":"细雨敲打东窗檐"}}`))
		case "/api/phone/desk/presence":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"door_sign":"AT_HOME_OPEN","door_status":"ok","desk":{"current_work":{"available":true,"title":"海堤风物记","version_number":4},"reading":{"available":true,"title":"港町风物诗","page":3,"pages":8,"bookmark_page":3,"unclear_count":1}}}}`))
		case "/api/phone/v04/neighborhood":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"season":"autumn","weather":"rain","second_resident":{"name_cn":"佐伯葵","role_cn":"咖啡屋店主","public_status_cn":"烘豆中"}}}`))
		case "/api/phone/v03/ecology":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"economy":{"subject_balance_jpy":1820},"illness":{"status_cn":"日常平稳"},"slow_letters":[{"share_id":"sl1","delivered":true,"status":"delivered","text":"海堤风很凉"}]}}`))
		case "/api/phone/home/window":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"at_home":true,"plants":[{"object_id":"p1","name":"东窗薄荷"}],"window":{"window":{"orientation":{"value":"east"},"view":{"value":"防波堤海景"}}}}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, _, _, _ := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	out, err := exec.Command(nodeBin, auditScript, d.BootURL()).CombinedOutput()
	t.Logf("Chrome audit output:\n%s", string(out))
	if err != nil {
		t.Fatalf("Headless Chrome stage audit failed: %v", err)
	}
}
