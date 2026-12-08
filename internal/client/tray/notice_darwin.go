//go:build darwin

package tray

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// showNotice puts the steps in a small window and waits for "OK". A bare
// command-line program cannot post a notification that does something when
// it is clicked (that needs an app bundle), and a window cannot be missed.
func showNotice(n Notice) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	text := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(n.Steps())
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e",
		`display dialog "`+text+`" with title "SeaTime" buttons {"OK"} default button "OK"`).Run() == nil
}
