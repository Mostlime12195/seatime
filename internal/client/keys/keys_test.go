package keys

import (
	"math/rand"
	"os"
	"testing"
	"time"
)

func count(chunks ...string) Counts {
	var k Counter
	for _, c := range chunks {
		k.Feed([]byte(c), time.Second)
	}
	return k.Counts()
}

// each string is one read, as a keyboard sends one key per read
func typed(s string) []string {
	var out []string
	for _, r := range s {
		out = append(out, string(r))
	}
	return out
}

func TestTypingDeletesAndOtherKeys(t *testing.T) {
	in := typed("fix the bug héllo 日本")
	in = append(in, "\x7f", "\x7f", "\x08", "\x1b[3~", "\x17", "\x15", "\x1b\x7f") // 7 deletes
	in = append(in, "\x1b[A", "\x1b[D", "\x1bOC", "\x1b[1;5C", "\x1b[H", "\t", "\x1bb", "\x03", "\x1b[15~", "\r")
	c := count(in...)
	if c.Keys != 20 || c.Deletes != 7 || c.Other != 10 || c.Pastes != 0 || c.Pasted != 0 || c.Burst != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestPasteIsCountedApartAtAnySplit(t *testing.T) {
	text := "pasted text, with a line\rbreak and an \x1b[2 oddity é"
	whole := "ab\x1b[200~" + text + "\x1b[201~c\r"
	want := Counts{Keys: 3, Other: 1, Pastes: 1, Pasted: uint64(len([]rune(text)))}
	for i := 0; i <= len(whole); i++ {
		var k Counter
		k.Feed([]byte(whole[:i]), time.Second)
		k.Feed([]byte(whole[i:]), 0)
		if got := k.Counts(); got != want {
			t.Fatalf("split at %d: got %+v want %+v", i, got, want)
		}
	}
}

func TestPasteAndEnterAskForAWrite(t *testing.T) {
	var k Counter
	if k.Feed([]byte("a"), time.Second) {
		t.Fatal("a key asked for a write")
	}
	if !k.Feed([]byte("\r"), time.Second) || !k.Feed([]byte("\x1b[200~x\x1b[201~"), time.Second) || !k.Feed([]byte("\x1b[13u"), time.Second) {
		t.Fatal("Enter or a paste did not ask for a write")
	}
}

func TestTerminalAnswersAndMouseAreNotKeys(t *testing.T) {
	c := count("\x1b[?62;4c", "\x1b[>1;10;0c", "\x1b[12;40R", "\x1b[?2026;2$y", "\x1b[?1u",
		"\x1b]11;rgb:1e1e/1e1e/1e1e\x07", "\x1b]10;rgb:ffff/ffff/ffff\x1b\\", "\x1bP>|kitty(0.31)\x1b\\", "\x1b_Gi=1;OK\x1b\\",
		"\x1b[<0;12;7M", "\x1b[<0;12;7m", "\x1b[M !!", "\x1b[I", "\x1b[O", "\x1b[4;600;800t")
	if c != (Counts{}) {
		t.Fatalf("got %+v", c)
	}
}

func TestKeysThatComeAsNumbers(t *testing.T) {
	c := count("\x1b[97u", "\x1b[97;2u", "\x1b[97;1:3u", "\x1b[127u", "\x1b[13u", "\x1b[99;5u", "\x1b[57358u", "\x1b[27;2;65~", "\x1b[27;5;119~", "\x1b[233;1;233u")
	if c.Keys != 4 || c.Deletes != 1 || c.Other != 4 {
		t.Fatalf("got %+v", c)
	}
}

func TestManyCharactersInOneReadAreABurst(t *testing.T) {
	c := count("h", "i", "this came in one piece", "!")
	if c.Keys != 3 || c.Burst != 22 {
		t.Fatalf("got %+v", c)
	}
}

func TestAPauseEndsAHalfSequence(t *testing.T) {
	var k Counter
	k.Feed([]byte("\x1b]"), time.Second) // Alt-]: begins like a terminal's answer
	for _, s := range typed("hello") {
		k.Feed([]byte(s), time.Second)
	}
	k.Feed([]byte("\x1b"), time.Second) // Escape by itself
	k.Feed([]byte("x"), time.Second)
	if c := k.Counts(); c.Keys != 6 || c.Other != 1 {
		t.Fatalf("got %+v", c)
	}
	// with no pause the same bytes are one answer of the terminal's
	if c := count("\x1b]hello\x07"); c != (Counts{}) {
		t.Fatalf("got %+v", c)
	}
}

func TestAnyBytesOnlyEverCount(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var k Counter
	var last Counts
	for i := 0; i < 20000; i++ {
		b := make([]byte, r.Intn(40))
		for j := range b {
			switch r.Intn(4) {
			case 0:
				const odd = "\x1b[]~u;:<0123456789MOP\\\x07"
				b[j] = odd[r.Intn(len(odd))]
			default:
				b[j] = byte(r.Intn(256))
			}
		}
		k.Feed(b, time.Duration(r.Intn(300))*time.Millisecond)
		c := k.Counts()
		if c.Keys < last.Keys || c.Deletes < last.Deletes || c.Other < last.Other || c.Pastes < last.Pastes || c.Pasted < last.Pasted || c.Burst < last.Burst {
			t.Fatalf("a total went back: %+v after %+v", c, last)
		}
		last = c
	}
}

func FuzzFeed(f *testing.F) {
	f.Add([]byte("\x1b[200~x\x1b[201~"), []byte("\x1b[97;1:3u"))
	f.Fuzz(func(t *testing.T, a, b []byte) {
		var k Counter
		k.Feed(a, 0)
		k.Feed(b, time.Second)
	})
}

func TestSinceNamesEveryCount(t *testing.T) {
	d := Counts{Keys: 12, Deletes: 2, Pastes: 1, Pasted: 300}.Since(Counts{Keys: 10, Deletes: 2})
	if len(d) != 6 || d[NumKeys] != 2 || d[NumDeletes] != 0 || d[NumPasted] != 300 || d[NumPastes] != 1 {
		t.Fatalf("got %v", d)
	}
	if d := (Counts{Keys: 3}).Since(Counts{Keys: 10}); d[NumKeys] != 3 {
		t.Fatalf("a total that went back: got %v", d)
	}
}

func TestFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	alive := func(pid int) bool { return pid == 42 }
	f, err := Create(dir, "/dev/pts/7", Head{Writer: 42, Rdev: 0x8807, Started: 5})
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Keys: 9, Deletes: 1, Other: 2, Pastes: 1, Pasted: 80, Burst: 3}
	if _, c, ok := Read(dir, "/dev/pts/7", 0x8807, alive); !ok || c != (Counts{}) {
		t.Fatalf("a new file: %+v %v", c, ok)
	}
	if err := f.Write(want); err != nil {
		t.Fatal(err)
	}
	h, c, ok := Read(dir, "/dev/pts/7", 0x8807, alive)
	if !ok || c != want || h.Writer != 42 || h.Started != 5 {
		t.Fatalf("got %+v %+v %v", h, c, ok)
	}
	if _, _, ok := Read(dir, "/dev/pts/7", 0x8808, alive); ok {
		t.Fatal("another device was taken for this one")
	}
	if _, _, ok := Read(dir, "/dev/pts/7", 0x8807, func(int) bool { return false }); ok {
		t.Fatal("a dead writer's file was read")
	}
	b, _ := os.ReadFile(Path(dir, "/dev/pts/7"))
	b[20] ^= 1
	os.WriteFile(Path(dir, "/dev/pts/7"), b, 0o600)
	if _, _, ok := Read(dir, "/dev/pts/7", 0x8807, alive); ok {
		t.Fatal("a damaged file was read")
	}
	f.Close()
	if _, err := os.Stat(Path(dir, "/dev/pts/7")); err == nil {
		t.Fatal("the file outlived its tool")
	}
}
