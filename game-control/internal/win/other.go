//go:build !windows

package win

import (
	"context"
	"os"
	"path/filepath"
)

type shellImpl struct{}

// The rest lets the program run on other systems for tests.

func Windows() []Window                        { return []Window{} }
func Foreground() (Window, bool)               { return Window{}, false }
func Message(string, string)                   {}
func OpenPanel(string) error                   { return nil }
func Single(string) (func(), bool)             { return func() {}, true }
func Seal(b []byte) ([]byte, error)            { return b, nil }
func Unseal(b []byte) ([]byte, error)          { return b, nil }
func (s *Shell) SetHotkeys(map[string]func())  {}
func (s *Shell) SetIcon(string, string)        {}
func (s *Shell) Run(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

func DataDir() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "Fenr1r-Game")
}
