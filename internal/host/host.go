package host

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// HostName is the native messaging host name Chrome expects.
	HostName = "com.bookmarkcurator.host"

	hostDescription = "Bookmark Curator native host"
	manifestName    = HostName + ".json"
	registryKey     = `Software\Google\Chrome\NativeMessagingHosts\` + HostName

	invalidExtensionID = "error: --extension-id must be 32 characters in a-p"
	usageLine          = "usage: bmk register --extension-id <id> | bmk unregister | bmk doctor | bmk host | bmk mcp"
)

var (
	extensionIDPattern = regexp.MustCompile(`^[a-p]{32}$`)
	originPattern      = regexp.MustCompile(`^chrome-extension://[a-p]{32}/$`)
)

// Manifest is the native messaging manifest Chrome reads.
type Manifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// Registry isolates the Windows registry so tests can record calls.
type Registry interface {
	SetDefault(key, value string) error
	GetDefault(key string) (string, error)
	Delete(key string) error
}

// Deps are the process-boundary dependencies of the CLI.
type Deps struct {
	Registry Registry
	AppData  string
	ExePath  string
	Stdout   io.Writer
	Stderr   io.Writer
	Stdin    io.Reader
	Bridge   *bridgeState // set on hello, for NM<->WS forwarding
}

// bridgeState tracks the WebSocket bridge connection and forwards messages
// between the WS client (MCP) and the NM connection (Chrome extension).
type bridgeState struct {
	mu            sync.Mutex
	wsConn        *websocket.Conn
	wsCancel      context.CancelFunc
	authenticated bool
	token         string
	nmWriter      io.Writer
	listener      net.Listener
	bridgePath    string
}

// ManifestPath returns the canonical manifest location inside the data dir.
func ManifestPath(appData string) string {
	return filepath.Join(appData, "native", manifestName)
}

// DataDir resolves %APPDATA%\bookmark-curator, with a test override.
func DataDir() string {
	root := os.Getenv("BOOKMARK_CURATOR_APPDATA")
	if root == "" {
		root = os.Getenv("APPDATA")
	}
	if root == "" {
		root, _ = os.UserConfigDir()
	}
	return filepath.Join(root, "bookmark-curator")
}

// RealDeps wires the real registry, data dir, executable and streams.
func RealDeps() (Deps, error) {
	exe, err := os.Executable()
	if err != nil {
		return Deps{}, err
	}
	return Deps{
		Registry: WindowsRegistry{},
		AppData:  DataDir(),
		ExePath:  exe,
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Stdin:    os.Stdin,
	}, nil
}

// Run executes one CLI command and returns its exit code.
func Run(args []string, deps Deps) int {
	if len(args) == 0 {
		return usage(deps, "missing command")
	}
	switch args[0] {
	case "register":
		return runRegister(args[1:], deps)
	case "unregister":
		return runUnregister(deps)
	case "doctor":
		return runDoctor(deps)
	case "host":
		return runHost(deps)
	case "mcp":
		return runMCP(deps)
	default:
		return usage(deps, fmt.Sprintf("unknown command %q", args[0]))
	}
}

func runRegister(args []string, deps Deps) int {
	flags := flag.NewFlagSet("register", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	extensionID := flags.String("extension-id", "", "32-char extension ID in a-p")
	if err := flags.Parse(args); err != nil {
		return usage(deps, err.Error())
	}
	if !extensionIDPattern.MatchString(*extensionID) {
		fmt.Fprintln(stderr(deps), invalidExtensionID)
		return 2
	}

	exePath, err := filepath.Abs(deps.ExePath)
	if err != nil {
		return fail(deps, err)
	}

	manifestPath := ManifestPath(deps.AppData)
	manifest := Manifest{
		Name:           HostName,
		Description:    hostDescription,
		Path:           exePath,
		Type:           "stdio",
		AllowedOrigins: []string{"chrome-extension://" + *extensionID + "/"},
	}
	if err := writeManifest(manifestPath, manifest); err != nil {
		return fail(deps, err)
	}
	if err := deps.Registry.SetDefault(registryKey, manifestPath); err != nil {
		return fail(deps, err)
	}
	return 0
}

func runUnregister(deps Deps) int {
	if _, err := deps.Registry.GetDefault(registryKey); err == nil {
		if err := deps.Registry.Delete(registryKey); err != nil {
			return fail(deps, err)
		}
	}
	if err := os.Remove(ManifestPath(deps.AppData)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(deps, err)
	}
	return 0
}

func runDoctor(deps Deps) int {
	manifestPath := ManifestPath(deps.AppData)
	var failures []string

	if value, err := deps.Registry.GetDefault(registryKey); err != nil {
		failures = append(failures, "key-missing")
	} else if !samePath(value, manifestPath) {
		failures = append(failures, "key-mismatch")
	}

	manifest, err := readManifest(manifestPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		failures = append(failures, "manifest-missing")
	case err != nil:
		failures = append(failures, "manifest-invalid")
	default:
		if !validOrigins(manifest.AllowedOrigins) {
			failures = append(failures, "origin-invalid")
		}
		if !isRegularFile(manifest.Path) {
			failures = append(failures, "binary-missing")
		}
	}

	if len(failures) == 0 {
		fmt.Fprintln(stdout(deps), "doctor: OK registered")
		return 0
	}
	for _, id := range failures {
		fmt.Fprintf(stderr(deps), "doctor: FAIL %s\n", id)
	}
	return 1
}

func runHost(deps Deps) int {
	stdin := deps.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := stdout(deps)

	// Read 4-byte length prefix (little-endian)
	buf := make([]byte, 4)
	for {
		_, err := io.ReadFull(stdin, buf)
		if err == io.EOF {
			// Clean shutdown: close bridge if exists
			if deps.Bridge != nil {
				deps.Bridge.close()
			}
			return 0 // Clean shutdown when stdin closes
		}
		if err != nil {
			return fail(deps, fmt.Errorf("read length: %w", err))
		}

		length := binary.LittleEndian.Uint32(buf)
		if length > 1024*1024 { // Chrome's 1 MB limit
			return fail(deps, fmt.Errorf("message too large: %d bytes", length))
		}

		msgBuf := make([]byte, length)
		_, err = io.ReadFull(stdin, msgBuf)
		if err != nil {
			return fail(deps, fmt.Errorf("read message: %w", err))
		}

		var req map[string]any
		if err := json.Unmarshal(msgBuf, &req); err != nil {
			return fail(deps, fmt.Errorf("unmarshal: %w", err))
		}

		// Handle "hello" message (no id, no method, type="hello")
		if msgType, _ := req["type"].(string); msgType == "hello" {
			extID, _ := req["extensionId"].(string)
			extVersion, _ := req["version"].(string)
			log.Printf("[host] hello from extension %s v%s", extID, extVersion)

			// Write bridge.json on first hello
			bridgePath := filepath.Join(deps.AppData, "bridge.json")
			if err := writeBridgeJSON(bridgePath, extID, extVersion, deps.ExePath); err != nil {
				return fail(deps, fmt.Errorf("write bridge.json: %w", err))
			}

			// Start WS server in background
			go runWSBridge(bridgePath, deps)

			continue
		}

		// Forward NM message to WS if bridge is authenticated
		if deps.Bridge != nil && deps.Bridge.isAuthenticated() {
			if err := deps.Bridge.writeToWS(req); err != nil {
				log.Printf("[host] forward to WS failed: %v", err)
			}
		}

		// Handle tree.get method (forward to extension via NM)
		if method, _ := req["method"].(string); method == "tree.get" {
			resp := deps.handleTreeGet(req)
			respBytes, err := json.Marshal(resp)
			if err != nil {
				return fail(deps, fmt.Errorf("marshal response: %w", err))
			}

			// Write 4-byte length prefix + JSON
			lenBuf := make([]byte, 4)
			binary.LittleEndian.PutUint32(lenBuf, uint32(len(respBytes)))
			if _, err := stdout.Write(lenBuf); err != nil {
				return fail(deps, fmt.Errorf("write length: %w", err))
			}
			if _, err := stdout.Write(respBytes); err != nil {
				return fail(deps, fmt.Errorf("write response: %w", err))
			}
			continue
		}

		resp := handleHostRequest(req)
		respBytes, err := json.Marshal(resp)
		if err != nil {
			return fail(deps, fmt.Errorf("marshal response: %w", err))
		}

		// Write 4-byte length prefix + JSON
		lenBuf := make([]byte, 4)
		binary.LittleEndian.PutUint32(lenBuf, uint32(len(respBytes)))
		if _, err := stdout.Write(lenBuf); err != nil {
			return fail(deps, fmt.Errorf("write length: %w", err))
		}
		if _, err := stdout.Write(respBytes); err != nil {
			return fail(deps, fmt.Errorf("write response: %w", err))
		}
	}
}

func runMCP(deps Deps) int {
	bridgePath := filepath.Join(deps.AppData, "bridge.json")

	// Read bridge.json
	data, err := os.ReadFile(bridgePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr(deps), "error: No active bridge. Open Chrome with Bookmark Curator extension enabled.\n")
			return 3
		}
		return fail(deps, fmt.Errorf("read bridge.json: %w", err))
	}

	var bridge map[string]any
	if err := json.Unmarshal(data, &bridge); err != nil {
		return fail(deps, fmt.Errorf("unmarshal bridge.json: %w", err))
	}

	// Check staleness: pid not running OR startedAt > 30s ago
	pid, _ := bridge["pid"].(float64)
	startedAtStr, _ := bridge["startedAt"].(string)
	startedAt, _ := time.Parse(time.RFC3339, startedAtStr)

	stale := false
	if pid > 0 {
		if _, err := os.FindProcess(int(pid)); err != nil {
			stale = true
		}
	}
	if time.Since(startedAt) > 30*time.Second {
		stale = true
	}
	if stale {
		fmt.Fprintf(stderr(deps), "error: No active bridge. Open Chrome with Bookmark Curator extension enabled.\n")
		return 3
	}

	port, _ := bridge["port"].(float64)
	token, _ := bridge["token"].(string)

	// Connect to WebSocket
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d", int(port))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return fail(deps, fmt.Errorf("WS dial: %w", err))
	}
	defer conn.Close()

	// Authenticate
	authMsg := map[string]any{
		"type":           "auth",
		"token":          token,
		"protocolVersion": 1,
	}
	if err := conn.WriteJSON(authMsg); err != nil {
		return fail(deps, fmt.Errorf("auth write: %w", err))
	}

	var authResp map[string]any
	if err := conn.ReadJSON(&authResp); err != nil {
		return fail(deps, fmt.Errorf("auth read: %w", err))
	}
	if authResp["type"] != "auth_ok" {
		errMsg, _ := authResp["error"].(string)
		return fail(deps, fmt.Errorf("auth failed: %s", errMsg))
	}

	log.Printf("[mcp] authenticated, starting bridge")

	// Forward stdin -> WS, WS -> stdout
	errChan := make(chan error, 2)

	// stdin -> WS
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := scanner.Bytes()
			var req map[string]any
			if err := json.Unmarshal(line, &req); err != nil {
				log.Printf("[mcp] invalid stdin JSON: %v", err)
				continue
			}
			if err := conn.WriteJSON(req); err != nil {
				errChan <- fmt.Errorf("WS write: %w", err)
				return
			}
		}
		if err := scanner.Err(); err != nil {
			errChan <- fmt.Errorf("stdin scan: %w", err)
		}
	}()

	// WS -> stdout
	go func() {
		for {
			var resp map[string]any
			if err := conn.ReadJSON(&resp); err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
					return
				}
				errChan <- fmt.Errorf("WS read: %w", err)
				return
			}
			data, _ := json.Marshal(resp)
			fmt.Println(string(data))
		}
	}()

	select {
	case err := <-errChan:
		return fail(deps, err)
	case <-ctx.Done():
		return 0
	}
}

func writeManifest(path string, manifest Manifest) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "."+manifestName+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	tmpPath = ""
	return nil
}

func readManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, err
	}
	if err := validateManifest(manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func validateManifest(manifest Manifest) error {
	switch {
	case manifest.Name != HostName:
		return fmt.Errorf("manifest name %q, want %q", manifest.Name, HostName)
	case manifest.Description == "":
		return errors.New("manifest description is empty")
	case manifest.Type != "stdio":
		return fmt.Errorf("manifest type %q, want stdio", manifest.Type)
	case manifest.Path == "" || !filepath.IsAbs(manifest.Path):
		return fmt.Errorf("manifest path %q is not absolute", manifest.Path)
	}
	return nil
}

func validOrigins(origins []string) bool {
	if len(origins) == 0 {
		return false
	}
	for _, origin := range origins {
		if !originPattern.MatchString(origin) {
			return false
		}
	}
	return true
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func handleHostRequest(req map[string]any) map[string]any {
	id, _ := req["id"].(string)
	method, _ := req["method"].(string)

	if method == "ping" {
		return map[string]any{
			"id":      id,
			"type":    "response",
			"result":  map[string]string{"extensionVersion": "0.1.0", "chromeVersion": "0.0.0"},
		}
	}

	return map[string]any{
		"id":   id,
		"type": "response",
		"error": map[string]any{
			"code":    "E_UNSUPPORTED",
			"message": fmt.Sprintf("method %q not supported", method),
			"data":    map[string]any{},
		},
	}
}

func (e *Deps) handleTreeGet(req map[string]any) map[string]any {
	id, _ := req["id"].(string)
	params, _ := req["params"].(map[string]any)
	subtreePath, _ := params["subtreePath"].(string)

	// Forward tree.get to extension via NM
	nmReq := map[string]any{
		"id":     id,
		"type":   "request",
		"method": "tree.get",
		"params": map[string]any{},
	}
	if subtreePath != "" {
		nmReq["params"].(map[string]any)["subtreePath"] = subtreePath
	}

	nmReqBytes, _ := json.Marshal(nmReq)
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(nmReqBytes)))

	// Write to NM (stdout)
	stdout := e.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	if _, err := stdout.Write(lenBuf); err != nil {
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("write to NM: %v", err))
	}
	if _, err := stdout.Write(nmReqBytes); err != nil {
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("write to NM: %v", err))
	}

	// Read response from extension via NM (stdin)
	stdin := e.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}

	// Read 4-byte length prefix
	respLenBuf := make([]byte, 4)
	if _, err := io.ReadFull(stdin, respLenBuf); err != nil {
		if err == io.EOF {
			return e.errorResponse(id, "E_NO_BRIDGE", "bridge closed during request")
		}
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("read NM length: %v", err))
	}

	length := binary.LittleEndian.Uint32(respLenBuf)
	if length > 1024*1024 {
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("response too large: %d bytes", length))
	}

	msgBuf := make([]byte, length)
	if _, err := io.ReadFull(stdin, msgBuf); err != nil {
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("read NM message: %v", err))
	}

	var extResp map[string]any
	if err := json.Unmarshal(msgBuf, &extResp); err != nil {
		return e.errorResponse(id, "E_CHROME", fmt.Sprintf("unmarshal extension response: %v", err))
	}

	// Process extension response
	result, ok := extResp["result"].(map[string]any)
	if !ok {
		return e.errorResponse(id, "E_CHROME", "extension response missing result")
	}

	rawTree, ok := result["tree"].([]any)
	if !ok {
		return e.errorResponse(id, "E_CHROME", "extension response missing tree")
	}

	// Compute snapshotId, counts, and resolve subtree if needed
	tree, counts, snapshotId := e.processTree(rawTree, subtreePath)

	return map[string]any{
		"id":   id,
		"type": "response",
		"result": map[string]any{
			"tree":         tree,
			"counts":       counts,
			"schemaVersion": "1",
			"snapshotId":   snapshotId,
		},
	}
}

func (e *Deps) processTree(rawTree []any, subtreePath string) ([]any, map[string]any, string) {
	// Compute counts and snapshotId in single traversal
	counts := map[string]any{
		"folders":    0,
		"bookmarks":  0,
		"total":      0,
		"uniqueUrls": 0,
	}
	urlSet := make(map[string]bool)

	var resolveSubtree func(nodes []any, pathParts []string) []any

	resolveSubtree = func(nodes []any, pathParts []string) []any {
		if len(pathParts) == 0 {
			return nodes
		}
		target := pathParts[0]
		for _, n := range nodes {
			node := n.(map[string]any)
			if node["title"] == target && node["url"] == nil {
				children, _ := node["children"].([]any)
				return resolveSubtree(children, pathParts[1:])
			}
		}
		return []any{}
	}

	var walk func(nodes []any)
	walk = func(nodes []any) {
		for _, n := range nodes {
			node := n.(map[string]any)
			counts["total"] = counts["total"].(int) + 1
			if node["url"] == nil { // folder
				counts["folders"] = counts["folders"].(int) + 1
				if children, ok := node["children"].([]any); ok {
					walk(children)
				}
			} else {
				counts["bookmarks"] = counts["bookmarks"].(int) + 1
				if url, ok := node["url"].(string); ok {
					urlSet[url] = true
				}
			}
		}
	}

	walk(rawTree)
	counts["uniqueUrls"] = len(urlSet)

	// Resolve subtree if path provided
	finalTree := rawTree
	if subtreePath != "" && subtreePath != "/" {
		pathParts := strings.Split(strings.Trim(subtreePath, "/"), "/")
		// Escape handling: \/ -> /
		for i, part := range pathParts {
			pathParts[i] = strings.ReplaceAll(part, "\\/", "/")
		}
		subtree := resolveSubtree(rawTree, pathParts)
		if len(subtree) > 0 {
			finalTree = subtree
		}
	}

	// Compute snapshotId as SHA-256 of canonical full tree JSON
	canonicalJSON, _ := json.Marshal(rawTree)
	var canonical any
	_ = json.Unmarshal(canonicalJSON, &canonical)
	canonData, _ := json.Marshal(canonical)
	hash := sha256.Sum256(canonData)
	snapshotId := fmt.Sprintf("%x", hash)

	return finalTree, counts, snapshotId
}

func (e *Deps) errorResponse(id, code, message string) map[string]any {
	return map[string]any{
		"id":   id,
		"type": "response",
		"error": map[string]any{
			"code":    code,
			"message": message,
			"data":    map[string]any{},
		},
	}
}

func writeBridgeJSON(path, extID, extVersion, exePath string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	tokenStr := base64.RawURLEncoding.EncodeToString(token)

	bridge := map[string]any{
		"schemaVersion": 1,
		"port":          0, // will be filled by WS server
		"token":         tokenStr,
		"pid":           os.Getpid(),
		"extensionId":   extID,
		"version":       extVersion,
		"startedAt":     time.Now().UTC().Format(time.RFC3339),
	}

	data, err := json.MarshalIndent(bridge, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	// Write atomically
	tmp, err := os.CreateTemp(dir, ".bridge.json.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func runWSBridge(bridgePath string, deps Deps) {
	// Read bridge.json to get token
	data, err := os.ReadFile(bridgePath)
	if err != nil {
		log.Printf("[host] read bridge.json for WS: %v", err)
		return
	}
	var bridge map[string]any
	if err := json.Unmarshal(data, &bridge); err != nil {
		log.Printf("[host] unmarshal bridge.json for WS: %v", err)
		return
	}
	token := bridge["token"].(string)

	// Start WS server on ephemeral port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("[host] WS listen: %v", err)
		return
	}
	port := listener.Addr().(*net.TCPAddr).Port
	log.Printf("[host] WS listening on 127.0.0.1:%d", port)

	// Update bridge.json with port
	if err := updateBridgePort(bridgePath, port); err != nil {
		log.Printf("[host] update bridge port: %v", err)
		listener.Close()
		return
	}

	// Create bridge state and attach to deps for NM->WS forwarding
	state := &bridgeState{
		token:      token,
		nmWriter:   deps.Stdout,
		listener:   listener,
		bridgePath: bridgePath,
	}
	deps.Bridge = state

	// Accept connections in background
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go state.handleWSConnection(conn)
		}
	}()

	// Note: The main loop handles stdin EOF and will signal shutdown.
	// For tests, we just start the server and return.
}

// updateBridgePort updates the port field in bridge.json atomically
func updateBridgePort(bridgePath string, port int) error {
	data, err := os.ReadFile(bridgePath)
	if err != nil {
		return err
	}
	var bridge map[string]any
	if err := json.Unmarshal(data, &bridge); err != nil {
		return err
	}
	bridge["port"] = port
	newData, err := json.MarshalIndent(bridge, "", "  ")
	if err != nil {
		return err
	}
	newData = append(newData, '\n')
	return os.WriteFile(bridgePath, newData, 0o600)
}

func (s *bridgeState) handleWSConnection(conn net.Conn) {
	s.mu.Lock()
	if s.wsConn != nil {
		s.mu.Unlock()
		conn.Close()
		return
	}

	// Upgrade to WebSocket using gorilla/websocket
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true }, // localhost only
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
	}

	// Create a fake HTTP request for the upgrade
	// We need to construct a minimal HTTP request to satisfy the upgrader
	req, err := http.NewRequest("GET", "/", nil)
	if err != nil {
		log.Printf("[bridge] failed to create HTTP request: %v", err)
		s.mu.Unlock()
		conn.Close()
		return
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Sec-WebSocket-Version", "13")

	// Use a custom response writer that wraps the net.Conn
	rw := &wsResponseWriter{conn: conn, header: http.Header{}}

	wsConn, err := upgrader.Upgrade(rw, req, nil)
	if err != nil {
		log.Printf("[bridge] WS upgrade failed: %v", err)
		s.mu.Unlock()
		conn.Close()
		return
	}

	s.wsConn = wsConn
	s.wsCancel = func() {}
	s.mu.Unlock()

	// Read first message (must be auth)
	_, msg, err := wsConn.ReadMessage()
	if err != nil {
		log.Printf("[bridge] auth read failed: %v", err)
		s.close()
		return
	}

	var authMsg map[string]any
	if err := json.Unmarshal(msg, &authMsg); err != nil {
		s.sendErrorAndClose("invalid auth message")
		return
	}

	if authMsg["type"] != "auth" {
		s.sendErrorAndClose("first message must be auth")
		return
	}

	providedToken, _ := authMsg["token"].(string)
	protoVer, _ := authMsg["protocolVersion"].(float64)
	if providedToken != s.token {
		s.sendErrorAndClose("invalid token")
		return
	}
	if protoVer != 1 {
		s.sendErrorAndClose("unsupported protocol version")
		return
	}

	s.mu.Lock()
	s.authenticated = true
	s.mu.Unlock()

	// Send auth_ok
	authOk := map[string]any{"type": "auth_ok", "protocolVersion": 1}
	authOkData, _ := json.Marshal(authOk)
	if err := wsConn.WriteMessage(websocket.TextMessage, authOkData); err != nil {
		log.Printf("[bridge] auth_ok write failed: %v", err)
		s.close()
		return
	}
	log.Printf("[bridge] MCP authenticated")

	// Read loop
	for {
		_, msg, err := wsConn.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				log.Printf("[bridge] WS closed normally")
			} else {
				log.Printf("[bridge] WS read error: %v", err)
			}
			break
		}

		var req map[string]any
		if err := json.Unmarshal(msg, &req); err != nil {
			log.Printf("[bridge] unmarshal WS message failed: %v", err)
			continue
		}

		// Forward to NM (stdout)
		if err := s.writeToNM(req); err != nil {
			log.Printf("[bridge] write to NM failed: %v", err)
			break
		}
	}

	s.close()
}

func (s *bridgeState) forwardWSToNM(ctx context.Context) {
	// This is a placeholder - in the full implementation, we'd need a way
	// to read from NM and forward to WS. For now, the main loop handles NM->WS.
}

func (s *bridgeState) writeToNM(req map[string]any) error {
	s.mu.Lock()
	writer := s.nmWriter
	s.mu.Unlock()

	if writer == nil {
		return nil
	}

	data, err := json.Marshal(req)
	if err != nil {
		return err
	}

	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(data)))
	if _, err := writer.Write(lenBuf); err != nil {
		return err
	}
	if _, err := writer.Write(data); err != nil {
		return err
	}
	return nil
}

func (s *bridgeState) isAuthenticated() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticated
}

// wsResponseWriter wraps a net.Conn to satisfy http.ResponseWriter for websocket upgrade
type wsResponseWriter struct {
	conn   net.Conn
	header http.Header
}

func (rw *wsResponseWriter) Header() http.Header {
	return rw.header
}

func (rw *wsResponseWriter) Write(buf []byte) (int, error) {
	return rw.conn.Write(buf)
}

func (rw *wsResponseWriter) WriteHeader(statusCode int) {
	// Status is written by the upgrader; we just pass through
}

func (s *bridgeState) writeToWS(req map[string]any) error {
	s.mu.Lock()
	wsConn := s.wsConn
	s.mu.Unlock()

	if wsConn == nil {
		return nil
	}

	data, err := json.Marshal(req)
	if err != nil {
		return err
	}

	return wsConn.WriteMessage(websocket.TextMessage, data)
}

func (s *bridgeState) sendErrorAndClose(errMsg string) {
	s.mu.Lock()
	wsConn := s.wsConn
	s.mu.Unlock()

	if wsConn != nil {
		errResp := map[string]any{
			"type":  "auth_fail",
			"error": errMsg,
		}
		data, _ := json.Marshal(errResp)
		_ = wsConn.WriteMessage(websocket.TextMessage, data)
		wsConn.Close()
	}
	s.close()
}

func (s *bridgeState) close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.wsCancel != nil {
		s.wsCancel()
	}
	if s.wsConn != nil {
		s.wsConn.Close()
		s.wsConn = nil
	}
	if s.listener != nil {
		s.listener.Close()
		s.listener = nil
	}
	// Delete bridge.json on shutdown
	if s.bridgePath != "" {
		_ = os.Remove(s.bridgePath)
	}
	s.authenticated = false
}

func usage(deps Deps, message string) int {
	fmt.Fprintf(stderr(deps), "error: %s\n", message)
	fmt.Fprintln(stderr(deps), usageLine)
	return 2
}

func fail(deps Deps, err error) int {
	fmt.Fprintf(stderr(deps), "error: %v\n", err)
	return 1
}

func stdout(deps Deps) io.Writer {
	if deps.Stdout == nil {
		return io.Discard
	}
	return deps.Stdout
}

func stderr(deps Deps) io.Writer {
	if deps.Stderr == nil {
		return io.Discard
	}
	return deps.Stderr
}