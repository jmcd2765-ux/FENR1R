// Package hid turns the state of a keyboard, a mouse and a gamepad into raw HID
// report bytes. It does no input or output of its own.
package hid

import (
	"fmt"
	"strings"
)

// Keys maps key names to usages on HID usage page 0x07.
var Keys = func() map[string]byte {
	m := map[string]byte{
		"enter": 0x28, "esc": 0x29, "backspace": 0x2A, "tab": 0x2B, "space": 0x2C,
		"minus": 0x2D, "equal": 0x2E, "leftbrace": 0x2F, "rightbrace": 0x30, "backslash": 0x31,
		"semicolon": 0x33, "apostrophe": 0x34, "grave": 0x35, "comma": 0x36, "dot": 0x37, "slash": 0x38,
		"capslock": 0x39, "insert": 0x49, "home": 0x4A, "pageup": 0x4B, "delete": 0x4C, "end": 0x4D, "pagedown": 0x4E,
		"right": 0x4F, "left": 0x50, "down": 0x51, "up": 0x52,
		"kpslash": 0x54, "kpasterisk": 0x55, "kpminus": 0x56, "kpplus": 0x57, "kpenter": 0x58, "kpdot": 0x63,
		"leftctrl": 0xE0, "leftshift": 0xE1, "leftalt": 0xE2, "rightctrl": 0xE4, "rightshift": 0xE5, "rightalt": 0xE6,
	}
	for i := range 26 {
		m[string(rune('a'+i))] = 0x04 + byte(i)
	}
	for i := range 10 {
		m[fmt.Sprint((i+1)%10)] = 0x1E + byte(i)
		m[fmt.Sprint("kp", (i+1)%10)] = 0x59 + byte(i)
	}
	for i := range 12 {
		m[fmt.Sprint("f", i+1)] = 0x3A + byte(i)
	}
	return m
}()

// The Windows key is missing on purpose: it always leaves the game.

var keyAliases = map[string]string{
	"ctrl": "leftctrl", "control": "leftctrl", "shift": "leftshift", "alt": "leftalt", "escape": "esc", "return": "enter",
	"spacebar": "space", "-": "minus", "=": "equal", "[": "leftbrace", "]": "rightbrace", ";": "semicolon", "'": "apostrophe",
	"`": "grave", ",": "comma", ".": "dot", "/": "slash", `\`: "backslash", "page up": "pageup", "page down": "pagedown",
}

// MouseButtons maps names to bits of the mouse report's first byte.
var MouseButtons = map[string]byte{"left": 0, "right": 1, "middle": 2, "back": 3, "forward": 4}

// PadControls are the gamepad buttons the USB board understands.
var PadControls = map[string]bool{"a": true, "b": true, "x": true, "y": true, "lb": true, "rb": true, "lt": true, "rt": true, "back": true,
	"start": true, "guide": true, "ls": true, "rs": true, "up": true, "down": true, "left": true, "right": true}

// Control checks a name such as "key:w", "mouse:left" or "pad:a" and returns its
// standard form.
func Control(s string) (string, error) {
	kind, name, ok := strings.Cut(strings.ToLower(strings.TrimSpace(s)), ":")
	name = strings.TrimSpace(name)
	switch {
	case !ok:
	case kind == "key":
		if a := keyAliases[name]; a != "" {
			name = a
		}
		name = strings.ReplaceAll(name, " ", "") // "Right Ctrl", "Kp 5"
		if _, ok := Keys[name]; ok {
			return "key:" + name, nil
		}
	case kind == "mouse":
		if _, ok := MouseButtons[name]; ok {
			return "mouse:" + name, nil
		}
	case kind == "pad":
		if PadControls[name] {
			return "pad:" + name, nil
		}
	}
	return "", fmt.Errorf("%q is not a key or button", strings.TrimSpace(name))
}
