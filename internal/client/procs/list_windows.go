//go:build windows

package procs

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// list is one program per line: its name.
func list() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "tasklist", "/fo", "csv", "/nh")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := c.Output()
	var b strings.Builder
	for _, l := range strings.Split(string(out), "\n") { // "Codex.exe","123",...
		if f := strings.SplitN(l, `","`, 2); len(f) > 0 {
			b.WriteString(f[0] + "\n")
		}
	}
	return b.String(), err
}
