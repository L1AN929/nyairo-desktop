package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// makeTestImageDataURL 生成一张指定字节数的合法 data URL（内容无需是真实图片，只做尺寸校验）。
func makeTestImageDataURL(mime string, size int) string {
	raw := make([]byte, size)
	for i := range raw {
		raw[i] = byte(i % 251)
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestTalkReqImagesJSONSerialization(t *testing.T) {
	plain, err := json.Marshal(talkReq{Text: "你好"})
	if err != nil {
		t.Fatalf("marshal plain talkReq: %v", err)
	}
	if strings.Contains(string(plain), `"images"`) {
		t.Fatalf("talkReq without images must omit the images field, got %s", plain)
	}

	withImg, err := json.Marshal(talkReq{
		Text: "看看这个",
		Images: []talkImageAttachment{{
			Name:     "窗边.png",
			MimeType: "image/png",
			DataURL:  makeTestImageDataURL("image/png", 64),
		}},
	})
	if err != nil {
		t.Fatalf("marshal talkReq with images: %v", err)
	}
	if !strings.Contains(string(withImg), `"images"`) {
		t.Fatalf("talkReq with images must include the images field, got %s", withImg)
	}
	if !strings.Contains(string(withImg), `"data_url"`) || !strings.Contains(string(withImg), `"mime_type"`) {
		t.Fatalf("image attachment must carry data_url and mime_type, got %s", withImg)
	}
}

func TestTalkImagesValidation(t *testing.T) {
	ok := makeTestImageDataURL("image/png", 128)

	images, reason := talkImagesForRun([]talkImageAttachment{
		{Name: "a.png", MimeType: "image/png", DataURL: ok},
		{Name: "b.jpg", MimeType: "image/jpeg", Data: ok},
		{Name: "c.webp", MimeType: "image/webp", Base64: ok},
	})
	if reason != "" || len(images) != 3 {
		t.Fatalf("expected 3 valid normalized images, reason=%q count=%d", reason, len(images))
	}
	for _, im := range images {
		du, _ := im["data_url"].(string)
		if !strings.HasPrefix(du, "data:image/") || !strings.Contains(du, ";base64,") {
			t.Fatalf("normalized image must be a base64 data URL, got %+v", im)
		}
	}

	if _, reason := talkImagesForRun([]talkImageAttachment{
		{DataURL: ok}, {DataURL: ok}, {DataURL: ok}, {DataURL: ok},
	}); reason != "TOO_MANY_IMAGES" {
		t.Fatalf("expected TOO_MANY_IMAGES for 4 images, got %q", reason)
	}

	oversized := makeTestImageDataURL("image/png", talkMaxImageBytes+1)
	if _, reason := talkImagesForRun([]talkImageAttachment{{DataURL: oversized}}); reason != "IMAGE_TOO_LARGE" {
		t.Fatalf("expected IMAGE_TOO_LARGE for oversized image, got %q", reason)
	}

	if _, reason := talkImagesForRun([]talkImageAttachment{{MimeType: "image/svg+xml", DataURL: ok}}); reason != "UNSUPPORTED_IMAGE_TYPE" {
		t.Fatalf("expected UNSUPPORTED_IMAGE_TYPE, got %q", reason)
	}

	if _, reason := talkImagesForRun([]talkImageAttachment{{MimeType: "image/png"}}); reason != "INVALID_IMAGE" {
		t.Fatalf("expected INVALID_IMAGE for empty payload, got %q", reason)
	}
}

// TestStray404ProbesRemoved 确认两个历史遗留的 404 兜底探测不再出现在桌面端源码里。
func TestStray404ProbesRemoved(t *testing.T) {
	stale := []string{
		`"/api/phone/neighborhood"`,
		`"/api/phone/home"`,
	}
	for _, file := range []string{"v05_stage.go", "v02_deep.go"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		src := string(raw)
		for _, probe := range stale {
			if strings.Contains(src, probe) {
				t.Fatalf("%s still contains stray 404 probe %s", file, probe)
			}
		}
	}
}

func TestV09UXHooksPresent(t *testing.T) {
	htmlRaw, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	html := string(htmlRaw)

	htmlHooks := []string{
		`id="v09FirstMeetModal"`,
		`class="v09-dev-ledger-fold"`,
		`忘掉刚才那段`,
		`主动联络与安静边界`,
		`体面告别与封存`,
		`回到 2D 房间画布`,
		`id="v09NotesConflictBanner"`,
		`id="btnV09NotesReloadExternal"`,
		`id="btnV09NotesOverwrite"`,
		`id="talkImageInput"`,
		`id="v05ImageInput"`,
	}
	for _, hook := range htmlHooks {
		if !strings.Contains(html, hook) {
			t.Fatalf("web/index.html is missing expected UX hook %q", hook)
		}
	}

	jsFiles := []string{
		"web/js/v09-ux-polish.js",
		"web/js/talk-workbench.js",
		"web/js/room-stage.js",
	}
	allJS := ""
	for _, file := range jsFiles {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		allJS += string(raw) + "\n"
	}
	jsHooks := []string{
		"v09FirstMeetModal",
		"request_forget_scope_hold",
		"configure_proactive_outbound",
		"prepare_dignified_retirement",
		"persist",
		"v05ReturnToRoomCanvas",
		"addImageFiles",
	}
	for _, hook := range jsHooks {
		if !strings.Contains(allJS, hook) {
			t.Fatalf("web js is missing expected UX hook %q", hook)
		}
	}

	roomJS, err := os.ReadFile("web/js/room-stage.js")
	if err != nil {
		t.Fatalf("read room-stage.js: %v", err)
	}
	if !strings.Contains(string(roomJS), `applyHomeMode("classic", false)`) {
		t.Fatalf("temporary drawer inspection must not persist the home mode")
	}
	if strings.Contains(string(roomJS), `applyHomeMode("classic", true)`) {
		t.Fatalf("v05OpenMappedDrawer must not overwrite the persisted home mode")
	}
}
