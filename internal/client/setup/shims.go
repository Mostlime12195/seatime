package setup

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"seatime/internal/client/config"
)

// How SeaTime gets between a terminal and an AI tool that runs in one
// (package wrap), with nobody running a command: a launcher file per tool,
// named like the tool, in a folder of SeaTime's own, and one line in the
// shell's startup file that puts that folder first on PATH. A shell opened
// after that finds the launcher when the tool's name is typed; the
// launcher finds the real tool further along PATH each time it runs, so a
// tool that updates or moves is found again.
//
// The tool's own files are never touched. A launcher that cannot do its
// part runs the tool directly.

// TerminalTools are the commands that get a launcher, with the adapter
// each belongs to.
var TerminalTools = map[string]string{"claude": "claudecode", "codex": "codex"}

// goneFor is how long a launcher that found its tool gone stays away.
const goneFor = 24 * time.Hour

// shq quotes s for a POSIX shell.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ShimScript is the launcher for the tool called name: dir is the folder
// it lives in, bin the SeaTime binary.
func ShimScript(name, dir, bin string) string {
	return `#!/bin/sh
# SeaTime's launcher for ` + name + `. It starts the real ` + name + ` behind a terminal of its
# own, so that SeaTime can count the keys typed into it (how many, never which),
# and starts it directly whenever that is not possible.
# Made by SeaTime; "seatime uninstall" removes it.
name=` + shq(name) + `
dir=` + shq(dir) + `
bin=` + shq(bin) + `
if [ "$SEATIME_SHIM_PID" = "$$" ]; then
	echo "$name: SeaTime's launcher found itself instead of $name; take $dir out of PATH" >&2
	exit 127
fi
SEATIME_SHIM_PID=$$
export SEATIME_SHIM_PID
real=
set -f
old=$IFS
IFS=:
for d in $PATH; do
	[ -n "$d" ] || continue
	[ "$d" = "$dir" ] && continue
	[ "$d" = "$dir/" ] && continue
	[ "$d/$name" -ef "$0" ] 2>/dev/null && continue
	if [ -f "$d/$name" ] && [ -x "$d/$name" ]; then
		real=$d/$name
		break
	fi
done
IFS=$old
set +f
if [ -z "$real" ]; then
	# the tool is gone: so is this file
	( : >"$dir/.gone-$name" ) 2>/dev/null
	rm -f "$dir/$name" 2>/dev/null
	echo "$name: command not found" >&2
	exit 127
fi
if [ -z "$SEATIME_WRAP" ] && [ -t 0 ] && [ -t 1 ] && [ -x "$bin" ] && "$bin" wrap --ok >/dev/null 2>&1; then
	as=$dir/.as/$name
	[ -x "$as" ] || as=$bin
	exec "$as" wrap -- "$real" "$@"
fi
exec "$real" "$@"
`
}

// The lines SeaTime keeps in a shell's startup file sit between these.
const (
	rcBegin = "# >>> seatime >>>"
	rcEnd   = "# <<< seatime <<<"
)

func rcBlock(dir string) string {
	return rcBegin + `
# Lets SeaTime count the keys typed into AI tools started from this shell
# (how many, never which). "seatime uninstall" removes these lines.
__seatime_shims=` + shq(dir) + `
case ":$PATH:" in *":$__seatime_shims:"*) ;; *) PATH="$__seatime_shims:$PATH"; export PATH ;; esac
unset __seatime_shims
` + rcEnd + "\n"
}

func fishFile(dir string) string {
	return `# Lets SeaTime count the keys typed into AI tools started from this shell
# (how many, never which). "seatime uninstall" removes this file.
if not contains -- ` + shq(dir) + ` $PATH
    set -gx PATH ` + shq(dir) + ` $PATH
end
`
}

// rcFiles are the startup files to keep the PATH line in: those of the
// shells that are in use here. A file is made only for the login shell.
func rcFiles(home, shell, goos string) (posix []string, fish string) {
	shell = filepath.Base(shell)
	add := func(name string, make bool) {
		p := filepath.Join(home, name)
		if _, err := os.Stat(p); err == nil || make {
			posix = append(posix, p)
		}
	}
	add(".zshrc", shell == "zsh")
	add(".bashrc", shell == "bash" && goos != "darwin")
	if goos == "darwin" { // Terminal starts login shells, which read this one
		_, err := os.Stat(filepath.Join(home, ".profile"))
		add(".bash_profile", shell == "bash" && err != nil)
		if shell == "bash" && err == nil {
			add(".profile", false)
		}
	}
	if fi, err := os.Stat(filepath.Join(home, ".config", "fish")); err == nil && fi.IsDir() {
		fish = filepath.Join(home, ".config", "fish", "conf.d", "seatime.fish")
	}
	return posix, fish
}

// loginShell is the person's shell: what the environment says, else what
// the system has on record (a daemon started at login may have no SHELL).
func loginShell(goos string) string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("LOGNAME")
	}
	if name == "" {
		return ""
	}
	if goos == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+name, "UserShell").Output()
		if f := strings.Fields(string(out)); err == nil && len(f) == 2 {
			return f[1] // "UserShell: /bin/zsh"
		}
		return ""
	}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ":"); len(f) >= 7 && f[0] == name {
			return f[6]
		}
	}
	return ""
}

// cutBlock takes SeaTime's lines out of a startup file's text.
func cutBlock(s string) string {
	for {
		i := strings.Index(s, rcBegin)
		if i < 0 {
			return s
		}
		j := strings.Index(s[i:], rcEnd)
		if j < 0 {
			return s // half a block: someone edited it; leave it alone
		}
		end := i + j + len(rcEnd)
		if end < len(s) && s[end] == '\n' {
			end++
		}
		s = s[:i] + s[end:]
	}
}

// replaceFile writes a startup file in one step, keeping its mode, and
// through a symbolic link when the file is one (a dotfiles folder).
func replaceFile(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp := path + ".seatime-new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// setBlock makes a startup file end with SeaTime's lines (or, with no
// block, hold none). It reports whether the file changed.
func setBlock(path, block string) (bool, error) {
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if block != "" && bytes.Contains(old, []byte(block)) {
		return false, nil
	}
	s := cutBlock(string(old))
	if block != "" {
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += block
	}
	if s == string(old) {
		return false, nil
	}
	if s == "" && block == "" {
		return true, os.Remove(path) // a file that held nothing else
	}
	return true, replaceFile(path, []byte(s))
}

// ShimOptions are what SyncShims needs to know.
type ShimOptions struct {
	Bin    string                    // the SeaTime binary the launchers call
	Dry    bool                      // only report
	Wanted func(harness string) bool // is this tool in use here and not opted out?
	Shell  string                    // the login shell ("" = $SHELL)
	goos   string
	home   string
}

// SyncShims brings the launchers and the PATH line to what cfg asks for:
// there for each wanted tool while terminal keys are on, gone otherwise.
// It returns what it changed, in plain words. Nothing is done on Windows,
// where tools in a terminal are not wrapped.
func SyncShims(cfg config.Config, o ShimOptions) []string {
	goos, home := o.goos, o.home
	if goos == "" {
		goos = runtime.GOOS
	}
	if home == "" {
		home = config.Home()
	}
	if goos == "windows" {
		return nil
	}
	if o.Shell == "" {
		o.Shell = loginShell(goos)
	}
	dir := config.ShimDir()
	var did []string
	say := func(f string, a ...any) {
		s := fmt.Sprintf(f, a...)
		if o.Dry {
			s = "would: " + s
		}
		did = append(did, s)
	}
	var names []string
	for n := range TerminalTools {
		names = append(names, n)
	}
	sort.Strings(names)
	any := false
	for _, n := range names {
		p := filepath.Join(dir, n)
		want := cfg.TerminalKeysEnabled() && o.Wanted != nil && o.Wanted(TerminalTools[n])
		if fi, err := os.Stat(filepath.Join(dir, ".gone-"+n)); want && err == nil {
			if time.Since(fi.ModTime()) < goneFor {
				want = false // its launcher found the tool gone
			} else if !o.Dry {
				os.Remove(filepath.Join(dir, ".gone-"+n))
			}
		}
		old, err := os.ReadFile(p)
		switch {
		case want:
			any = true
			script := ShimScript(n, dir, o.Bin)
			as := filepath.Join(dir, ".as", n)
			if l, _ := os.Readlink(as); l != o.Bin && !o.Dry {
				// the launcher starts SeaTime under the tool's name, so a
				// terminal's title still says the tool
				_ = os.MkdirAll(filepath.Dir(as), 0o755)
				_ = os.Remove(as)
				_ = os.Symlink(o.Bin, as)
			}
			if err == nil && string(old) == script {
				continue
			}
			say("launcher for %s in %s", n, dir)
			if o.Dry {
				continue
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				did = append(did, fmt.Sprintf("launcher for %s FAILED: %v", n, err))
				continue
			}
			tmp := p + ".new"
			werr := os.WriteFile(tmp, []byte(script), 0o755)
			if werr == nil {
				werr = os.Rename(tmp, p)
			}
			if werr != nil {
				os.Remove(tmp)
				did = append(did, fmt.Sprintf("launcher for %s FAILED: %v", n, werr))
			}
		case err == nil:
			say("removed the launcher for %s", n)
			if !o.Dry {
				os.Remove(p)
				os.Remove(filepath.Join(dir, ".as", n))
			}
		}
	}
	// the PATH line: there while any launcher is, and never taken out of
	// a file while a launcher may still be wanted again tomorrow
	block, fishText := "", ""
	if cfg.TerminalKeysEnabled() && (any || hasGone(dir)) {
		block, fishText = rcBlock(dir), fishFile(dir)
	}
	posix, fish := rcFiles(home, o.Shell, goos)
	if block == "" { // take it out wherever it is
		posix = nil
		for _, n := range []string{".zshrc", ".bashrc", ".bash_profile", ".profile"} {
			posix = append(posix, filepath.Join(home, n))
		}
		fish = filepath.Join(home, ".config", "fish", "conf.d", "seatime.fish")
	}
	for _, p := range posix {
		if o.Dry {
			if b, _ := os.ReadFile(p); (block != "") != bytes.Contains(b, []byte(rcBegin)) {
				say("PATH line in %s", p)
			}
			continue
		}
		if changed, err := setBlock(p, block); err != nil {
			did = append(did, fmt.Sprintf("PATH line in %s FAILED: %v", p, err))
		} else if changed && block != "" {
			say("PATH line added to %s (new terminals use it)", p)
		} else if changed {
			say("PATH line removed from %s", p)
		}
	}
	if fish != "" && !o.Dry {
		old, err := os.ReadFile(fish)
		switch {
		case fishText != "" && string(old) != fishText:
			if os.MkdirAll(filepath.Dir(fish), 0o755) == nil && os.WriteFile(fish, []byte(fishText), 0o644) == nil {
				say("PATH line added in %s", fish)
			}
		case fishText == "" && err == nil:
			os.Remove(fish)
			say("removed %s", fish)
		}
	}
	if !cfg.TerminalKeysEnabled() && !o.Dry {
		os.RemoveAll(dir)
	}
	return did
}

func hasGone(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, ".gone-*"))
	return len(m) > 0
}

// WantedFrom says which tools are in use, from a pass over the adapters.
func WantedFrom(res []HookResult) func(harness string) bool {
	return func(harness string) bool {
		for _, r := range res {
			if r.Name == harness {
				return r.Status == "installed" || r.Status == "repaired" || r.Status == "ok"
			}
		}
		return false
	}
}

// RemoveShims takes the launchers, the PATH line and the counts away.
func RemoveShims(o Options) {
	off := false
	cfg := config.Config{TerminalKeys: &off}
	for _, s := range SyncShims(cfg, ShimOptions{Dry: o.DryRun}) {
		o.say("terminal keys: %s", s)
	}
	if !o.DryRun {
		os.RemoveAll(config.KeysDir())
	}
}
