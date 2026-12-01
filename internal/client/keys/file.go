package keys

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A counts file is how the process that sits between a terminal and an AI
// tool (package wrap) hands its totals to the daemon: one small file per
// wrapped terminal, named after the terminal the tool sees, rewritten in
// place. It holds the totals, which process wrote them and for which
// terminal, and nothing else. The daemon reads it when it writes a typing
// record. No daemon, no reader: the file is still written and nothing
// waits for anyone.

const (
	fileMagic = "STK1"
	fileSize  = 4 + 4 + 8*11
)

// WriteEvery is the least time the writer leaves between two writes that
// no Enter, paste or burst asked for.
const WriteEvery = time.Second

// Path is the counts file of the terminal at tty (e.g. /dev/pts/3) in dir.
func Path(dir, tty string) string {
	return filepath.Join(dir, strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(strings.TrimPrefix(tty, "/dev/")))
}

// Head says whose totals a file holds.
type Head struct {
	Writer  int    // the process that writes it
	Rdev    uint64 // the device number of the terminal the tool sees
	Started int64  // when that process started (unix ms)
}

// File is an open counts file.
type File struct {
	mu   sync.Mutex
	f    *os.File
	path string
	head Head
	seq  uint64
}

// Create makes the counts file for tty in dir, with zero totals.
func Create(dir, tty string, h Head) (*File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := Path(dir, tty)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	w := &File{f: f, path: p, head: h}
	if err := w.Write(Counts{}); err != nil {
		f.Close()
		os.Remove(p)
		return nil, err
	}
	return w, nil
}

// Write puts the totals in the file.
func (w *File) Write(c Counts) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return os.ErrClosed
	}
	w.seq++
	_, err := w.f.WriteAt(encode(w.head, w.seq, c), 0)
	return err
}

// Close removes the file: the tool is gone.
func (w *File) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		w.f.Close()
		os.Remove(w.path)
		w.f = nil
	}
}

func encode(h Head, seq uint64, c Counts) []byte {
	b := make([]byte, fileSize)
	copy(b, fileMagic)
	v := []uint64{uint64(h.Writer), h.Rdev, uint64(h.Started), seq, c.Keys, c.Deletes, c.Other, c.Pastes, c.Pasted, c.Burst}
	var sum uint64
	for i, x := range v {
		binary.LittleEndian.PutUint64(b[8+8*i:], x)
		sum = sum*31 + x
	}
	binary.LittleEndian.PutUint64(b[8+8*len(v):], sum)
	return b
}

var errTorn = errors.New("counts file: not whole")

func decode(b []byte) (Head, Counts, error) {
	if len(b) != fileSize || string(b[:4]) != fileMagic {
		return Head{}, Counts{}, errTorn
	}
	var v [10]uint64
	var sum uint64
	for i := range v {
		v[i] = binary.LittleEndian.Uint64(b[8+8*i:])
		sum = sum*31 + v[i]
	}
	if sum != binary.LittleEndian.Uint64(b[8+8*len(v):]) {
		return Head{}, Counts{}, errTorn
	}
	return Head{Writer: int(v[0]), Rdev: v[1], Started: int64(v[2])},
		Counts{Keys: v[4], Deletes: v[5], Other: v[6], Pastes: v[7], Pasted: v[8], Burst: v[9]}, nil
}

// Read reads the counts file of tty in dir. ok is false when there is
// none, it is for another device than rdev, or the process that wrote it
// is gone (alive says so): the terminal is then not a wrapped one.
func Read(dir, tty string, rdev uint64, alive func(pid int) bool) (Head, Counts, bool) {
	for try := 0; try < 3; try++ {
		b, err := os.ReadFile(Path(dir, tty))
		if err != nil {
			return Head{}, Counts{}, false
		}
		h, c, err := decode(b)
		if err != nil {
			continue // read in the middle of a write
		}
		if h.Rdev != rdev || alive != nil && !alive(h.Writer) {
			return Head{}, Counts{}, false
		}
		return h, c, true
	}
	return Head{}, Counts{}, false
}

// Sweep removes the counts files in dir whose writer is gone.
func Sweep(dir string, alive func(pid int) bool) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range es {
		p := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if h, _, err := decode(b); err != nil || !alive(h.Writer) {
			if fi, serr := os.Stat(p); serr == nil && time.Since(fi.ModTime()) > time.Minute {
				os.Remove(p)
			}
		}
	}
}
