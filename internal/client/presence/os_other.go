//go:build !linux && !darwin && !windows

package presence

import "fmt"

func terminal() Terminal                  { return nil }
func windows(func(string) string) Windows { return nil }

func toolTerminal() (Term, bool) { return Term{}, false }
func terminalClock(string) (int64, uint64, error) {
	return 0, 0, fmt.Errorf("no terminal clock: %w", ErrUnsupported)
}
func alive(int) bool { return false }

const terminalStepS = 5

const frontCheap = false
