// Package link connects to the AI port of the Fenr1r app and thinks for it, using
// the "brain" role that the app's manual describes. The app needs no changes.
package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/ai"
)

// Turn is something Fenr1r wants answered.
type Turn struct {
	ID uint64
	ai.Request
}

// Handler reacts to what Fenr1r says.
type Handler struct {
	// Answer writes a reply with say. An error lets Fenr1r's next AI take over.
	Answer func(ctx context.Context, t Turn, say func(string)) error
	// State is told whether Fenr1r is running, paused or stopped.
	State func(string)
	// Status is told how the connection is doing. ok is false until it works.
	Status func(ok bool, text string)
}

type message struct {
	Type        string          `json:"type"`
	Key         string          `json:"key,omitempty"`
	Name        string          `json:"name,omitempty"`
	Role        string          `json:"role,omitempty"`
	Want        []string        `json:"want,omitempty"`
	Turn        uint64          `json:"turn,omitempty"`
	Text        string          `json:"text,omitempty"`
	Error       string          `json:"error,omitempty"`
	System      string          `json:"system,omitempty"`
	Messages    []ai.Message    `json:"messages,omitempty"`
	Temperature float64         `json:"temperature,omitempty"`
	MaxTokens   int             `json:"maxTokens,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
}

// refused means Fenr1r answered and turned us away.
type refused string

func (r refused) Error() string { return "Fenr1r said no: " + string(r) }

// Run keeps the connection open until ctx ends.
func Run(ctx context.Context, port int, key string, h Handler) {
	if key == "" {
		h.Status(false, "Paste a key from Fenr1r's AI port page")
		return
	}
	for wait := time.Second; ctx.Err() == nil; {
		began := time.Now()
		err := once(ctx, port, key, h)
		if ctx.Err() != nil {
			return
		}
		h.State("disconnected")
		if r, ok := errors.AsType[refused](err); ok {
			h.Status(false, r.Error())
			wait = 15 * time.Second
		} else {
			h.Status(false, "Fenr1r is not answering. Is it open, with its AI port switched on?")
			if wait = min(wait*2, 8*time.Second); time.Since(began) > time.Minute {
				wait = time.Second
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func once(ctx context.Context, port int, key string, h Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	ws, _, err := d.DialContext(ctx, fmt.Sprintf("ws://127.0.0.1:%d/link", port), nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	defer context.AfterFunc(ctx, func() { ws.Close() })()
	ws.SetReadLimit(8 << 20)

	var out sync.Mutex
	send := func(m message) error {
		out.Lock()
		defer out.Unlock()
		ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return ws.WriteJSON(m)
	}
	if err := send(message{Type: "hello", Key: key, Name: "Fenr1r Game Control", Role: "brain", Want: []string{"state"}}); err != nil {
		return err
	}
	alive := func() { ws.SetReadDeadline(time.Now().Add(60 * time.Second)) } // it pings every 20 seconds
	alive()
	ws.SetPingHandler(func(s string) error {
		alive()
		return ws.WriteControl(websocket.PongMessage, []byte(s), time.Now().Add(5*time.Second))
	})
	var mu sync.Mutex
	turns := map[uint64]context.CancelFunc{}
	var work sync.WaitGroup
	defer work.Wait()
	defer cancel()
	for {
		var m message
		if err := ws.ReadJSON(&m); err != nil {
			return err
		}
		alive()
		switch m.Type {
		case "bye":
			return refused(m.Error)
		case "welcome":
			var d struct {
				Version string `json:"version"`
				Status  struct {
					State string `json:"state"`
				} `json:"status"`
			}
			json.Unmarshal(m.Data, &d)
			h.Status(true, "Connected to Fenr1r "+d.Version)
			h.State(d.Status.State)
		case "state":
			var d struct {
				State string `json:"state"`
			}
			if json.Unmarshal(m.Data, &d) == nil && d.State != "" {
				h.State(d.State)
			}
		case "turn":
			tctx, stop := context.WithCancel(ctx)
			mu.Lock()
			turns[m.Turn] = stop
			mu.Unlock()
			work.Go(func() {
				defer func() {
					stop()
					mu.Lock()
					delete(turns, m.Turn)
					mu.Unlock()
				}()
				err := h.Answer(tctx, Turn{m.Turn, ai.Request{System: m.System, Messages: m.Messages, Temperature: m.Temperature, MaxTokens: m.MaxTokens}},
					func(s string) { send(message{Type: "delta", Turn: m.Turn, Text: s}) })
				switch {
				case tctx.Err() != nil:
				case err != nil:
					send(message{Type: "fail", Turn: m.Turn, Error: err.Error()})
				default:
					send(message{Type: "done", Turn: m.Turn})
				}
			})
		case "cancel":
			mu.Lock()
			if stop := turns[m.Turn]; stop != nil {
				stop()
			}
			mu.Unlock()
		}
	}
}
