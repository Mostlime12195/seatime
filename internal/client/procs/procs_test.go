package procs

import "testing"

func TestMatch(t *testing.T) {
	ps := "/Applications/Codex.app/Contents/MacOS/Codex\nnode\n/usr/bin/zsh\n"
	if !match(ps, []string{"codex"}) {
		t.Error("the app is not seen")
	}
	if !match("\"Codex.exe\"\n", []string{"codex"}) || !match("codex\n", []string{"codex"}) {
		t.Error("windows or linux name not seen")
	}
	if match("codex-helper\ncodexd\nnode\n", []string{"codex"}) {
		t.Error("another program's name matched")
	}
}
