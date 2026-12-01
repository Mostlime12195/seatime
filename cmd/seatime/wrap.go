package main

import (
	"os"
	"path/filepath"

	"seatime/internal/client/config"
	"seatime/internal/client/logx"
	"seatime/internal/client/wrap"
)

// runWrap implements `seatime wrap`, which the launcher files on PATH
// call in place of an AI tool that runs in a terminal (package wrap):
//
//	seatime wrap --ok              exit 0 when wrapping is on and works here
//	seatime wrap -- <tool> <args>  run the tool behind a terminal of its own
//	seatime wrap --inner -- ...    the second process of the above
//
// It prints nothing and takes no flag of the tool's for its own. When it
// cannot wrap, it becomes the tool.
func runWrap(args []string) {
	if len(args) == 1 && args[0] == "--ok" {
		if !wrap.Supported || !config.Load().TerminalKeysEnabled() {
			os.Exit(1)
		}
		os.Exit(0)
	}
	inner := len(args) > 0 && args[0] == "--inner"
	if inner {
		args = args[1:]
	}
	if len(args) < 2 || args[0] != "--" {
		os.Exit(2)
	}
	real, rest := args[1], args[2:]
	if inner {
		os.Exit(wrap.Inner(real, rest))
	}
	self, err := os.Executable()
	if err == nil {
		var code int
		if code, err = wrap.Run(wrap.Options{Self: self, Real: real, Args: rest, Dir: config.KeysDir()}); err == nil {
			os.Exit(code)
		}
	}
	logx.Printf("wrap: %s runs without SeaTime in between: %v", filepath.Base(real), err)
	err = wrap.Exec(real, rest)
	logx.Printf("wrap: could not run %s: %v", real, err)
	os.Exit(126)
}
