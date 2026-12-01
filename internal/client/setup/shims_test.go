package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"seatime/internal/client/config"
)

func shimSandbox(t *testing.T) (home, bin string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no launchers on Windows")
	}
	home = t.TempDir()
	t.Setenv("SEATIME_FAKE_HOME", home)
	t.Setenv("SEATIME_HOME", filepath.Join(home, "sea time")) // a space, as on macOS
	bin = filepath.Join(home, "sea time", "bin", "seatime")
	return home, bin
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func onlyClaude(h string) bool { return h == "claudecode" }

func TestLaunchersAndPathLineComeAndGo(t *testing.T) {
	home, bin := shimSandbox(t)
	rc := "export EDITOR=vi\n# mine"
	write(t, filepath.Join(home, ".zshrc"), rc, 0o600)
	write(t, filepath.Join(home, "dotfiles", "bashrc"), "alias l=ls\n", 0o644)
	if err := os.Symlink(filepath.Join(home, "dotfiles", "bashrc"), filepath.Join(home, ".bashrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".config", "fish"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/bin/zsh", goos: "linux"}
	cfg := config.Config{}

	if did := SyncShims(cfg, ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/bin/zsh", goos: "linux", Dry: true}); len(did) == 0 {
		t.Fatal("a dry run reported nothing")
	}
	if _, err := os.Stat(config.ShimDir()); err == nil || read(t, filepath.Join(home, ".zshrc")) != rc {
		t.Fatal("a dry run changed something")
	}

	did := SyncShims(cfg, o)
	if len(did) == 0 || strings.Contains(strings.Join(did, "\n"), "FAILED") {
		t.Fatalf("first pass: %v", did)
	}
	dir := config.ShimDir()
	if fi, err := os.Stat(filepath.Join(dir, "claude")); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("no launcher for claude: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "codex")); err == nil {
		t.Fatal("a launcher for a tool that is not in use")
	}
	if l, _ := os.Readlink(filepath.Join(dir, ".as", "claude")); l != bin {
		t.Fatalf("the name link points at %q", l)
	}
	z := read(t, filepath.Join(home, ".zshrc"))
	if !strings.HasPrefix(z, rc+"\n"+rcBegin) || !strings.HasSuffix(z, rcEnd+"\n") || !strings.Contains(z, shq(dir)) {
		t.Fatalf(".zshrc:\n%s", z)
	}
	if fi, _ := os.Stat(filepath.Join(home, ".zshrc")); fi.Mode().Perm() != 0o600 {
		t.Fatalf(".zshrc mode %v", fi.Mode())
	}
	if l, err := os.Readlink(filepath.Join(home, ".bashrc")); err != nil || !strings.Contains(read(t, l), rcBegin) {
		t.Fatal("a linked startup file was replaced, or not written through")
	}
	if !strings.Contains(read(t, filepath.Join(home, ".config", "fish", "conf.d", "seatime.fish")), dir) {
		t.Fatal("no fish file")
	}
	if did := SyncShims(cfg, o); len(did) != 0 {
		t.Fatalf("a second pass changed something: %v", did)
	}

	// the PATH line works in a real shell, once
	out, err := exec.Command("sh", "-c", `PATH=/usr/bin:/bin; . "$1"; . "$1"; echo "$PATH"`, "sh", filepath.Join(home, ".zshrc")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH after the startup file: %q %v", out, err)
	}

	// switched off: everything goes, and what was the person's stays
	off := false
	cfg.TerminalKeys = &off
	SyncShims(cfg, o)
	if read(t, filepath.Join(home, ".zshrc")) != rc+"\n" || read(t, filepath.Join(home, "dotfiles", "bashrc")) != "alias l=ls\n" {
		t.Fatalf("startup files after removal:\n%q\n%q", read(t, filepath.Join(home, ".zshrc")), read(t, filepath.Join(home, "dotfiles", "bashrc")))
	}
	for _, p := range []string{dir, filepath.Join(home, ".config", "fish", "conf.d", "seatime.fish")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s is still there", p)
		}
	}
}

func TestAStartupFileIsMadeOnlyForTheLoginShell(t *testing.T) {
	home, bin := shimSandbox(t)
	SyncShims(config.Config{}, ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/usr/bin/zsh", goos: "darwin"})
	if !strings.Contains(read(t, filepath.Join(home, ".zshrc")), rcBegin) {
		t.Fatal("no .zshrc for a zsh user")
	}
	for _, n := range []string{".bashrc", ".bash_profile", ".profile"} {
		if _, err := os.Stat(filepath.Join(home, n)); err == nil {
			t.Fatalf("%s was made for a zsh user", n)
		}
	}
	// no tool in use: no file is touched
	home2 := t.TempDir()
	t.Setenv("SEATIME_FAKE_HOME", home2)
	t.Setenv("SEATIME_HOME", filepath.Join(home2, "seatime"))
	SyncShims(config.Config{}, ShimOptions{Bin: bin, Wanted: func(string) bool { return false }, Shell: "/bin/zsh", goos: "linux"})
	if es, _ := os.ReadDir(home2); len(es) != 0 {
		t.Fatalf("files were made with no tool in use: %v", es)
	}
}

// The launcher itself, run by the shells it will meet.
func TestLauncherRunsTheToolWhateverHappens(t *testing.T) {
	home, bin := shimSandbox(t)
	dir := config.ShimDir()
	tools := filepath.Join(home, "tools dir")
	write(t, filepath.Join(tools, "claude"), "#!/bin/sh\necho \"real $0 [$1] [$2] wrap=$SEATIME_WRAP\"\nexit 5\n", 0o755)
	SyncShims(config.Config{}, ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/bin/bash", goos: "linux"})
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	run := func(shell []string, path string) (string, int) {
		cmd := exec.Command(shell[0], append(shell[1:], filepath.Join(dir, "claude"), "a b", "c")...)
		cmd.Env = []string{"PATH=" + path, "HOME=" + home}
		out, _ := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), cmd.ProcessState.ExitCode()
	}
	want := "real " + filepath.Join(tools, "claude") + " [a b] [c] wrap="
	for _, shell := range [][]string{{"sh"}, {"dash"}, {"bash", "--posix"}, {"bash"}, {"zsh", "--emulate", "sh"}} {
		if _, err := exec.LookPath(shell[0]); err != nil {
			continue
		}
		// no SeaTime binary at all; not a terminal; the folder on PATH twice, once under another name
		for _, path := range []string{dir + ":" + tools + ":/usr/bin:/bin", alias + ":" + dir + "/:" + tools + ":/usr/bin:/bin"} {
			if out, code := run(shell, path); out != want || code != 5 {
				t.Fatalf("%v with PATH=%s: %q, exit %d", shell, path, out, code)
			}
		}
		// a SeaTime binary that is broken, or says no
		for _, text := range []string{"garbage", "#!/bin/sh\nexit 1\n"} {
			write(t, bin, text, 0o755)
			if out, code := run(shell, dir+":"+tools+":/usr/bin:/bin"); out != want || code != 5 {
				t.Fatalf("%v with a SeaTime binary %q: %q, exit %d", shell, text, out, code)
			}
		}
		os.Remove(bin)
	}
	// the tool is gone: the launcher says what a shell would, and removes itself
	out, code := run([]string{"sh"}, dir+":/usr/bin:/bin")
	if code != 127 || !strings.Contains(out, "claude: command not found") {
		t.Fatalf("with no tool: %q, exit %d", out, code)
	}
	if _, err := os.Stat(filepath.Join(dir, "claude")); err == nil {
		t.Fatal("the launcher of a tool that is gone stayed on PATH")
	}
	// and it is not made again the same day, but the PATH line stays for when it is
	if did := SyncShims(config.Config{}, ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/bin/bash", goos: "linux"}); len(did) != 0 {
		t.Fatalf("after the tool went: %v", did)
	}
	if _, err := os.Stat(filepath.Join(dir, "claude")); err == nil {
		t.Fatal("the launcher came back while its tool is gone")
	}
}

func TestLauncherNeverRunsItselfForever(t *testing.T) {
	home, bin := shimSandbox(t)
	dir := config.ShimDir()
	SyncShims(config.Config{}, ShimOptions{Bin: bin, Wanted: onlyClaude, Shell: "/bin/bash", goos: "linux"})
	// a copy of the launcher further along PATH stands in for a launcher
	// that finds itself (a PATH the checks did not see through)
	other := filepath.Join(home, "other")
	write(t, filepath.Join(other, "claude"), read(t, filepath.Join(dir, "claude")), 0o755)
	cmd := exec.Command("sh", filepath.Join(dir, "claude"))
	cmd.Env = []string{"PATH=" + dir + ":" + other + ":/usr/bin:/bin"}
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 127 || !strings.Contains(string(out), "found itself") {
		t.Fatalf("%q, exit %d", out, cmd.ProcessState.ExitCode())
	}
}
