//go:build windows

// Testgame is a window that behaves like a game: it reads the keyboard and mouse
// through Raw Input and prints what arrives. It is used to test the outputs.
package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	call     = func(n string, a ...uintptr) uintptr { r, _, _ := user32.NewProc(n).Call(a...); return r }
	out      = os.Stdout
	start    = time.Now()
	dx, dy   int32
	lastMove time.Time
)

func say(f string, a ...any) {
	fmt.Fprintf(out, "%d "+f+"\n", append([]any{time.Since(start).Milliseconds()}, a...)...)
}

func flush() {
	if dx != 0 || dy != 0 {
		say("moved %d %d", dx, dy)
		dx, dy = 0, 0
	}
}

func raw(l uintptr) {
	var b [256]byte
	n := uint32(len(b))
	if int32(call("GetRawInputData", l, 0x10000003, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)), 24)) <= 0 {
		return
	}
	u16 := func(i int) uint16 { return *(*uint16)(unsafe.Pointer(&b[i])) }
	if b[0] == 1 { // keyboard: make code, flags
		flush()
		say("key scan %02x up %d ext %d", u16(24), u16(26)&1, u16(26)>>1&1)
		return
	}
	if f := u16(28); f != 0 {
		flush()
		say("mouse buttons %04x data %d", f, int16(u16(30)))
	}
	dx += *(*int32)(unsafe.Pointer(&b[36]))
	dy += *(*int32)(unsafe.Pointer(&b[40]))
}

func main() {
	runtime.LockOSThread()
	if len(os.Args) > 1 {
		out, _ = os.Create(os.Args[1])
	}
	cls, _ := windows.UTF16PtrFromString("TestGame")
	title, _ := windows.UTF16PtrFromString("Test Game")
	wc := struct {
		size, style uint32
		proc        uintptr
		a, b        int32
		c, d, e, f  uintptr
		g, name     *uint16
		h           uintptr
	}{proc: syscall.NewCallback(func(h uintptr, m uint32, w, l uintptr) uintptr {
		switch m {
		case 0x00FF:
			raw(l)
		case 0x0113:
			flush()
		case 0x0002:
			os.Exit(0)
		}
		return call("DefWindowProcW", h, uintptr(m), w, l)
	}), name: cls}
	wc.size = uint32(unsafe.Sizeof(wc))
	call("RegisterClassExW", uintptr(unsafe.Pointer(&wc)))
	h := call("CreateWindowExW", 0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), 0x10CF0000, 50, 50, 700, 500, 0, 0, 0, 0)
	devices := [2]struct {
		page, usage uint16
		flags       uint32
		h           uintptr
	}{{1, 6, 0, h}, {1, 2, 0, h}}
	call("RegisterRawInputDevices", uintptr(unsafe.Pointer(&devices[0])), 2, unsafe.Sizeof(devices[0]))
	call("SetForegroundWindow", h)
	call("SetTimer", h, 1, 200, 0)
	say("ready")
	var m [64]byte
	for int32(call("GetMessageW", uintptr(unsafe.Pointer(&m[0])), 0, 0, 0)) > 0 {
		call("TranslateMessage", uintptr(unsafe.Pointer(&m[0])))
		call("DispatchMessageW", uintptr(unsafe.Pointer(&m[0])))
	}
}
