package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/moves"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/protect"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

// View is everything the control panel shows. Secrets never leave the program;
// the panel only learns whether they are set.
func (a *App) View() map[string]any {
	c, s := a.st.get()
	l, _ := moves.Parse(c.Moves)
	names := []string{}
	for _, m := range l {
		names = append(names, m.Name)
	}
	may := ""
	if err := a.may(true); err != nil {
		may = err.Error()
	}
	a.play.Lock()
	now := a.play.now
	a.play.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	until := int64(0)
	if !a.until.IsZero() && a.now().Before(a.until) {
		until = a.until.UnixMilli()
	}
	log := make([]Line, len(a.log))
	for i, x := range a.log { // newest first
		log[len(log)-1-i] = x
	}
	return map[string]any{"config": c, "has": map[string]bool{"fenrir": s.Fenrir != "", "ai": s.AI != "", "board": s.Board != ""},
		"link": map[string]any{"ok": a.linkOK, "text": a.linkText, "state": a.state}, "until": until, "may": may, "now": now, "log": log, "moves": names,
		"needsPad": l.NeedsPad(), "outputError": a.sinkErr, "presets": map[string]string{"keys": moves.Default, "arrows": moves.Arrows, "pad": moves.Pad}}
}

// HasDriver reports whether the virtual HID driver is there. It is asked for rarely,
// because finding out means looking at every HID device.
func (a *App) HasDriver() bool { return output.HasDriver() }

// Windows lists the programs that could be the game.
func (a *App) Windows() map[string]any {
	type row struct {
		Exe, Title, Protected string
	}
	out := []row{}
	for _, w := range win.Windows() {
		n, bad := protect.Protected(w.Exe, w.Path)
		if !bad {
			n = ""
		}
		out = append(out, row{w.Exe, w.Title, n})
	}
	return map[string]any{"windows": out, "driver": a.HasDriver()}
}

// Models asks the AI which models it has.
func (a *App) Models(ctx context.Context) ([]string, error) {
	c, _ := a.st.get()
	return c.AI.Models(ctx)
}

// Change applies new settings. Fields that are left out stay as they are.
func (a *App) Change(b []byte) error {
	c, s := a.st.get()
	old, oldS := c, s
	in := struct {
		*Config
		Secrets map[string]string `json:"secrets"`
	}{Config: &c}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	for k, v := range in.Secrets {
		v = strings.TrimSpace(v)
		switch k {
		case "fenrir":
			s.Fenrir = v
		case "ai":
			s.AI = v
		case "board":
			s.Board = v
		}
	}
	if n, bad := protect.Protected(c.Exe, ""); bad {
		return protectedError(n)
	}
	c.AI.URL = strings.TrimSpace(c.AI.URL)
	if c.AI.URL != old.AI.URL || c.AI.Kind != old.AI.Kind {
		if c.AI.Name == old.AI.Name {
			c.AI.Name = "" // another server has other models
		}
		if _, given := in.Secrets["ai"]; !given {
			s.AI = "" // never hand a key to a different server
		}
	}
	c.AI.Key = ""
	if err := a.st.set(c, s); err != nil {
		return err
	}
	if c.Exe != old.Exe || c.Output != old.Output || c.BoardAddr != old.BoardAddr || c.Elsewhere != old.Elsewhere || c.Moves != old.Moves || s.Board != oldS.Board {
		a.mu.Lock()
		had := !a.until.IsZero()
		a.until, a.sinkErr = time.Time{}, ""
		a.mu.Unlock()
		a.Halt()
		if had {
			a.note("info", "The settings changed, so allow game control again")
		}
	}
	if c.Port != old.Port || s.Fenrir != oldS.Fenrir {
		a.relink()
	}
	return nil
}

// Tray returns the icon, its hover text, and the stop hotkey.
func (a *App) Tray() (icon, tip, stopKey string) {
	c, _ := a.st.get()
	switch err := a.may(false); {
	case err == nil:
		return "running", "Fenr1r may play " + c.Title + ". Stop: " + c.StopKey, c.StopKey
	case strings.HasPrefix(err.Error(), "you"):
		return "paused", "Fenr1r is connected, but may not play yet", c.StopKey
	}
	return "stopped", "Fenr1r Game Control: not connected", c.StopKey
}
