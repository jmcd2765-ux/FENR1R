// Package moves holds the owner's list of game moves, and reads the ones the AI
// asks for in its replies. The AI can only use moves from the list, whatever it is
// told by chat or by the game.
package moves

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/engine"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
)

// Limits on what one reply can do.
const (
	MaxSteps  = 12
	MaxStepMs = 10_000
	MaxPlanMs = 30_000
	tapMs     = 80
)

// Move is a named entry of the list.
type Move struct {
	Name     string
	parts    []engine.Intent
	ms       float64
	timed    bool // the owner gave a time
	needsPad bool
}

// List is the owner's moves, in order.
type List []Move

// Step is one or more moves done together.
type Step struct {
	Names   []string
	Intents []engine.Intent
	Ms      float64
}

func (s Step) String() string { return strings.Join(s.Names, " + ") }

// Default suits most games with keyboard and mouse.
const Default = `forward = W 1s
back = S 1s
left = A 600ms
right = D 600ms
jump = Space
crouch = Ctrl 1s
sprint = Shift + W 2s
use = E
reload = R
attack = mouse left
aim = mouse right 1s
look left = mouse move -400 0 300ms
look right = mouse move 400 0 300ms
look up = mouse move 0 -200 300ms
look down = mouse move 0 200 300ms
turn around = mouse move 1600 0 500ms
next item = scroll -1
inventory = Tab
map = M`

// Arrows suits platformers and older games.
const Arrows = `left = Left 600ms
right = Right 600ms
up = Up 400ms
down = Down 400ms
jump = Space
long jump = Space 400ms
action = Z
cancel = X
start = Enter`

// Pad needs the USB board.
const Pad = `forward = stick left 0 1 1s
back = stick left 0 -1 1s
left = stick left -1 0 600ms
right = stick left 1 0 600ms
look left = stick right -0.7 0 400ms
look right = stick right 0.7 0 400ms
look up = stick right 0 0.6 300ms
look down = stick right 0 -0.6 300ms
jump = pad a
back out = pad b
reload = pad x
swap = pad y
aim = trigger left 1 1s
shoot = trigger right 1 150ms
grenade = pad rb
pause menu = pad start`

var name = regexp.MustCompile(`^[a-z0-9][a-z0-9 '\-]{0,29}$`)
var timeAtEnd = regexp.MustCompile(`(?i)^(.*?)\s*(?:\bfor\s+)?\b(\d+(?:\.\d+)?)\s*(ms|milliseconds?|s|secs?|seconds?)$`)

// cutTime splits "W 1.5s" into "W" and 1500.
func cutTime(s string) (string, float64, bool) {
	m := timeAtEnd.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return strings.TrimSpace(s), 0, false
	}
	v, _ := strconv.ParseFloat(m[2], 64)
	if !strings.HasPrefix(strings.ToLower(m[3]), "m") {
		v *= 1000
	}
	return strings.TrimSpace(m[1]), v, true
}

// Parse reads the owner's list, one "name = keys" per line.
func Parse(text string) (List, error) {
	var l List
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		bad := func(why any) error { return fmt.Errorf("line %d, %q: %v", n+1, line, why) }
		k, v, ok := strings.Cut(line, "=")
		k = strings.Join(strings.Fields(strings.ToLower(k)), " ")
		switch {
		case !ok:
			return nil, bad("write it as name = key")
		case !name.MatchString(k):
			return nil, bad("use letters, numbers and spaces for the name, up to 30")
		case slices.ContainsFunc(l, func(m Move) bool { return m.Name == k }):
			return nil, bad("this name is already used")
		}
		m := Move{Name: k, ms: tapMs}
		what, ms, timed := cutTime(v)
		if timed {
			if ms < 10 || ms > MaxStepMs {
				return nil, bad("the time has to be between 10ms and 10s")
			}
			m.ms, m.timed = ms, true
		}
		for _, p := range splitPlus(what) {
			i, err := part(p)
			if err != nil {
				return nil, bad(err)
			}
			if strings.HasPrefix(i.Control, "pad:") || i.Type == "SetStick" || i.Type == "SetTrigger" {
				m.needsPad = true
			}
			m.parts = append(m.parts, i)
		}
		if err := safe(m.parts); err != nil {
			return nil, bad(err)
		}
		l = append(l, m)
	}
	if len(l) == 0 {
		return nil, errors.New("the list is empty")
	}
	if len(l) > 60 {
		return nil, errors.New("60 moves are the most an AI can keep apart")
	}
	return l, nil
}

// splitPlus splits "Shift + W" but leaves a lone "+" out.
func splitPlus(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, "+") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func part(s string) (engine.Intent, error) {
	f := strings.Fields(strings.ToLower(s))
	nums := func(from, count int, lo, hi float64) ([]float64, error) {
		if len(f) != from+count {
			return nil, fmt.Errorf("%q needs %d number(s)", strings.Join(f[:min(from, len(f))], " "), count)
		}
		var out []float64
		for _, x := range f[from:] {
			v, err := strconv.ParseFloat(x, 64)
			if err != nil || math.IsNaN(v) || v < lo || v > hi {
				return nil, fmt.Errorf("%q has to be a number from %g to %g", x, lo, hi)
			}
			out = append(out, v)
		}
		return out, nil
	}
	if len(f) == 0 {
		return engine.Intent{}, errors.New("a key is missing")
	}
	side := func() (string, error) {
		if len(f) > 1 && (f[1] == "left" || f[1] == "right") {
			return f[1], nil
		}
		return "", fmt.Errorf("%q needs left or right", f[0])
	}
	switch {
	case f[0] == "mouse" && len(f) > 1 && f[1] == "move":
		v, err := nums(2, 2, -20000, 20000)
		if err != nil {
			return engine.Intent{}, err
		}
		return engine.Intent{Type: "MoveMouse", X: v[0], Y: v[1]}, nil
	case f[0] == "scroll":
		v, err := nums(1, 1, -50, 50)
		if err != nil {
			return engine.Intent{}, err
		}
		return engine.Intent{Type: "Scroll", Vertical: v[0]}, nil
	case f[0] == "stick":
		sd, err := side()
		if err != nil {
			return engine.Intent{}, err
		}
		v, err := nums(2, 2, -1, 1)
		if err != nil {
			return engine.Intent{}, err
		}
		return engine.Intent{Type: "SetStick", Side: sd, X: v[0], Y: v[1]}, nil
	case f[0] == "trigger":
		sd, err := side()
		if err != nil {
			return engine.Intent{}, err
		}
		v, err := nums(2, 1, 0, 1)
		if err != nil {
			return engine.Intent{}, err
		}
		return engine.Intent{Type: "SetTrigger", Side: sd, Value: v[0]}, nil
	}
	c := "key:" + strings.Join(f, " ")
	if f[0] == "mouse" || f[0] == "pad" {
		c = f[0] + ":" + strings.Join(f[1:], " ")
	}
	c, err := hid.Control(c)
	return engine.Intent{Type: "Hold", Control: c}, err
}

// safe refuses key combinations that act on Windows instead of the game.
func safe(in []engine.Intent) error {
	held := map[string]bool{}
	for _, i := range in {
		held[strings.NewReplacer("key:left", "key:", "key:right", "key:").Replace(i.Control)] = true
	}
	// The arrow keys are "key:left" and "key:right" themselves and end up as "key:",
	// which matches nothing below.
	bad := [][]string{{"alt", "tab"}, {"alt", "f4"}, {"alt", "esc"}, {"alt", "space"}, {"alt", "enter"}, {"ctrl", "esc"}, {"ctrl", "alt", "delete"}}
	for _, b := range bad {
		if !slices.ContainsFunc(b, func(k string) bool { return !held["key:"+k] }) {
			return fmt.Errorf("%s acts on Windows, not on the game", strings.Join(b, "+"))
		}
	}
	return nil
}

// Find looks a move up by name.
func (l List) Find(s string) (Move, bool) {
	s = strings.Join(strings.Fields(strings.ToLower(strings.Trim(s, ` "'.!`))), " ")
	s = strings.ReplaceAll(s, "_", " ")
	for _, m := range l {
		if m.Name == s {
			return m, true
		}
	}
	return Move{}, false
}

// NeedsPad reports whether any move needs the USB board.
func (l List) NeedsPad() bool { return slices.ContainsFunc(l, func(m Move) bool { return m.needsPad }) }

// Names lists the moves for the AI.
func (l List) Names() string {
	var s []string
	for _, m := range l {
		s = append(s, m.Name)
	}
	return strings.Join(s, ", ")
}

// Order reads what the AI wrote inside a tag: "forward 2s", "forward + jump",
// "look left, attack". Unknown moves are skipped and returned.
func (l List) Order(s string) (steps []Step, unknown []string) {
	for part := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		what, ms, timed := cutTime(part)
		if timed {
			ms = min(max(ms, 10), MaxStepMs)
		}
		if w := strings.ToLower(what); w == "wait" || w == "pause" {
			if !timed {
				ms = 500
			}
			steps = append(steps, Step{Names: []string{"wait"}, Ms: ms})
			continue
		}
		var st Step
		var raw []engine.Intent
		for _, n := range splitPlus(what) {
			if n == "" {
				continue
			}
			m, ok := l.Find(n)
			if !ok {
				unknown = append(unknown, n)
				continue
			}
			long := m.ms
			if timed {
				long = ms
			}
			st.Names = append(st.Names, m.Name)
			st.Ms = max(st.Ms, long)
			raw = append(raw, m.parts...)
			st.Intents = append(st.Intents, timing(m.parts, long)...)
		}
		if len(st.Names) > 0 && safe(raw) == nil {
			steps = append(steps, st)
		}
	}
	return steps, unknown
}

func timing(parts []engine.Intent, ms float64) []engine.Intent {
	var out []engine.Intent
	for _, i := range parts {
		i.Ms = ms
		switch i.Type {
		case "Scroll":
			i.Ms = 0
		case "SetStick", "SetTrigger":
			i.Ms = 0
			end := i
			end.X, end.Y, end.Value, end.DelayMs = 0, 0, 0, ms
			out = append(out, i, end)
			continue
		}
		out = append(out, i)
	}
	return out
}

// Trim cuts a plan down to the limits.
func Trim(steps []Step) []Step {
	total := 0.0
	for n, s := range steps {
		if total += s.Ms; n >= MaxSteps || total > MaxPlanMs {
			return steps[:n]
		}
	}
	return steps
}
