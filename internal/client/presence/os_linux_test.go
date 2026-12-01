package presence

import "testing"

// On Wayland the front window is not asked at all (most compositors do not
// say which window is in front, and the X server sees only X11 windows).
func TestNoFrontWindowOnWayland(t *testing.T) {
	if w := windows(env(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"})); w != nil {
		t.Fatalf("front window on Wayland: %#v", w)
	}
	if w := windows(env(map[string]string{"DISPLAY": ":0"})); w == nil {
		t.Fatal("no front window on X11")
	}
}

// /proc/<pid>/stat, with a name that holds spaces and brackets: parent
// 2967874, group 2971001, terminal 34816 (/dev/pts/0), foreground group
// 2971001.
func TestParseProcStat(t *testing.T) {
	p, err := ParseProcStat(2971001, []byte("2971001 (my (odd) tool) S 2967874 2971001 2967874 34816 2971001 4194304 9 0"))
	if err != nil || p != (Proc{PID: 2971001, Parent: 2967874, Group: 2971001, TTY: 34816, Front: 2971001}) {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := ParseProcStat(1, []byte("1 (init) S 0")); err == nil {
		t.Fatal("a short line parsed")
	}
}

// Device numbers as /proc and stat give them: major 136 is a pseudo
// terminal, also past minor 255; major 4 below 64 is a virtual console;
// a serial line is not named.
func TestTTYPath(t *testing.T) {
	for dev, want := range map[uint64]string{
		136 << 8:           "/dev/pts/0",
		136<<8 | 3:         "/dev/pts/3",
		136<<8 | 1<<20 | 4: "/dev/pts/260",
		4<<8 | 2:           "/dev/tty2",
		4<<8 | 64:          "",
		0:                  "",
	} {
		if got := TTYPath(dev); got != want {
			t.Errorf("device %d: %q, want %q", dev, got, want)
		}
	}
}
