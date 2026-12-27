// Command render sends a Halo document through the production compiler for integration tests.
package main

import (
	"clash-halo/mihomo"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: render document.json")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err == nil {
		raw, err = mihomo.Compile(raw, 0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err = os.Stdout.Write(raw); err != nil {
		os.Exit(1)
	}
}
