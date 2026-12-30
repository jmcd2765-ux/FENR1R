package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/ai"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/moves"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

// Board is the output that uses the USB board.
const Board = "board"

// Config is what the owner chose.
type Config struct {
	Port      int      `json:"port"` // Fenr1r's AI port
	AI        ai.Model `json:"ai"`
	Exe       string   `json:"exe"` // the game's program file
	Title     string   `json:"title"`
	Output    string   `json:"output"` // driver, windows or board
	BoardAddr string   `json:"boardAddr"`
	Elsewhere bool     `json:"elsewhere"` // the game runs on another PC, behind the board
	Chat      bool     `json:"chat"`      // viewers may ask for moves too
	Moves     string   `json:"moves"`
	StopKey   string   `json:"stopKey"`
}

// Secrets are stored encrypted for this Windows account.
type Secrets struct {
	Fenrir string `json:"fenrir"` // key for the AI port
	AI     string `json:"ai"`
	Board  string `json:"board"` // token
}

func defaults() Config {
	return Config{Port: 47802, AI: ai.Model{Kind: "ollama", URL: "http://127.0.0.1:11434"}, Output: output.Windows, Moves: moves.Default, StopKey: "Ctrl+Alt+End"}
}

func (c *Config) check() error {
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("the port has to be between 1 and 65535")
	}
	if c.AI.Kind != "ollama" && c.AI.Kind != "openai" {
		return errors.New("unknown kind of AI")
	}
	if !strings.HasPrefix(c.AI.URL, "http://") && !strings.HasPrefix(c.AI.URL, "https://") {
		return errors.New("the AI's address has to start with http:// or https://")
	}
	switch c.Output {
	case output.Driver, output.Windows, Board, output.Dry:
	default:
		return errors.New("unknown output")
	}
	if c.Elsewhere && c.Output != Board {
		c.Elsewhere = false
	}
	if _, err := win.ParseHotkey(c.StopKey); err != nil {
		return err
	}
	_, err := moves.Parse(c.Moves)
	return err
}

type store struct {
	dir string
	mu  sync.Mutex
	c   Config
	s   Secrets
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &store{dir: dir, c: defaults()}
	if b, err := os.ReadFile(filepath.Join(dir, "config.json")); err == nil {
		c := defaults()
		if json.Unmarshal(b, &c) == nil && c.check() == nil {
			st.c = c
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "secrets.dat")); err == nil {
		if b, err = win.Unseal(b); err == nil {
			json.Unmarshal(b, &st.s)
		}
	}
	return st, nil
}

func (st *store) get() (Config, Secrets) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.c
	c.AI.Key = st.s.AI
	return c, st.s
}

func (st *store) set(c Config, s Secrets) error {
	if err := c.check(); err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := write(filepath.Join(st.dir, "config.json"), b); err != nil {
		return err
	}
	if s != st.s {
		b, _ := json.Marshal(s)
		b, err := win.Seal(b)
		if err == nil {
			err = write(filepath.Join(st.dir, "secrets.dat"), b)
		}
		if err != nil {
			return err
		}
	}
	st.c, st.s = c, s
	return nil
}

// write replaces a file in one go, so that a crash cannot leave half of it.
func write(path string, b []byte) error {
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}
