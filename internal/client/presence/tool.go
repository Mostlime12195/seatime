package presence

// The AI tool's own terminal. A prompt's hook runs under the tool, and the
// tool runs in a terminal (inside tmux, a pane's): that terminal has its
// own last-input clock, the access time the kernel moves when the tool
// reads keys from it, which is what `w` prints as idle time. The hook
// finds the terminal once and tells the daemon; the daemon reads the clock
// every few seconds with one stat call (package toolinput). Only the
// device's path and process ids pass through here, never a name of a
// program and nothing that was typed.

// Proc is what the finder reads about one process: ids only.
type Proc struct {
	PID    int
	Parent int
	Group  int    // its process group
	TTY    uint64 // its controlling terminal's device number (0: none)
	Front  int    // the process group in the foreground of that terminal
}

// Term is the terminal an AI tool runs in.
type Term struct {
	Path string // the device, e.g. /dev/pts/3
	Rdev uint64 // its device number, so a reader can tell it is still that device
	PID  int    // the tool's process: when it is gone, the terminal is no longer the tool's
}

// ToolOf picks the tool's process and terminal from a hook's ancestors,
// nearest first. The terminal is the first controlling terminal on the way
// up (a hook started in a session of its own has none itself). From there
// up, the processes in that terminal's foreground are the tool and the
// command that started it, as a program that reads keys is in the
// foreground; the shell above them is not, while the tool runs. The tool
// is the highest of them.
//
// When the first process on the terminal is not in its foreground there
// is no tool terminal. An editor started from a terminal and left running
// is the case: its chat box is not that terminal, and reading the
// terminal's clock for it would say "no input" while the person types in
// the editor.
func ToolOf(chain []Proc) (pid int, tty uint64, ok bool) {
	for _, p := range chain {
		if tty == 0 {
			if p.TTY == 0 {
				continue
			}
			tty = p.TTY
		}
		if p.TTY != tty || p.Group <= 0 || p.Group != p.Front {
			break
		}
		pid = p.PID
	}
	return pid, tty, pid != 0
}

// ToolTerminal finds the terminal of the AI tool this process (a hook)
// runs under. ok is false when there is none or this OS has no terminal
// clock (Windows).
func ToolTerminal() (Term, bool) { return toolTerminal() }

// TerminalClock reads a terminal's last-input clock: the second its access
// time holds, and its device number.
func TerminalClock(path string) (sec int64, rdev uint64, err error) { return terminalClock(path) }

// Alive reports whether a process still exists.
func Alive(pid int) bool { return alive(pid) }

// TerminalStepS is how many seconds one reading of a terminal's clock can
// tell apart on this OS (see event.ToolInput.StepS).
func TerminalStepS() int { return terminalStepS }
