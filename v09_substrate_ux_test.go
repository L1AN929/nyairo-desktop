package main

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// v09SubstrateReadFile 读取 UTF-8 文本资源并在失败时立即终止子测试。
func v09SubstrateReadFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func TestV09SubstrateStageFirstFoldAndButtonLabel(t *testing.T) {
	index := v09SubstrateReadFile(t, "web/index.html")

	deskRe := regexp.MustCompile(`<details[^>]*id="v09DeskContainersCard"[^>]*>`)
	deskTag := deskRe.FindString(index)
	if deskTag == "" {
		t.Fatalf("web/index.html missing #v09DeskContainersCard details element")
	}
	if strings.Contains(deskTag, " open") || strings.HasSuffix(strings.TrimSpace(deskTag), " open>") {
		t.Fatalf("#v09DeskContainersCard must stay collapsed by default, got %q", deskTag)
	}
	if want := `<details class="v09-desk-containers" id="v09DeskContainersCard">`; !strings.Contains(index, want) {
		t.Fatalf("web/index.html must keep %q", want)
	}

	btnRe := regexp.MustCompile(`<button[^>]*id="btnToggleClassicHomeView"[^>]*>[^<]*</button>`)
	btnTag := btnRe.FindString(index)
	if btnTag == "" {
		t.Fatalf("web/index.html missing #btnToggleClassicHomeView button")
	}
	if !strings.Contains(btnTag, `aria-pressed="false"`) {
		t.Fatalf("#btnToggleClassicHomeView must keep aria-pressed=false, got %q", btnTag)
	}
	if !strings.Contains(btnTag, "屋里细节") {
		t.Fatalf("#btnToggleClassicHomeView label must read 屋里细节, got %q", btnTag)
	}
}

func TestV09SubstrateCornersFoldPlacementAndLegacyIDs(t *testing.T) {
	index := v09SubstrateReadFile(t, "web/index.html")

	wrapStart := strings.Index(index, `<div id="homeClassicDrawersWrap">`)
	if wrapStart < 0 {
		t.Fatalf("web/index.html missing #homeClassicDrawersWrap")
	}
	wrapEnd := strings.Index(index[wrapStart:], `<section id="homeV09LivingAgencyStrip"`)
	if wrapEnd < 0 {
		t.Fatalf("could not delimit #homeClassicDrawersWrap block")
	}
	block := index[wrapStart : wrapStart+wrapEnd]

	for _, foldID := range []string{"homeMoreCornersFold", "homeAtelierCornersFold"} {
		tagRe := regexp.MustCompile(`<details[^>]*id="` + foldID + `"[^>]*>`)
		tag := tagRe.FindString(block)
		if tag == "" {
			t.Fatalf("#%s must exist inside #homeClassicDrawersWrap", foldID)
		}
		if strings.Contains(tag, " open") {
			t.Fatalf("#%s must stay collapsed by default, got %q", foldID, tag)
		}
	}

	legacyIDs := []string{
		"homeDeskStrip",
		"homeV03CompanionStrip",
		"homeWorkbenchCurioStrip",
		"homeLongtermDrawer",
		"v09RealityBridgeHost",
		"v05StageWorkspace",
		"homeClassicDrawersWrap",
	}
	for _, id := range legacyIDs {
		if !strings.Contains(index, `id="`+id+`"`) {
			t.Fatalf("legacy DOM id %q must be preserved", id)
		}
	}

	if got := strings.Count(index, string(rune(0x5979))); got > 7 {
		t.Fatalf("web/index.html must not gain new hardcoded pronoun characters, count=%d", got)
	}
}

func TestV09SubstrateCornersFoldBalancedTags(t *testing.T) {
	index := v09SubstrateReadFile(t, "web/index.html")

	wrapStart := strings.Index(index, `<div id="homeClassicDrawersWrap">`)
	if wrapStart < 0 {
		t.Fatalf("web/index.html missing #homeClassicDrawersWrap")
	}
	rel := strings.Index(index[wrapStart:], `<section id="homeV09LivingAgencyStrip"`)
	if rel < 0 {
		t.Fatalf("could not delimit #homeClassicDrawersWrap block")
	}
	block := index[wrapStart : wrapStart+rel]

	divOpen := len(regexp.MustCompile(`<div\b`).FindAllString(block, -1))
	divClose := strings.Count(block, "</div>")
	if divOpen != divClose {
		t.Fatalf("unbalanced div tags inside #homeClassicDrawersWrap: open=%d close=%d", divOpen, divClose)
	}

	detailsOpen := len(regexp.MustCompile(`<details\b`).FindAllString(block, -1))
	detailsClose := strings.Count(block, "</details>")
	if detailsOpen != detailsClose {
		t.Fatalf("unbalanced details tags inside #homeClassicDrawersWrap: open=%d close=%d", detailsOpen, detailsClose)
	}
}

func TestV09SubstrateLivingSubstrateFieldsAndSyntax(t *testing.T) {
	js := v09SubstrateReadFile(t, "web/js/v09-daily-living.js")

	for _, marker := range []string{
		"active_prop_affordances",
		"today_settled_summary",
		"homeMoreCornersBadge",
		"v09-dl-director-tag",
		"v09-dl-prop-chip",
		"v09-dl-traces-row",
	} {
		if !strings.Contains(js, marker) {
			t.Fatalf("web/js/v09-daily-living.js must reference %q", marker)
		}
	}

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in PATH; skipping --check")
	}
	out, err := exec.Command(nodePath, "--check", "web/js/v09-daily-living.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --check web/js/v09-daily-living.js failed: %v\n%s", err, string(out))
	}
}
