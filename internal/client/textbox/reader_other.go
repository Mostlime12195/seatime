//go:build !darwin

package textbox

// Supported: this system's text boxes can be read. Only macOS so far:
// Windows has such an interface too (UI Automation), not built yet.
const Supported = false

func system() reader { return nil }

// CodeEditor reports whether a process is a code editor of the VS Code
// family.
func CodeEditor(int) bool { return false }
