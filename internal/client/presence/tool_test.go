package presence

import "testing"

// The process trees a hook can sit in. T is the tool's terminal; a
// process in the terminal's foreground has Group == Front.
func TestToolOf(t *testing.T) {
	const T, other = 34819, 34820
	for _, c := range []struct {
		name  string
		chain []Proc // the hook first
		pid   int
		ok    bool
	}{
		{"a shell started the tool: hook 930 <- sh 925 <- tool 920 <- shell 910",
			[]Proc{{930, 925, 920, T, 920}, {925, 920, 920, T, 920}, {920, 910, 920, T, 920}, {910, 900, 910, T, 920}, {900, 1, 900, 0, 0}}, 920, true},
		{"the tool behind a starter command (npx): the starter lives as long as the tool",
			[]Proc{{930, 920, 915, T, 915}, {920, 915, 915, T, 915}, {915, 910, 915, T, 915}, {910, 900, 910, T, 915}}, 915, true},
		{"the terminal started the tool itself (tmux new-session claude)",
			[]Proc{{930, 925, 920, T, 920}, {925, 920, 920, T, 920}, {920, 700, 920, T, 920}, {700, 1, 700, 0, 0}}, 920, true},
		{"the hook runs in a session of its own, with no terminal",
			[]Proc{{930, 925, 930, 0, 0}, {925, 920, 925, 0, 0}, {920, 910, 920, T, 920}, {910, 900, 910, T, 920}}, 920, true},
		{"an editor started from a terminal and left in the background: its chat box is not that terminal",
			[]Proc{{930, 920, 920, T, 910}, {920, 910, 920, T, 910}, {910, 900, 910, T, 910}}, 0, false},
		{"an editor's extension, no terminal anywhere",
			[]Proc{{930, 920, 920, 0, 0}, {920, 1, 920, 0, 0}}, 0, false},
		{"a script started the tool and waits for it (no job control): the script lives as long as the tool",
			[]Proc{{930, 920, 910, T, 910}, {920, 910, 910, T, 910}, {910, 700, 910, T, 910}, {700, 1, 700, 0, 0}}, 910, true},
		{"a terminal inside a terminal (tmux run from a shell): only the inner one",
			[]Proc{{930, 920, 920, T, 920}, {920, 910, 920, T, 920}, {910, 905, 910, T, 920}, {905, 900, 905, other, 905}}, 920, true},
	} {
		pid, tty, ok := ToolOf(c.chain)
		if pid != c.pid || ok != c.ok || ok && tty != T {
			t.Errorf("%s: pid %d tty %d ok %v, want pid %d ok %v", c.name, pid, tty, ok, c.pid, c.ok)
		}
	}
}
