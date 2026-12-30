package hid

import (
	"encoding/binary"
	"math"
	"slices"
)

// Device names one HID device.
type Device string

// The devices this program can be on its own. The USB board adds a gamepad.
const (
	Keyboard Device = "keyboard"
	Mouse    Device = "mouse"
)

// Lengths of the input reports.
const (
	KeyboardLen = 8 // modifiers, reserved, six key slots: the boot protocol layout
	MouseLen    = 7 // buttons, dx int16, dy int16, wheel int8, pan int8
)

// KeyboardState is what is held on the keyboard.
type KeyboardState struct {
	mods byte
	keys []byte
}

// Set presses or releases a key. It reports false if six keys are already held.
func (k *KeyboardState) Set(name string, down bool) bool {
	u := Keys[name]
	switch {
	case u >= 0xE0 && down:
		k.mods |= 1 << (u - 0xE0)
	case u >= 0xE0:
		k.mods &^= 1 << (u - 0xE0)
	case !down:
		k.keys = slices.DeleteFunc(k.keys, func(x byte) bool { return x == u })
	case !slices.Contains(k.keys, u):
		if len(k.keys) == 6 {
			return false
		}
		k.keys = append(k.keys, u)
	}
	return true
}

// Report returns the bytes that describe the current state.
func (k *KeyboardState) Report() []byte {
	r := make([]byte, KeyboardLen)
	r[0] = k.mods
	copy(r[2:], k.keys)
	return r
}

// MouseState is what is held on the mouse, and motion that is still to be sent.
type MouseState struct {
	buttons      byte
	x, y         float64
	wheel, pan   float64
	sx, sy       int
	swheel, span int
}

// maxStep caps how far one report moves the mouse.
const maxStep = 1000

// Set presses or releases a button.
func (m *MouseState) Set(name string, down bool) bool {
	if b := byte(1) << MouseButtons[name]; down {
		m.buttons |= b
	} else {
		m.buttons &^= b
	}
	return true
}

// Move adds motion, in counts. Right and down are positive.
func (m *MouseState) Move(dx, dy float64) { m.x += dx; m.y += dy }

// Scroll adds wheel notches. Up and right are positive.
func (m *MouseState) Scroll(v, h float64) { m.wheel += v; m.pan += h }

func whole(f float64) int { return int(f + math.Copysign(1e-6, f)) }

func (m *MouseState) next() (x, y, w, p int) {
	fx, fy := m.x, m.y
	if peak := max(math.Abs(fx), math.Abs(fy)); peak > maxStep { // keep the direction
		fx, fy = fx*maxStep/peak, fy*maxStep/peak
	}
	return whole(fx), whole(fy), min(127, max(-127, whole(m.wheel))), min(127, max(-127, whole(m.pan)))
}

// Moving reports whether motion is waiting.
func (m *MouseState) Moving() bool {
	x, y, w, p := m.next()
	return x|y|w|p != 0
}

// Report returns the bytes for the buttons and the next bit of motion.
func (m *MouseState) Report() []byte {
	m.sx, m.sy, m.swheel, m.span = m.next()
	r := make([]byte, MouseLen)
	r[0] = m.buttons
	binary.LittleEndian.PutUint16(r[1:], uint16(int16(m.sx)))
	binary.LittleEndian.PutUint16(r[3:], uint16(int16(m.sy)))
	r[5], r[6] = byte(int8(m.swheel)), byte(int8(m.span))
	return r
}

// Sent removes the motion of the last Report, once it was delivered.
func (m *MouseState) Sent() {
	m.x -= float64(m.sx)
	m.y -= float64(m.sy)
	m.wheel -= float64(m.swheel)
	m.pan -= float64(m.span)
	m.sx, m.sy, m.swheel, m.span = 0, 0, 0, 0
}

// Neutral is the report for "nothing is held".
func Neutral(d Device) []byte {
	if d == Mouse {
		return make([]byte, MouseLen)
	}
	return make([]byte, KeyboardLen)
}
