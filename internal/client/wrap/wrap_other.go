//go:build !linux && !darwin

package wrap

import "errors"

// Supported: this system has no wrapping (Windows consoles are not read).
const Supported = false

func Run(Options) (int, error) { return 0, errors.New("not supported on this system") }

func Inner(string, []string) int { return 127 }

func Check() error { return errors.New("not supported on this system") }

func Exec(real string, args []string) error { return errors.New("not supported on this system") }
