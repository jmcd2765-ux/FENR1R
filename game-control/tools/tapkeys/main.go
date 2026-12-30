//go:build windows

// Tapkeys presses keys together once, such as: tapkeys leftctrl leftalt end
// It is used to test the stop hotkey.
package main

import (
	"log"
	"os"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
)

func main() {
	out, err := output.Open(output.Windows)
	if err != nil {
		log.Fatal(err)
	}
	var k hid.KeyboardState
	for _, down := range []bool{true, false} {
		for _, n := range os.Args[1:] {
			k.Set(n, down)
			if err := out.Send(hid.Keyboard, k.Report()); err != nil {
				log.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
