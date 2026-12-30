package main

import (
	"slices"
	"testing"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

func TestStopKeyWorksWhileModifiersAreHeld(t *testing.T) {
	for key, want := range map[string][]string{
		"Ctrl+Alt+End": {"Ctrl+Alt+End", "Shift+Ctrl+Alt+End"},
		"Pause":        {"Pause", "Shift+Pause", "Ctrl+Pause", "Alt+Pause", "Shift+Ctrl+Pause", "Shift+Alt+Pause", "Ctrl+Alt+Pause", "Shift+Ctrl+Alt+Pause"},
	} {
		m := stopKeys(key, func() {})
		if len(m) != len(want) {
			t.Errorf("%s: %d combinations", key, len(m))
		}
		for k := range m {
			if _, err := win.ParseHotkey(k); err != nil || !slices.Contains(want, k) {
				t.Errorf("%s: %q %v", key, k, err)
			}
		}
	}
}
