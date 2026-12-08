//go:build windows

package tray

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// showNotice puts the steps in a small window and waits for "OK". A toast
// from a program that has no installed shortcut is not reliably shown.
func showNotice(n Notice) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command",
		"Add-Type -AssemblyName System.Windows.Forms; [void][System.Windows.Forms.MessageBox]::Show($env:SEATIME_NOTICE,'SeaTime')")
	c.Env = append(os.Environ(), "SEATIME_NOTICE="+n.Steps())
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c.Run() == nil
}
