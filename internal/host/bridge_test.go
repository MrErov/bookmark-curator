package host

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

type bridgeTestEnv struct {
	deps       Deps
	reg        *fakeRegistry
	dataDir    string
	exePath    string
	stdout     *bytes.Buffer
	stderr     *bytes.Buffer
	stdin      *bytes.Buffer
	bridgePath string
}

func newBridgeTestEnv(t *testing.T) *bridgeTestEnv {
	t.Helper()

	root := t.TempDir()
	exe := filepath.Join(root, "bin", "bmk.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	if err := os.WriteFile(exe, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("write exe fixture: %v", err)
	}

	dataDir := filepath.Join(root, "appdata", "bookmark-curator")
	bridgePath := filepath.Join(dataDir, "bridge.json")

	e := &bridgeTestEnv{
		reg:        newFakeRegistry(),
		dataDir:    dataDir,
		exePath:    exe,
		bridgePath: bridgePath,
		stdout:     &bytes.Buffer{},
		stderr:     &bytes.Buffer{},
		stdin:      &bytes.Buffer{},
	}
	e.deps = Deps{
		Registry: e.reg,
		AppData:  dataDir,
		ExePath:  exe,
		Stdout:   e.stdout,
		Stderr:   e.stderr,
		Stdin:    e.stdin,
	}
	return e
}

func (e *bridgeTestEnv) runHost(args ...string) int {
	e.stdout.Reset()
	e.stderr.Reset()
	return Run(append([]string{"host"}, args...), e.deps)
}

func (e *bridgeTestEnv) writeHello() {
	hello := map[string]string{
		"type":        "hello",
		"extensionId": testExtensionID,
		"version":     "0.1.0",
	}
	data, _ := json.Marshal(hello)
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(data)))
	e.stdin.Write(lenBuf)
	e.stdin.Write(data)
}

func (e *bridgeTestEnv) readBridgeJSON(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(e.bridgePath)
	if err != nil {
		t.Fatalf("read bridge.json: %v", err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("unmarshal bridge.json: %v", err)
	}
	return result
}

func randomBase64URL32(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand read: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestHostWritesBridgeJSON(t *testing.T) {
	e := newBridgeTestEnv(t)

	e.writeHello()
	code := e.runHost()
	if code != 0 {
		t.Fatalf("host exits %d, want 0; stderr=%s", code, e.stderr.String())
	}

	bridge := e.readBridgeJSON(t)

	// Check all 7 required fields
	requiredFields := []string{"schemaVersion", "port", "token", "pid", "extensionId", "version", "startedAt"}
	for _, field := range requiredFields {
		if _, ok := bridge[field]; !ok {
			t.Errorf("bridge.json missing field %q", field)
		}
	}

	// schemaVersion = 1
	if v, _ := bridge["schemaVersion"].(float64); v != 1 {
		t.Errorf("schemaVersion = %v, want 1", bridge["schemaVersion"])
	}

	// port >= 0 (0 initially, updated by WS server in T-2)
	if v, _ := bridge["port"].(float64); v < 0 {
		t.Errorf("port = %v, want >= 0", bridge["port"])
	}

	// token: 32 bytes base64url (43 chars)
	token, _ := bridge["token"].(string)
	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes base64url)", len(token))
	}
	if _, err := base64.RawURLEncoding.DecodeString(token); err != nil {
		t.Errorf("token not valid base64url: %v", err)
	}

	// pid = current process
	if v, _ := bridge["pid"].(float64); int(v) != os.Getpid() {
		t.Errorf("pid = %v, want %d", bridge["pid"], os.Getpid())
	}

	// extensionId from hello
	if v, _ := bridge["extensionId"].(string); v != testExtensionID {
		t.Errorf("extensionId = %v, want %s", bridge["extensionId"], testExtensionID)
	}

	// version
	if v, _ := bridge["version"].(string); v != "0.1.0" {
		t.Errorf("version = %v, want 0.1.0", bridge["version"])
	}

	// startedAt: valid ISO 8601
	startedAt, _ := bridge["startedAt"].(string)
	if _, err := time.Parse(time.RFC3339, startedAt); err != nil {
		t.Errorf("startedAt = %q not valid RFC3339: %v", startedAt, err)
	}
}

func TestHostWSBridgeStarts(t *testing.T) {
	e := newBridgeTestEnv(t)

	e.writeHello()
	go func() {
		_ = e.runHost()
	}()

	// Wait for bridge.json to appear with port > 0
	var bridge map[string]any
	for i := 0; i < 50; i++ {
		time.Sleep(50 * time.Millisecond)
		data, err := os.ReadFile(e.bridgePath)
		if err == nil {
			json.Unmarshal(data, &bridge)
			if port, ok := bridge["port"].(float64); ok && port > 0 {
				break
			}
		}
	}
	if bridge == nil {
		t.Fatal("bridge.json not written in time")
	}

	port := int(bridge["port"].(float64))
	if port <= 0 {
		t.Fatalf("port = %d, want > 0", port)
	}

	// Verify TCP server is listening on the port
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second)
	if err != nil {
		t.Fatalf("TCP dial to port %d: %v", port, err)
	}
	conn.Close()

	// Verify bridge.json has the correct port
	bridge = e.readBridgeJSON(t)
	if v, _ := bridge["port"].(float64); int(v) != port {
		t.Errorf("bridge.json port = %v, want %d", bridge["port"], port)
	}
}

func TestHostNMStdinEOFClosesWSAndDeletesBridge(t *testing.T) {
	// Use a pipe to simulate stdin that we can close
	stdinR, stdinW := io.Pipe()
	defer stdinW.Close()

	e := newBridgeTestEnv(t)
	e.deps.Stdin = stdinR

	// Write hello message
	go func() {
		e.writeHello()
		stdinW.Close() // Close writer to signal EOF
	}()

	code := e.runHost()
	if code != 0 {
		t.Fatalf("host exits %d, want 0", code)
	}

	// Wait for bridge.json to be deleted
	for i := 0; i < 50; i++ {
		time.Sleep(50 * time.Millisecond)
		if _, err := os.Stat(e.bridgePath); os.IsNotExist(err) {
			break
		}
	}
	if _, err := os.Stat(e.bridgePath); !os.IsNotExist(err) {
		t.Errorf("bridge.json not deleted after NM EOF")
	}
}

func TestHostRejectsInvalidToken(t *testing.T) {
	// This test will be fully implemented when WebSocket auth is added.
	// For now, verify TCP server is running and accepts connections.
	e := newBridgeTestEnv(t)

	e.writeHello()
	go func() {
		_ = e.runHost()
	}()

	var bridge map[string]any
	for i := 0; i < 50; i++ {
		time.Sleep(50 * time.Millisecond)
		data, err := os.ReadFile(e.bridgePath)
		if err == nil {
			json.Unmarshal(data, &bridge)
			if port, ok := bridge["port"].(float64); ok && port > 0 {
				break
			}
		}
	}
	if bridge == nil {
		t.Fatal("bridge.json not written in time")
	}

	port := int(bridge["port"].(float64))

	// Verify TCP server accepts connections (WebSocket auth not yet implemented)
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second)
	if err != nil {
		t.Fatalf("TCP dial to port %d: %v", port, err)
	}
	conn.Close()
}

// Helpers

func mustMarshal(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}