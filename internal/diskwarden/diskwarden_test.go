package diskwarden

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestExecuteCleanupDryRunTrashAndDelete(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	target := filepath.Join(home, ".cache", "demo")
	createSizedFile(t, filepath.Join(target, "blob.bin"), 4096)

	// Dry run should keep the directory intact
	res, err := ExecuteCleanup([]CleanRequestItem{{Path: target, Action: "delete"}}, true, "trash", home)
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
	}}, false, "permanent", home)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if badCmdRes.Results[0].Status != "blocked" {
		t.Fatalf("expected disallowed command to be blocked, got %+v", badCmdRes.Results[0])
	}

	// Move to Trash should relocate target into Trash/files with .trashinfo
	trashRes, err := ExecuteCleanup([]CleanRequestItem{{Path: target, Action: "delete"}}, false, "trash", home)
	if err != nil {
		t.Fatalf("trash move failed: %v", err)
	}
	if trashRes.Results[0].Status != "trashed" || trashRes.TotalFreedBytes < 4096 {
		t.Fatalf("unexpected trash result: %+v", trashRes)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected original target to be moved out, stat err=%v", err)
	}
	trashedFile := filepath.Join(home, ".local", "share", "Trash", "files", "demo", "blob.bin")
	if _, err := os.Stat(trashedFile); err != nil {
		t.Fatalf("expected file inside Trash/files, got err=%v", err)
	}
	trashInfo := filepath.Join(home, ".local", "share", "Trash", "info", "demo.trashinfo")
	if _, err := os.Stat(trashInfo); err != nil {
		t.Fatalf("expected .trashinfo file, got err=%v", err)
	}

	// Permanent delete should remove target completely
	target2 := filepath.Join(home, ".cache", "demo-perm")
	createSizedFile(t, filepath.Join(target2, "blob.bin"), 4096)
	delRes, err := ExecuteCleanup([]CleanRequestItem{{Path: target2, Action: "delete"}}, false, "permanent", home)
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if delRes.Results[0].Status != "cleaned" || delRes.TotalFreedBytes < 4096 {
		t.Fatalf("unexpected delete result: %+v", delRes)
	}
	if _, err := os.Stat(target2); !os.IsNotExist(err) {
		t.Fatalf("expected target2 to be deleted, stat err=%v", err)
	}
}

func TestScanProjectArtifactsAndSecurityGuards(t *testing.T) {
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
	if artifacts[0].LastModifiedDays == nil {
		t.Fatalf("expected LastModifiedDays to be populated on artifact")
	}

	// Test ScanLargeFiles (>5 MB threshold in temp home)
	largeFile := filepath.Join(home, "Downloads", "ubuntu.iso")
	createSizedFile(t, largeFile, 6*1024*1024)
	largeItems, err := ScanLargeFiles(home, home, 5*1024*1024, 10)
	if err != nil {
		t.Fatalf("ScanLargeFiles failed: %v", err)
	}
	if len(largeItems) != 1 || largeItems[0].Name != "ubuntu.iso" || largeItems[0].Category != "Disk Image" {
		t.Fatalf("unexpected large files: %+v", largeItems)
	}

	webFS := fstest.MapFS{
		"index.html": {Data: []byte("<html><head><title>ant-disk</title></head><body>ok</body></html>")},
	}
	const testToken = "secret-session-token-123"
	called := make(chan struct{}, 1)
	handler := NewHandlerWithOptions(webFS, home, testToken, func() { called <- struct{}{} })

	// 1. Embedded index.html must contain injected session token meta tag
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3847/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testToken) {
		t.Fatalf("expected injected session token in index.html, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. /api/overview returns fast without top_entries
	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3847/api/overview", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/overview, got %d", rec2.Code)
	}
	var ov DiskOverview
	if err := json.Unmarshal(rec2.Body.Bytes(), &ov); err != nil {
		t.Fatalf("invalid overview JSON: %v", err)
	}
	if ov.DefaultProjectRoot != filepath.Join(home, "Projects") || len(ov.TopEntries) != 0 {
		t.Fatalf("unexpected overview: %+v", ov)
	}

	// 3. /api/clean without token must be rejected (403)
	reqNoTok := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3847/api/clean", strings.NewReader(`{"targets":[],"dryRun":true}`))
	recNoTok := httptest.NewRecorder()
	handler.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when token missing, got %d", recNoTok.Code)
	}

	// 4. /api/clean with cross-origin Origin must be rejected (403) even with valid token
	reqEvil := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3847/api/clean", strings.NewReader(`{"targets":[],"dryRun":true}`))
	reqEvil.Header.Set("Origin", "https://evil.example")
	reqEvil.Header.Set(TokenHeader, testToken)
	recEvil := httptest.NewRecorder()
	handler.ServeHTTP(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin request, got %d", recEvil.Code)
	}

	// 5. /api/open must reject outside-home paths (400) and missing token (403)
	reqOpenNoTok := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3847/api/open", strings.NewReader(`{"path":"/etc"}`))
	recOpenNoTok := httptest.NewRecorder()
	handler.ServeHTTP(recOpenNoTok, reqOpenNoTok)
	if recOpenNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on unauthorized /api/open, got %d", recOpenNoTok.Code)
	}
	reqOpenOutside := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3847/api/open", strings.NewReader(`{"path":"/etc"}`))
	reqOpenOutside.Header.Set("Origin", "http://127.0.0.1:3847")
	reqOpenOutside.Header.Set(TokenHeader, testToken)
	recOpenOutside := httptest.NewRecorder()
	handler.ServeHTTP(recOpenOutside, reqOpenOutside)
	if recOpenOutside.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for outside-home /api/open, got %d", recOpenOutside.Code)
	}

	// 6. /api/shutdown with valid token + same-origin succeeds (200)
	reqShut := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3847/api/shutdown", nil)
	reqShut.Header.Set("Origin", "http://127.0.0.1:3847")
	reqShut.Header.Set(TokenHeader, testToken)
	recShut := httptest.NewRecorder()
	handler.ServeHTTP(recShut, reqShut)
	if recShut.Code != http.StatusOK {
		t.Fatalf("expected 200 on authorized /api/shutdown, got %d", recShut.Code)
	}
}
