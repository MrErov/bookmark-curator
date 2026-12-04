//go:build windows

package host

import (
	"errors"
	"io/fs"
	"strings"

	"golang.org/x/sys/windows/registry"
)

var registryViews = []uint32{registry.WOW64_32KEY, registry.WOW64_64KEY}

// WindowsRegistry implements Registry against HKCU, mirroring Chrome's
// 32-bit-then-64-bit lookup order.
type WindowsRegistry struct{}

func (WindowsRegistry) SetDefault(key, value string) error {
	handle, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE|registry.WOW64_32KEY)
	if err == nil {
		err = handle.SetStringValue("", value)
		handle.Close()
		if err == nil {
			return nil
		}
	}
	return setDefaultInView(key, value, registry.WOW64_64KEY)
}

func (WindowsRegistry) GetDefault(key string) (string, error) {
	var lastErr error
	for _, view := range registryViews {
		value, err := getDefaultInView(key, view)
		if err == nil {
			return value, nil
		}
		lastErr = err
	}
	return "", lastErr
}

func (WindowsRegistry) Delete(key string) error {
	parentPath, name := splitRegistryKey(key)
	var failures []error
	for _, view := range registryViews {
		parent, err := registry.OpenKey(registry.CURRENT_USER, parentPath, registry.ALL_ACCESS|view)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				failures = append(failures, err)
			}
			continue
		}
		err = registry.DeleteKey(parent, name)
		parent.Close()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func setDefaultInView(key, value string, view uint32) error {
	handle, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE|view)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.SetStringValue("", value)
}

func getDefaultInView(key string, view uint32) (string, error) {
	handle, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE|view)
	if err != nil {
		return "", err
	}
	defer handle.Close()
	value, _, err := handle.GetStringValue("")
	return value, err
}

func splitRegistryKey(key string) (parent, name string) {
	if i := strings.LastIndexByte(key, '\\'); i >= 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}
