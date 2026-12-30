package win

import (
	"context"
	_ "embed"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed icons/running.png
var iconRunning []byte

//go:embed icons/paused.png
var iconPaused []byte

//go:embed icons/stopped.png
var iconStopped []byte

var (
	shell32          = windows.NewLazySystemDLL("shell32.dll")
	notifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	registerClass    = user32.NewProc("RegisterClassExW")
	createWindow     = user32.NewProc("CreateWindowExW")
	defWindowProc    = user32.NewProc("DefWindowProcW")
	destroyWindow    = user32.NewProc("DestroyWindow")
	getMessage       = user32.NewProc("GetMessageW")
	translateMessage = user32.NewProc("TranslateMessage")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	postMessage      = user32.NewProc("PostMessageW")
	postQuit         = user32.NewProc("PostQuitMessage")
	registerMessage  = user32.NewProc("RegisterWindowMessageW")
	registerHotKey   = user32.NewProc("RegisterHotKey")
	unregisterHotKey = user32.NewProc("UnregisterHotKey")
	createPopupMenu  = user32.NewProc("CreatePopupMenu")
	appendMenu       = user32.NewProc("AppendMenuW")
	destroyMenu      = user32.NewProc("DestroyMenu")
	trackPopupMenu   = user32.NewProc("TrackPopupMenu")
	getCursorPos     = user32.NewProc("GetCursorPos")
	createIcon       = user32.NewProc("CreateIconFromResourceEx")
)

const (
	wmDestroy    = 0x0002
	wmEndSession = 0x0016
	wmHotkey     = 0x0312
	wmTray       = 0x8001
	wmUpdate     = 0x8002
	wmLeftUp     = 0x0202
	wmRightUp    = 0x0205
	hotkeyBase   = 100
)

type wndClass struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

type notifyData struct {
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	message     uint32
	icon        uintptr
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon uintptr
}

type point struct{ x, y int32 }

type message struct {
	hwnd    uintptr
	message uint32
	w, l    uintptr
	time    uint32
	pt      point
	private uint32
}

type shellImpl struct {
	mu      sync.Mutex
	hwnd    uintptr
	icons   map[string]uintptr
	icon    string
	tip     string
	want    map[string]func() // hotkey text -> action
	active  []func()
	taskbar uint32
	shown   bool
}

var current *Shell // the window procedure has no other way to find it

func loadIcon(png []byte) uintptr {
	h, _, _ := createIcon.Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)), 1, 0x00030000, 32, 32, 0)
	return h
}

// SetHotkeys replaces the global hotkeys.
func (s *Shell) SetHotkeys(m map[string]func()) {
	s.impl.mu.Lock()
	s.impl.want = m
	h := s.impl.hwnd
	s.impl.mu.Unlock()
	if h != 0 {
		postMessage.Call(h, wmUpdate, 1, 0)
	}
}

// SetIcon changes the tray icon (running, paused or stopped) and its hover text.
func (s *Shell) SetIcon(state, tip string) {
	s.impl.mu.Lock()
	s.impl.icon, s.impl.tip = state, tip
	h := s.impl.hwnd
	s.impl.mu.Unlock()
	if h != 0 {
		postMessage.Call(h, wmUpdate, 0, 0)
	}
}

func (s *Shell) paint() {
	i := &s.impl
	i.mu.Lock()
	defer i.mu.Unlock()
	d := notifyData{hwnd: i.hwnd, id: 1, flags: 1 | 2 | 4, message: wmTray, icon: i.icons[i.icon]}
	d.size = uint32(unsafe.Sizeof(d))
	if d.icon == 0 {
		d.icon = i.icons["stopped"]
	}
	t, _ := windows.UTF16FromString(i.tip)
	copy(d.tip[:127], t)
	op := uintptr(1) // modify
	if !i.shown {
		op = 0 // add
	}
	if r, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(&d))); r != 0 {
		i.shown = true
	}
}

func (s *Shell) hotkeys() {
	i := &s.impl
	i.mu.Lock()
	defer i.mu.Unlock()
	for n := range i.active {
		unregisterHotKey.Call(i.hwnd, uintptr(hotkeyBase+n))
	}
	i.active = nil
	for text, do := range i.want {
		h, err := ParseHotkey(text)
		if err != nil || h.vk == 0 {
			continue
		}
		const noRepeat = 0x4000
		if r, _, _ := registerHotKey.Call(i.hwnd, uintptr(hotkeyBase+len(i.active)), uintptr(h.mods|noRepeat), uintptr(h.vk)); r == 0 {
			if s.Problem != nil {
				go s.Problem(fmt.Sprintf("The hotkey %s is already used by another program", text))
			}
			continue
		}
		i.active = append(i.active, do)
	}
}

func (s *Shell) menu() {
	items := s.Menu()
	m, _, _ := createPopupMenu.Call()
	defer destroyMenu.Call(m)
	for n, it := range items {
		if it.Text == "" {
			appendMenu.Call(m, 0x800, 0, 0)
			continue
		}
		f := uintptr(0)
		if it.Off {
			f = 1
		}
		t, _ := windows.UTF16PtrFromString(it.Text)
		appendMenu.Call(m, f, uintptr(n+1), uintptr(unsafe.Pointer(t)))
	}
	var p point
	getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	setForeground.Call(s.impl.hwnd) // otherwise the menu stays open when you click away
	n, _, _ := trackPopupMenu.Call(m, 0x0100|0x0002, uintptr(p.x), uintptr(p.y), 0, s.impl.hwnd, 0)
	postMessage.Call(s.impl.hwnd, 0, 0, 0)
	if n > 0 && int(n) <= len(items) && items[n-1].Do != nil {
		go items[n-1].Do()
	}
}

var windowProc = syscall.NewCallback(func(h uintptr, msg uint32, w, l uintptr) uintptr {
	s := current
	switch {
	case s == nil:
	case msg == wmTray:
		switch uint32(l) & 0xFFFF {
		case wmLeftUp:
			go s.Open()
		case wmRightUp:
			s.menu()
		}
		return 0
	case msg == wmUpdate:
		if w == 1 {
			s.hotkeys()
		} else {
			s.paint()
		}
		return 0
	case msg == wmHotkey:
		s.impl.mu.Lock()
		var do func()
		if n := int(w) - hotkeyBase; n >= 0 && n < len(s.impl.active) {
			do = s.impl.active[n]
		}
		s.impl.mu.Unlock()
		if do != nil {
			go do()
		}
		return 0
	case msg == wmEndSession && w != 0:
		s.Quit() // finish saving before Windows ends us
		return 0
	case msg == wmDestroy:
		postQuit.Call(0)
		return 0
	case msg == s.impl.taskbar && msg != 0: // Explorer restarted and lost our icon
		s.impl.mu.Lock()
		s.impl.shown = false
		s.impl.mu.Unlock()
		s.paint()
		return 0
	}
	r, _, _ := defWindowProc.Call(h, uintptr(msg), w, l)
	return r
})

// Run shows the tray icon and handles hotkeys until ctx ends.
func (s *Shell) Run(ctx context.Context) error {
	runtime.LockOSThread() // a window belongs to the thread that made it
	defer runtime.UnlockOSThread()
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	cls, _ := windows.UTF16PtrFromString("Fenr1rGameTray")
	wc := wndClass{proc: windowProc, instance: uintptr(inst), name: cls}
	wc.size = uint32(unsafe.Sizeof(wc))
	registerClass.Call(uintptr(unsafe.Pointer(&wc)))
	current = s
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)), 0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if h == 0 {
		return fmt.Errorf("could not create the tray icon: %w", err)
	}
	tb, _ := windows.UTF16PtrFromString("TaskbarCreated")
	id, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(tb)))
	i := &s.impl
	i.mu.Lock()
	i.hwnd, i.taskbar = h, uint32(id)
	i.icons = map[string]uintptr{"running": loadIcon(iconRunning), "paused": loadIcon(iconPaused), "stopped": loadIcon(iconStopped)}
	i.mu.Unlock()
	s.paint()
	s.hotkeys()
	defer context.AfterFunc(ctx, func() { postMessage.Call(h, 0x0010, 0, 0) })() // WM_CLOSE
	var m message
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	i.mu.Lock()
	d := notifyData{hwnd: h, id: 1}
	d.size = uint32(unsafe.Sizeof(d))
	notifyIcon.Call(2, uintptr(unsafe.Pointer(&d)))
	i.hwnd = 0
	i.mu.Unlock()
	return ctx.Err()
}
