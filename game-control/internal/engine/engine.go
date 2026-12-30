// Package engine plays input: it keeps track of what is held, builds HID reports
// and sends them on time. It is the part that must never leave a key stuck.
package engine

import (
	"container/heap"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
)

// Intent is one thing to do with a control. It matches the messages of the USB
// board, so the same intents work on this PC and on the board.
type Intent struct {
	Type     string // Hold, MoveMouse, Scroll, SetStick, SetTrigger
	Control  string // Hold: key:w, mouse:left, pad:a
	Ms       float64
	DelayMs  float64
	X, Y     float64 // MoveMouse: counts. SetStick: -1 to 1
	Side     string  // SetStick, SetTrigger
	Value    float64 // SetTrigger: 0 to 1
	Vertical float64 // Scroll: notches
}

// Sink plays intents.
type Sink interface {
	// Submit starts a group of intents together.
	Submit([]Intent) error
	// Release lets go of everything and forgets what was planned.
	Release()
	Close()
}

// ErrNeedsBoard means only the USB board can be a gamepad.
var ErrNeedsBoard = errors.New("gamepad moves need the USB board")

const (
	tick     = 2 * time.Millisecond   // 500 reports a second
	patience = 250 * time.Millisecond // how long an output may stay busy
)

type event struct {
	at  time.Time
	seq int
	do  string // down, up, move, scroll
	in  Intent
	own int // which press an "up" belongs to
}

type events []event

func (e events) Len() int { return len(e) }
func (e events) Less(i, j int) bool {
	return e[i].at.Before(e[j].at) || e[i].at.Equal(e[j].at) && e[i].seq < e[j].seq
}
func (e events) Swap(i, j int) { e[i], e[j] = e[j], e[i] }
func (e *events) Push(x any)   { *e = append(*e, x.(event)) }
func (e *events) Pop() any {
	o := *e
	x := o[len(o)-1]
	*e = o[:len(o)-1]
	return x
}

type glide struct {
	x, y, done float64
	start      time.Time
	long       time.Duration
}

// Engine is the Sink for this PC.
type Engine struct {
	out    output.Output
	guard  Guard
	failed func(error)

	mu     sync.Mutex
	wake   chan struct{}
	quit   chan struct{}
	done   chan struct{}
	plan   events
	late   []event // due, but waiting for the previous change to be delivered
	glides []glide
	seq    int
	owner  map[string]int
	kb     hid.KeyboardState
	ms     hid.MouseState
	last   map[hid.Device][]byte
	fresh  map[string]bool // controls that changed since the last delivery
	force  map[hid.Device]bool
	busy   map[hid.Device]time.Time
	err    error
}

// Guard is told what the host last saw, so that another process can let go of it.
type Guard interface {
	Note(d hid.Device, report []byte)
	Beat()
	Close()
}

// New starts an engine. guard may be nil. failed is told once if the output breaks;
// the engine then refuses input until it is closed.
func New(out output.Output, guard Guard, failed func(error)) *Engine {
	e := &Engine{out: out, guard: guard, failed: failed, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
		owner: map[string]int{}, last: map[hid.Device][]byte{hid.Keyboard: hid.Neutral(hid.Keyboard), hid.Mouse: hid.Neutral(hid.Mouse)},
		fresh: map[string]bool{}, force: map[hid.Device]bool{hid.Keyboard: true, hid.Mouse: true}, busy: map[hid.Device]time.Time{}}
	go e.run()
	return e
}

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func deviceOf(control string) (hid.Device, string) {
	kind, name, _ := strings.Cut(control, ":")
	if kind == "mouse" {
		return hid.Mouse, name
	}
	return hid.Keyboard, name
}

// Submit implements Sink.
func (e *Engine) Submit(in []Intent) error {
	for _, i := range in {
		if i.Type == "SetStick" || i.Type == "SetTrigger" || strings.HasPrefix(i.Control, "pad:") {
			return ErrNeedsBoard
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	if len(e.plan)+len(in) > 1000 {
		return errors.New("too much input at once")
	}
	now := time.Now()
	add := func(delay float64, do string, i Intent, own int) {
		e.seq++
		heap.Push(&e.plan, event{now.Add(time.Duration(delay * float64(time.Millisecond))), e.seq, do, i, own})
	}
	for _, i := range in {
		switch i.Type {
		case "Hold":
			e.seq++
			own := e.seq
			add(i.DelayMs, "down", i, own)
			add(i.DelayMs+max(1, i.Ms), "up", i, own)
		case "MoveMouse":
			add(i.DelayMs, "move", i, 0)
		case "Scroll":
			add(i.DelayMs, "scroll", i, 0)
		default:
			return fmt.Errorf("unknown intent %q", i.Type)
		}
	}
	e.poke()
	return nil
}

// Release implements Sink.
func (e *Engine) Release() {
	e.mu.Lock()
	e.clear()
	e.mu.Unlock()
	e.poke()
}

func (e *Engine) clear() {
	e.plan, e.late, e.glides = nil, nil, nil
	e.kb, e.ms = hid.KeyboardState{}, hid.MouseState{}
	clear(e.owner)
	clear(e.fresh)
	e.force[hid.Keyboard], e.force[hid.Mouse] = true, true
}

// Held lists the controls that are down.
func (e *Engine) Held() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for c := range e.owner {
		out = append(out, c)
	}
	return out
}

// Close lets go of everything and stops.
func (e *Engine) Close() {
	close(e.quit)
	<-e.done
	e.out.Close()
	if e.guard != nil {
		e.guard.Close()
	}
}

func (e *Engine) run() {
	defer close(e.done)
	beat := time.NewTicker(100 * time.Millisecond)
	defer beat.Stop()
	for {
		e.mu.Lock()
		active := e.step(time.Now())
		e.mu.Unlock()
		if active {
			select {
			case <-e.quit:
				e.finish()
				return
			case <-beat.C:
				e.beat()
			case <-time.After(tick):
			}
			continue
		}
		select {
		case <-e.quit:
			e.finish()
			return
		case <-beat.C:
			e.beat()
		case <-e.wake:
		}
	}
}

func (e *Engine) beat() {
	if e.guard != nil {
		e.guard.Beat()
	}
}

func (e *Engine) finish() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clear()
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if !e.step(time.Now()) {
			return
		}
	}
}

// step plays what is due. It reports whether there is more to do soon.
func (e *Engine) step(now time.Time) bool {
	if e.err != nil {
		return false
	}
	todo := e.late
	e.late = nil
	for len(e.plan) > 0 && !e.plan[0].at.After(now.Add(tick/2)) {
		todo = append(todo, heap.Pop(&e.plan).(event))
	}
	waiting := map[string]bool{}
	for _, v := range todo {
		d, name := deviceOf(v.in.Control)
		if v.do == "move" || v.do == "scroll" {
			d = hid.Mouse
		}
		c := v.in.Control
		// A press has to reach the host before its release, and a release before
		// the next press, or a quick tap would vanish.
		if e.force[d] || c != "" && (e.fresh[c] || waiting[c]) {
			waiting[c] = true
			e.late = append(e.late, v)
			continue
		}
		switch v.do {
		case "down":
			if e.set(d, name, true) {
				if _, held := e.owner[c]; !held {
					e.fresh[c] = true
				}
				e.owner[c] = v.own
			}
		case "up":
			if own, held := e.owner[c]; held && own == v.own { // a later press decides for itself
				delete(e.owner, c)
				e.set(d, name, false)
				e.fresh[c] = true
			}
		case "move":
			if v.in.Ms < 5 {
				e.ms.Move(v.in.X, v.in.Y)
			} else {
				e.glides = append(e.glides, glide{x: v.in.X, y: v.in.Y, start: now, long: time.Duration(v.in.Ms * float64(time.Millisecond))})
			}
		case "scroll":
			e.ms.Scroll(v.in.Vertical, 0)
		}
	}
	keep := e.glides[:0]
	for _, g := range e.glides {
		part := min(1, float64(now.Sub(g.start))/float64(g.long))
		e.ms.Move(g.x*(part-g.done), g.y*(part-g.done))
		if g.done = part; part < 1 {
			keep = append(keep, g)
		}
	}
	e.glides = keep

	for _, d := range []hid.Device{hid.Keyboard, hid.Mouse} {
		e.deliver(d, now)
	}
	return e.err == nil && (len(e.plan)+len(e.late)+len(e.glides)+len(e.busy) > 0 || e.ms.Moving() || e.force[hid.Keyboard] || e.force[hid.Mouse])
}

func (e *Engine) set(d hid.Device, name string, down bool) bool {
	if d == hid.Mouse {
		return e.ms.Set(name, down)
	}
	return e.kb.Set(name, down)
}

func (e *Engine) deliver(d hid.Device, now time.Time) {
	r := e.kb.Report()
	if d == hid.Mouse {
		r = e.ms.Report()
	}
	if e.force[d] {
		r = hid.Neutral(d)
	} else if string(r) == string(e.last[d]) && (d != hid.Mouse || !e.ms.Moving()) {
		return
	}
	err := e.out.Send(d, r)
	if errors.Is(err, output.ErrBusy) {
		if e.busy[d].IsZero() {
			e.busy[d] = now
		}
		if now.Sub(e.busy[d]) < patience {
			return
		}
		err = fmt.Errorf("Windows stopped taking input: %w", err)
	}
	if err != nil {
		e.clear()
		e.err = err
		if e.failed != nil {
			go e.failed(err)
		}
		return
	}
	delete(e.busy, d)
	if e.force[d] {
		e.force[d] = false
	} else if d == hid.Mouse {
		e.ms.Sent()
	}
	for c := range e.fresh {
		if own, _ := deviceOf(c); own == d {
			delete(e.fresh, c)
		}
	}
	if d == hid.Mouse { // motion is never repeated, so remember only the buttons
		b := hid.Neutral(d)
		b[0] = r[0]
		r = b
	}
	if e.guard != nil && string(e.last[d]) != string(r) {
		e.guard.Note(d, r)
	}
	e.last[d] = r
}
