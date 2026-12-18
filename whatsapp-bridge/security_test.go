package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateMediaPath_BlocksSensitiveDirs(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	keyPath := filepath.Join(sshDir, "id_test_whatsapp_mcp")
	if err := os.WriteFile(keyPath, []byte("not-a-real-key"), 0600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(keyPath) })

	err = validateMediaPath(keyPath)
	if err == nil {
		t.Fatal("expected blocked path error")
	}
	if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateMediaPath_AllowsNormalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(path, []byte("jpeg"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := validateMediaPath(path); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExtractMediaInfo_SanitizesDocumentFilename(t *testing.T) {
	// Path traversal attempt in WhatsApp-supplied document filename.
	msg := buildDocumentMessage("../../../etc/passwd")
	_, filename, _, _, _, _, _ := extractMediaInfo(msg)
	if filename != "passwd" {
		t.Fatalf("filename = %q, want passwd (basenamed)", filename)
	}
	if strings.Contains(filename, "..") || strings.Contains(filename, "/") {
		t.Fatalf("unsanitized filename: %q", filename)
	}
}

func TestRequireAPIKey_RejectsMissingAndWrongKey(t *testing.T) {
	t.Setenv("WHATSAPP_BRIDGE_API_KEY", "correct-key")

	handler := requireAPIKey(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	req := httptest.NewRequest(http.MethodGet, "/api/send", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/send", nil)
	req.Header.Set("X-API-Key", "wrong")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key status = %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/send", nil)
	req.Header.Set("X-API-Key", "correct-key")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("correct key status = %d", rr.Code)
	}
}
