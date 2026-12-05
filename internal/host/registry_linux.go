//go:build !windows

package host

// WindowsRegistry is a no-op stub for non-Windows platforms (tests, Linux).
type WindowsRegistry struct{}

func (WindowsRegistry) SetDefault(key, value string) error { return nil }
func (WindowsRegistry) GetDefault(key string) (string, error) { return "", nil }
func (WindowsRegistry) Delete(key string) error { return nil }