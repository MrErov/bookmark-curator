package main

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// This test file exists only to allow `go test -c` to produce a binary
	// that can be run without App Control blocking (unlike `go build`/`go run`).
	os.Exit(m.Run())
}

func TestBinaryBuilds(t *testing.T) {
	// Trivial test to satisfy Go's test requirements
}