// Package procs says whether a program is running now. It is a hint (the
// program's name is all it looks at), used to tell that an AI tool is open.
package procs

import "strings"

// Running reports whether any running program is called one of names
// (compared without case, without a folder and without ".exe").
func Running(names ...string) bool {
	out, err := list()
	if err != nil {
		return false
	}
	return match(out, names)
}

func match(listing string, names []string) bool {
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.LastIndexAny(line, `/\`); i >= 0 {
			line = line[i+1:]
		}
		line = strings.TrimSuffix(strings.ToLower(strings.Trim(line, `"`)), ".exe")
		for _, n := range names {
			if line == strings.ToLower(n) {
				return true
			}
		}
	}
	return false
}
