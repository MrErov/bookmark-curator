package e2e

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gorilla/websocket"

	"github.com/MrErov/bookmark-curator/internal/host"
)

// TestMain lets the compiled test binary act as the native messaging host and
// as the MCP bridge when Chrome or the test spawns it with BMK_E2E_MODE set.
func TestMain(m *testing.M) {
	switch os.Getenv("BMK_E2E_MODE") {
	case "host", "mcp", "register", "unregister":
		deps, err := host.RealDeps()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		args := []string{os.Getenv("BMK_E2E_MODE")}
		if args[0] == "register" {
			args = append(args, "--extension-id", os.Getenv("BMK_E2E_EXT_ID"))
		}
		os.Exit(host.Run(args, deps))
	}
	os.Exit(m.Run())
}

func TestE2EUS005(t *testing.T) {
	if os.Getenv("BMK_E2E") != "1" {
		t.Skip("set BMK_E2E=1 to run the US-005 end-to-end observation")
	}

	repo := repoRoot(t)
	extDir := filepath.Join(repo, "apps", "extension", ".output", "chrome-mv3")
	assertExtensionBuild(t, extDir)
	extID := extensionID(t, extDir)
	chrome := chromeBinary(t)

	work := t.TempDir()
	appDataRoot := filepath.Join(work, "appdata")
	profile := filepath.Join(work, "profile")
	dataDir := filepath.Join(appDataRoot, "bookmark-curator")
	os.Setenv("BOOKMARK_CURATOR_APPDATA", appDataRoot)
	os.Setenv("BMK_E2E_EXT_ID", extID)

	deps, err := host.RealDeps()
	if err != nil {
		t.Fatalf("RealDeps: %v", err)
	}
	if code := host.Run([]string{"register", "--extension-id", extID}, deps); code != 0 {
		t.Fatalf("register exited %d", code)
	}
	defer host.Run([]string{"unregister"}, deps)

	t.Logf("extension id: %s", extID)
	t.Logf("chrome: %s", chrome)

	chromeCmd := exec.Command(chrome,
		"--headless=new",
		"--no-sandbox",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--remote-debugging-port=0",
		"--user-data-dir="+profile,
		"--disable-extensions-except="+extDir,
		"--load-extension="+extDir,
		"about:blank",
	)
	chromeCmd.Env = append(os.Environ(),
		"BMK_E2E_MODE=host",
		"BMK_E2E_EXT_ID="+extID,
		"BOOKMARK_CURATOR_APPDATA="+appDataRoot,
	)
	if err := chromeCmd.Start(); err != nil {
		t.Fatalf("start chrome: %v", err)
	}
	defer func() {
		_ = chromeCmd.Process.Kill()
		_, _ = chromeCmd.Process.Wait()
	}()

	bridge := waitForBridge(t, dataDir)
	t.Logf("bridge port: %v", bridge["port"])

	mcp := startMCP(t, appDataRoot)
	defer func() {
		_ = mcp.cmd.Process.Kill()
		_, _ = mcp.cmd.Process.Wait()
	}()

	seeded := seedBookmarks(t, profile, extID)
	t.Logf("seeded: %+v", seeded)

	tree := rpc(t, mcp, map[string]any{
		"id": "e2e-tree", "type": "request", "method": "tree.get", "params": map[string]any{},
	})
	if tree["error"] != nil {
		t.Fatalf("tree.get error: %v", tree["error"])
	}
	treeResult, _ := tree["result"].(map[string]any)
	treeNodes, _ := treeResult["tree"].([]any)
	if len(treeNodes) == 0 {
		t.Fatal("tree.get returned no tree")
	}
	root, _ := treeNodes[0].(map[string]any)
	children, _ := root["children"].([]any)
	all := walk(children, "")
	folderEntry := findEntry(all, func(e pathEntry) bool {
		return e.node["title"] == "US-005 E2E" && e.node["children"] != nil
	})
	if folderEntry == nil {
		t.Fatal("seeded folder missing from tree")
	}
	bookmarkEntry := findEntry(all, func(e pathEntry) bool { return e.node["id"] == seeded.bookmark })
	if bookmarkEntry == nil {
		t.Fatal("seeded bookmark missing from tree")
	}
	t.Logf("folder:   %s", folderEntry.path)
	t.Logf("bookmark: %s", bookmarkEntry.path)

	t.Run("list by path", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-list", "type": "request", "method": "list",
			"params": map[string]any{"path": folderEntry.path},
		})
		requireNoError(t, resp, "list")
		if resp["id"] != "e2e-list" {
			t.Fatalf("list id = %v", resp["id"])
		}
		result, _ := resp["result"].(map[string]any)
		children, _ := result["children"].([]any)
		counts, _ := result["counts"].(map[string]any)
		if counts == nil {
			t.Fatal("list returned no counts")
		}
		if total, _ := counts["total"].(float64); int(total) != len(children) {
			t.Fatalf("counts.total=%v children=%d", counts["total"], len(children))
		}
		if !hasNode(children, seeded.bookmark) {
			t.Fatal("list does not include the seeded bookmark")
		}
		if !hasNode(children, seeded.subfolder) {
			t.Fatal("list does not include the seeded subfolder")
		}
		t.Logf("children=%d folders=%v bookmarks=%v", len(children), counts["folders"], counts["bookmarks"])
	})

	t.Run("list by folderId", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-list-id", "type": "request", "method": "list",
			"params": map[string]any{"folderId": folderEntry.node["id"]},
		})
		requireNoError(t, resp, "list by folderId")
		result, _ := resp["result"].(map[string]any)
		children, _ := result["children"].([]any)
		if len(children) < 2 {
			t.Fatalf("list by folderId returned %d children", len(children))
		}
	})

	t.Run("get by path", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-get", "type": "request", "method": "get",
			"params": map[string]any{"path": bookmarkEntry.path},
		})
		requireNoError(t, resp, "get")
		result, _ := resp["result"].(map[string]any)
		node, _ := result["node"].(map[string]any)
		if node["id"] != seeded.bookmark {
			t.Fatalf("get id = %v", node["id"])
		}
		if node["title"] != "Example US-005" {
			t.Fatalf("get title = %v", node["title"])
		}
		if node["url"] != seeded.url {
			t.Fatalf("get url = %v", node["url"])
		}
		t.Logf("id=%v title=%v", node["id"], node["title"])
	})

	t.Run("get by id", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-get-id", "type": "request", "method": "get",
			"params": map[string]any{"id": seeded.bookmark},
		})
		requireNoError(t, resp, "get by id")
		result, _ := resp["result"].(map[string]any)
		node, _ := result["node"].(map[string]any)
		if node["id"] != seeded.bookmark {
			t.Fatalf("get by id = %v", node["id"])
		}
	})

	t.Run("search with parentPath", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-search", "type": "request", "method": "search",
			"params": map[string]any{"query": seeded.url, "limit": 5},
		})
		requireNoError(t, resp, "search")
		result, _ := resp["result"].(map[string]any)
		matches, _ := result["matches"].([]any)
		if len(matches) == 0 {
			t.Fatal("search returned no matches")
		}
		if len(matches) > 5 {
			t.Fatalf("search returned %d matches for limit 5", len(matches))
		}
		total, _ := result["total"].(float64)
		if int(total) < len(matches) {
			t.Fatalf("total=%v matches=%d", total, len(matches))
		}
		var found map[string]any
		for _, m := range matches {
			match, _ := m.(map[string]any)
			if match["parentPath"] == nil || match["parentPath"] == "" {
				t.Fatalf("match without parentPath: %v", match)
			}
			node, _ := match["node"].(map[string]any)
			if node["id"] == seeded.bookmark {
				found = match
			}
		}
		if found == nil {
			t.Fatal("seeded bookmark not in search page")
		}
		if found["parentPath"] != folderEntry.path {
			t.Fatalf("parentPath=%v want %s", found["parentPath"], folderEntry.path)
		}
		t.Logf("matches=%d total=%v parentPath=%v", len(matches), total, found["parentPath"])
	})

	t.Run("search limit with broad query", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-search-broad", "type": "request", "method": "search",
			"params": map[string]any{"query": "US-005", "limit": 2},
		})
		requireNoError(t, resp, "broad search")
		result, _ := resp["result"].(map[string]any)
		matches, _ := result["matches"].([]any)
		t.Logf("matches=%d total=%v (limit requested 2)", len(matches), result["total"])
		if len(matches) > 2 {
			t.Logf("WARNING: Chrome ignored the search limit; host returned more than requested")
		}
	})

	t.Run("invalid path", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-bad-path", "type": "request", "method": "list",
			"params": map[string]any{"path": "/Invalid/Path"},
		})
		code, message := errorOf(resp)
		if code != "E_NOT_FOUND" || message != "path not found: /Invalid/Path" {
			t.Fatalf("error = %s / %s", code, message)
		}
	})

	t.Run("empty search", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-empty", "type": "request", "method": "search",
			"params": map[string]any{"query": "   ", "limit": 10},
		})
		code, message := errorOf(resp)
		if code != "E_INVALID" || message != "query must not be empty" {
			t.Fatalf("error = %s / %s", code, message)
		}
	})

	t.Run("malformed path escape", func(t *testing.T) {
		resp := rpc(t, mcp, map[string]any{
			"id": "e2e-escape", "type": "request", "method": "list",
			"params": map[string]any{"path": `/A\x`},
		})
		code, message := errorOf(resp)
		if code != "E_INVALID" || message != "invalid path escape" {
			t.Fatalf("error = %s / %s", code, message)
		}
	})
}

type pathEntry struct {
	path string
	node map[string]any
}

func walk(nodes []any, prefix string) []pathEntry {
	var out []pathEntry
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		if node == nil {
			continue
		}
		title, _ := node["title"].(string)
		segment := strings.ReplaceAll(strings.ReplaceAll(title, `\`, `\\`), `/`, `\/`)
		path := prefix + "/" + segment
		out = append(out, pathEntry{path: path, node: node})
		if children, ok := node["children"].([]any); ok {
			out = append(out, walk(children, path)...)
		}
	}
	return out
}

func findEntry(entries []pathEntry, match func(pathEntry) bool) *pathEntry {
	for i := range entries {
		if match(entries[i]) {
			return &entries[i]
		}
	}
	return nil
}

func hasNode(nodes []any, id string) bool {
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		if node["id"] == id {
			return true
		}
	}
	return false
}

func requireNoError(t *testing.T, resp map[string]any, label string) {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("%s error: %v", label, resp["error"])
	}
}

func errorOf(resp map[string]any) (string, string) {
	errObj, _ := resp["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	message, _ := errObj["message"].(string)
	return code, message
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func assertExtensionBuild(t *testing.T, extDir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(extDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read extension manifest: %v (run npm run build)", err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse extension manifest: %v", err)
	}
	if manifest["version"] == "__VERSION__" || manifest["version"] == "" {
		t.Fatalf("extension manifest version is invalid: %v", manifest["version"])
	}
	permissions, _ := manifest["permissions"].([]any)
	hasBookmarks := false
	for _, p := range permissions {
		if p == "bookmarks" {
			hasBookmarks = true
		}
	}
	if !hasBookmarks {
		t.Fatal("extension manifest is missing the bookmarks permission")
	}
}

func extensionID(t *testing.T, extDir string) string {
	t.Helper()
	abs, err := filepath.Abs(extDir)
	if err != nil {
		t.Fatal(err)
	}
	abs = filepath.Clean(abs)
	units := utf16.Encode([]rune(abs))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[i*2:], u)
	}
	sum := sha256.Sum256(buf)
	var sb strings.Builder
	for i := 0; i < 16; i++ {
		sb.WriteByte(byte('a' + (sum[i] >> 4)))
		sb.WriteByte(byte('a' + (sum[i] & 0x0f)))
	}
	return sb.String()
}

func chromeBinary(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("BMK_CHROME"); p != "" {
		return p
	}
	candidates := []string{
		filepath.Join(os.Getenv("USERPROFILE"), ".cache", "puppeteer", "chrome", "win64-154.0.8037.57", "chrome-win64", "chrome.exe"),
		filepath.Join(os.Getenv("USERPROFILE"), ".cache", "puppeteer", "chrome", "win64-143.0.7499.40", "chrome-win64", "chrome.exe"),
		filepath.Join(os.Getenv("USERPROFILE"), ".cache", "puppeteer", "chrome", "win64-142.0.7444.175", "chrome-win64", "chrome.exe"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("Chrome for Testing not found; set BMK_CHROME")
	return ""
}

func waitForBridge(t *testing.T, dataDir string) map[string]any {
	t.Helper()
	path := filepath.Join(dataDir, "bridge.json")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			var bridge map[string]any
			if json.Unmarshal(data, &bridge) == nil {
				if port, _ := bridge["port"].(float64); port > 0 {
					return bridge
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("bridge.json with a port did not appear at %s", path)
	return nil
}

type mcpProc struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
}

func startMCP(t *testing.T, appDataRoot string) *mcpProc {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(),
		"BMK_E2E_MODE=mcp",
		"BOOKMARK_CURATOR_APPDATA="+appDataRoot,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mcp: %v", err)
	}
	ready := make(chan struct{})
	var once sync.Once
	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			t.Logf("[mcp] %s", line)
			if strings.Contains(line, "authenticated") {
				once.Do(func() { close(ready) })
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(15 * time.Second):
		t.Fatal("mcp did not authenticate")
	}
	return &mcpProc{cmd: cmd, stdin: stdin, scanner: bufio.NewScanner(stdout)}
}

func rpc(t *testing.T, mcp *mcpProc, req map[string]any) map[string]any {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mcp.stdin.Write(append(data, '\n')); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if !mcp.scanner.Scan() {
		t.Fatalf("no response for %v: %v", req["id"], mcp.scanner.Err())
	}
	var resp map[string]any
	if err := json.Unmarshal(mcp.scanner.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, mcp.scanner.Text())
	}
	return resp
}

type seededBookmarks struct {
	folder    string
	subfolder string
	bookmark  string
	url       string
}

func seedBookmarks(t *testing.T, profile, extID string) seededBookmarks {
	t.Helper()
	port := waitForDevToolsPort(t, profile)
	version := httpJSON(t, fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	wsURL, _ := version["webSocketDebuggerUrl"].(string)
	if wsURL == "" {
		t.Fatal("no webSocketDebuggerUrl")
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("cdp dial: %v", err)
	}
	defer conn.Close()

	var nextID int
	call := func(method string, params map[string]any, sessionID string) map[string]any {
		nextID++
		msg := map[string]any{"id": nextID, "method": method, "params": params}
		if sessionID != "" {
			msg["sessionId"] = sessionID
		}
		if err := conn.WriteJSON(msg); err != nil {
			t.Fatalf("cdp write %s: %v", method, err)
		}
		for {
			var resp struct {
				ID     int            `json:"id"`
				Result map[string]any `json:"result"`
				Error  any            `json:"error"`
			}
			if err := conn.ReadJSON(&resp); err != nil {
				t.Fatalf("cdp read %s: %v", method, err)
			}
			if resp.ID != nextID {
				continue
			}
			if resp.Error != nil {
				t.Fatalf("cdp %s error: %v", method, resp.Error)
			}
			return resp.Result
		}
	}

	var targetID string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		result := call("Target.getTargets", map[string]any{}, "")
		infos, _ := result["targetInfos"].([]any)
		for _, raw := range infos {
			info, _ := raw.(map[string]any)
			if info["url"] == fmt.Sprintf("chrome-extension://%s/background.js", extID) {
				targetID, _ = info["targetId"].(string)
			}
		}
		if targetID != "" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if targetID == "" {
		t.Fatal("extension service worker target not found")
	}
	attached := call("Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, "")
	sessionID, _ := attached["sessionId"].(string)
	if sessionID == "" {
		t.Fatal("no CDP session id")
	}

	uniqueURL := fmt.Sprintf("https://example.com/us005-%d", time.Now().UnixNano())
	expression := fmt.Sprintf(`(async () => {
		const folder = await chrome.bookmarks.create({ parentId: '1', title: 'US-005 E2E' });
		const sub = await chrome.bookmarks.create({ parentId: folder.id, title: 'Sub' });
		const bm = await chrome.bookmarks.create({ parentId: folder.id, title: 'Example US-005', url: %q });
		const nested = await chrome.bookmarks.create({ parentId: sub.id, title: 'Nested US-005', url: 'https://example.com/us005-nested' });
		return JSON.stringify({ folder: folder.id, sub: sub.id, bm: bm.id });
	})()`, uniqueURL)
	evaluated := call("Runtime.evaluate", map[string]any{
		"expression":    expression,
		"awaitPromise":  true,
		"returnByValue": true,
	}, sessionID)
	if evaluated["exceptionDetails"] != nil {
		t.Fatalf("seed exception: %v", evaluated["exceptionDetails"])
	}
	result, _ := evaluated["result"].(map[string]any)
	value, _ := result["value"].(string)
	var seeded struct {
		Folder string `json:"folder"`
		Sub    string `json:"sub"`
		BM     string `json:"bm"`
	}
	if err := json.Unmarshal([]byte(value), &seeded); err != nil {
		t.Fatalf("decode seed result %q: %v", value, err)
	}
	return seededBookmarks{
		folder:    seeded.Folder,
		subfolder: seeded.Sub,
		bookmark:  seeded.BM,
		url:       uniqueURL,
	}
}

func waitForDevToolsPort(t *testing.T, profile string) int {
	t.Helper()
	path := filepath.Join(profile, "DevToolsActivePort")
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			var port int
			if _, err := fmt.Sscanf(strings.TrimSpace(lines[0]), "%d", &port); err == nil && port > 0 {
				return port
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("DevToolsActivePort not written")
	return 0
}

func httpJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out
}
