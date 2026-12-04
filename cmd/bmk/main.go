package main

import (
	"fmt"
	"os"

	"github.com/MrErov/bookmark-curator/internal/host"
)

func main() {
	deps, err := host.RealDeps()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	os.Exit(host.Run(os.Args[1:], deps))
}
