//go:build !(darwin || windows || linux)

package tray

func showNotice(Notice) bool { return false }
