// Package app joins the parts: it decides whether Fenr1r may act right now, and
// plays the moves it asks for.
package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/ai"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/board"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/engine"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/link"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/moves"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/protect"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

// Line is an entry of the activity list.
type Line struct {
	At   int64  `json:"at"`
	Kind string `json:"kind"` // did, refused, info
	Text string `json:"text"`
}

// App is the whole program without its window.
type App struct {
	st  *store
	ctx context.Context

	// Replaced in tests.
	foreground func() (win.Window, bool)
	open       func(kind string, c Config, s Secrets, failed func(error)) (engine.Sink, error)
	ask        func(context.Context, ai.Model, ai.Request, func(string)) error
	now        func() time.Time

	mu       sync.Mutex
	linkOK   bool
	linkText string
	state    string // running, paused, stopped or disconnected
	until    time.Time
	sink     engine.Sink
	sinkKey  string
	sinkErr  string
	log      []Line
	stopLink context.CancelFunc

	play struct {
		sync.Mutex
		turn  uint64
		queue []moves.Step
		run   context.CancelFunc
		gen   int
		steps int
		ms    float64
		now   string
	}
}

// New loads the settings in dir. Call Start next.
func New(ctx context.Context, dir string) (*App, error) {
	st, err := openStore(dir)
	if err != nil {
		return nil, err
	}
	return &App{st: st, ctx: ctx, foreground: win.Foreground, open: openSink, now: time.Now, state: "disconnected",
		ask: func(ctx context.Context, m ai.Model, r ai.Request, on func(string)) error {
			return m.Stream(ctx, r, on)
		}}, nil
}

func openSink(kind string, c Config, s Secrets, failed func(error)) (engine.Sink, error) {
	if kind == Board {
		b, err := board.Dial(c.BoardAddr, s.Board, failed)
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	out, err := output.Open(kind)
	if err != nil {
		return nil, err
	}
	var g engine.Guard
	if kind != output.Dry {
		p, err := engine.StartGuardian(kind)
		if err != nil {
			out.Close()
			return nil, fmt.Errorf("the safety helper did not start: %w", err)
		}
		g = p
	}
	return engine.New(out, g, failed), nil
}

// Start connects to Fenr1r.
func (a *App) Start() { a.relink() }

func (a *App) relink() {
	c, s := a.st.get()
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	if a.stopLink != nil {
		a.stopLink()
	}
	a.stopLink = cancel
	a.linkOK, a.linkText = false, "Connecting"
	a.mu.Unlock()
	current := func() bool { return ctx.Err() == nil }
	go link.Run(ctx, c.Port, s.Fenrir, link.Handler{
		Answer: a.answer,
		State: func(v string) {
			if current() {
				a.setState(v)
			}
		},
		Status: func(ok bool, text string) {
			if !current() {
				return
			}
			a.mu.Lock()
			a.linkOK, a.linkText = ok, text
			a.mu.Unlock()
		},
	})
}

func (a *App) setState(v string) {
	a.mu.Lock()
	was := a.state
	a.state = v
	had := !a.until.IsZero()
	if v != "running" {
		a.until = time.Time{}
	}
	a.mu.Unlock()
	if v != "running" && was != v {
		a.Halt()
		if had {
			a.note("info", "Fenr1r is "+v+", so your permission ended")
		}
	}
}

func (a *App) note(kind, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.log = append(a.log, Line{a.now().UnixMilli(), kind, text})
	if len(a.log) > 100 {
		a.log = a.log[len(a.log)-100:]
	}
}

// ---- may it act? ----

func protectedError(n string) error {
	return fmt.Errorf("%s uses anti-cheat that bans accounts for simulated input, so Fenr1r won't play it", n)
}

// Allow gives permission for a while.
func (a *App) Allow(d time.Duration) error {
	c, _ := a.st.get()
	if c.Exe == "" && !c.Elsewhere {
		return errors.New("choose the game first")
	}
	if n, bad := protect.Protected(c.Exe, ""); bad {
		return protectedError(n)
	}
	a.mu.Lock()
	state := a.state
	a.mu.Unlock()
	if state != "running" {
		return errors.New("Fenr1r has to be connected and running first")
	}
	if _, err := a.sinkFor(c); err != nil {
		return err
	}
	a.mu.Lock()
	a.until = a.now().Add(d)
	a.mu.Unlock()
	a.note("info", fmt.Sprintf("You allowed game control for %d minutes", int(d.Minutes())))
	return nil
}

// Stop takes the permission back and lets go of everything.
func (a *App) Stop(who string) {
	a.mu.Lock()
	a.until = time.Time{}
	a.mu.Unlock()
	a.Halt()
	a.note("info", "Stopped by "+who)
}

// Halt cancels the current moves and lets go of everything.
func (a *App) Halt() {
	a.play.Lock()
	if a.play.run != nil {
		a.play.run()
	}
	a.play.gen++
	a.play.queue, a.play.run, a.play.now = nil, nil, ""
	a.play.Unlock()
	a.mu.Lock()
	s := a.sink
	a.mu.Unlock()
	if s != nil {
		s.Release()
	}
}

// may says why Fenr1r can't act now, or nil. inFront also checks the game window.
func (a *App) may(inFront bool) error {
	c, _ := a.st.get()
	a.mu.Lock()
	state, until := a.state, a.until
	a.mu.Unlock()
	switch {
	case state != "running":
		return fmt.Errorf("Fenr1r is %s", state)
	case until.IsZero():
		return errors.New("you have not allowed game control")
	case !a.now().Before(until):
		return errors.New("your permission ran out")
	case !inFront:
		return nil
	}
	return a.front(c)
}

func (a *App) front(c Config) error {
	if c.Elsewhere {
		return nil
	}
	w, ok := a.foreground()
	if !ok || !strings.EqualFold(w.Exe, c.Exe) {
		return errors.New("the game is not in front")
	}
	if n, bad := protect.Protected(w.Exe, w.Path); bad {
		a.mu.Lock()
		a.until = time.Time{}
		a.mu.Unlock()
		return protectedError(n)
	}
	return nil
}

// sinkFor opens the chosen output, or returns the one that is open.
func (a *App) sinkFor(c Config) (engine.Sink, error) {
	_, s := a.st.get()
	key := c.Output + "|" + c.BoardAddr + "|" + s.Board
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sink != nil && a.sinkKey == key {
		return a.sink, nil
	}
	if a.sink != nil {
		a.sink.Close()
		a.sink = nil
	}
	var mine engine.Sink
	sink, err := a.open(c.Output, c, s, func(err error) {
		a.mu.Lock()
		if a.sink == mine {
			a.sink, a.sinkErr = nil, err.Error()
		}
		a.mu.Unlock()
		mine.Close()
		a.note("refused", err.Error())
	})
	if err != nil {
		a.sinkErr = err.Error()
		return nil, err
	}
	mine = sink // the callback above waits for a.mu, so it always sees this
	a.sink, a.sinkKey, a.sinkErr = sink, key, ""
	return sink, nil
}

// ---- playing ----

// add queues steps of one reply. A newer reply replaces the moves of an older one.
func (a *App) add(turn uint64, steps []moves.Step, check func() error) {
	a.play.Lock()
	if a.play.run == nil || a.play.turn != turn {
		if a.play.run != nil {
			a.play.Unlock()
			a.Halt()
			a.play.Lock()
		}
		ctx, cancel := context.WithCancel(a.ctx)
		if a.play.turn != turn {
			a.play.steps, a.play.ms = 0, 0
		}
		a.play.turn, a.play.run = turn, cancel
		a.play.gen++
		go a.perform(ctx, a.play.gen, check)
	}
	for _, s := range steps {
		if a.play.steps >= moves.MaxSteps || a.play.ms+s.Ms > moves.MaxPlanMs {
			break
		}
		a.play.steps++
		a.play.ms += s.Ms
		a.play.queue = append(a.play.queue, s)
	}
	a.play.Unlock()
}

func (a *App) perform(ctx context.Context, gen int, check func() error) {
	defer func() {
		a.play.Lock()
		if a.play.gen == gen {
			a.play.run, a.play.now = nil, ""
		}
		a.play.Unlock()
	}()
	idle := time.Now()
	for {
		a.play.Lock()
		if a.play.gen != gen {
			a.play.Unlock()
			return
		}
		var s moves.Step
		have := len(a.play.queue) > 0
		if have {
			s, a.play.queue = a.play.queue[0], a.play.queue[1:]
			a.play.now = s.String()
		} else if time.Since(idle) > 1500*time.Millisecond { // the reply may still bring more
			a.play.run, a.play.now = nil, ""
			a.play.gen++
			a.play.Unlock()
			return
		}
		a.play.Unlock()
		if !have {
			if !sleep(ctx, 10*time.Millisecond) {
				return
			}
			continue
		}
		if err := a.step(ctx, s, check); err != nil {
			if ctx.Err() == nil {
				a.Halt()
				a.note("refused", s.String()+": "+err.Error())
			}
			return
		}
		a.note("did", s.String())
		idle = time.Now()
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// step plays one step, and stops it the moment it is no longer allowed.
func (a *App) step(ctx context.Context, s moves.Step, check func() error) error {
	if err := check(); err != nil {
		return err
	}
	if len(s.Intents) > 0 {
		c, _ := a.st.get()
		sink, err := a.sinkFor(c)
		if err != nil {
			return err
		}
		if err := sink.Submit(s.Intents); err != nil {
			return err
		}
	}
	end := time.Now().Add(time.Duration(s.Ms*float64(time.Millisecond)) + 30*time.Millisecond)
	for time.Now().Before(end) {
		if !sleep(ctx, min(20*time.Millisecond, time.Until(end))) {
			return ctx.Err()
		}
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// Try plays one move for the owner. here plays it into the control panel's own
// test box, whatever window is in front.
func (a *App) Try(order string, wait time.Duration, here bool) error {
	c, _ := a.st.get()
	l, err := moves.Parse(c.Moves)
	if err != nil {
		return err
	}
	steps, unknown := l.Order(order)
	if len(steps) == 0 {
		return fmt.Errorf("%q is not in your list", strings.Join(unknown, ", "))
	}
	if c.Output != Board {
		for _, st := range steps {
			for _, i := range st.Intents {
				if i.Type == "SetStick" || i.Type == "SetTrigger" || strings.HasPrefix(i.Control, "pad:") {
					return engine.ErrNeedsBoard
				}
			}
		}
	}
	if here && c.Elsewhere {
		return errors.New("the board is plugged into another PC; use the 3 second test and watch that PC")
	}
	if !here && !c.Elsewhere && c.Exe == "" {
		return errors.New("choose the game first")
	}
	if _, err := a.sinkFor(c); err != nil {
		return err
	}
	check := func() error {
		if here {
			return nil
		}
		return a.front(c)
	}
	turn := uint64(time.Now().UnixNano())
	go func() {
		if sleep(a.ctx, wait) {
			a.add(turn, moves.Trim(steps), check)
		}
	}()
	return nil
}

// ---- thinking for Fenr1r ----

// asker finds out who Fenr1r is answering, from the way the app words its last
// line. Anything that is not clearly the owner or a viewer may never act.
func asker(m []ai.Message) (owner, viewer bool) {
	if len(m) == 0 || m[len(m)-1].Role != "user" {
		return
	}
	t := m[len(m)-1].Content
	t = t[strings.LastIndexByte(t, '\n')+1:]
	who, _, ok := strings.Cut(t, `"`) // the app removes quotes from what people write
	switch {
	case !ok:
	case strings.HasPrefix(who, "Viewer ") && strings.HasSuffix(who, " says in chat: "):
		viewer = true
	case strings.HasPrefix(who, "Viewer "):
	case strings.HasSuffix(who, " says to you: "):
		owner = true
	}
	return
}

func (a *App) rules(c Config, l moves.List, no error) string {
	game := c.Title
	if game == "" {
		game = "the game"
	}
	if no != nil {
		return "\n\nYou have paws on a game controller, but you can't play right now, because " + strings.NewReplacer("you have", "the streamer has", "your permission", "the streamer's permission").Replace(no.Error()) + ". If someone asks you to play, say so in your own words. Never pretend that you pressed something."
	}
	return "\n\nYou can really play " + game + ". When you are asked to do something in the game, begin your reply with one tag, then one short sentence:\n" +
		"<do forward 2s, jump> Off we go!\n" +
		"Inside the tag: moves separated by commas happen one after another. Join two with + to do them together. Add a time such as 2s to hold one longer. \"wait 1s\" does nothing for a second.\n" +
		"Your only moves: " + l.Names() + ".\n" +
		"Use a tag only when you are asked for an action. Never talk about the tag, and never invent a move."
}

func (a *App) answer(ctx context.Context, t link.Turn, say func(string)) error {
	c, _ := a.st.get()
	l, err := moves.Parse(c.Moves)
	if err != nil {
		return err
	}
	owner, viewer := asker(t.Messages)
	no := a.may(false)
	allowed := no == nil && (owner || viewer && c.Chat)
	r := t.Request
	switch {
	case no != nil:
		r.System += a.rules(c, l, no)
	case allowed:
		r.System += a.rules(c, l, nil)
		r.MaxTokens += 80 // room for the tag
	case viewer:
		r.System += a.rules(c, l, errors.New("only the streamer may ask you to"))
	}
	if c.AI.Name == "" {
		if m, err := c.AI.Models(ctx); err != nil {
			return err
		} else if len(m) == 0 {
			return errors.New("the AI has no models")
		} else {
			c.AI.Name = m[0]
		}
	}
	var tags moves.Tags
	said, words := false, false
	take := func(text string, orders []string) {
		if !words { // no gap where a tag was
			text = strings.TrimLeft(text, " \n")
		}
		if text != "" {
			said, words = true, true
			say(text)
		}
		for _, o := range orders {
			if !allowed {
				a.note("refused", o+": it was not asked by someone who may, or not allowed now")
				continue
			}
			steps, unknown := l.Order(o)
			if len(unknown) > 0 {
				a.note("refused", strings.Join(unknown, ", ")+": not in your list")
			}
			if len(steps) > 0 {
				said = true
				a.add(t.ID, steps, func() error { return a.may(true) })
			}
		}
	}
	err = a.ask(ctx, c.AI, r, func(s string) { take(tags.Push(s)) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && !said {
		a.note("refused", err.Error())
		return err
	}
	take(tags.Flush(), nil)
	return nil
}

// Close lets go of everything.
func (a *App) Close() {
	a.Halt()
	a.mu.Lock()
	s := a.sink
	a.sink = nil
	a.mu.Unlock()
	if s != nil {
		s.Close()
	}
}
