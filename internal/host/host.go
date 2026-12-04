package host

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// HostName is the native messaging host name Chrome expects.
	HostName = "com.bookmarkcurator.host"

	hostDescription = "Bookmark Curator native host"
	manifestName    = HostName + ".json"
	registryKey     = `Software\Google\Chrome\NativeMessagingHosts\` + HostName

	invalidExtensionID = "error: --extension-id must be 32 characters in a-p"
	usageLine          = "usage: bmk register --extension-id <id> | bmk unregister | bmk doctor | bmk host"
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
			// No response for hello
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
