//go:build linux

package tray

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// showNotice puts the steps in a small window when the desktop has a
// program for that (zenity, kdialog), else in a notification that stays
// until it is closed. false: nothing could show them (the menu line still
// does).
func showNotice(n Notice) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	text := n.Steps()
	for _, c := range [][]string{
		{"zenity", "--info", "--title=SeaTime", "--no-markup", "--text=" + text},
		{"kdialog", "--title", "SeaTime", "--msgbox", text},
	} {
		if p, err := exec.LookPath(c[0]); err == nil && shown(exec.CommandContext(ctx, p, c[1:]...).Run()) {
			return true
		}
	}
	if p, err := exec.LookPath("notify-send"); err == nil {
		return exec.CommandContext(ctx, p, "--app-name=SeaTime", "--urgency=critical", "SeaTime", oneLine(text)).Run() == nil
	}
	return false
}

// shown: the window came up and the person answered it. Closing it with
// the window's own button exits with 1; that is an answer too.
func shown(err error) bool {
	var x *exec.ExitError
	return err == nil || (errors.As(err, &x) && x.ExitCode() == 1)
}
