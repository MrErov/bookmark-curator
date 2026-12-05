package host

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// --- NM framing helpers (test-local) ---

func readNMFrame(r io.Reader) (map[string]any, error) {
	lenBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return nil, err
	}
	length := binary.LittleEndian.Uint32(lenBuf)
	if length > 1024*1024 {
		return nil, fmt.Errorf("frame too large: %d", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var msg map[string]any
	if err := json.Unmarshal(body, &msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func writeNMFrame(w io.Writer, msg map[string]any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(body)))
	if _, err := w.Write(lenBuf); err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

// --- fake extension ---

type fakeExtension struct {
	in      *io.PipeReader // host stdout (NM requests)
	out     *io.PipeWriter // host stdin (NM responses)
	handler func(req map[string]any) map[string]any
	closeOn map[string]bool
	mu      sync.Mutex
}

func (f *fakeExtension) run() {
	defer f.out.Close()
	for {
		req, err := readNMFrame(f.in)
		if err != nil {
			return
		}
		msgType, _ := req["type"].(string)
		if msgType != "request" {
			continue
		}
		method, _ := req["method"].(string)
		if f.closeOn[method] {
			return // simulate NM EOF mid-request
		}
		resp := f.handler(req)
		if resp == nil {
			continue
		}
		f.mu.Lock()
		err = writeNMFrame(f.out, resp)
		f.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// --- recorder ---

type recorder struct {
	mu     sync.Mutex
	counts map[string]int
	params map[string][]map[string]any
}

func newRecorder() *recorder {
	return &recorder{counts: map[string]int{}, params: map[string][]map[string]any{}}
}

func (r *recorder) record(req map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	method, _ := req["method"].(string)
	r.counts[method]++
	params, _ := req["params"].(map[string]any)
	r.params[method] = append(r.params[method], params)
}

func (r *recorder) count(method string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts[method]
}

func (r *recorder) lastParams(method string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.params[method]
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

// --- MCP harness ---

type mcpHarness struct {
	t          *testing.T
	stdinW     *io.PipeWriter
	stdoutR    *io.PipeReader
	bridgePath string
	hostDone   chan int
}

func newMCPHarness(t *testing.T, handler func(map[string]any) map[string]any, closeOn map[string]bool) *mcpHarness {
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
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderr := &bytes.Buffer{}

	deps := Deps{
		Registry: newFakeRegistry(),
		AppData:  dataDir,
		ExePath:  exe,
		Stdin:    stdinR,
		Stdout:   stdoutW,
		Stderr:   stderr,
	}

	h := &mcpHarness{
		t:          t,
		stdinW:     stdinW,
		stdoutR:    stdoutR,
		bridgePath: filepath.Join(dataDir, "bridge.json"),
		hostDone:   make(chan int, 1),
	}

	ext := &fakeExtension{in: stdoutR, out: stdinW, handler: handler, closeOn: closeOn}
	go ext.run()
	go func() { h.hostDone <- Run([]string{"host"}, deps) }()

	if err := writeNMFrame(stdinW, map[string]any{
		"type":        "hello",
		"extensionId": testExtensionID,
		"version":     "0.1.0",
	}); err != nil {
		t.Fatalf("write hello: %v", err)
	}

	t.Cleanup(func() {
		_ = stdinW.Close()
		select {
		case <-h.hostDone:
		case <-time.After(5 * time.Second):
		}
	})

	return h
}

func (h *mcpHarness) connect() *websocket.Conn {
	h.t.Helper()

	var bridge map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(h.bridgePath)
		if err == nil {
			var parsed map[string]any
			if json.Unmarshal(data, &parsed) == nil {
				if port, ok := parsed["port"].(float64); ok && port > 0 {
					bridge = parsed
					break
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if bridge == nil {
		h.t.Fatal("bridge.json not ready with a port")
	}

	port := int(bridge["port"].(float64))
	token, _ := bridge["token"].(string)

	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d", port), nil)
	if err != nil {
		h.t.Fatalf("WS dial: %v", err)
	}
	h.t.Cleanup(func() { conn.Close() })

	if err := conn.WriteJSON(map[string]any{"type": "auth", "token": token, "protocolVersion": 1}); err != nil {
		h.t.Fatalf("auth write: %v", err)
	}
	var authResp map[string]any
	if err := conn.ReadJSON(&authResp); err != nil {
		h.t.Fatalf("auth read: %v", err)
	}
	if authResp["type"] != "auth_ok" {
		h.t.Fatalf("auth failed: %v", authResp)
	}
	return conn
}

func (h *mcpHarness) closeNM() {
	_ = h.stdinW.Close()
}

func (h *mcpHarness) request(conn *websocket.Conn, req map[string]any) map[string]any {
	h.t.Helper()

	if err := conn.WriteJSON(req); err != nil {
		h.t.Fatalf("WS write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var resp map[string]any
	if err := conn.ReadJSON(&resp); err != nil {
		h.t.Fatalf("WS read: %v", err)
	}
	return resp
}

// --- fixtures ---

func folderNode(id string, parent any, index int, title string, children ...any) map[string]any {
	node := map[string]any{
		"id": id, "parentId": parent, "index": index, "title": title,
		"children": children,
	}
	return node
}

func bookmarkNode(id string, parent any, index int, title, url string) map[string]any {
	return map[string]any{
		"id": id, "parentId": parent, "index": index, "title": title,
		"url": url, "dateAdded": "123",
	}
}

func us005Tree() []any {
	return []any{
		folderNode("0", nil, 0, "",
			folderNode("1", "0", 0, "Bookmarks Bar",
				folderNode("2", "1", 0, "Development",
					bookmarkNode("3", "2", 0, "Example", "https://example.com"),
					folderNode("4", "2", 1, "Empty"),
				),
				folderNode("5", "1", 1, "A/B"),
				folderNode("6", "1", 2, `A\B`),
				folderNode("7", "1", 3, "",
					bookmarkNode("8", "7", 0, "Hidden", "https://hidden.example"),
				),
				folderNode("9", "1", 4, "Duplicate",
					bookmarkNode("10", "9", 0, "Dup", "https://one.example"),
					bookmarkNode("11", "9", 1, "Dup", "https://two.example"),
				),
				folderNode("12", "1", 5, "Case"),
				folderNode("13", "1", 6, "case"),
			),
			folderNode("14", "0", 1, "Other Bookmarks"),
		),
	}
}

func minimalTree(developmentID string) []any {
	return []any{
		folderNode("0", nil, 0, "",
			folderNode("1", "0", 0, "Bookmarks Bar",
				folderNode(developmentID, "1", 0, "Development",
					bookmarkNode("3", developmentID, 0, "Example", "https://example.com"),
				),
			),
		),
	}
}

func treeResult(id string, tree []any) map[string]any {
	return map[string]any{
		"id": id, "type": "response",
		"result": map[string]any{
			"tree":          tree,
			"counts":        map[string]any{"folders": 2, "bookmarks": 1, "total": 3, "uniqueUrls": 1},
			"schemaVersion": "1",
			"snapshotId":    "unused",
		},
	}
}

func errorFixture(id, code, message string) map[string]any {
	return map[string]any{
		"id": id, "type": "response",
		"error": map[string]any{"code": code, "message": message, "data": map[string]any{}},
	}
}

func assertError(t *testing.T, resp map[string]any, wantCode, wantMessagePart string) {
	t.Helper()
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error: %v", resp)
	}
	if errObj["code"] != wantCode {
		t.Errorf("error code = %v, want %s", errObj["code"], wantCode)
	}
	msg, _ := errObj["message"].(string)
	if wantMessagePart != "" && !bytes.Contains([]byte(msg), []byte(wantMessagePart)) {
		t.Errorf("error message = %q, want to contain %q", msg, wantMessagePart)
	}
	if _, ok := errObj["data"].(map[string]any); !ok {
		t.Errorf("error data = %v, want JSON object", errObj["data"])
	}
}

func assertNoError(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("unexpected error: %v", resp["error"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing: %v", resp)
	}
	return result
}

func newTreeHarness(t *testing.T, tree []any, rec *recorder, handle func(map[string]any) map[string]any) *mcpHarness {
	t.Helper()
	return newMCPHarness(t, func(req map[string]any) map[string]any {
		rec.record(req)
		id, _ := req["id"].(string)
		if req["method"] == "tree.get" {
			return treeResult(id, tree)
		}
		if handle != nil {
			return handle(req)
		}
		return errorFixture(id, "E_UNSUPPORTED", "unexpected method")
	}, nil)
}

func listResponse(id, folderID string, children []any, folders, bookmarks int) map[string]any {
	return map[string]any{
		"id": id, "type": "response",
		"result": map[string]any{
			"children": children,
			"counts": map[string]any{
				"folders": folders, "bookmarks": bookmarks, "total": folders + bookmarks,
			},
		},
	}
}

func expectFolder(rec *recorder, folderID string, children []any, folders, bookmarks int) func(map[string]any) map[string]any {
	return func(req map[string]any) map[string]any {
		id, _ := req["id"].(string)
		if req["method"] != "list" {
			return errorFixture(id, "E_UNSUPPORTED", "unexpected method")
		}
		params, _ := req["params"].(map[string]any)
		if params["folderId"] != folderID {
			return errorFixture(id, "E_CHROME", "expected folderId "+folderID+", got "+fmt.Sprint(params["folderId"]))
		}
		return listResponse(id, folderID, children, folders, bookmarks)
	}
}

func listReq(id string, params map[string]any) map[string]any {
	return map[string]any{"id": id, "type": "request", "method": "list", "params": params}
}

func getReq(id string, params map[string]any) map[string]any {
	return map[string]any{"id": id, "type": "request", "method": "get", "params": params}
}

func searchReq(id string, params map[string]any) map[string]any {
	return map[string]any{"id": id, "type": "request", "method": "search", "params": params}
}

// --- T-1 ---

func TestT1List(t *testing.T) {
	t.Run("by path", func(t *testing.T) {
		rec := newRecorder()
		children := []any{
			bookmarkNode("3", "2", 0, "Example", "https://example.com"),
			map[string]any{"id": "4", "parentId": "2", "index": 1, "title": "Empty"},
		}
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "2", children, 1, 1))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-path", map[string]any{"path": "/Bookmarks Bar/Development"}))
		result := assertNoError(t, resp)
		gotChildren, _ := result["children"].([]any)
		if len(gotChildren) != 2 {
			t.Fatalf("children = %v, want 2", result["children"])
		}
		counts, _ := result["counts"].(map[string]any)
		if counts["folders"].(float64) != 1 || counts["bookmarks"].(float64) != 1 || counts["total"].(float64) != 2 {
			t.Errorf("counts = %v, want folders=1 bookmarks=1 total=2", counts)
		}
		if rec.count("tree.get") != 1 {
			t.Errorf("tree.get calls = %d, want 1", rec.count("tree.get"))
		}
	})

	t.Run("by folderId without tree", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "2", []any{}, 0, 0))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-id", map[string]any{"folderId": "2"}))
		assertNoError(t, resp)
		if rec.count("tree.get") != 0 {
			t.Errorf("tree.get calls = %d, want 0", rec.count("tree.get"))
		}
	})

	t.Run("root", func(t *testing.T) {
		rec := newRecorder()
		children := []any{
			map[string]any{"id": "1", "parentId": "0", "index": 0, "title": "Bookmarks Bar"},
			map[string]any{"id": "14", "parentId": "0", "index": 1, "title": "Other Bookmarks"},
		}
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "0", children, 2, 0))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-root", map[string]any{"path": "/"}))
		result := assertNoError(t, resp)
		counts, _ := result["counts"].(map[string]any)
		if counts["folders"].(float64) != 2 || counts["total"].(float64) != 2 {
			t.Errorf("root counts = %v, want folders=2 total=2", counts)
		}
	})

	t.Run("empty folder", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "4", []any{}, 0, 0))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-empty", map[string]any{"path": "/Bookmarks Bar/Development/Empty"}))
		result := assertNoError(t, resp)
		children, _ := result["children"].([]any)
		if len(children) != 0 {
			t.Errorf("children = %v, want empty", children)
		}
	})

	t.Run("path to bookmark", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, nil)
		conn := h.connect()

		resp := h.request(conn, listReq("t1-bm", map[string]any{"path": "/Bookmarks Bar/Development/Example"}))
		assertError(t, resp, "E_NOT_FOUND", "folder not found: /Bookmarks Bar/Development/Example")
		if rec.count("list") != 0 {
			t.Errorf("list forwarded %d times, want 0", rec.count("list"))
		}
	})

	t.Run("literal backslash title", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "6", []any{}, 0, 0))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-bs", map[string]any{"path": `/Bookmarks Bar/A\\B`}))
		assertNoError(t, resp)
	})

	t.Run("path precedence over folderId", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, "2", []any{}, 0, 0))
		conn := h.connect()

		resp := h.request(conn, listReq("t1-prec", map[string]any{"path": "/Bookmarks Bar/Development", "folderId": "999"}))
		assertNoError(t, resp)
	})

	t.Run("case-sensitive", func(t *testing.T) {
		rec := newRecorder()
		calls := 0
		handler := func(req map[string]any) map[string]any {
			calls++
			if calls == 1 {
				return expectFolder(rec, "12", []any{}, 0, 0)(req)
			}
			return expectFolder(rec, "13", []any{}, 0, 0)(req)
		}
		h := newTreeHarness(t, us005Tree(), rec, handler)
		conn := h.connect()

		assertNoError(t, h.request(conn, listReq("t1-case1", map[string]any{"path": "/Bookmarks Bar/Case"})))
		assertNoError(t, h.request(conn, listReq("t1-case2", map[string]any{"path": "/Bookmarks Bar/case"})))
	})

	t.Run("duplicate sibling first", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			if req["method"] != "get" {
				return errorFixture(id, "E_UNSUPPORTED", "unexpected method")
			}
			params, _ := req["params"].(map[string]any)
			if params["id"] != "10" {
				return errorFixture(id, "E_CHROME", "expected id 10")
			}
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": bookmarkNode("10", "9", 0, "Dup", "https://one.example"),
			}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t1-dup", map[string]any{"path": "/Bookmarks Bar/Duplicate/Dup"}))
		assertNoError(t, resp)
	})

	t.Run("unknown folderId", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "Bookmark not found")
		})
		conn := h.connect()

		resp := h.request(conn, listReq("t1-unknown", map[string]any{"folderId": "999"}))
		assertError(t, resp, "E_CHROME", "Bookmark not found")
	})

	t.Run("non-folder folderId", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "not a folder: 3")
		})
		conn := h.connect()

		resp := h.request(conn, listReq("t1-notfolder", map[string]any{"folderId": "3"}))
		assertError(t, resp, "E_CHROME", "not a folder: 3")
	})

	t.Run("tree E_CHROME", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "tree unavailable")
		}, nil)
		conn := h.connect()

		resp := h.request(conn, listReq("t1-treeerr", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_CHROME", "tree unavailable")
	})

	t.Run("tree E_NO_BRIDGE", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			return nil
		}, map[string]bool{"tree.get": true})
		conn := h.connect()

		resp := h.request(conn, listReq("t1-treenm", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_NO_BRIDGE", "bridge closed during request")
	})
}

// --- T-2 ---

func TestT2Get(t *testing.T) {
	t.Run("by path", func(t *testing.T) {
		rec := newRecorder()
		node := bookmarkNode("3", "2", 0, "Example", "https://example.com")
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			if req["method"] != "get" {
				return errorFixture(id, "E_UNSUPPORTED", "unexpected method")
			}
			params, _ := req["params"].(map[string]any)
			if params["id"] != "3" {
				return errorFixture(id, "E_CHROME", "expected id 3")
			}
			return map[string]any{"id": id, "type": "response", "result": map[string]any{"node": node}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-path", map[string]any{"path": "/Bookmarks Bar/Development/Example"}))
		result := assertNoError(t, resp)
		got, _ := result["node"].(map[string]any)
		if got["id"] != "3" || got["title"] != "Example" || got["url"] != "https://example.com" {
			t.Errorf("node = %v", got)
		}
		if _, ok := got["dateModified"]; ok {
			t.Errorf("node must not include dateModified: %v", got)
		}
		if rec.count("tree.get") != 1 {
			t.Errorf("tree.get calls = %d, want 1", rec.count("tree.get"))
		}
	})

	t.Run("by id without tree", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": bookmarkNode("3", "2", 0, "Example", "https://example.com"),
			}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-id", map[string]any{"id": "3"}))
		assertNoError(t, resp)
		if rec.count("tree.get") != 0 {
			t.Errorf("tree.get calls = %d, want 0", rec.count("tree.get"))
		}
	})

	t.Run("path wins over id", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			params, _ := req["params"].(map[string]any)
			if params["id"] != "3" {
				return errorFixture(id, "E_CHROME", "expected id 3")
			}
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": bookmarkNode("3", "2", 0, "Example", "https://example.com"),
			}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-prec", map[string]any{"path": "/Bookmarks Bar/Development/Example", "id": "999"}))
		assertNoError(t, resp)
	})

	t.Run("folder has no url", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": map[string]any{"id": "4", "parentId": "2", "index": 1, "title": "Empty"},
			}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-folder", map[string]any{"id": "4"}))
		result := assertNoError(t, resp)
		node, _ := result["node"].(map[string]any)
		if _, ok := node["url"]; ok {
			t.Errorf("folder node must not include url: %v", node)
		}
	})

	t.Run("root shape", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": map[string]any{"id": "0", "parentId": nil, "index": 0, "title": ""},
			}}
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-root", map[string]any{"path": "/"}))
		result := assertNoError(t, resp)
		node, _ := result["node"].(map[string]any)
		if node["id"] != "0" || node["parentId"] != nil || node["index"].(float64) != 0 || node["title"] != "" {
			t.Errorf("root node = %v", node)
		}
		if _, ok := node["url"]; ok {
			t.Errorf("root node must not include url: %v", node)
		}
	})

	t.Run("unknown id", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "Bookmark not found")
		})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-unknown", map[string]any{"id": "999"}))
		assertError(t, resp, "E_CHROME", "Bookmark not found")
	})

	t.Run("tree E_CHROME", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "tree unavailable")
		}, nil)
		conn := h.connect()

		resp := h.request(conn, getReq("t2-treeerr", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_CHROME", "tree unavailable")
	})

	t.Run("tree E_NO_BRIDGE", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			return nil
		}, map[string]bool{"tree.get": true})
		conn := h.connect()

		resp := h.request(conn, getReq("t2-treenm", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_NO_BRIDGE", "bridge closed during request")
	})
}

// --- T-3 ---

func TestT3Search(t *testing.T) {
	t.Run("enriches parentPath and preserves order", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			if req["method"] != "search" {
				return errorFixture(id, "E_UNSUPPORTED", "unexpected method")
			}
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"matches": []any{
					map[string]any{"node": bookmarkNode("3", "2", 0, "Example", "https://example.com"), "parentPath": ""},
					map[string]any{"node": map[string]any{"id": "1", "parentId": "0", "index": 0, "title": "Bookmarks Bar"}, "parentPath": ""},
					map[string]any{"node": bookmarkNode("8", "7", 0, "Hidden", "https://hidden.example"), "parentPath": ""},
					map[string]any{"node": bookmarkNode("99", "999", 0, "Orphan", "https://orphan.example"), "parentPath": ""},
				},
				"total": 4,
			}}
		})
		conn := h.connect()

		resp := h.request(conn, searchReq("t3-main", map[string]any{"query": "  example  ", "limit": 4}))
		result := assertNoError(t, resp)
		if result["total"].(float64) != 4 {
			t.Errorf("total = %v, want 4", result["total"])
		}
		matches, _ := result["matches"].([]any)
		if len(matches) != 4 {
			t.Fatalf("matches = %v, want 4", result["matches"])
		}
		wantPaths := []any{"/Bookmarks Bar/Development", "", nil, nil}
		for i, m := range matches {
			match, _ := m.(map[string]any)
			if match["parentPath"] != wantPaths[i] {
				t.Errorf("match %d parentPath = %v, want %v", i, match["parentPath"], wantPaths[i])
			}
		}
		params := rec.lastParams("search")
		if params["query"] != "example" || params["limit"].(float64) != 4 {
			t.Errorf("search params = %v, want query=example limit=4", params)
		}
		if rec.count("tree.get") != 1 {
			t.Errorf("tree.get calls = %d, want 1", rec.count("tree.get"))
		}
	})

	t.Run("limit normalization", func(t *testing.T) {
		cases := []struct {
			name  string
			input any
			want  float64
		}{
			{"default", nil, 50},
			{"clamp low", 0, 1},
			{"clamp high", 500, 200},
			{"fraction", 2.9, 2},
			{"non-number", "x", 50},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := newRecorder()
				h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
					id, _ := req["id"].(string)
					return map[string]any{"id": id, "type": "response", "result": map[string]any{
						"matches": []any{}, "total": 0,
					}}
				})
				conn := h.connect()
				params := map[string]any{"query": "x"}
				if tc.input != nil {
					params["limit"] = tc.input
				}
				resp := h.request(conn, searchReq("t3-limit", params))
				assertNoError(t, resp)
				got := rec.lastParams("search")
				if got["limit"].(float64) != tc.want {
					t.Errorf("limit = %v, want %v", got["limit"], tc.want)
				}
			})
		}
	})

	t.Run("empty matches still fetch tree", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"matches": []any{}, "total": 0,
			}}
		})
		conn := h.connect()

		resp := h.request(conn, searchReq("t3-empty", map[string]any{"query": "none", "limit": 10}))
		result := assertNoError(t, resp)
		matches, _ := result["matches"].([]any)
		if len(matches) != 0 {
			t.Errorf("matches = %v, want empty", matches)
		}
		if rec.count("tree.get") != 1 {
			t.Errorf("tree.get calls = %d, want 1", rec.count("tree.get"))
		}
	})

	t.Run("tree E_CHROME keeps matches with null parentPath", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			if req["method"] == "tree.get" {
				return errorFixture(id, "E_CHROME", "tree unavailable")
			}
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"matches": []any{
					map[string]any{"node": bookmarkNode("3", "2", 0, "Example", "https://example.com"), "parentPath": ""},
				},
				"total": 1,
			}}
		}, nil)
		conn := h.connect()

		resp := h.request(conn, searchReq("t3-treeerr", map[string]any{"query": "example", "limit": 10}))
		result := assertNoError(t, resp)
		matches, _ := result["matches"].([]any)
		if len(matches) != 1 {
			t.Fatalf("matches = %v, want 1", matches)
		}
		match := matches[0].(map[string]any)
		if match["parentPath"] != nil {
			t.Errorf("parentPath = %v, want nil", match["parentPath"])
		}
	})

	t.Run("tree E_NO_BRIDGE", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			return nil
		}, map[string]bool{"tree.get": true})
		conn := h.connect()

		resp := h.request(conn, searchReq("t3-treenm", map[string]any{"query": "example", "limit": 10}))
		assertError(t, resp, "E_NO_BRIDGE", "bridge closed during request")
	})
}

// --- T-4 ---

func TestT4InvalidPathsAndParameters(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		params  map[string]any
		code    string
		message string
	}{
		{"relative path", "list", map[string]any{"path": "A/B"}, "E_INVALID", "path must start with /"},
		{"empty middle segment", "list", map[string]any{"path": "/A//B"}, "E_INVALID", "empty path segment"},
		{"trailing slash", "list", map[string]any{"path": "/A/"}, "E_INVALID", "empty path segment"},
		{"malformed escape", "list", map[string]any{"path": `/A\x`}, "E_INVALID", "invalid path escape"},
		{"trailing backslash", "list", map[string]any{"path": `/A\`}, "E_INVALID", "invalid path escape"},
		{"non-string path", "list", map[string]any{"path": 123}, "E_INVALID", "path must be a string"},
		{"missing list id", "list", map[string]any{}, "E_INVALID", "folderId is required"},
		{"missing get id", "get", map[string]any{}, "E_INVALID", "id is required"},
		{"non-string folderId", "list", map[string]any{"folderId": 123}, "E_INVALID", "folderId is required"},
		{"non-string id", "get", map[string]any{"id": 123}, "E_INVALID", "id is required"},
		{"get path absent", "get", map[string]any{"path": "/Nope"}, "E_NOT_FOUND", "path not found: /Nope"},
		{"list path absent", "list", map[string]any{"path": "/Nope"}, "E_NOT_FOUND", "folder not found: /Nope"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder()
			h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
				id, _ := req["id"].(string)
				return errorFixture(id, "E_UNSUPPORTED", "request must not be forwarded")
			})
			conn := h.connect()

			resp := h.request(conn, map[string]any{
				"id": "t4", "type": "request", "method": tc.method, "params": tc.params,
			})
			assertError(t, resp, tc.code, tc.message)
			if tc.code == "E_INVALID" && rec.count(tc.method) != 0 {
				t.Errorf("%s forwarded %d times, want 0", tc.method, rec.count(tc.method))
			}
		})
	}

	accepted := []struct {
		name     string
		path     string
		folderID string
	}{
		{"root", "/", "0"},
		{"escaped slash", `/Bookmarks Bar/A\/B`, "5"},
		{"escaped backslash", `/Bookmarks Bar/A\\B`, "6"},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder()
			h := newTreeHarness(t, us005Tree(), rec, expectFolder(rec, tc.folderID, []any{}, 0, 0))
			conn := h.connect()

			resp := h.request(conn, listReq("t4-ok", map[string]any{"path": tc.path}))
			assertNoError(t, resp)
		})
	}
}

// --- T-5 ---

func TestT5SearchQueryValidation(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
	}{
		{"missing", map[string]any{}},
		{"non-string", map[string]any{"query": 123}},
		{"empty", map[string]any{"query": ""}},
		{"whitespace", map[string]any{"query": "   "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder()
			h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
				id, _ := req["id"].(string)
				return errorFixture(id, "E_UNSUPPORTED", "search must not be forwarded")
			})
			conn := h.connect()

			resp := h.request(conn, searchReq("t5", tc.params))
			assertError(t, resp, "E_INVALID", "query must not be empty")
			if rec.count("search") != 0 {
				t.Errorf("search forwarded %d times, want 0", rec.count("search"))
			}
		})
	}
}

// --- T-6 ---

func TestT6NMEOF(t *testing.T) {
	t.Run("in-flight", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			if req["method"] == "tree.get" {
				return treeResult(id, us005Tree())
			}
			return nil
		}, map[string]bool{"list": true})
		conn := h.connect()

		resp := h.request(conn, listReq("t6-flight", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_NO_BRIDGE", "bridge closed during request")

		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var after map[string]any
		if err := conn.ReadJSON(&after); err == nil {
			t.Fatalf("expected WS close, got %v", after)
		}
	})

	t.Run("attached idle", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			return nil
		}, nil)
		conn := h.connect()

		h.closeNM()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var after map[string]any
		if err := conn.ReadJSON(&after); err == nil {
			t.Fatalf("expected WS close, got %v", after)
		}
	})
}

// --- T-7 ---

func TestT7ChromeErrors(t *testing.T) {
	t.Run("extension error forwarded with data", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "error": map[string]any{
				"code": "E_CHROME", "message": "boom", "data": map[string]any{"detail": "x"},
			}}
		})
		conn := h.connect()

		resp := h.request(conn, listReq("t7", map[string]any{"folderId": "2"}))
		errObj, _ := resp["error"].(map[string]any)
		if errObj["code"] != "E_CHROME" || errObj["message"] != "boom" {
			t.Errorf("error = %v", errObj)
		}
		data, _ := errObj["data"].(map[string]any)
		if data["detail"] != "x" {
			t.Errorf("data = %v, want detail=x", data)
		}
	})

	t.Run("non-folder folderId", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "not a folder: 3")
		})
		conn := h.connect()

		resp := h.request(conn, listReq("t7-nf", map[string]any{"folderId": "3"}))
		assertError(t, resp, "E_CHROME", "not a folder: 3")
	})

	t.Run("tree failure message", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "invalid tree response")
		}, nil)
		conn := h.connect()

		resp := h.request(conn, getReq("t7-tree", map[string]any{"path": "/Bookmarks Bar"}))
		assertError(t, resp, "E_CHROME", "invalid tree response")
	})
}

// --- T-8 ---

func TestT8TreeFreshness(t *testing.T) {
	t.Run("two path requests refetch", func(t *testing.T) {
		rec := newRecorder()
		treeCalls := 0
		var mu sync.Mutex
		handler := func(req map[string]any) map[string]any {
			rec.record(req)
			id, _ := req["id"].(string)
			if req["method"] == "tree.get" {
				mu.Lock()
				treeCalls++
				call := treeCalls
				mu.Unlock()
				if call == 1 {
					return treeResult(id, minimalTree("2"))
				}
				return treeResult(id, minimalTree("20"))
			}
			params, _ := req["params"].(map[string]any)
			want := "2"
			mu.Lock()
			if treeCalls > 1 {
				want = "20"
			}
			mu.Unlock()
			if params["folderId"] != want {
				return errorFixture(id, "E_CHROME", "expected folderId "+want)
			}
			return listResponse(id, want, []any{}, 0, 0)
		}
		h := newMCPHarness(t, handler, nil)
		conn := h.connect()

		assertNoError(t, h.request(conn, listReq("t8-1", map[string]any{"path": "/Bookmarks Bar/Development"})))
		assertNoError(t, h.request(conn, listReq("t8-2", map[string]any{"path": "/Bookmarks Bar/Development"})))
		if rec.count("tree.get") != 2 {
			t.Errorf("tree.get calls = %d, want 2", rec.count("tree.get"))
		}
	})

	t.Run("search refetches per request", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"matches": []any{}, "total": 0,
			}}
		})
		conn := h.connect()

		assertNoError(t, h.request(conn, searchReq("t8-s1", map[string]any{"query": "x", "limit": 10})))
		assertNoError(t, h.request(conn, searchReq("t8-s2", map[string]any{"query": "x", "limit": 10})))
		if rec.count("tree.get") != 2 {
			t.Errorf("tree.get calls = %d, want 2", rec.count("tree.get"))
		}
	})

	t.Run("direct id makes no tree call", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return map[string]any{"id": id, "type": "response", "result": map[string]any{
				"node": bookmarkNode("3", "2", 0, "Example", "https://example.com"),
			}}
		})
		conn := h.connect()

		assertNoError(t, h.request(conn, getReq("t8-id", map[string]any{"id": "3"})))
		if rec.count("tree.get") != 0 {
			t.Errorf("tree.get calls = %d, want 0", rec.count("tree.get"))
		}
	})
}

// --- T-9 ---

func TestT9ErrorDataObject(t *testing.T) {
	t.Run("E_INVALID", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, nil)
		conn := h.connect()
		assertError(t, h.request(conn, searchReq("t9-inv", map[string]any{"query": ""})), "E_INVALID", "query must not be empty")
	})

	t.Run("E_NOT_FOUND", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, nil)
		conn := h.connect()
		assertError(t, h.request(conn, listReq("t9-nf", map[string]any{"path": "/Nope"})), "E_NOT_FOUND", "folder not found: /Nope")
	})

	t.Run("E_CHROME", func(t *testing.T) {
		rec := newRecorder()
		h := newTreeHarness(t, us005Tree(), rec, func(req map[string]any) map[string]any {
			id, _ := req["id"].(string)
			return errorFixture(id, "E_CHROME", "boom")
		})
		conn := h.connect()
		assertError(t, h.request(conn, listReq("t9-chrome", map[string]any{"folderId": "2"})), "E_CHROME", "boom")
	})

	t.Run("E_NO_BRIDGE", func(t *testing.T) {
		rec := newRecorder()
		h := newMCPHarness(t, func(req map[string]any) map[string]any {
			rec.record(req)
			return nil
		}, map[string]bool{"tree.get": true})
		conn := h.connect()
		assertError(t, h.request(conn, listReq("t9-nm", map[string]any{"path": "/Bookmarks Bar"})), "E_NO_BRIDGE", "bridge closed during request")
	})
}
