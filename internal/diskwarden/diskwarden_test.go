package diskwarden

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func createSizedFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTargetPathGuardrails(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	cacheDir := filepath.Join(home, ".cache", "pip")
	_ = os.MkdirAll(sshDir, 0o755)
	_ = os.MkdirAll(cacheDir, 0o755)

	if _, err := ValidateTargetPath(home, home); err == nil {
		t.Fatal("expected home directory deletion to be blocked")
	}
	if _, err := ValidateTargetPath("/etc", home); err == nil {
		t.Fatal("expected outside-home path to be blocked")
	}
	if _, err := ValidateTargetPath(sshDir, home); err == nil {
		t.Fatal("expected protected top-level .ssh directory to be blocked")
	}
	if got, err := ValidateTargetPath(cacheDir, home); err != nil || got == "" {
		t.Fatalf("expected nested cache dir to be allowed, got err=%v", err)
	}
}

func TestExecuteCleanupDryRunAndDelete(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, ".cache", "demo")
	createSizedFile(t, filepath.Join(target, "blob.bin"), 4096)

	// Dry run should keep the directory intact
	res, err := ExecuteCleanup([]CleanRequestItem{{Path: target, Action: "delete"}}, true, home)
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	if !res.DryRun || len(res.Results) != 1 || res.Results[0].Status != "dry_run" {
		t.Fatalf("unexpected dry run result: %+v", res)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("expected target to still exist after dry run: %v", err)
	}

	// Disallowed command must be blocked
	badCmdRes, err := ExecuteCleanup([]CleanRequestItem{{
		Path:    target,
		Action:  "command",
		Command: []string{"rm", "-rf", "/"},
	}}, false, home)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if badCmdRes.Results[0].Status != "blocked" {
		t.Fatalf("expected disallowed command to be blocked, got %+v", badCmdRes.Results[0])
	}

	// Real delete should remove target and report freed bytes
	delRes, err := ExecuteCleanup([]CleanRequestItem{{Path: target, Action: "delete"}}, false, home)
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if delRes.Results[0].Status != "cleaned" || delRes.TotalFreedBytes < 4096 {
		t.Fatalf("unexpected delete result: %+v", delRes)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected target to be deleted, stat err=%v", err)
	}
}

func TestScanProjectArtifactsAndHTTPAPI(t *testing.T) {
	home := t.TempDir()
	nodeModules := filepath.Join(home, "Projects", "demo-app", "node_modules")
	createSizedFile(t, filepath.Join(nodeModules, "big.bin"), 6*1024*1024)

	artifacts, err := ScanProjectArtifacts(filepath.Join(home, "Projects"), home, 4)
	if err != nil {
		t.Fatalf("scan artifacts failed: %v", err)
	}
	if len(artifacts) != 1 || artifacts[0].Name != "demo-app/node_modules" {
		t.Fatalf("unexpected artifacts: %+v", artifacts)
	}

	webFS := fstest.MapFS{
		"index.html": {Data: []byte("<html>ant-disk</html>")},
	}
	handler := NewHandler(webFS, home)

	// Test embedded WebUI serving
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("ant-disk")) {
		t.Fatalf("expected embedded index.html, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Test /api/overview
	req2 := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/overview, got %d", rec2.Code)
	}
	var ov DiskOverview
	if err := json.Unmarshal(rec2.Body.Bytes(), &ov); err != nil {
		t.Fatalf("invalid overview JSON: %v", err)
	}
	if ov.DefaultProjectRoot != filepath.Join(home, "Projects") {
		t.Fatalf("expected DefaultProjectRoot=%s, got %s", filepath.Join(home, "Projects"), ov.DefaultProjectRoot)
	}
	if len(ov.TopEntries) != 0 {
		t.Fatalf("expected fast /api/overview to skip top_entries by default, got %d", len(ov.TopEntries))
	}

	// Test /api/shutdown
	called := make(chan struct{}, 1)
	shHandler := NewHandlerWithShutdown(webFS, home, func() { called <- struct{}{} })
	req3 := httptest.NewRequest(http.MethodPost, "/api/shutdown", nil)
	rec3 := httptest.NewRecorder()
	shHandler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/shutdown, got %d", rec3.Code)
	}
}
