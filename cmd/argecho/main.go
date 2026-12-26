// Command argecho prints the argv it received as a JSON array.
//
// It exists for host verification: quoting a command line is only correct if the *child
// process* sees the intended argument vector, and on Windows that is decided by
// CommandLineToArgvW inside the child's C runtime - not by the parent. Comparing argecho's
// output against the argv the caller meant is the shortest independent proof, so
// scripts/win-smoke.ps1 uses it as its oracle.
package main

import (
	"encoding/json"
	"os"
)

func main() {
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	if err := e.Encode(os.Args); err != nil {
		os.Exit(1)
	}
}
