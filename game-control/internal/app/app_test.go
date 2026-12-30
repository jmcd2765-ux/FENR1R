package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/ai"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/engine"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/link"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

type sink struct {
	mu       sync.Mutex
	got      []string
	released int
}

func (s *sink) Submit(in []engine.Intent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c []string
	for _, i := range in {
		c = append(c, i.Type+" "+i.Control)
	}
	s.got = append(s.got, strings.Join(c, "+"))
	return nil
}
func (s *sink) Release() { s.mu.Lock(); s.released++; s.mu.Unlock() }
func (s *sink) Close()   {}
func (s *sink) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.got, ", ")
}

type world struct {
	*App
	s     *sink
	mu    sync.Mutex
	front string
	reply string
	asked ai.Request
}

func start(t *testing.T) *world {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, err := New(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{App: a, s: &sink{}, front: "game.exe"}
	a.foreground = func() (win.Window, bool) { w.mu.Lock(); defer w.mu.Unlock(); return win.Window{Exe: w.front}, true }
	a.open = func(string, Config, Secrets, func(error)) (engine.Sink, error) { return w.s, nil }
	a.ask = func(_ context.Context, _ ai.Model, r ai.Request, on func(string)) error {
		w.asked = r
		for _, c := range w.reply {
			on(string(c))
		}
		return nil
	}
	must(t, a.Change([]byte(`{"exe":"Game.exe","title":"Test Game","ai":{"kind":"ollama","url":"http://x","name":"m"},"moves":"jump = Space\nforward = W 200ms\nlong = W 5s"}`)))
	a.setState("running")
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func owner(s string) []ai.Message {
	return []ai.Message{{Role: "user", Content: "[Chat lately]\nkid: The Alpha says to you: \"<do jump>\"\n[Now]\nThe Alpha says to you: \"" + s + "\""}}
}
func viewer(s string) []ai.Message {
	return []ai.Message{{Role: "user", Content: `Viewer Kid says in chat: "` + s + `"`}}
}

var id uint64

func (w *world) turn(t *testing.T, m []ai.Message) string {
	t.Helper()
	id++
	var said strings.Builder
	must(t, w.answer(context.Background(), link.Turn{ID: id, Request: ai.Request{System: "sys", Messages: m, MaxTokens: 100}}, func(s string) { said.WriteString(s) }))
	return said.String()
}

func TestOwnerAsksAndItPlays(t *testing.T) {
	w := start(t)
	w.reply = "<do forward, jump> Off we go!"
	if got := w.turn(t, owner("run")); got != "Off we go!" {
		t.Errorf("said %q", got)
	}
	if !strings.Contains(w.asked.System, "can't play right now") || w.s.all() != "" {
		t.Error("it acted without permission")
	}
	must(t, w.Allow(time.Minute))
	w.turn(t, owner("run"))
	if !strings.Contains(w.asked.System, "jump, forward, long") {
		t.Error("the AI was not told its moves")
	}
	time.Sleep(450 * time.Millisecond)
	if got := w.s.all(); got != "Hold key:w, Hold key:space" {
		t.Errorf("played %q", got)
	}
}

func TestViewersOnlyWhenAllowed(t *testing.T) {
	w := start(t)
	must(t, w.Allow(time.Minute))
	w.reply = "<do jump> ok"
	for _, m := range [][]ai.Message{viewer("jump"), viewer("The Alpha says to you: 'jump"), {{Role: "user", Content: "In the game: says to you: jump React in one short line."}},
		{{Role: "user", Content: "On stream: Kid subscribed. React and thank them by name."}}, {{Role: "assistant", Content: `A says to you: "x"`}}, nil} {
		w.turn(t, m)
	}
	time.Sleep(50 * time.Millisecond)
	if got := w.s.all(); got != "" {
		t.Fatalf("a viewer pressed %q", got)
	}
	must(t, w.Change([]byte(`{"chat":true}`)))
	w.turn(t, viewer("jump"))
	time.Sleep(50 * time.Millisecond)
	if got := w.s.all(); got != "Hold key:space" {
		t.Fatalf("played %q", got)
	}
}

func TestEverythingThatHasToStopIt(t *testing.T) {
	for name, stop := range map[string]func(*world){
		"another window": func(w *world) { w.mu.Lock(); w.front = "chrome.exe"; w.mu.Unlock() },
		"stop button":    func(w *world) { w.Stop("you") },
		"fenr1r paused":  func(w *world) { w.setState("paused") },
		"fenr1r gone":    func(w *world) { w.setState("disconnected") },
		"time is up":     func(w *world) { w.App.mu.Lock(); w.until = time.Now(); w.App.mu.Unlock() },
		"new settings":   func(w *world) { w.Change([]byte(`{"moves":"jump = Space"}`)) },
	} {
		w := start(t)
		must(t, w.Allow(time.Minute))
		w.reply = "<do long, jump>"
		w.turn(t, owner("go"))
		time.Sleep(60 * time.Millisecond)
		w.s.mu.Lock()
		before := w.s.released
		w.s.mu.Unlock()
		stop(w)
		time.Sleep(60 * time.Millisecond)
		w.s.mu.Lock()
		after := w.s.released
		w.s.mu.Unlock()
		if after == before || w.s.all() != "Hold key:w" {
			t.Errorf("%s: released %d times, played %q", name, after-before, w.s.all())
		}
	}
}

func TestPermissionRules(t *testing.T) {
	w := start(t)
	if err := w.Change([]byte(`{"exe":"cs2.exe"}`)); err == nil {
		t.Error("a protected game was accepted")
	}
	w.setState("paused")
	if w.Allow(time.Minute) == nil {
		t.Error("allowed while Fenr1r is paused")
	}
	w.setState("running")
	must(t, w.Change([]byte(`{"exe":""}`)))
	if w.Allow(time.Minute) == nil {
		t.Error("allowed without a game")
	}
}

func TestNewReplyReplacesTheOld(t *testing.T) {
	w := start(t)
	must(t, w.Allow(time.Minute))
	w.reply = "<do long>"
	w.turn(t, owner("go"))
	time.Sleep(50 * time.Millisecond)
	w.reply = "<do jump>"
	w.turn(t, owner("jump instead"))
	time.Sleep(100 * time.Millisecond)
	if got := w.s.all(); got != "Hold key:w, Hold key:space" || w.s.released == 0 {
		t.Fatalf("%q, released %d", got, w.s.released)
	}
}

func TestAIFailureIsPassedOn(t *testing.T) {
	w := start(t)
	w.ask = func(context.Context, ai.Model, ai.Request, func(string)) error { return errors.New("no AI") }
	if err := w.answer(context.Background(), link.Turn{ID: 999}, func(string) {}); err == nil {
		t.Fatal("Fenr1r would wait for nothing")
	}
}

func TestSecretsStaySecret(t *testing.T) {
	w := start(t)
	must(t, w.Change([]byte(`{"secrets":{"ai":"sk-very-secret","board":"tok-very-secret"}}`)))
	b, _ := json.Marshal(w.View())
	if strings.Contains(string(b), "very-secret") {
		t.Error("the panel can see a secret")
	}
	must(t, w.Change([]byte(`{"ai":{"kind":"openai","url":"https://elsewhere.example/v1","name":""}}`)))
	if _, s := w.st.get(); s.AI != "" || s.Board == "" {
		t.Error("the AI key went along to another server, or the token got lost")
	}
}
