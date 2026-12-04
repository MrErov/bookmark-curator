package host

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMCPMissingBridgeJSON(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "appdata", "bookmark-curator")

	deps := Deps{
		Registry: NewFakeRegistry(),
		AppData:  dataDir,
		ExePath:  t.TempDir() + "/bmk.exe",
		Stdout:   &bytes.Buffer{},
		Stderr:   &bytes.Buffer{},
	}

	code := Run([]string{"mcp"}, deps)
	if code != 3 {
		t.Errorf("mcp exits %d, want 3 (bridge unavailable)", code)
	}
	// Check error message
	stderr := deps.Stderr.(*bytes.Buffer).String()
	if !contains(stderr, "No active bridge") {
		t.Errorf("stderr = %q, want actionable error about no active bridge", stderr)
	}
}

func TestMCPStaleBridgeJSON(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "appdata", "bookmark-curator")
	bridgePath := filepath.Join(dataDir, "bridge.json")

	// Write stale bridge.json (startedAt > 30s ago, pid not running)
	staleBridge := map[string]any{
		"schemaVersion": 1,
		"port":          12345,
		"token":         "dGVzdC10b2tlbi10aGF0LWlzLWxvbmdlbm91Z2g", // base64url
		"pid":           999999, // non-existent pid
		"extensionId":   "abcdefghijklmnopabcdefghijklmnop",
		"version":       "0.1.0",
		"startedAt":     time.Now().Add(-2 * time.Minute).Format(time.RFC3339),
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	data, _ := json.MarshalIndent(staleBridge, "", "  ")
	if err := os.WriteFile(bridgePath, data, 0o600); err != nil {
		t.Fatalf("write bridge.json: %v", err)
	}

	deps := Deps{
		Registry: NewFakeRegistry(),
		AppData:  dataDir,
		ExePath:  t.TempDir() + "/bmk.exe",
		Stdout:   &bytes.Buffer{},
		Stderr:   &bytes.Buffer{},
	}

	code := Run([]string{"mcp"}, deps)
	if code != 3 {
		t.Errorf("mcp exits %d, want 3 (bridge unavailable)", code)
	}
	stderr := deps.Stderr.(*bytes.Buffer).String()
	if !contains(stderr, "No active bridge") {
		t.Errorf("stderr = %q, want actionable error about no active bridge", stderr)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) && (s[:len(substr)] == substr || s[len(s)-len(substr):] == substr || containsMiddle(s, substr)))
}

func containsMiddle(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}