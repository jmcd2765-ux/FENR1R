// Fenr1r Game Control lets the Fenr1r app play games. It connects to Fenr1r's AI
// port, thinks for it with the owner's own AI, and turns the moves it asks for
// into raw HID reports.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/app"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/engine"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/output"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/panel"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/win"
)

var version = "dev" // set by the build

const title = "Fenr1r Game Control"

func main() {
	guardian := flag.String(engine.GuardianFlag[1:], "", "used internally")
	dir := flag.String("data", win.DataDir(), "folder for settings")
	port := flag.Int("port", panel.Port, "port of the control panel")
	headless := flag.Bool("headless", false, "no tray icon and no window")
	show := flag.Bool("version", false, "print the version")
	flag.Parse()
	switch {
	case *guardian != "":
		engine.Watch(os.Stdin, func() (output.Output, error) { return output.Open(*guardian) }, time.Second)
		return
	case *show:
		fmt.Println(title, version)
		return
	}
	if err := run(*dir, *port, *headless); err != nil {
		log.Print(err)
		if !*headless {
			win.Message(title, err.Error())
		}
		os.Exit(1)
	}
}

func run(dir string, port int, headless bool) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	free, first := win.Single("Fenr1rGameControl")
	defer free()
	if !first {
		return win.OpenPanel(url)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if f, err := os.OpenFile(filepath.Join(dir, "log.txt"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		log.SetOutput(f)
		if headless {
			log.SetOutput(os.Stderr)
		}
	}
	log.Println(title, version)
	ctx, quit := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer quit()
	a, err := app.New(ctx, dir)
	if err != nil {
		return err
	}
	defer a.Close()

	open := func() {
		if err := win.OpenPanel(url); err != nil {
			log.Println("cannot open the panel:", err)
		}
	}
	if !headless {
		s := &win.Shell{Open: open, Quit: func() { a.Close(); quit() }, Problem: func(m string) { log.Println(m) }}
		s.Menu = func() []win.MenuItem {
			return []win.MenuItem{{Text: "Open " + title, Do: open}, {Text: "Stop all input", Do: func() { a.Stop("the tray menu") }}, {}, {Text: "Quit", Do: quit}}
		}
		go func() {
			key := ""
			for icon := ""; ctx.Err() == nil; time.Sleep(300 * time.Millisecond) {
				want, tip, k := a.Tray()
				if want+tip != icon {
					icon = want + tip
					s.SetIcon(want, tip)
				}
				if k != key {
					key = k
					s.SetHotkeys(stopKeys(k, func() { a.Stop(k) }))
				}
			}
		}()
		go func() {
			if err := s.Run(ctx); err != nil && ctx.Err() == nil {
				log.Println("no tray icon:", err)
			}
		}()
	}
	a.Start()
	err = panel.Serve(ctx, a, port, func() {
		if !headless {
			go open()
		}
	})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// stopKeys also covers the hotkey together with Shift, Ctrl and Alt. Windows only
// recognises the exact combination, and Fenr1r may be holding one of them at the
// very moment you want it to stop.
func stopKeys(key string, stop func()) map[string]func() {
	m := map[string]func(){}
	for _, extra := range []string{"", "Shift+", "Ctrl+", "Alt+", "Shift+Ctrl+", "Shift+Alt+", "Ctrl+Alt+", "Shift+Ctrl+Alt+"} {
		have := false
		for _, x := range []string{"Shift", "Ctrl", "Alt"} { // skip doubles of the same combination
			have = have || strings.Contains(extra, x) && strings.Contains(strings.ToLower(key), strings.ToLower(x))
		}
		if !have {
			m[extra+key] = stop
		}
	}
	return m
}
