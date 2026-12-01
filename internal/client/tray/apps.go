package tray

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// appsTitle is the menu row that sets up reading AI apps' message boxes.
// It shows only while such an app is in use and the system has not been
// told to allow it; SeaTime never asks by itself.
const appsTitle = "Show typing in AI apps…"

// explainApps says, before the system asks, what is about to be asked and
// why, and reports whether the person wants to go on. Saying no changes
// nothing: SeaTime works as before, and the row stays in the menu.
func explainApps() bool {
	if runtime.GOOS != "darwin" {
		return true
	}
	const text = "SeaTime can show that you typed your prompts in apps like Claude, Codex or Cursor.\\n\\n" +
		"It looks at the app's message box and notes how many characters are in it and where the cursor is. It never reads the text.\\n\\n" +
		"macOS asks for the Accessibility permission for this. In the list that opens next, switch on “seatime”."
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e",
		`display dialog "`+text+`" with title "SeaTime" buttons {"Not now", "Continue"} default button "Continue" cancel button "Not now"`).Output()
	return err == nil && strings.Contains(string(out), "Continue")
}
