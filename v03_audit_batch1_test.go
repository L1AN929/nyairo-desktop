package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV03AuditBatch1EmbodiedAndCh25Routing(t *testing.T) {
	var mu sync.Mutex
	var containmentPosts []map[string]any
	var socialPosts []map[string]any

	phoneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/phone/state" || r.URL.Path == "/api/phone/csrf"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "csrf_token": "csrf_audit"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/stance/containment":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			containmentPosts = append(containmentPosts, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/phone/v03/embodied-social":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			socialPosts = append(socialPosts, b)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "applied"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": map[string]any{}})
		}
	}))
	defer phoneSrv.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, phoneSrv.Listener.Addr().(*net.TCPAddr).Port)

	postEmbodied := func(body string) {
		t.Helper()
		code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodPost, "/api/v07/v03-embodied-social", body)
		if code != http.StatusOK || doc["ok"] != true {
			t.Fatalf("embodied-social %s expected 200 ok:true, got %d %s", body, code, raw)
		}
	}

	postEmbodied(`{"op":"suggest_item_use","item_id":"mug_01","suggestion":"泡热大麦茶"}`)
	postEmbodied(`{"op":"lend_item","item_id":"shawl_01","item_name":"羊毛披肩","duration_hours":8}`)
	postEmbodied(`{"op":"preview_lamp_move","target_zone":"desk_corner"}`)
	postEmbodied(`{"op":"tidy_bed","note":"把被子叠好"}`)
	postEmbodied(`{"op":"exit_copresence","note":"先去洗漱"}`)
	postEmbodied(`{"op":"respond_contact","proposal_id":"cp_1","decision":"adjust","note":"轻轻换一下姿势"}`)

	mu.Lock()
	defer mu.Unlock()

	if len(containmentPosts) != 3 {
		t.Fatalf("expected 3 stance/containment posts, got %d: %+v", len(containmentPosts), containmentPosts)
	}
	if containmentPosts[0]["action"] != "suggest_item_use" || containmentPosts[0]["target_id"] != "mug_01" || containmentPosts[0]["suggested_use"] != "泡热大麦茶" {
		t.Fatalf("suggest_item_use should route to stance/containment with target_id & suggested_use, got %+v", containmentPosts[0])
	}
	if _, badLbl := containmentPosts[0]["label"]; badLbl {
		t.Fatalf("suggest_item_use containment payload must not carry disallowed key label: %+v", containmentPosts[0])
	}
	if containmentPosts[1]["action"] != "lend_item" || containmentPosts[1]["item_id"] != "shawl_01" {
		t.Fatalf("lend_item should route to stance/containment with item_id, got %+v", containmentPosts[1])
	}
	if _, badDur := containmentPosts[1]["duration_hours"]; badDur {
		t.Fatalf("lend_item containment payload must not carry disallowed key duration_hours: %+v", containmentPosts[1])
	}
	if containmentPosts[2]["action"] != "preview_lamp_move" || containmentPosts[2]["to_place_id"] != "desk_corner" {
		t.Fatalf("preview_lamp_move should route to stance/containment with to_place_id, got %+v", containmentPosts[2])
	}
	if _, badTZ := containmentPosts[2]["target_zone"]; badTZ {
		t.Fatalf("preview_lamp_move containment payload must not carry disallowed key target_zone: %+v", containmentPosts[2])
	}

	if len(socialPosts) != 3 {
		t.Fatalf("expected 3 embodied-social posts, got %d: %+v", len(socialPosts), socialPosts)
	}
	if socialPosts[0]["action"] != "tidy_bed" {
		t.Fatalf("tidy_bed should forward to embodied-social, got %+v", socialPosts[0])
	}
	if socialPosts[1]["action"] != "exit_copresence" {
		t.Fatalf("exit_copresence should forward to embodied-social, got %+v", socialPosts[1])
	}
	if socialPosts[2]["action"] != "respond_contact" || socialPosts[2]["decision"] != "gentle_shift" {
		t.Fatalf("respond_contact adjust should forward decision gentle_shift, got %+v", socialPosts[2])
	}
}

func TestV03AuditBatch1WebWiringAndHygiene(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return string(b)
	}

	roomStage := read("web/js/room-stage.js")
	for _, banned := range []string{"stop_and_aftercare", "tighten_to_fade_out"} {
		if strings.Contains(roomStage, banned) {
			t.Fatalf("room-stage.js still contains legacy scene op %q", banned)
		}
	}

	indexHTML := read("web/index.html")
	for _, want := range []string{"STOPPED", "keepCustomRoute", "v03SubjectContactPromptText", "gentle_shift"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("index.html missing expected wiring %q", want)
		}
	}
	if n := strings.Count(indexHTML, string(rune(0x5979))); n > 7 {
		t.Fatalf("index.html contains %d occurrences of 0x5979, want <= 7", n)
	}

	phone := read("web/js/pocket-phone.js")
	for _, want := range []string{"/api/v07/v02-common-ground", "/api/v07/v02-recall-projection"} {
		if !strings.Contains(phone, want) {
			t.Fatalf("pocket-phone.js memories tab missing fetch %q", want)
		}
	}
	if strings.Contains(phone, `op: "return_to_thread"`) || strings.Contains(phone, `op:"return_to_thread"`) {
		t.Fatalf("pocket-phone.js still posts return_to_thread to autonomy-rhythm")
	}
	if !strings.Contains(phone, `action: "return_to_thread"`) {
		t.Fatalf("pocket-phone.js should keep local return_to_thread navigation handling")
	}

	mainGo := read("main.go")
	if !strings.Contains(mainGo, `triggerWindowsToastAsync(title, "收到一条新的日常留言，打开桌面查看")`) {
		t.Fatalf("main.go should pass neutral preview body to triggerWindowsToastAsync")
	}

	for _, path := range []string{"web/js/room-stage.js", "web/js/pocket-phone.js", "v03_audit_batch1_test.go"} {
		src := read(path)
		if strings.Contains(src, "\r") {
			t.Fatalf("%s contains CRLF line endings, want pure LF", path)
		}
		for _, r := range src {
			if unicode.Is(unicode.So, r) {
				t.Fatalf("%s contains unicode.So rune %U, want zero symbol-other characters", path, r)
			}
		}
	}
}
