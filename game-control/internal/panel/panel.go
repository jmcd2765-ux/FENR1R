// Package panel serves the control panel to a browser window on this PC.
package panel

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/app"
	"github.com/jmcd2765-ux/fenr1r/game-control/internal/local"
)

//go:embed panel.html
var page []byte

// Port is where the panel is. Fenr1r itself uses 47800 to 47802.
const Port = 47810

// Serve runs until ctx ends.
func Serve(ctx context.Context, a *app.App, port int, ready func()) error {
	return local.Serve(ctx, port, Handler(a), ready)
}

// Handler answers the panel's requests.
func Handler(a *app.App) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline' data:; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.View(), nil) })
	m.HandleFunc("GET /api/windows", func(w http.ResponseWriter, r *http.Request) { reply(w, a.Windows(), nil) })
	m.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.Models(r.Context())
		reply(w, v, err)
	})
	post := func(path string, f func(body []byte) error) {
		m.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") != "application/json" { // no plain web form can send this
				http.Error(w, "send JSON", http.StatusUnsupportedMediaType)
				return
			}
			b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err == nil {
				err = f(b)
			}
			reply(w, a.View(), err)
		})
	}
	post("/api/settings", a.Change)
	post("/api/allow", func(b []byte) error {
		var v struct{ Minutes int }
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		return a.Allow(time.Duration(min(max(v.Minutes, 1), 240)) * time.Minute)
	})
	post("/api/stop", func([]byte) error { a.Stop("you"); return nil })
	post("/api/try", func(b []byte) error {
		var v struct {
			Move string
			Wait int
			Here bool
		}
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		return a.Try(v.Move, time.Duration(min(max(v.Wait, 0), 10))*time.Second, v.Here)
	})
	return m
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}
