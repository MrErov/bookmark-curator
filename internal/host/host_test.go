package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	testExtensionID = "abcdefghijklmnopabcdefghijklmnop"
	testOrigin      = "chrome-extension://" + testExtensionID + "/"
	testDescription = "Bookmark Curator native host"
	invalidIDLine   = "error: --extension-id must be 32 characters in a-p"
)

type registrySet struct {
	key, value string
}

// fakeRegistry is the recording fake required by Section 4 of the spec.
type fakeRegistry struct {
	entries map[string]string
	sets    []registrySet
	deletes []string
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{entries: make(map[string]string)}
}

// NewFakeRegistry returns a new fake registry for testing.
func NewFakeRegistry() *fakeRegistry {
	return newFakeRegistry()
}

func (f *fakeRegistry) SetDefault(key, value string) error {
	f.entries[key] = value
	f.sets = append(f.sets, registrySet{key: key, value: value})
	return nil
}

func (f *fakeRegistry) GetDefault(key string) (string, error) {
	value, ok := f.entries[key]
	if !ok {
		return "", errors.New("registry key not found")
	}
	return value, nil
}

func (f *fakeRegistry) Delete(key string) error {
	delete(f.entries, key)
	f.deletes = append(f.deletes, key)
	return nil
}

type testEnv struct {
	deps    Deps
	reg     *fakeRegistry
	dataDir string
	exePath string
	stdout  bytes.Buffer
	stderr  bytes.Buffer
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	root := t.TempDir()
	exe := filepath.Join(root, "bin", "bmk.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.WriteFile(exe, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("write exe fixture: %v", err)
	}

	e := &testEnv{
		reg:     newFakeRegistry(),
		dataDir: filepath.Join(root, "appdata", "bookmark-curator"),
		exePath: exe,
	}
	e.deps = Deps{
		Registry: e.reg,
		AppData:  e.dataDir,
		ExePath:  exe,
		Stdout:   &e.stdout,
		Stderr:   &e.stderr,
	}
	return e
}

func (e *testEnv) run(args ...string) int {
	e.stdout.Reset()
	e.stderr.Reset()
	return Run(args, e.deps)
}

func (e *testEnv) manifestPath() string {
	return ManifestPath(e.dataDir)
}

func (e *testEnv) seedValidManifest(t *testing.T) {
	t.Helper()
	writeManifestFixture(t, e.manifestPath(), Manifest{
		Name:           HostName,
		Description:    testDescription,
		Type:           "stdio",
		Path:           e.exePath,
		AllowedOrigins: []string{testOrigin},
	})
}

func writeManifestFixture(t *testing.T, path string, manifest any) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create manifest dir: %v", err)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func writeRawFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
}

func readManifestFile(t *testing.T, path string) Manifest {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	return manifest
}

func mustExit(t *testing.T, e *testEnv, want int, args ...string) {
	t.Helper()

	if got := e.run(args...); got != want {
		t.Fatalf("%v exits %d, want %d; stderr=%q", args, got, want, e.stderr.String())
	}
}

func hashFile(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return sha256.Sum256(data)
}

func stderrLines(e *testEnv) []string {
	text := strings.TrimSuffix(e.stderr.String(), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func TestRegisterWritesManifestAndSetsKey(t *testing.T) {
	e := newTestEnv(t)

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)

	data, err := os.ReadFile(e.manifestPath())
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode manifest fields: %v", err)
	}
	wantFields := []string{"name", "description", "path", "type", "allowed_origins"}
	if len(raw) != len(wantFields) {
		t.Fatalf("manifest has %d fields, want exactly %d: %v", len(raw), len(wantFields), raw)
	}
	for _, field := range wantFields {
		if _, ok := raw[field]; !ok {
			t.Fatalf("manifest missing field %q", field)
		}
	}

	manifest := readManifestFile(t, e.manifestPath())
	if manifest.Name != HostName {
		t.Errorf("name = %q, want %q", manifest.Name, HostName)
	}
	if manifest.Description != testDescription {
		t.Errorf("description = %q, want %q", manifest.Description, testDescription)
	}
	if manifest.Type != "stdio" {
		t.Errorf("type = %q, want stdio", manifest.Type)
	}
	wantExe, err := filepath.Abs(e.exePath)
	if err != nil {
		t.Fatalf("abs exe path: %v", err)
	}
	if manifest.Path != wantExe {
		t.Errorf("path = %q, want %q", manifest.Path, wantExe)
	}
	if !filepath.IsAbs(manifest.Path) {
		t.Errorf("path %q is not absolute", manifest.Path)
	}
	if len(manifest.AllowedOrigins) != 1 || manifest.AllowedOrigins[0] != testOrigin {
		t.Errorf("allowed_origins = %v, want [%s]", manifest.AllowedOrigins, testOrigin)
	}

	if len(e.reg.sets) != 1 {
		t.Fatalf("registry SetDefault calls = %d, want 1", len(e.reg.sets))
	}
	if got := e.reg.sets[0]; got.key != registryKey || got.value != e.manifestPath() {
		t.Errorf("SetDefault(%q, %q), want (%q, %q)", got.key, got.value, registryKey, e.manifestPath())
	}
}

func TestRegisterIsIdempotent(t *testing.T) {
	e := newTestEnv(t)

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)
	firstHash := hashFile(t, e.manifestPath())

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)
	secondHash := hashFile(t, e.manifestPath())

	if firstHash != secondHash {
		t.Errorf("manifest SHA-256 changed between identical registers: %x != %x", firstHash, secondHash)
	}
	if len(e.reg.entries) != 1 {
		t.Errorf("registry holds %d entries, want exactly 1", len(e.reg.entries))
	}
	if got := e.reg.entries[registryKey]; got != e.manifestPath() {
		t.Errorf("registry entry = %q, want %q", got, e.manifestPath())
	}
}

func TestRegisterRepairsStaleManifest(t *testing.T) {
	e := newTestEnv(t)

	writeManifestFixture(t, e.manifestPath(), Manifest{
		Name:           HostName,
		Description:    testDescription,
		Type:           "stdio",
		Path:           filepath.Join(t.TempDir(), "old-bmk.exe"),
		AllowedOrigins: []string{testOrigin},
	})
	e.reg.entries[registryKey] = `C:\old\com.bookmarkcurator.host.json`

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)

	manifest := readManifestFile(t, e.manifestPath())
	wantExe, err := filepath.Abs(e.exePath)
	if err != nil {
		t.Fatalf("abs exe path: %v", err)
	}
	if manifest.Path != wantExe {
		t.Errorf("path = %q, want repaired path %q", manifest.Path, wantExe)
	}
	if got := e.reg.entries[registryKey]; got != e.manifestPath() {
		t.Errorf("registry entry = %q, want %q", got, e.manifestPath())
	}
}

func TestUnregisterIsIdempotent(t *testing.T) {
	e := newTestEnv(t)

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)
	mustExit(t, e, 0, "unregister")

	if _, ok := e.reg.entries[registryKey]; ok {
		t.Error("registry entry still present after unregister")
	}
	if _, err := os.Stat(e.manifestPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("manifest still present after unregister: %v", err)
	}
	if len(e.reg.deletes) != 1 {
		t.Fatalf("registry Delete calls = %d, want 1", len(e.reg.deletes))
	}

	setsAfterFirst := len(e.reg.sets)
	deletesAfterFirst := len(e.reg.deletes)

	mustExit(t, e, 0, "unregister")

	if len(e.reg.sets) != setsAfterFirst {
		t.Errorf("second unregister performed %d SetDefault calls, want 0", len(e.reg.sets)-setsAfterFirst)
	}
	if len(e.reg.deletes) != deletesAfterFirst {
		t.Errorf("second unregister performed %d Delete calls, want 0", len(e.reg.deletes)-deletesAfterFirst)
	}
	if _, err := os.Stat(e.manifestPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("manifest reappeared after second unregister: %v", err)
	}
}

func TestDoctorReportsAllFailuresInFixedOrder(t *testing.T) {
	otherManifest := `C:\elsewhere\com.bookmarkcurator.host.json`

	tests := []struct {
		name  string
		setup func(t *testing.T, e *testEnv)
		want  []string
	}{
		{
			name: "key missing",
			setup: func(t *testing.T, e *testEnv) {
				e.seedValidManifest(t)
			},
			want: []string{"key-missing"},
		},
		{
			name: "key mismatch",
			setup: func(t *testing.T, e *testEnv) {
				e.seedValidManifest(t)
				e.reg.entries[registryKey] = otherManifest
			},
			want: []string{"key-mismatch"},
		},
		{
			name: "manifest missing",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
			},
			want: []string{"manifest-missing"},
		},
		{
			name: "manifest malformed",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
				writeRawFile(t, e.manifestPath(), `{"name":`)
			},
			want: []string{"manifest-invalid"},
		},
		{
			name: "manifest wrong name",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
				writeManifestFixture(t, e.manifestPath(), Manifest{
					Name:           "com.other.host",
					Description:    testDescription,
					Type:           "stdio",
					Path:           e.exePath,
					AllowedOrigins: []string{testOrigin},
				})
			},
			want: []string{"manifest-invalid"},
		},
		{
			name: "manifest relative path",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
				writeManifestFixture(t, e.manifestPath(), Manifest{
					Name:           HostName,
					Description:    testDescription,
					Type:           "stdio",
					Path:           `bin\bmk.exe`,
					AllowedOrigins: []string{testOrigin},
				})
			},
			want: []string{"manifest-invalid"},
		},
		{
			name: "origin invalid",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
				writeManifestFixture(t, e.manifestPath(), Manifest{
					Name:           HostName,
					Description:    testDescription,
					Type:           "stdio",
					Path:           e.exePath,
					AllowedOrigins: []string{"chrome-extension://not-an-id/"},
				})
			},
			want: []string{"origin-invalid"},
		},
		{
			name: "binary missing",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = e.manifestPath()
				writeManifestFixture(t, e.manifestPath(), Manifest{
					Name:           HostName,
					Description:    testDescription,
					Type:           "stdio",
					Path:           filepath.Join(filepath.Dir(e.exePath), "gone.exe"),
					AllowedOrigins: []string{testOrigin},
				})
			},
			want: []string{"binary-missing"},
		},
		{
			name: "several failures keep spec order",
			setup: func(t *testing.T, e *testEnv) {
				e.reg.entries[registryKey] = otherManifest
				writeManifestFixture(t, e.manifestPath(), Manifest{
					Name:           HostName,
					Description:    testDescription,
					Type:           "stdio",
					Path:           filepath.Join(filepath.Dir(e.exePath), "gone.exe"),
					AllowedOrigins: []string{"chrome-extension://not-an-id/"},
				})
			},
			want: []string{"key-mismatch", "origin-invalid", "binary-missing"},
		},
		{
			name: "missing key and missing manifest",
			setup: func(t *testing.T, e *testEnv) {
			},
			want: []string{"key-missing", "manifest-missing"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			tc.setup(t, e)

			if code := e.run("doctor"); code != 1 {
				t.Fatalf("doctor exits %d, want 1; stderr=%q", code, e.stderr.String())
			}

			want := make([]string, len(tc.want))
			for i, id := range tc.want {
				want[i] = "doctor: FAIL " + id
			}
			if got := stderrLines(e); !slices.Equal(got, want) {
				t.Errorf("stderr lines = %q, want %q", got, want)
			}
			if e.stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", e.stdout.String())
			}
		})
	}
}

func TestDoctorOK(t *testing.T) {
	e := newTestEnv(t)

	mustExit(t, e, 0, "register", "--extension-id", testExtensionID)

	if code := e.run("doctor"); code != 0 {
		t.Fatalf("doctor exits %d, want 0; stderr=%q", code, e.stderr.String())
	}
	if got := e.stdout.String(); got != "doctor: OK registered\n" {
		t.Errorf("stdout = %q, want exactly %q", got, "doctor: OK registered\n")
	}
	if e.stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", e.stderr.String())
	}
}

func TestRegisterRejectsMissingExtensionIDWithoutWrites(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "flag absent", args: []string{"register"}},
		{name: "flag empty", args: []string{"register", "--extension-id="}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)

			if code := e.run(tc.args...); code != 2 {
				t.Fatalf("exit code = %d, want 2; stderr=%q", code, e.stderr.String())
			}
			if got := e.stderr.String(); got != invalidIDLine+"\n" {
				t.Errorf("stderr = %q, want exactly %q", got, invalidIDLine+"\n")
			}
			if _, err := os.Stat(e.manifestPath()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("manifest exists after invalid register: %v", err)
			}
			if _, err := os.Stat(filepath.Join(e.dataDir, "native")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("native directory exists after invalid register: %v", err)
			}
			if _, err := os.Stat(e.dataDir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("data directory exists after invalid register: %v", err)
			}
			if len(e.reg.sets) != 0 || len(e.reg.deletes) != 0 {
				t.Errorf("registry mutated: %d sets, %d deletes", len(e.reg.sets), len(e.reg.deletes))
			}
		})
	}
}

func TestRegisterRejectsMalformedExtensionIDs(t *testing.T) {
	malformed := []string{
		strings.Repeat("a", 31),
		strings.Repeat("a", 33),
		strings.Repeat("A", 32),
		strings.Repeat("q", 32),
		"abcdefghijklmnop-abcd-efgh-ijkl",
	}

	e := newTestEnv(t)
	for _, id := range malformed {
		t.Run(id, func(t *testing.T) {
			if code := e.run("register", "--extension-id", id); code != 2 {
				t.Fatalf("exit code = %d, want 2; stderr=%q", code, e.stderr.String())
			}
			if got := e.stderr.String(); got != invalidIDLine+"\n" {
				t.Errorf("stderr = %q, want exactly %q", got, invalidIDLine+"\n")
			}
			if len(e.reg.sets) != 0 || len(e.reg.deletes) != 0 {
				t.Errorf("registry mutated: %d sets, %d deletes", len(e.reg.sets), len(e.reg.deletes))
			}
			if _, err := os.Stat(e.manifestPath()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("manifest exists after invalid register: %v", err)
			}
		})
	}
}

func TestHostPingHandler(t *testing.T) {
	e := newTestEnv(t)

	input := `{"id":"req-1","type":"request","method":"ping","params":{}}`
	inputBytes := []byte(input)
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(inputBytes)))
	stdin := bytes.NewReader(append(lenBuf, inputBytes...))

	stdout := &bytes.Buffer{}
	deps := e.deps
	deps.Stdin = stdin
	deps.Stdout = stdout

	code := Run([]string{"host"}, deps)
	if code != 0 {
		t.Fatalf("host exits %d, want 0", code)
	}

	respLenBuf := make([]byte, 4)
	if _, err := io.ReadFull(stdout, respLenBuf); err != nil {
		t.Fatalf("read response length: %v", err)
	}
	respLen := binary.LittleEndian.Uint32(respLenBuf)
	respBuf := make([]byte, respLen)
	if _, err := io.ReadFull(stdout, respBuf); err != nil {
		t.Fatalf("read response: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(respBuf, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp["id"] != "req-1" {
		t.Errorf("id = %v, want req-1", resp["id"])
	}
	if resp["type"] != "response" {
		t.Errorf("type = %v, want response", resp["type"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing or not object: %v", resp["result"])
	}
	if result["extensionVersion"] != "0.1.0" {
		t.Errorf("extensionVersion = %v, want 0.1.0", result["extensionVersion"])
	}
	if result["chromeVersion"] != "0.0.0" {
		t.Errorf("chromeVersion = %v, want 0.0.0", result["chromeVersion"])
	}
}

func TestHostExitsOnStdinClose(t *testing.T) {
	e := newTestEnv(t)

	input := `{"id":"req-1","type":"request","method":"ping","params":{}}`
	inputBytes := []byte(input)
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(inputBytes)))
	stdin := bytes.NewReader(append(lenBuf, inputBytes...))

	stdout := &bytes.Buffer{}
	deps := e.deps
	deps.Stdin = stdin
	deps.Stdout = stdout

	code := Run([]string{"host"}, deps)
	if code != 0 {
		t.Fatalf("host exits %d, want 0 (clean shutdown on EOF)", code)
	}
}

func TestHostUnsupportedMethod(t *testing.T) {
	e := newTestEnv(t)

	input := `{"id":"req-1","type":"request","method":"unknown","params":{}}`
	inputBytes := []byte(input)
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(inputBytes)))
	stdin := bytes.NewReader(append(lenBuf, inputBytes...))

	stdout := &bytes.Buffer{}
	deps := e.deps
	deps.Stdin = stdin
	deps.Stdout = stdout

	code := Run([]string{"host"}, deps)
	if code != 0 {
		t.Fatalf("host exits %d, want 0", code)
	}

	respLenBuf := make([]byte, 4)
	if _, err := io.ReadFull(stdout, respLenBuf); err != nil {
		t.Fatalf("read response length: %v", err)
	}
	respLen := binary.LittleEndian.Uint32(respLenBuf)
	respBuf := make([]byte, respLen)
	if _, err := io.ReadFull(stdout, respBuf); err != nil {
		t.Fatalf("read response: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(respBuf, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp["id"] != "req-1" {
		t.Errorf("id = %v, want req-1", resp["id"])
	}
	if resp["type"] != "response" {
		t.Errorf("type = %v, want response", resp["type"])
	}
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("error missing or not object: %v", resp["error"])
	}
	if errObj["code"] != "E_UNSUPPORTED" {
		t.Errorf("error code = %v, want E_UNSUPPORTED", errObj["code"])
	}
}
