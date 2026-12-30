package engine

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
)

type rec struct {
	mu   sync.Mutex
	at   []time.Time
	dev  []hid.Device
	rep  [][]byte
	busy bool
	err  error
	from map[hid.Device][]byte
}

func (r *rec) Send(d hid.Device, b []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy {
		return output.ErrBusy
	}
	if r.err != nil {
		return r.err
	}
	r.at, r.dev, r.rep = append(r.at, time.Now()), append(r.dev, d), append(r.rep, bytes.Clone(b))
	return nil
}
func (r *rec) Resume(d hid.Device, b []byte) { r.from[d] = b }
func (r *rec) Close() error                  { return nil }

func (r *rec) of(d hid.Device) (at []time.Time, rep [][]byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.dev {
		if r.dev[i] == d {
			at, rep = append(at, r.at[i]), append(rep, r.rep[i])
		}
	}
	return
}

func hold(c string, ms float64) Intent { return Intent{Type: "Hold", Control: c, Ms: ms} }

func neutral(t *testing.T, r *rec, d hid.Device) {
	t.Helper()
	_, rep := r.of(d)
	last := rep[len(rep)-1]
	if d == hid.Mouse {
		last = last[:1]
	}
	if slices.Max(last) != 0 {
		t.Fatalf("%s still holds %x", d, last)
	}
}

func TestHoldLengthAndGroups(t *testing.T) {
	r := &rec{}
	e := New(r, nil, nil)
	defer e.Close()
	e.Submit([]Intent{hold("key:leftshift", 200), hold("key:w", 200), hold("mouse:left", 100)})
	time.Sleep(300 * time.Millisecond)
	at, rep := r.of(hid.Keyboard)
	if len(rep) != 3 || !bytes.Equal(rep[1], []byte{2, 0, 0x1A, 0, 0, 0, 0, 0}) {
		t.Fatalf("%x", rep)
	}
	if d := at[2].Sub(at[1]); d < 190*time.Millisecond || d > 215*time.Millisecond {
		t.Errorf("held for %v", d)
	}
	neutral(t, r, hid.Mouse)
}

func TestMouseMotionAddsUp(t *testing.T) {
	r := &rec{}
	e := New(r, nil, nil)
	defer e.Close()
	e.Submit([]Intent{{Type: "MoveMouse", X: 3333, Y: -77, Ms: 100}, {Type: "MoveMouse", X: -2500}})
	time.Sleep(200 * time.Millisecond)
	x, y := 0, 0
	_, rep := r.of(hid.Mouse)
	for _, b := range rep {
		x += int(int16(uint16(b[1]) | uint16(b[2])<<8))
		y += int(int16(uint16(b[3]) | uint16(b[4])<<8))
	}
	if x != 833 || y != -77 {
		t.Fatalf("moved %d, %d", x, y)
	}
}

func TestQuickTapsAreNotLost(t *testing.T) {
	r := &rec{}
	e := New(r, nil, nil)
	defer e.Close()
	for range 5 {
		e.Submit([]Intent{hold("key:f", 1)})
	}
	time.Sleep(100 * time.Millisecond)
	_, rep := r.of(hid.Keyboard)
	if slices.Max(rep[len(rep)-1]) != 0 || len(rep) < 3 {
		t.Fatalf("%x", rep)
	}
	r.mu.Lock()
	r.busy = true
	r.mu.Unlock()
	e.Submit([]Intent{hold("key:g", 1)})
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	r.busy = false
	r.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	_, rep = r.of(hid.Keyboard)
	if rep[len(rep)-2][2] != 0x0A || rep[len(rep)-1][2] != 0 {
		t.Fatalf("a tap was lost while the output was busy: %x", rep)
	}
}

func TestReleaseIsQuick(t *testing.T) {
	r := &rec{}
	e := New(r, nil, nil)
	defer e.Close()
	e.Submit([]Intent{hold("key:w", 5000), hold("mouse:right", 5000), {Type: "Hold", Control: "key:d", Ms: 100, DelayMs: 100}, {Type: "MoveMouse", X: 9000, Ms: 3000}})
	time.Sleep(50 * time.Millisecond)
	t0 := time.Now()
	e.Release()
	time.Sleep(200 * time.Millisecond)
	neutral(t, r, hid.Keyboard)
	neutral(t, r, hid.Mouse)
	at, _ := r.of(hid.Mouse)
	if l := at[len(at)-1].Sub(t0); l > 20*time.Millisecond {
		t.Errorf("took %v", l)
	}
	if h := e.Held(); len(h) != 0 {
		t.Error(h)
	}
}

func TestCloseReleases(t *testing.T) {
	r := &rec{}
	e := New(r, nil, nil)
	e.Submit([]Intent{hold("key:w", 5000)})
	time.Sleep(20 * time.Millisecond)
	e.Close()
	neutral(t, r, hid.Keyboard)
}

func TestBrokenOutputIsReported(t *testing.T) {
	r := &rec{}
	said := make(chan error, 1)
	e := New(r, nil, func(err error) { said <- err })
	defer e.Close()
	time.Sleep(20 * time.Millisecond)
	r.mu.Lock()
	r.err = errors.New("gone")
	r.mu.Unlock()
	e.Submit([]Intent{hold("key:w", 100)})
	select {
	case <-said:
	case <-time.After(time.Second):
		t.Fatal("nobody was told")
	}
	if e.Submit([]Intent{hold("key:w", 100)}) == nil {
		t.Fatal("it still takes input")
	}
}

func TestGamepadNeedsTheBoard(t *testing.T) {
	e := New(&rec{}, nil, nil)
	defer e.Close()
	if e.Submit([]Intent{hold("pad:a", 100)}) != ErrNeedsBoard {
		t.Fatal("accepted")
	}
}

func TestGuardianReleases(t *testing.T) {
	for _, how := range []string{"killed", "frozen"} {
		r := &rec{from: map[hid.Device][]byte{}}
		pr, pw := io.Pipe()
		done := make(chan struct{})
		go func() {
			Watch(pr, func() (output.Output, error) { return r, nil }, 100*time.Millisecond)
			close(done)
		}()
		io.WriteString(pw, "keyboard 02001a0000000000\nbeat\n")
		if how == "killed" {
			pw.Close()
			<-done
		} else {
			time.Sleep(250 * time.Millisecond)
		}
		neutral(t, r, hid.Keyboard)
		if r.from[hid.Keyboard][2] != 0x1A {
			t.Errorf("%s: it did not know what was held", how)
		}
		pw.Close()
	}
}
