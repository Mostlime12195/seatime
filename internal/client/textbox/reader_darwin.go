//go:build darwin

package textbox

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Supported: this system's text boxes can be read.
const Supported = true

// The macOS side: the Accessibility API (AXUIElement) of the
// ApplicationServices framework, called without cgo. Written from the
// documentation and not yet run on a Mac: `seatime doctor --apps` is the
// first run. It asks an app only for a role, two numbers and its name;
// the attributes that hold a box's text (AXValue, AXSelectedText) are
// never asked for.

const (
	encUTF8      = 0x08000100 // kCFStringEncodingUTF8
	numberSInt64 = 4          // kCFNumberSInt64Type
	valueRange   = 4          // kAXValueTypeCFRange
)

type cfRange struct{ Location, Length int64 }

type mac struct {
	release     func(ref uintptr)
	newString   func(alloc uintptr, s string, enc uint32) uintptr
	getCString  func(s uintptr, buf *byte, size int, enc uint32) bool
	numberValue func(n uintptr, typ int, out *int64) bool
	equal       func(a, b uintptr) bool
	typeID      func(ref uintptr) uintptr
	stringType  func() uintptr
	numberType  func() uintptr
	newDict     func(alloc uintptr, keys, values *uintptr, n int, keyCB, valueCB uintptr) uintptr

	trusted     func() bool
	trustedOpts func(opts uintptr) bool
	systemWide  func() uintptr
	application func(pid int32) uintptr
	copyAttr    func(el, attr uintptr, out *uintptr) int32
	setAttr     func(el, attr, value uintptr) int32
	pidOf       func(el uintptr, pid *int32) int32
	timeout     func(el uintptr, seconds float32) int32
	valueGet    func(v uintptr, typ uint32, out *cfRange) bool

	boolTrue, keyCB, valueCB uintptr
	sys                      uintptr
	apps                     map[int]uintptr
	woken                    map[int]bool
	names                    map[string]uintptr
	prev                     uintptr // the box read last
}

var (
	macOnce sync.Once
	macLib  *mac
)

func system() reader {
	macOnce.Do(func() {
		m, err := load()
		if err != nil {
			fmt.Fprintln(os.Stderr, "textbox:", err)
			return
		}
		macLib = m
	})
	if macLib == nil {
		return nil
	}
	return macLib
}

// at reads the pointer a symbol's address holds.
func at(sym uintptr) uintptr {
	p := *(*unsafe.Pointer)(unsafe.Pointer(&sym))
	return *(*uintptr)(p)
}

func load() (m *mac, err error) {
	defer func() {
		if r := recover(); r != nil {
			m, err = nil, fmt.Errorf("the system's interface is not as expected: %v", r)
		}
	}()
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	ax, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	m = &mac{apps: map[int]uintptr{}, woken: map[int]bool{}, names: map[string]uintptr{}}
	purego.RegisterLibFunc(&m.release, cf, "CFRelease")
	purego.RegisterLibFunc(&m.newString, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&m.getCString, cf, "CFStringGetCString")
	purego.RegisterLibFunc(&m.numberValue, cf, "CFNumberGetValue")
	purego.RegisterLibFunc(&m.equal, cf, "CFEqual")
	purego.RegisterLibFunc(&m.typeID, cf, "CFGetTypeID")
	purego.RegisterLibFunc(&m.stringType, cf, "CFStringGetTypeID")
	purego.RegisterLibFunc(&m.numberType, cf, "CFNumberGetTypeID")
	purego.RegisterLibFunc(&m.newDict, cf, "CFDictionaryCreate")
	purego.RegisterLibFunc(&m.trusted, ax, "AXIsProcessTrusted")
	purego.RegisterLibFunc(&m.trustedOpts, ax, "AXIsProcessTrustedWithOptions")
	purego.RegisterLibFunc(&m.systemWide, ax, "AXUIElementCreateSystemWide")
	purego.RegisterLibFunc(&m.application, ax, "AXUIElementCreateApplication")
	purego.RegisterLibFunc(&m.copyAttr, ax, "AXUIElementCopyAttributeValue")
	purego.RegisterLibFunc(&m.setAttr, ax, "AXUIElementSetAttributeValue")
	purego.RegisterLibFunc(&m.pidOf, ax, "AXUIElementGetPid")
	purego.RegisterLibFunc(&m.timeout, ax, "AXUIElementSetMessagingTimeout")
	purego.RegisterLibFunc(&m.valueGet, ax, "AXValueGetValue")
	t, err := purego.Dlsym(cf, "kCFBooleanTrue")
	if err != nil {
		return nil, err
	}
	m.boolTrue = at(t)
	if m.keyCB, err = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks"); err != nil {
		return nil, err
	}
	if m.valueCB, err = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks"); err != nil {
		return nil, err
	}
	if m.sys = m.systemWide(); m.sys == 0 {
		return nil, fmt.Errorf("no system-wide element")
	}
	m.timeout(m.sys, 0.5)
	return m, nil
}

// name is an attribute's name as the system wants it.
func (m *mac) name(s string) uintptr {
	if n := m.names[s]; n != 0 {
		return n
	}
	n := m.newString(0, s, encUTF8)
	m.names[s] = n
	return n
}

func (m *mac) Trusted(ask bool) bool {
	if !ask {
		return m.trusted()
	}
	keys, values := []uintptr{m.name("AXTrustedCheckOptionPrompt")}, []uintptr{m.boolTrue}
	opts := m.newDict(0, &keys[0], &values[0], 1, m.keyCB, m.valueCB)
	if opts == 0 {
		return m.trusted()
	}
	defer m.release(opts)
	return m.trustedOpts(opts)
}

func (m *mac) Front() (int, bool) {
	var app uintptr
	if m.copyAttr(m.sys, m.name("AXFocusedApplication"), &app) != 0 || app == 0 {
		return 0, false
	}
	defer m.release(app)
	var pid int32
	if m.pidOf(app, &pid) != 0 || pid <= 0 {
		return 0, false
	}
	return int(pid), true
}

func (m *mac) app(pid int) uintptr {
	if a := m.apps[pid]; a != 0 {
		return a
	}
	if len(m.apps) > 64 { // processes come and go
		for k, a := range m.apps {
			m.release(a)
			delete(m.apps, k)
		}
	}
	a := m.application(int32(pid))
	if a != 0 {
		m.timeout(a, 0.5) // an app that hangs is not waited for
		m.apps[pid] = a
	}
	return a
}

// text reads a short fixed word of the system's (a role, an app's name).
func (m *mac) text(el uintptr, attr string) string {
	var v uintptr
	if m.copyAttr(el, m.name(attr), &v) != 0 || v == 0 {
		return ""
	}
	defer m.release(v)
	if m.typeID(v) != m.stringType() {
		return ""
	}
	buf := make([]byte, 256)
	if !m.getCString(v, &buf[0], len(buf), encUTF8) {
		return ""
	}
	return unix.ByteSliceToString(buf)
}

func (m *mac) number(el uintptr, attr string) (int, bool) {
	var v uintptr
	if m.copyAttr(el, m.name(attr), &v) != 0 || v == 0 {
		return 0, false
	}
	defer m.release(v)
	var n int64
	if m.typeID(v) != m.numberType() || !m.numberValue(v, numberSInt64, &n) || n < 0 {
		return 0, false
	}
	return int(n), true
}

func (m *mac) Box(pid int, wake bool) (Box, bool) {
	app := m.app(pid)
	if app == 0 {
		return Box{}, false
	}
	none := func() (Box, bool) {
		if m.prev != 0 {
			m.release(m.prev)
			m.prev = 0
		}
		if wake && !m.woken[pid] {
			// Electron and Chromium apps build what a screen reader sees
			// only once one asks them to: this is how one asks
			m.woken[pid] = true
			m.setAttr(app, m.name("AXManualAccessibility"), m.boolTrue)
			return Box{Woken: true}, false
		}
		return Box{}, false
	}
	var el uintptr
	if m.copyAttr(app, m.name("AXFocusedUIElement"), &el) != 0 || el == 0 {
		return none()
	}
	switch m.text(el, "AXRole") {
	case "AXTextArea", "AXTextField", "AXComboBox":
	default:
		m.release(el)
		return none()
	}
	n, ok := m.number(el, "AXNumberOfCharacters")
	if !ok || m.text(el, "AXSubrole") == "AXSecureTextField" { // a password box is left alone
		m.release(el)
		return none()
	}
	b := Box{Chars: n, Cursor: n}
	var sel uintptr
	if m.copyAttr(el, m.name("AXSelectedTextRange"), &sel) == 0 && sel != 0 {
		var r cfRange
		if m.valueGet(sel, valueRange, &r) && r.Location >= 0 {
			b.Cursor = int(r.Location)
		}
		m.release(sel)
	}
	b.Same = m.prev != 0 && m.equal(m.prev, el)
	if m.prev != 0 {
		m.release(m.prev)
	}
	m.prev = el
	return b, true
}

func (m *mac) Name(pid int) string {
	if app := m.app(pid); app != 0 {
		if s := m.text(app, "AXTitle"); s != "" {
			return s
		}
	}
	return fmt.Sprintf("process %d", pid)
}

// CodeEditor reports whether a process is a code editor of the VS Code
// family (VS Code, Cursor, Windsurf...): its app has the product.json
// they all ship. Such an editor changes how it behaves when a screen
// reader asks it to turn its support on, so SeaTime does not ask it to
// unless told to (config app_typing "all").
func CodeEditor(pid int) bool {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 5 {
		return false
	}
	exe := unix.ByteSliceToString(b[4:])
	i := strings.Index(exe, ".app/Contents/")
	if i < 0 {
		return false
	}
	_, err = os.Stat(exe[:i] + ".app/Contents/Resources/app/product.json")
	return err == nil
}
