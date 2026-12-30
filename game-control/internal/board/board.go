// Package board talks to the USB board: a Raspberry Pi running the HID server
// from the hid-server folder. The board is a real USB keyboard, mouse and gamepad,
// and does the timing itself.
package board

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/engine"
)

// Port is where the board listens unless told otherwise.
const Port = "47805"

// Board is a connection to a board. It implements engine.Sink.
type Board struct {
	conn   net.Conn
	mu     sync.Mutex
	once   sync.Once
	quit   chan struct{}
	failed func(error) // told once when the connection breaks

	smu    sync.Mutex
	status Status
	heard  time.Time
}

// Status is the board's own report.
type Status struct {
	Estop   string            `json:"estop"`
	Devices map[string]string `json:"devices"`
}

type message struct {
	Nonce  string  `json:"nonce"`
	OK     bool    `json:"ok"`
	Error  string  `json:"error"`
	Status *Status `json:"status"`
}

// Dial connects and proves that we know the token. The token itself is not sent.
// failed is told once if the connection breaks later.
func Dial(addr, token string, failed func(error)) (*Board, error) {
	if !strings.Contains(addr, ":") {
		addr = net.JoinHostPort(addr, Port)
	}
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("no answer from the USB board at %s", addr)
	}
	c.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(c)
	var hello, answer message
	if err := read(r, &hello); err != nil || hello.Nonce == "" {
		c.Close()
		return nil, errors.New("that address answers, but it is not the HID server")
	}
	m := hmac.New(sha256.New, []byte(strings.TrimSpace(token)))
	m.Write([]byte(hello.Nonce))
	b := &Board{conn: c, quit: make(chan struct{}), heard: time.Now(), failed: failed}
	if b.send(map[string]any{"auth": hex.EncodeToString(m.Sum(nil)), "role": "driver"}); read(r, &answer) != nil || !answer.OK {
		c.Close()
		if answer.Error == "" {
			answer.Error = "it hung up"
		}
		return nil, errors.New("the USB board said no: " + answer.Error)
	}
	c.SetDeadline(time.Time{})
	go b.listen(r)
	go b.beat()
	return b, nil
}

func read(r *bufio.Reader, m *message) error {
	l, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(l, m)
}

func (b *Board) send(v any) error {
	j, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err = b.conn.Write(append(j, '\n'))
	return err
}

func (b *Board) listen(r *bufio.Reader) {
	for {
		var m message
		if err := read(r, &m); err != nil {
			b.fail(errors.New("the connection to the USB board was lost"))
			return
		}
		b.smu.Lock()
		b.heard = time.Now()
		if m.Status != nil {
			b.status = *m.Status
		}
		b.smu.Unlock()
	}
}

// beat keeps the board's watchdog calm. If this program dies, the beats stop and
// the board lets go of everything.
func (b *Board) beat() {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-b.quit:
			return
		case <-t.C:
		}
		b.smu.Lock()
		quiet := time.Since(b.heard)
		b.smu.Unlock()
		if err := b.send(map[string]any{"heartbeat": true}); err != nil || quiet > 3*time.Second {
			b.fail(errors.New("the USB board stopped answering"))
			return
		}
	}
}

func (b *Board) fail(err error) {
	b.once.Do(func() {
		close(b.quit)
		b.conn.Close()
		if b.failed != nil {
			go b.failed(err)
		}
	})
}

// Status returns the board's latest report.
func (b *Board) Status() Status {
	b.smu.Lock()
	defer b.smu.Unlock()
	return b.status
}

func encode(i engine.Intent) map[string]any {
	m := map[string]any{"type": i.Type}
	if i.DelayMs > 0 {
		m["delay_ms"] = i.DelayMs
	}
	switch i.Type {
	case "Hold":
		m["control"], m["ms"] = i.Control, max(1, i.Ms)
	case "MoveMouse":
		m["dx"], m["dy"], m["ms"] = i.X, i.Y, i.Ms
	case "Scroll":
		m["vertical"] = i.Vertical
	case "SetStick":
		m["side"], m["x"], m["y"] = i.Side, i.X, i.Y
	case "SetTrigger":
		m["side"], m["value"] = i.Side, i.Value
	}
	return m
}

// Submit implements engine.Sink.
func (b *Board) Submit(in []engine.Intent) error {
	if s := b.Status(); s.Estop != "" {
		return errors.New("the USB board is in emergency stop (" + s.Estop + ")")
	}
	list := make([]map[string]any, len(in))
	for n, i := range in {
		list[n] = encode(i)
	}
	return b.send(map[string]any{"intents": list})
}

// Release implements engine.Sink.
func (b *Board) Release() {
	b.send(map[string]any{"intents": []any{map[string]any{"type": "ReleaseAll"}}})
}

// Close implements engine.Sink. The board lets go when the connection ends.
func (b *Board) Close() {
	b.Release()
	b.once.Do(func() { close(b.quit); b.conn.Close() })
}
