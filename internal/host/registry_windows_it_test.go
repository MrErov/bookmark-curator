//go:build windows

package host

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestRegisterRealRegistryOptIn(t *testing.T) {
	if os.Getenv("BC_WINREG_IT") != "1" {
		t.Skip("set BC_WINREG_IT=1 to run against the real HKCU hive")
	}

	root := t.TempDir()
	exe := filepath.Join(root, "bmk.exe")
	if err := os.WriteFile(exe, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("write exe fixture: %v", err)
	}

	dataDir := filepath.Join(root, "appdata", "bookmark-curator")
	reg := WindowsRegistry{}
	t.Cleanup(func() { _ = reg.Delete(registryKey) })

	deps := Deps{
		Registry: reg,
		AppData:  dataDir,
		ExePath:  exe,
		Stdout:   io.Discard,
		Stderr:   io.Discard,
	}

	if code := Run([]string{"register", "--extension-id", testExtensionID}, deps); code != 0 {
		t.Fatalf("register exits %d, want 0", code)
	}

	key, err := registry.OpenKey(registry.CURRENT_USER, registryKey, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		t.Fatalf("open 32-bit registry view: %v", err)
	}
	defer key.Close()

	got, _, err := key.GetStringValue("")
	if err != nil {
		t.Fatalf("read default value: %v", err)
	}
	if want := ManifestPath(dataDir); got != want {
		t.Errorf("HKCU default = %q, want %q", got, want)
	}

	if code := Run([]string{"doctor"}, deps); code != 0 {
		t.Errorf("doctor exits %d after real registration, want 0", code)
	}
}
