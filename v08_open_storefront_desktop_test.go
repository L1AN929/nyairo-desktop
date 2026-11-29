package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode"
)

func TestV08OpenStorefrontShopBuyItemNameForwarding(t *testing.T) {
	type capturedBuy struct {
		path    string
		payload map[string]any
	}
	var (
		mu    sync.Mutex
		calls []capturedBuy
	)

	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/phone/state" {
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-open-store"}`))
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mu.Lock()
			calls = append(calls, capturedBuy{path: r.URL.Path, payload: m})
			mu.Unlock()
			itemNm, _ := m["item_name"].(string)
			if itemNm == "" {
				itemNm = "默认商品"
			}
			resp, _ := json.Marshal(map[string]any{
				"ok":     true,
				"status": "applied",
				"data": map[string]any{
					"item_name": itemNm,
					"price":     360,
					"currency":  "JPY",
				},
			})
			_, _ = w.Write(resp)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))

	// 1) channel="store" + 含控制符/多余空白的自定义商品名：清洗后转发至 /api/phone/store/purchases
	code, raw, doc := doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v05/shop/buy",
		"{\"channel\":\"store\",\"catalog_item_id\":\"shop_slot:cafe:drink:signature\",\"item_name\":\"  冰\\r\\n美式\\u0000   少冰  \"}",
	)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("store buy expected 200 ok:true, got %d %s", code, raw)
	}

	// 2) channel="store" + 超出 40 个字符的商品名：截断至 <= 40 runes
	longName := strings.Repeat("热乎关东煮萝卜", 8) // 56 runes
	code, raw, doc = doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v05/shop/buy",
		`{"channel":"store","catalog_item_id":"shop_slot:convenience_store:food:warm","item_name":"`+longName+`"}`,
	)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("store long-name buy expected 200 ok:true, got %d %s", code, raw)
	}

	// 3) channel="store" + 空商品名：不转发 item_name 字段
	code, raw, doc = doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v05/shop/buy",
		"{\"channel\":\"store\",\"catalog_item_id\":\"ceramic_mug\",\"item_name\":\"  \\r\\n\\t  \"}",
	)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("store empty-name buy expected 200 ok:true, got %d %s", code, raw)
	}

	// 4) channel="online"：即使带 item_name 也绝不向 /api/phone/purchases 转发 item_name
	code, raw, doc = doAuthedDesktopReq(
		t, client, baseURL, sess, d.csrfToken,
		http.MethodPost, "/api/v05/shop/buy",
		`{"channel":"online","catalog_item_id":"desk_lamp_warm","item_name":"试图夹带自定义名"}`,
	)
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("online buy expected 200 ok:true, got %d %s", code, raw)
	}

	mu.Lock()
	gotCalls := append([]capturedBuy(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 4 {
		t.Fatalf("expected 4 upstream buy calls, got %d", len(gotCalls))
	}

	if gotCalls[0].path != "/api/phone/store/purchases" {
		t.Fatalf("call[0] path = %q, want /api/phone/store/purchases", gotCalls[0].path)
	}
	if gotCalls[0].payload["item_name"] != "冰美式 少冰" {
		t.Fatalf("call[0] item_name = %#v, want %q", gotCalls[0].payload["item_name"], "冰美式 少冰")
	}
	if opKey, _ := gotCalls[0].payload["operation_key"].(string); !strings.HasPrefix(opKey, "desk-store-") {
		t.Fatalf("call[0] operation_key = %q, want prefix desk-store-", opKey)
	}

	capped, _ := gotCalls[1].payload["item_name"].(string)
	if len([]rune(capped)) != 40 {
		t.Fatalf("call[1] expected item_name capped to 40 runes, got %d (%q)", len([]rune(capped)), capped)
	}

	if _, hasItemName := gotCalls[2].payload["item_name"]; hasItemName {
		t.Fatalf("call[2] expected empty item_name omitted on store channel, got %+v", gotCalls[2].payload)
	}

	if gotCalls[3].path != "/api/phone/purchases" {
		t.Fatalf("call[3] path = %q, want /api/phone/purchases", gotCalls[3].path)
	}
	if _, hasItemName := gotCalls[3].payload["item_name"]; hasItemName {
		t.Fatalf("call[3] expected item_name omitted on online channel, got %+v", gotCalls[3].payload)
	}
}

func TestV08RoomDisplayPreservesMultipleOpenCounterSlotItems(t *testing.T) {
	mockDay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/phone/state":
			_, _ = w.Write([]byte(`{"ok":true,"csrf_token":"csrf-room-slot"}`))
		case "/api/phone/inventory":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"items": [
						{
							"item_instance_id": "inst_slot_1",
							"catalog_item_id": "shop_slot:convenience_store:drink:budget",
							"name": "冷绿茶",
							"remaining_uses": 1
						},
						{
							"item_instance_id": "inst_slot_2",
							"catalog_item_id": "shop_slot:convenience_store:drink:budget",
							"name": "温麦茶",
							"remaining_uses": 1
						},
						{
							"item_instance_id": "inst_legacy_1",
							"catalog_item_id": "seashell_jar",
							"name": "海玻璃收纳瓶",
							"remaining_uses": 1
						}
					]
				}
			}`))
		case "/api/phone/world":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"data": {
					"objects": {
						"here": [
							{
								"object_id": "obj_slot_1",
								"item_instance_id": "inst_slot_1",
								"catalog_item_id": "shop_slot:convenience_store:drink:budget",
								"name": "冷绿茶"
							},
							{
								"object_id": "obj_cafe_1",
								"catalog_item_id": "shop_slot:cafe:drink:signature",
								"name": "冰美式"
							},
							{
								"object_id": "obj_cafe_2",
								"catalog_item_id": "shop_slot:cafe:drink:signature",
								"name": "手冲热拿铁"
							},
							{
								"object_id": "obj_legacy_dup",
								"catalog_item_id": "seashell_jar",
								"name": "海玻璃收纳瓶（桌面）"
							}
						]
					}
				}
			}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		}
	}))
	defer mockDay.Close()

	d, baseURL, sess, client := startAuthedTestDesktop(t, v08TestPort(t, mockDay))
	code, raw, doc := doAuthedDesktopReq(t, client, baseURL, sess, d.csrfToken, http.MethodGet, "/api/v07/room-display", "")
	if code != http.StatusOK || doc["ok"] != true {
		t.Fatalf("GET /api/v07/room-display expected 200 ok:true, got %d %s", code, raw)
	}

	shelfRaw, ok := doc["shelf_items"].([]any)
	if !ok {
		t.Fatalf("expected shelf_items array, got %T (%s)", doc["shelf_items"], raw)
	}
	gotNames := make([]string, 0, len(shelfRaw))
	nameSet := map[string]int{}
	for _, it := range shelfRaw {
		m, _ := it.(map[string]any)
		nm, _ := m["name"].(string)
		gotNames = append(gotNames, nm)
		nameSet[nm]++
	}

	for _, want := range []string{"冷绿茶", "温麦茶", "冰美式", "手冲热拿铁", "海玻璃收纳瓶"} {
		if nameSet[want] != 1 {
			t.Fatalf("expected %q once in shelf_items, got count=%d all=%v", want, nameSet[want], gotNames)
		}
	}
	if len(gotNames) != 5 {
		t.Fatalf("expected exactly 5 deduplicated shelf_items (4 distinct open-counter items + 1 legacy item), got %d: %v", len(gotNames), gotNames)
	}
}

func TestV08OpenStorefrontStaticHTMLWiringAndSafety(t *testing.T) {
	rawHTML, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(rawHTML)

	requiredMarkers := []string{
		"shop-open-inp",
		"sd.at_store === true",
		"sd.store_id",
		"'convenience_store'",
		"'cafe'",
		"'bookstore'",
		"'bakery'",
		"'flower_shop'",
		"'fish_market'",
		"前往其他店铺：",
		"自由点单",
		`placeholder="写具体商品名（如：冰美式）"`,
		"d.item_name || itemName || itemId",
		"/^[a-z0-9_.:-]+$/i",
		"en.kind === 'wallet_transaction'",
		"添置了「",
		"购入「",
	}
	for _, marker := range requiredMarkers {
		if !strings.Contains(html, marker) {
			t.Fatalf("expected open-storefront marker %q in web/index.html", marker)
		}
	}

	extractSection := func(startAnchor, endAnchor string) string {
		i := strings.Index(html, startAnchor)
		if i < 0 {
			t.Fatalf("missing start anchor %q in web/index.html", startAnchor)
		}
		j := strings.Index(html[i:], endAnchor)
		if j <= 0 {
			t.Fatalf("missing end anchor %q after %q in web/index.html", endAnchor, startAnchor)
		}
		return html[i : i+j]
	}

	cssBlock := extractSection("input[type=\"text\"].shop-open-inp", ".lore-box {")
	if strings.Contains(cssBlock, "transform") {
		t.Fatalf("open-storefront CSS must not apply resting/hover transform on text controls:\n%s", cssBlock)
	}

	checkedBlocks := []string{
		cssBlock,
		extractSection("function humanWalletTx(tx){", "function setHTML(id, html){"),
		extractSection("const humanTimelineLabel = en => {", "const tlEntries = tlData.entries || [];"),
		extractSection("function humanObjName(o){", "const roomRows = [];"),
		extractSection("const COMMERCIAL_STORE_KINDS = [", "async function doUseItem(instanceId){"),
	}

	for idx, blk := range checkedBlocks {
		for _, banned := range []string{"千代", "她"} {
			if strings.Contains(blk, banned) {
				t.Fatalf("block[%d] must stay pronoun-neutral, found hardcoded %q", idx, banned)
			}
		}
		for _, r := range blk {
			if unicode.Is(unicode.So, r) || (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0xFE00 && r <= 0xFE0F) {
				t.Fatalf("block[%d] must contain zero emojis/symbols, found %q (U+%04X)", idx, string(r), r)
			}
		}
	}

	if strings.Contains(html, "千代") {
		t.Fatalf("web/index.html must contain zero hardcoded 千代")
	}
	// 全文件仅保留代词选择按钮等原有的 7 处「她」，严禁新增硬编码称呼。
	if sheCount := strings.Count(html, "她"); sheCount != 7 {
		t.Fatalf("web/index.html must not introduce new hardcoded 她 (got %d occurrences, want 7)", sheCount)
	}
}
