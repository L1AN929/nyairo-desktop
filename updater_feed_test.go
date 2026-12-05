package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateFeedDefaultAndExplicitLocalTrust(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	originalKey := updatePublisherKeyHex
	t.Cleanup(func() { updatePublisherKeyHex = originalKey })
	t.Setenv("NYAIRO_UPDATE_MANIFEST", "")
	updatePublisherKeyHex = ""
	if got := manifestURL(); got != "" {
		t.Fatalf("development build default source = %q", got)
	}
	updatePublisherKeyHex = hex.EncodeToString(public)
	if got := manifestURL(); got != defaultUpdateManifestURL {
		t.Fatalf("publisher build default source = %q", got)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "latest.json")
	data := append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"version":"2.0.0","url":"setup.exe","sha256":"`+strings.Repeat("a", 64)+`"}`)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NYAIRO_UPDATE_MANIFEST", path)
	if st := CheckUpdate("1.0.0"); st.Error == "" || st.Checked || st.Available {
		t.Fatalf("publisher build accepted unsigned explicit local feed: %+v", st)
	}
	if err := os.WriteFile(path+".sig", ed25519.Sign(private, data), 0600); err != nil {
		t.Fatal(err)
	}
	if st := CheckUpdate("1.0.0"); st.Error != "" || !st.Checked || !st.Available {
		t.Fatalf("signed local BOM feed rejected: %+v", st)
	}
	if err := os.WriteFile(path, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if st := CheckUpdate("1.0.0"); st.Error == "" || st.Checked || st.Available {
		t.Fatalf("publisher build accepted tampered local feed: %+v", st)
	}
	updatePublisherKeyHex = ""
	if st := CheckUpdate("1.0.0"); st.Error != "" || !st.Checked || !st.Available {
		t.Fatalf("explicit unsigned development feed rejected: %+v", st)
	}
}

func TestUpdateFeedWindowsValidation(t *testing.T) {
	validWindows := map[string]any{
		"version": "2.0.0", "url": "https://nyairo.com/downloads/setup.exe",
		"sha256": strings.Repeat("a", 64), "size_bytes": 123,
	}
	for _, tc := range []struct {
		name  string
		field string
		value any
	}{
		{"valid", "", nil},
		{"missing version", "version", nil},
		{"mismatched version", "version", "2.0.1"},
		{"negative version component", "version", "2.-1.0"},
		{"missing URL", "url", nil},
		{"missing hash", "sha256", nil},
		{"invalid hash", "sha256", strings.Repeat("z", 64)},
		{"missing size", "size_bytes", nil},
		{"zero size", "size_bytes", 0},
		{"negative size", "size_bytes", -1},
		{"fractional size", "size_bytes", 1.5},
		{"string size", "size_bytes", "123"},
		{"overflowing size", "size_bytes", 1e30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windows := make(map[string]any)
			for k, v := range validWindows {
				windows[k] = v
			}
			if tc.field != "" {
				windows[tc.field] = tc.value
			}
			data, _ := json.Marshal(map[string]any{"version": "2.0.0", "windows": windows})
			m, err := parseUpdateManifest(data)
			if tc.name == "valid" {
				if err != nil || m.Size != 123 || m.URL != validWindows["url"] || m.SHA256 != validWindows["sha256"] {
					t.Fatalf("valid Windows manifest = %+v, %v", m, err)
				}
			} else if err == nil {
				t.Fatalf("invalid Windows manifest accepted: %+v", m)
			}
		})
	}
	for _, windows := range []any{nil, "invalid", []any{}, map[string]any{}} {
		data, _ := json.Marshal(map[string]any{
			"version": "2.0.0", "url": validWindows["url"], "sha256": validWindows["sha256"], "windows": windows,
		})
		if m, err := parseUpdateManifest(data); err == nil {
			t.Fatalf("malformed Windows section fell back to flat fields: %+v", m)
		}
	}
}

func TestUpdateFeedSignedWindowsThroughDownloadAPI(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("signed-windows-installer")
	sum := sha256.Sum256(payload)
	var data []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(data)
		case "/latest.json.sig":
			_, _ = w.Write(ed25519.Sign(private, data))
		case "/setup.exe":
			// Chunked response proves the signed size survives a missing Content-Length.
			w.(http.Flusher).Flush()
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	data, err = json.Marshal(map[string]any{
		"version": "999.0.0", "notes": "Windows update", "mandatory": true,
		"windows": map[string]any{
			"version": "999.0.0", "url": srv.URL + "/setup.exe", "size_bytes": len(payload), "sha256": hex.EncodeToString(sum[:]),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	originalKey, originalState := updatePublisherKeyHex, gUpd
	updatePublisherKeyHex, gUpd = hex.EncodeToString(public), &updState{phase: "idle"}
	t.Cleanup(func() {
		updatePublisherKeyHex, gUpd = originalKey, originalState
	})
	t.Setenv("NYAIRO_UPDATE_MANIFEST", srv.URL+"/latest.json")
	d := &Desktop{}
	d.handleUpdateCheck(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update/check", nil))
	waitUpdateFeedPhase(t, "available")
	gUpd.mu.Lock()
	st := gUpd.status
	gUpd.mu.Unlock()
	if st.Size != int64(len(payload)) || !st.Mandatory || st.Notes != "Windows update" || st.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("signed Windows fields lost: %+v", st)
	}
	d.handleUpdateDownload(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update/download", nil))
	waitUpdateFeedPhase(t, "ready")
	gUpd.mu.Lock()
	path, total, done := gUpd.ready, gUpd.totalBytes, gUpd.doneBytes
	gUpd.mu.Unlock()
	t.Cleanup(func() { _ = os.Remove(path) })
	if total != int64(len(payload)) || done != total {
		t.Fatalf("signed download size lost: done=%d total=%d", done, total)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded installer mismatch: %q, %v", got, err)
	}
	// Exercise the real install entry point safely with the now-missing package.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	d.handleUpdateInstall(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update/install", nil))
	waitUpdateFeedPhase(t, "error")
	if snapshot := gUpd.snap(); snapshot["error"] == "" {
		t.Fatalf("installer launch failure not exposed: %+v", snapshot)
	}
}

func waitUpdateFeedPhase(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if gUpd.snap()["phase"] == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("update never reached %s: %+v", want, gUpd.snap())
}

func TestUpdateFeedDownloadEnforcesSignedSize(t *testing.T) {
	payload := []byte("installer-with-valid-hash")
	sum := sha256.Sum256(payload)
	for _, chunked := range []bool{false, true} {
		for _, size := range []int64{int64(len(payload) - 1), int64(len(payload) + 1)} {
			dir := t.TempDir()
			ladDir := t.TempDir()
			t.Setenv("LOCALAPPDATA", ladDir)
			t.Setenv("TMP", dir)
			t.Setenv("TEMP", dir)
			t.Setenv("TMPDIR", dir)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if chunked {
					w.(http.Flusher).Flush()
				}
				_, _ = w.Write(payload)
			}))
			path, err := DownloadUpdate(UpdateManifest{URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: size}, nil)
			srv.Close()
			if err == nil || path != "" {
				t.Fatalf("signed size %d accepted with chunked=%v: %q, %v", size, chunked, path, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("size mismatch left installer in TMP: %v, %v", entries, err)
			}
			updEntries, err := os.ReadDir(filepath.Join(ladDir, "nyairo", "updates"))
			if (err != nil && !os.IsNotExist(err)) || len(updEntries) != 0 {
				t.Fatalf("size mismatch left installer in private updates dir: %v, %v", updEntries, err)
			}
		}
	}
}

func TestUpdateFeedAPIPreservesActiveOperation(t *testing.T) {
	original := gUpd
	t.Cleanup(func() { gUpd = original })
	for _, phase := range []string{"checking", "downloading", "installing"} {
		gUpd = &updState{phase: phase, status: UpdateStatus{Available: true}}
		d := &Desktop{}
		for _, handler := range []http.HandlerFunc{d.handleUpdateCheck, d.handleUpdateDownload, d.handleUpdateInstall} {
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodPost, "/api/update", nil))
			if snapshot := gUpd.snap(); snapshot["phase"] != phase {
				t.Fatalf("active %s operation overwritten: %+v", phase, snapshot)
			}
		}
	}
}

func TestFetchVerifiedCoreReleaseSHA256AndPreInstallVerify(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(public)
	digest := strings.Repeat("b", 64)
	shaContent := []byte(digest + "  nyairo-v1.0.1.zip\n")
	sigContent := ed25519.Sign(private, shaContent)
	tamperSig := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.1/nyairo-v1.0.1.zip.sha256":
			_, _ = w.Write(shaContent)
		case "/v1.0.1/nyairo-v1.0.1.zip.sha256.sig":
			if tamperSig {
				bad := append([]byte(nil), sigContent...)
				bad[0] ^= 1
				_, _ = w.Write(bad)
				return
			}
			_, _ = w.Write(sigContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origBase := coreReleaseDownloadBaseURL
	coreReleaseDownloadBaseURL = srv.URL
	t.Cleanup(func() { coreReleaseDownloadBaseURL = origBase })

	got, err := fetchVerifiedCoreReleaseSHA256("v1.0.1", pubHex)
	if err != nil || got != digest {
		t.Fatalf("fetchVerifiedCoreReleaseSHA256 valid = %q, %v", got, err)
	}

	tamperSig = true
	if badGot, err := fetchVerifiedCoreReleaseSHA256("v1.0.1", pubHex); err == nil || badGot != "" {
		t.Fatalf("tampered core sha256 sig unexpectedly passed: %q", badGot)
	}

	// Verify InstallVerifiedUpdate rejects a post-download tampered installer and removes it.
	lad := t.TempDir()
	t.Setenv("LOCALAPPDATA", lad)
	instFile := filepath.Join(lad, "nyairo", "updates", "nyairo-update-test.exe")
	if err := os.MkdirAll(filepath.Dir(instFile), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("good-installer-bytes")
	sum := sha256.Sum256(payload)
	if err := os.WriteFile(instFile, []byte("tampered-bytes-12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallVerifiedUpdate(instFile, hex.EncodeToString(sum[:]), int64(len(payload))); err == nil {
		t.Fatalf("tampered installer unexpectedly accepted")
	}
	if _, statErr := os.Stat(instFile); !os.IsNotExist(statErr) {
		t.Fatalf("tampered installer should be removed after verification failure: %v", statErr)
	}
}
