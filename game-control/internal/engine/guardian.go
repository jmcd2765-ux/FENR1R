package engine

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
)

// GuardianFlag starts this program as a guardian.
const GuardianFlag = "-guardian"

// Process is a second copy of this program that only watches the first. If the
// first is killed, crashes or freezes, it releases whatever was held.
type Process struct {
	mu  sync.Mutex
	in  io.WriteCloser
	cmd *exec.Cmd
}

// StartGuardian launches the guardian for one kind of output.
func StartGuardian(kind string) (*Process, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := exec.Command(exe, GuardianFlag, kind)
	hide(c)
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return &Process{in: in, cmd: c}, nil
}

func (p *Process) write(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	io.WriteString(p.in, s+"\n")
}

// Note implements Guard.
func (p *Process) Note(d hid.Device, r []byte) { p.write(string(d) + " " + hex.EncodeToString(r)) }

// Beat implements Guard.
func (p *Process) Beat() { p.write("beat") }

// Close implements Guard.
func (p *Process) Close() {
	p.in.Close()
	p.cmd.Wait()
}

// Watch is the guardian's own main loop. It returns when the other side is gone.
func Watch(r io.Reader, open func() (output.Output, error), stall time.Duration) {
	lines := make(chan string)
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(r); s.Scan(); {
			lines <- s.Text()
		}
	}()
	last := map[hid.Device][]byte{}
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				release(open, last)
				return
			}
			if d, h, ok := strings.Cut(l, " "); ok {
				if b, err := hex.DecodeString(h); err == nil {
					last[hid.Device(d)] = b
				}
			}
		case <-time.After(stall):
			release(open, last)
			clear(last)
		}
	}
}

func release(open func() (output.Output, error), last map[hid.Device][]byte) {
	held := map[hid.Device][]byte{}
	for d, r := range last {
		if string(r) != string(hid.Neutral(d)) {
			held[d] = r
		}
	}
	if len(held) == 0 {
		return
	}
	out, err := open()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer out.Close()
	for d, r := range held {
		out.Resume(d, r)
		for range 200 {
			if out.Send(d, hid.Neutral(d)) == nil {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
}
