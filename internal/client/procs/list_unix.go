//go:build !windows

package procs

import (
	"context"
	"os/exec"
	"time"
)

// list is one program per line: its name, with its folder on macOS.
func list() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "comm=").Output()
	return string(out), err
}
