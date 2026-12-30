package output

import (
	"bytes"
	"testing"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
)

// The layouts are those of fakerinputcommon.h: a control header (0x40, length),
// then the report with its own ID.
func TestFakerInputFrames(t *testing.T) {
	var k hid.KeyboardState
	k.Set("leftshift", true)
	k.Set("w", true)
	var m hid.MouseState
	m.Set("right", true)
	m.Move(300, -5)
	m.Scroll(-1, 0)
	for d, want := range map[hid.Device][]byte{
		hid.Keyboard: {0x40, 9, 1, 0x02, 0, 0x1A, 0, 0, 0, 0, 0},
		hid.Mouse:    {0x40, 8, 3, 0x02, 0x2C, 0x01, 0xFB, 0xFF, 0xFF, 0},
	} {
		r := k.Report()
		if d == hid.Mouse {
			r = m.Report()
		}
		f := fakerFrame(d, r)
		if len(f) != 65 || !bytes.Equal(f[:len(want)], want) || bytes.Count(f[len(want):], []byte{0}) != 65-len(want) {
			t.Errorf("%s: % x", d, f)
		}
	}
}

func TestEveryKeyHasAScanCode(t *testing.T) {
	seen := map[uint16]string{}
	for n, u := range hid.Keys {
		s := scan[u]
		if s == 0 || seen[s] != "" {
			t.Errorf("%s: scan code %04x, also %q", n, s, seen[s])
		}
		seen[s] = n
	}
}
