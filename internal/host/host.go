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
	writeMu       sync.Mutex
	wsConn        *websocket.Conn
	wsCancel      context.CancelFunc
	authenticated bool
	closed        bool
	token         string
	listener      net.Listener
	bridgePath    string
	requests      chan map[string]any
	done          chan struct{}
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

// hostSession serializes Native Messaging I/O and MCP request processing so
// that exactly one goroutine reads the NM stream at a time.
type hostSession struct {
	deps      Deps
	nmIn      chan map[string]any
	nmWriteMu sync.Mutex
	bridge    *bridgeState
	tree      []any
	seq       int
}

func runHost(deps Deps) int {
	s := &hostSession{deps: deps, nmIn: make(chan map[string]any)}
	go s.readNM()
	return s.run()
}

func (s *hostSession) readNM() {
	defer close(s.nmIn)
	stdin := s.deps.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	for {
		msg, err := readNMMessage(stdin)
		if err != nil {
			if err != io.EOF {
				log.Printf("[host] read NM: %v", err)
			}
			return
		}
		s.nmIn <- msg
	}
}

func readNMMessage(r io.Reader) (map[string]any, error) {
	lenBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return nil, err
	}
	length := binary.LittleEndian.Uint32(lenBuf)
	if length > 1024*1024 {
		return nil, fmt.Errorf("message too large: %d bytes", length)
	}
	msgBuf := make([]byte, length)
	if _, err := io.ReadFull(r, msgBuf); err != nil {
		return nil, err
	}
	var msg map[string]any
	if err := json.Unmarshal(msgBuf, &msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func (s *hostSession) writeNM(msg map[string]any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(data)))

	s.nmWriteMu.Lock()
	defer s.nmWriteMu.Unlock()

	out := s.deps.Stdout
	if out == nil {
		out = os.Stdout
	}
	if _, err := out.Write(lenBuf); err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		return err
	}
	return nil
}

func (s *hostSession) run() int {
	var bridgeReqCh chan map[string]any

	for {
		select {
		case msg, ok := <-s.nmIn:
			if !ok {
				if s.bridge != nil && s.bridge.hasClient() {
					s.bridge.close()
				}
				return 0
			}
			s.handleNM(msg)
			if s.bridge != nil && bridgeReqCh == nil {
				bridgeReqCh = s.bridge.requests
			}
		case req := <-bridgeReqCh:
			resp := s.process(req)
			if err := s.bridge.writeToWS(resp); err != nil {
				log.Printf("[host] write response to WS: %v", err)
			}
		}
	}
}

func (s *hostSession) handleNM(msg map[string]any) {
	msgType, _ := msg["type"].(string)
	if msgType == "hello" {
		s.startBridge(msg)
		return
	}
	if msgType == "response" {
		if s.bridge != nil && s.bridge.isAuthenticated() {
			if err := s.bridge.writeToWS(msg); err != nil {
				log.Printf("[host] forward NM response: %v", err)
			}
		}
		return
	}

	// Direct mode: a request arriving on the NM stream (tests / CLI).
	resp := s.process(msg)
	if err := s.writeNM(resp); err != nil {
		log.Printf("[host] write NM response: %v", err)
	}
}

func (s *hostSession) startBridge(hello map[string]any) {
	extID, _ := hello["extensionId"].(string)
	extVersion, _ := hello["version"].(string)
	log.Printf("[host] hello from extension %s v%s", extID, extVersion)

	bridgePath := filepath.Join(s.deps.AppData, "bridge.json")
	if err := writeBridgeJSON(bridgePath, extID, extVersion, s.deps.ExePath); err != nil {
		log.Printf("[host] write bridge.json: %v", err)
		return
	}

	state := &bridgeState{
		bridgePath: bridgePath,
		requests:   make(chan map[string]any),
		done:       make(chan struct{}),
	}
	s.bridge = state
	go runWSBridge(bridgePath, s.deps, state)
}

// requestNM sends one request to the extension and waits for its response.
// Only the session goroutine may call it, which keeps the NM stream single-reader.
func (s *hostSession) requestNM(req map[string]any) map[string]any {
	reqID, _ := req["id"].(string)
	if err := s.writeNM(req); err != nil {
		return s.errorResponse(reqID, "E_CHROME", fmt.Sprintf("write to NM: %v", err))
	}

	for {
		select {
		case msg, ok := <-s.nmIn:
			if !ok {
				return s.errorResponse(reqID, "E_NO_BRIDGE", "bridge closed during request")
			}
			msgID, _ := msg["id"].(string)
			msgType, _ := msg["type"].(string)
			if msgID == reqID && msgType == "response" {
				return msg
			}
			// Unexpected traffic while waiting: keep the bridge consistent.
			s.handleUnsolicited(msg)
		case <-time.After(10 * time.Second):
			return s.errorResponse(reqID, "E_TIMEOUT", "extension response timeout")
		}
	}
}

func (s *hostSession) handleUnsolicited(msg map[string]any) {
	msgType, _ := msg["type"].(string)
	if msgType == "hello" {
		s.startBridge(msg)
		return
	}
	if s.bridge != nil && s.bridge.isAuthenticated() {
		_ = s.bridge.writeToWS(msg)
	}
}

func (s *hostSession) nextID(base string) string {
	s.seq++
	return fmt.Sprintf("%s#%d", base, s.seq)
}

func (s *hostSession) errorResponse(id, code, message string) map[string]any {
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

func (s *hostSession) process(req map[string]any) map[string]any {
	id, _ := req["id"].(string)
	method, _ := req["method"].(string)
	params, _ := req["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	switch method {
	case "ping":
		return map[string]any{
			"id":     id,
			"type":   "response",
			"result": map[string]string{"extensionVersion": "0.1.0", "chromeVersion": "0.0.0"},
		}
	case "tree.get":
		return s.handleTreeGet(id, params)
	case "list", "get":
		return s.handleListGet(id, method, params)
	case "search":
		return s.handleSearch(id, params)
	default:
		return s.errorResponse(id, "E_UNSUPPORTED", fmt.Sprintf("method %q not supported", method))
	}
}

func (s *hostSession) handleTreeGet(id string, params map[string]any) map[string]any {
	nmParams := map[string]any{}
	if subtreePath, ok := params["subtreePath"].(string); ok && subtreePath != "" {
		nmParams["subtreePath"] = subtreePath
	}

	resp := s.requestNM(map[string]any{
		"id":     s.nextID(id),
		"type":   "request",
		"method": "tree.get",
		"params": nmParams,
	})
	if resp["error"] != nil {
		resp["id"] = id
		return resp
	}

	result, ok := resp["result"].(map[string]any)
	if !ok {
		return s.errorResponse(id, "E_CHROME", "invalid tree response")
	}
	rawTree, ok := result["tree"].([]any)
	if !ok {
		return s.errorResponse(id, "E_CHROME", "invalid tree response")
	}

	subtreePath, _ := params["subtreePath"].(string)
	tree, counts, snapshotId := s.deps.processTree(rawTree, subtreePath)

	return map[string]any{
		"id":   id,
		"type": "response",
		"result": map[string]any{
			"tree":          tree,
			"counts":        counts,
			"schemaVersion": "1",
			"snapshotId":    snapshotId,
		},
	}
}

func (s *hostSession) handleListGet(id, method string, params map[string]any) map[string]any {
	nmParams := map[string]any{}

	pathVal, pathExists := params["path"]
	if pathExists {
		path, ok := pathVal.(string)
		if !ok || path == "" {
			return s.errorResponse(id, "E_INVALID", "path must be a string")
		}
		parts, err := parsePath(path)
		if err != nil {
			return s.errorResponse(id, "E_INVALID", err.Error())
		}
		tree, errResp := s.ensureTree(id)
		if errResp != nil {
			return errResp
		}
		nodeID, ok := resolvePath(tree, parts, method == "get")
		if !ok {
			if method == "list" {
				return s.errorResponse(id, "E_NOT_FOUND", "folder not found: "+path)
			}
			return s.errorResponse(id, "E_NOT_FOUND", "path not found: "+path)
		}
		if method == "list" {
			nmParams["folderId"] = nodeID
		} else {
			nmParams["id"] = nodeID
		}
	} else if method == "list" {
		folderID, _ := params["folderId"].(string)
		if folderID == "" {
			return s.errorResponse(id, "E_INVALID", "folderId is required")
		}
		nmParams["folderId"] = folderID
	} else {
		nodeID, _ := params["id"].(string)
		if nodeID == "" {
			return s.errorResponse(id, "E_INVALID", "id is required")
		}
		nmParams["id"] = nodeID
	}

	resp := s.requestNM(map[string]any{
		"id":     s.nextID(id),
		"type":   "request",
		"method": method,
		"params": nmParams,
	})
	resp["id"] = id
	return resp
}

func (s *hostSession) handleSearch(id string, params map[string]any) map[string]any {
	query, _ := params["query"].(string)
	query = strings.TrimSpace(query)
	if query == "" {
		return s.errorResponse(id, "E_INVALID", "query must not be empty")
	}

	limit := 50
	if v, ok := params["limit"].(float64); ok {
		limit = int(v)
	} else if params["limit"] != nil {
		limit = 50
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}

	// Fetch tree first for parentPath enrichment (per-request, no cache)
	var index map[string]string
	tree, errResp := s.ensureTree(id)
	if errResp != nil {
		// Propagate E_NO_BRIDGE (NM EOF); for E_CHROME, continue with nil index
		if err, ok := errResp["error"].(map[string]any); ok {
			if err["code"] == "E_NO_BRIDGE" {
				errResp["id"] = id
				return errResp
			}
		}
		index = nil
	} else {
		index = make(map[string]string)
		buildPathIndex(rootChildren(tree), "", index)
	}

	resp := s.requestNM(map[string]any{
		"id":     s.nextID(id),
		"type":   "request",
		"method": "search",
		"params": map[string]any{"query": query, "limit": limit},
	})
	if resp["error"] != nil {
		resp["id"] = id
		return resp
	}

	result, ok := resp["result"].(map[string]any)
	if !ok {
		return s.errorResponse(id, "E_CHROME", "invalid search response")
	}
	matches, _ := result["matches"].([]any)

	for _, m := range matches {
		match, _ := m.(map[string]any)
		node, _ := match["node"].(map[string]any)
		parentID, _ := node["parentId"].(string)
		if parentID == "0" {
			match["parentPath"] = ""
			continue
		}
		if index != nil {
			if parentPath, ok := index[parentID]; ok {
				match["parentPath"] = parentPath
				continue
			}
		}
		match["parentPath"] = nil
	}

	return map[string]any{
		"id":   id,
		"type": "response",
		"result": map[string]any{
			"matches": matches,
			"total":   result["total"],
		},
	}
}

// ensureTree fetches the US-004 tree for this request (no caching across requests).
func (s *hostSession) ensureTree(id string) ([]any, map[string]any) {
	resp := s.handleTreeGet(s.nextID(id), map[string]any{})
	if resp["error"] != nil {
		resp["id"] = id
		return nil, resp
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		return nil, s.errorResponse(id, "E_CHROME", "invalid tree response")
	}
	rawTree, ok := result["tree"].([]any)
	if !ok {
		return nil, s.errorResponse(id, "E_CHROME", "invalid tree response")
	}
	return rawTree, nil
}

func parsePath(path string) ([]string, error) {
	if path == "" || path == "/" {
		return nil, nil
	}
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("path must start with /")
	}

	var parts []string
	var cur strings.Builder
	for i := 1; i < len(path); i++ {
		c := path[i]
		switch c {
		case '\\':
			if i+1 >= len(path) {
				return nil, errors.New("invalid path escape")
			}
			next := path[i+1]
			if next != '/' && next != '\\' {
				return nil, errors.New("invalid path escape")
			}
			cur.WriteByte(next)
			i++
		case '/':
			if cur.Len() == 0 {
				return nil, errors.New("empty path segment")
			}
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() == 0 {
		return nil, errors.New("empty path segment")
	}
	parts = append(parts, cur.String())
	return parts, nil
}

func rootChildren(tree []any) []any {
	if len(tree) == 1 {
		if node, ok := tree[0].(map[string]any); ok {
			if id, _ := node["id"].(string); id == "0" {
				children, _ := node["children"].([]any)
				return children
			}
		}
	}
	return tree
}

func resolvePath(tree []any, parts []string, allowLeafBookmark bool) (string, bool) {
	nodes := rootChildren(tree)
	current := "0"

	for i, part := range parts {
		last := i == len(parts)-1
		found := false
		for _, n := range nodes {
			node, ok := n.(map[string]any)
			if !ok {
				continue
			}
			url, hasURL := node["url"]
			isBookmark := hasURL && url != nil
			if isBookmark && !(allowLeafBookmark && last) {
				continue
			}
			title, _ := node["title"].(string)
			if title != part {
				continue
			}
			current, _ = node["id"].(string)
			nodes, _ = node["children"].([]any)
			found = true
			break
		}
		if !found {
			return "", false
		}
	}
	return current, true
}

func buildPathIndex(nodes []any, prefix string, index map[string]string) {
	for _, n := range nodes {
		node, ok := n.(map[string]any)
		if !ok {
			continue
		}
		id, _ := node["id"].(string)
		title, _ := node["title"].(string)

		if url, isBookmark := node["url"]; isBookmark && url != nil {
			index[id] = prefix
			continue
		}

		// Folder with empty title cannot be addressed by path; skip it and its children.
		if title == "" {
			continue
		}

		path := prefix + "/" + escapePathSegment(title)
		index[id] = path
		if children, ok := node["children"].([]any); ok {
			buildPathIndex(children, path, index)
		}
	}
}

func escapePathSegment(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `/`, `\/`)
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
		"type":            "auth",
		"token":           token,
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
			"id":     id,
			"type":   "response",
			"result": map[string]string{"extensionVersion": "0.1.0", "chromeVersion": "0.0.0"},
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
			"tree":          tree,
			"counts":        counts,
			"schemaVersion": "1",
			"snapshotId":    snapshotId,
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

func runWSBridge(bridgePath string, deps Deps, state *bridgeState) {
	// Read bridge.json to get the token generated for this host session.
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
	token, _ := bridge["token"].(string)

	// Start WS server on an ephemeral loopback port.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("[host] WS listen: %v", err)
		return
	}
	port := listener.Addr().(*net.TCPAddr).Port
	log.Printf("[host] WS listening on 127.0.0.1:%d", port)

	if err := updateBridgePort(bridgePath, port); err != nil {
		log.Printf("[host] update bridge port: %v", err)
		_ = listener.Close()
		return
	}

	state.mu.Lock()
	state.token = token
	state.listener = listener
	state.mu.Unlock()

	server := &http.Server{Handler: http.HandlerFunc(state.handleWSConnection)}
	if err := server.Serve(listener); err != nil &&
		!errors.Is(err, http.ErrServerClosed) &&
		!errors.Is(err, net.ErrClosed) {
		log.Printf("[host] WS server stopped: %v", err)
	}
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

func (s *bridgeState) handleWSConnection(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{
		CheckOrigin:     func(r *http.Request) bool { return true }, // loopback only
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
	}

	s.mu.Lock()
	busy := s.wsConn != nil
	s.mu.Unlock()
	if busy {
		http.Error(w, "bridge already connected", http.StatusConflict)
		return
	}

	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[bridge] WS upgrade failed: %v", err)
		return
	}

	s.mu.Lock()
	s.wsConn = wsConn
	s.mu.Unlock()

	// First message must be auth.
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

	s.mu.Lock()
	wantToken := s.token
	s.mu.Unlock()

	providedToken, _ := authMsg["token"].(string)
	protoVer, _ := authMsg["protocolVersion"].(float64)
	if providedToken != wantToken {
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

	if err := s.writeToWS(map[string]any{"type": "auth_ok", "protocolVersion": 1}); err != nil {
		log.Printf("[bridge] auth_ok write failed: %v", err)
		s.close()
		return
	}
	log.Printf("[bridge] MCP authenticated")

	// Read loop: hand every request to the host session for processing.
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

		select {
		case s.requests <- req:
		case <-s.done:
			return
		}
	}

	s.close()
}

// hasClient reports whether a WebSocket client is currently attached.
func (s *bridgeState) hasClient() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wsConn != nil
}

func (s *bridgeState) isAuthenticated() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticated
}

func (s *bridgeState) writeToWS(req map[string]any) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	wsConn := s.wsConn
	s.mu.Unlock()

	if wsConn == nil {
		return nil
	}

	return wsConn.WriteMessage(websocket.TextMessage, data)
}

func (s *bridgeState) sendErrorAndClose(errMsg string) {
	if err := s.writeToWS(map[string]any{"type": "auth_fail", "error": errMsg}); err != nil {
		log.Printf("[bridge] auth_fail write failed: %v", err)
	}
	s.close()
}

func (s *bridgeState) close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}
	s.closed = true
	if s.done != nil {
		close(s.done)
	}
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
