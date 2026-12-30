// Package win holds what is specific to Windows: the tray icon, the stop hotkey,
// the window in front, and encryption tied to the Windows account. It comes from
// the Fenr1r app.
package win

import (
	"fmt"
	"strings"
)

// Window is an open program window.
type Window struct {
	Title string `json:"title"`
	Exe   string `json:"exe"`
	Path  string `json:"-"`
	PID   uint32 `json:"-"`
}

// Key is a keyboard key or mouse button that chat may be allowed to press.
type Key struct {
	Name  string
	vk    uint16
	ext   bool
	mouse uint32 // down flag; the up flag is twice that
}

var keys = func() map[string]Key {
	m := map[string]Key{
		"space": {vk: 0x20}, "enter": {vk: 0x0D}, "tab": {vk: 0x09}, "shift": {vk: 0xA0}, "ctrl": {vk: 0xA2}, "backspace": {vk: 0x08},
		"up": {vk: 0x26, ext: true}, "down": {vk: 0x28, ext: true}, "left": {vk: 0x25, ext: true}, "right": {vk: 0x27, ext: true},
		"lmb": {mouse: 0x0002}, "rmb": {mouse: 0x0008}, "mmb": {mouse: 0x0020},
	}
	for c := 'a'; c <= 'z'; c++ {
		m[string(c)] = Key{vk: uint16(c - 32)}
	}
	for c := '0'; c <= '9'; c++ {
		m[string(c)] = Key{vk: uint16(c)}
	}
	for i := 1; i <= 12; i++ {
		m[fmt.Sprintf("f%d", i)] = Key{vk: uint16(0x6F + i)}
	}
	for n, k := range m {
		k.Name = n
		m[n] = k
	}
	return m
}()

// ParseKey finds a key by name. Alt, Esc and the Windows key are left out on
// purpose, so chat can never close the game or leave it.
func ParseKey(s string) (Key, error) {
	n := strings.ToLower(strings.TrimSpace(s))
	n = strings.NewReplacer("left click", "lmb", "right click", "rmb", "middle click", "mmb", "control", "ctrl", "arrow", "", "spacebar", "space", "return", "enter").Replace(n)
	n = strings.TrimSpace(n)
	if k, ok := keys[n]; ok {
		return k, nil
	}
	return Key{}, fmt.Errorf("%q is not a key chat may press", s)
}

// Hotkey is a global key combination such as Ctrl+Alt+P.
type Hotkey struct {
	mods uint32
	vk   uint32
}

// ParseHotkey reads a combination. An empty string gives a zero Hotkey.
func ParseHotkey(s string) (Hotkey, error) {
	var h Hotkey
	if strings.TrimSpace(s) == "" {
		return h, nil
	}
	for _, p := range strings.Split(s, "+") {
		p = strings.ToLower(strings.TrimSpace(p))
		switch p {
		case "ctrl", "control":
			h.mods |= 2
		case "alt":
			h.mods |= 1
		case "shift":
			h.mods |= 4
		case "win":
			h.mods |= 8
		case "pause":
			h.vk = 0x13
		case "insert":
			h.vk = 0x2D
		case "home":
			h.vk = 0x24
		case "end":
			h.vk = 0x23
		default:
			k, ok := keys[p]
			if !ok || k.mouse != 0 || h.vk != 0 {
				return Hotkey{}, fmt.Errorf("%q is not a valid hotkey", s)
			}
			h.vk = uint32(k.vk)
		}
	}
	if h.vk == 0 {
		return Hotkey{}, fmt.Errorf("%q needs a key as well as Ctrl, Alt or Shift", s)
	}
	fn := h.vk >= 0x70 && h.vk <= 0x7B || h.vk == 0x13 || h.vk == 0x2D
	if h.mods&^4 == 0 && !fn {
		return Hotkey{}, fmt.Errorf("%q would block normal typing; add Ctrl or Alt", s)
	}
	return h, nil
}

// VK returns the key code of the main key.
func (h Hotkey) VK() int { return int(h.vk) }

// MenuItem is an entry in the tray menu.
type MenuItem struct {
	Text string // empty for a separator line
	Do   func()
	Off  bool // shown greyed out
}

// Shell connects the program to the Windows desktop.
type Shell struct {
	Open    func()            // the tray icon was clicked
	Menu    func() []MenuItem // builds the menu each time it opens
	Quit    func()            // Windows is shutting down
	Problem func(string)

	impl shellImpl
}
