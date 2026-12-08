package tray

import "strings"

// Notice is an AI tool that needs one step from the person before SeaTime
// can hear it (Status.Notice). The daemon offers it until the icon has
// shown it once.
type Notice struct {
	Key  string `json:"key"`  // the tool, as the daemon names it ("codex")
	Tool string `json:"tool"` // its name for people ("Codex")
}

// Steps is what the pop-up says. It is plain words and a short list; the
// same step is also the menu line while the problem lasts.
func (n Notice) Steps() string {
	switch n.Key {
	case "codex":
		return "Codex needs one step before SeaTime can count it.\n\n" +
			"1. In Codex, type /hooks\n" +
			"2. Approve SeaTime\n\n" +
			"You only do this once."
	}
	return n.Tool + " needs one step before SeaTime can count it. Open " + n.Tool +
		" and approve SeaTime there."
}

// oneLine is Steps without the line breaks, for a system that only has a
// notification.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}
