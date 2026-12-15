//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "sing-box-win runs on Windows only")
	os.Exit(1)
}
