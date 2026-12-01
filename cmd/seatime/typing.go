package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"seatime/internal/client/config"
	"seatime/internal/client/setup"
	"seatime/internal/client/store"
	"seatime/internal/client/textbox"
	"seatime/internal/client/wrap"
	"seatime/pkg/event"
)

// typingChecks are `seatime doctor`'s lines about typing: whether SeaTime
// is in front of the tools that run in a terminal, and what the last
// typing record said. Numbers only, as the record itself.
func typingChecks(cfg config.Config) []check {
	var cs []check
	add := func(l, n, d string) { cs = append(cs, check{l, n, d}) }
	switch {
	case !wrap.Supported:
		add("ok", "terminal keys", "not counted on this system; typing records say when input came, not how much")
	case !cfg.TerminalKeysEnabled():
		add("ok", "terminal keys", `off ("terminal_keys": false in config.json)`)
	default:
		dir := config.ShimDir()
		var tools []string
		for n := range setup.TerminalTools {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				tools = append(tools, n)
			}
		}
		sort.Strings(tools)
		first := ""
		for _, d := range filepath.SplitList(os.Getenv("PATH")) {
			for _, n := range tools {
				if _, err := os.Stat(filepath.Join(d, n)); err == nil && first == "" {
					first = d
				}
			}
		}
		err := wrap.Check()
		switch {
		case err != nil:
			add("warn", "terminal keys", fmt.Sprintf("a terminal for a tool cannot be made here (%v); tools start directly and nothing is counted", err))
		case len(tools) == 0:
			add("ok", "terminal keys", "no launcher yet: one is made once Claude Code or Codex is in use")
		case filepath.Clean(first) != filepath.Clean(dir):
			add("warn", "terminal keys", fmt.Sprintf("launcher for %s is there, but this shell finds the tool elsewhere first (%s): open a new terminal window", strings.Join(tools, ", "), first))
		default:
			add("ok", "terminal keys", fmt.Sprintf("launcher for %s is first on PATH in this shell", strings.Join(tools, ", ")))
		}
	}
	if textbox.Supported {
		add("ok", "app typing", "`seatime doctor --apps` shows what can be read of AI apps' message boxes")
	}
	st, err := openStore()
	if err != nil {
		return cs
	}
	defer st.Close()
	evs, err := st.Events(store.Query{Kinds: []event.Kind{event.Typing}, Desc: true, Limit: 1})
	if err != nil || len(evs) == 0 || evs[0].ToolInput == nil {
		add("ok", "last typing record", "none yet")
		return cs
	}
	in := evs[0].ToolInput
	var names []string
	for n := range in.Numbers {
		names = append(names, n)
	}
	sort.Strings(names)
	var nums []string
	for _, n := range names {
		nums = append(nums, fmt.Sprintf("%s %d", n, in.Numbers[n]))
	}
	what := "no numbers (not counted: the tool was not started through SeaTime, or its text box could not be read)"
	if len(nums) > 0 {
		what = strings.Join(nums, ", ")
	}
	add("ok", "last typing record", fmt.Sprintf("%s ago, %s, from the %s, %d moment(s) of input: %s",
		time.Since(evs[0].TS).Round(time.Second), evs[0].Harness, in.Src, len(in.Beats), what))
	return cs
}
