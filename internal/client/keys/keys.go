// Package keys counts what is typed into an AI tool's terminal while
// SeaTime passes the terminal's bytes on to the tool (package wrap):
// how many characters, how many deletes, how many other keys, and what
// came as a paste. It keeps counts and nothing else: no byte is stored,
// compared with a text or written anywhere, and a count goes to disk at
// most once a second (File), so the file does not show when each key
// came either.
//
// The counter only looks. Whatever it makes of a byte, the byte goes to
// the tool unchanged.
package keys

import "time"

// Counts are running totals since the tool started.
type Counts struct {
	// Keys: characters typed one at a time (letters, digits, signs,
	// spaces), as a keyboard sends them.
	Keys uint64
	// Deletes: presses of Backspace or Delete, and of the keys that
	// delete a word or a line (Ctrl-W, Ctrl-U, Ctrl-K, Alt-Backspace).
	Deletes uint64
	// Other: keys that are neither: Enter, Tab, Escape, arrows, Home,
	// End, function keys, Ctrl and Alt combinations.
	Other uint64
	// Pastes: pastes the terminal labelled as one (bracketed paste), and
	// Pasted the characters in them.
	Pastes uint64
	Pasted uint64
	// Burst: characters that came BurstMin or more in one read with no
	// paste label: a paste into a tool that did not ask for labels, keys
	// sent by a program, dictation, or a terminal that lagged.
	Burst uint64
}

// The names the counts go by in a typing record (event.ToolInput.Numbers).
const (
	NumKeys    = "keys"
	NumDeletes = "deletes"
	NumOther   = "other_keys"
	NumPastes  = "pastes"
	NumPasted  = "pasted_chars"
	NumBurst   = "burst_chars"
)

// Since is what was counted from old to c, by name. Every name is there,
// also at zero: a record with these names was counted, one without them
// was not. A total that went back (another tool started in the terminal)
// counts from zero.
func (c Counts) Since(old Counts) map[string]int64 {
	d := func(a, b uint64) int64 {
		if a < b {
			return int64(a)
		}
		return int64(a - b)
	}
	return map[string]int64{
		NumKeys: d(c.Keys, old.Keys), NumDeletes: d(c.Deletes, old.Deletes), NumOther: d(c.Other, old.Other),
		NumPastes: d(c.Pastes, old.Pastes), NumPasted: d(c.Pasted, old.Pasted), NumBurst: d(c.Burst, old.Burst),
	}
}

// BurstMin is how many characters in one read are too many for typing.
const BurstMin = 8

// A pause this long in the input ends whatever sequence the counter was
// in the middle of: a terminal sends a sequence in one piece, so what
// comes after a pause is a new key. It is why Alt-] (which starts like a
// terminal's answer) does not swallow what is typed after it.
const (
	seqPause   = 200 * time.Millisecond
	pastePause = 5 * time.Second
)

type state uint8

const (
	ground state = iota
	esc          // after ESC
	csi          // after ESC [
	ss3          // after ESC O
	str          // in an OSC, DCS, APC, PM or SOS string
	strEsc       // ESC inside one
	paste        // inside a labelled paste
	skip         // the bytes of an old-style mouse report
)

// pasteEnd ends a labelled paste.
const pasteEnd = "\x1b[201~"

// Counter reads a terminal's input stream. The zero value is ready. It
// holds the totals and where in a sequence it is: a state, a few small
// numbers, never a byte of what was typed.
type Counter struct {
	c  Counts
	st state

	osc   bool   // the string in hand may end with BEL
	n     int    // bytes of the sequence in hand, or bytes left to skip
	priv  byte   // a CSI's private marker (< = > ?), 0: none
	p     [3]int // a CSI's first three numbers
	sub   int    // the number after ':' in the second
	np    int    // which number is being read
	inSub bool   // reading sub
	match int    // how much of pasteEnd has matched
}

// Counts are the totals so far.
func (k *Counter) Counts() Counts { return k.c }

// Feed counts one read of the terminal's input. waited is how long the
// read waited for it. flush reports that this read is worth writing down
// at once: Enter was pressed, or a paste or a burst came.
func (k *Counter) Feed(b []byte, waited time.Duration) (flush bool) {
	if k.st != ground && k.st != paste && waited >= seqPause {
		if k.st == esc {
			k.c.Other++ // the Escape key by itself
		}
		k.st = ground
	}
	if k.st == paste && waited >= pastePause {
		k.st = ground
	}
	typed := uint64(0)
	for _, x := range b {
		switch k.st {
		case ground:
			switch {
			case x == 0x1b:
				k.st = esc
			case x == 0x7f || x == 0x08 || x == 0x17 || x == 0x15 || x == 0x0b:
				k.c.Deletes++
			case x == '\r' || x == '\n':
				k.c.Other++
				flush = true
			case x < 0x20:
				k.c.Other++
			case x < 0x80 || x >= 0xc0: // one character: ASCII, or the first byte of a longer one
				typed++
			}
		case esc:
			switch x {
			case '[':
				k.st, k.n, k.priv, k.p, k.sub, k.np, k.inSub = csi, 0, 0, [3]int{}, 0, 0, false
			case 'O':
				k.st = ss3
			case ']', 'P', '_', '^', 'X':
				k.st, k.osc = str, x == ']'
			case 0x1b:
				// ESC ESC [ A: Alt with an arrow on some terminals
			case 0x7f, 0x08:
				k.c.Deletes++
				k.st = ground
			default:
				k.c.Other++ // Alt with a key
				k.st = ground
			}
		case ss3:
			k.c.Other++
			k.st = ground
		case csi:
			k.n++
			switch {
			case k.n > 64 || x < 0x20 || x == 0x7f:
				k.st = ground // not a sequence after all
			case x >= '0' && x <= '9':
				v := &k.sub
				if !k.inSub {
					if k.np >= len(k.p) {
						break
					}
					v = &k.p[k.np]
				}
				if *v < 1<<20 {
					*v = *v*10 + int(x-'0')
				}
			case x == ';':
				k.np++
				k.inSub = false
			case x == ':':
				k.inSub = k.np == 1 // the kind of event, after a key's modifiers
				if k.inSub {
					k.sub = 0
				}
			case x >= '<' && x <= '?':
				if k.n == 1 {
					k.priv = x
				}
			case x < 0x30: // an intermediate byte
			default:
				flush = k.final(x, &typed) || flush
			}
		case str:
			switch {
			case x == 0x1b:
				k.st = strEsc
			case x == 0x07 && k.osc:
				k.st = ground
			}
		case strEsc:
			if x == 0x1b {
				break
			}
			if x == '\\' {
				k.st = ground
			} else {
				k.st = str
			}
		case skip:
			if k.n--; k.n <= 0 {
				k.st = ground
			}
		case paste:
			if x == pasteEnd[k.match] {
				if k.match++; k.match == len(pasteEnd) {
					k.st, k.match = ground, 0
					flush = true
				}
				continue
			}
			// what matched so far was pasted text after all
			k.c.Pasted += uint64(k.match)
			k.match = 0
			switch {
			case x == pasteEnd[0]:
				k.match = 1
			case x < 0x80 || x >= 0xc0:
				k.c.Pasted++
			}
		}
	}
	if typed >= BurstMin {
		k.c.Burst += typed
		flush = true
	} else {
		k.c.Keys += typed
	}
	return flush
}

// final counts a finished CSI sequence. Most are keys with no character
// (arrows, Home, function keys); some are a character, a delete or the
// start of a paste; the terminal's own answers and the mouse are nothing.
func (k *Counter) final(x byte, typed *uint64) (flush bool) {
	k.st = ground
	if k.priv != 0 {
		return false // an answer of the terminal's, or the mouse
	}
	switch x {
	case '~':
		switch k.p[0] {
		case 200:
			k.st, k.match = paste, 0
			k.c.Pastes++
		case 201:
		case 3:
			k.c.Deletes++
		case 27: // a key with modifiers, xterm's way: 27 ; modifiers ; code
			return k.key(k.p[2], k.p[1], 1, typed)
		default:
			k.c.Other++
		}
	case 'u': // a key, kitty's way: code ; modifiers : event
		return k.key(k.p[0], k.p[1], k.sub, typed)
	case 'A', 'B', 'C', 'D', 'E', 'F', 'H', 'P', 'Q', 'S', 'Z':
		k.c.Other++
	case 'M':
		if k.n == 1 {
			k.st, k.n = skip, 3 // an old-style mouse report: three more bytes
		}
	}
	return false
}

// key counts a key that came as a number.
func (k *Counter) key(code, mods, ev int, typed *uint64) (flush bool) {
	if ev == 3 {
		return false // the key going up
	}
	if mods > 0 {
		mods--
	}
	switch {
	case code == 127 || code == 8:
		k.c.Deletes++
	case code == 13:
		k.c.Other++
		return true
	case mods&(2|4|8|16|32) != 0, code < 32, code >= 57344 && code <= 63743:
		k.c.Other++ // with Alt, Ctrl or Cmd, or a key with no character
	default:
		*typed++
	}
	return false
}
