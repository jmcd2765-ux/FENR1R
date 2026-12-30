// Package local keeps Fenr1r's ports private to this PC. Web pages you visit can
// try to reach local ports through your browser, so every request is checked.
package local

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func isLocal(host string) bool {
	h := host
	if x, _, err := net.SplitHostPort(host); err == nil {
		h = x
	}
	h = strings.Trim(h, "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// OK reports whether a request came from a program on this PC or from one of our
// own pages, and not from some website.
func OK(r *http.Request) bool {
	if !isLocal(r.Host) {
		return false // a website whose name was pointed at 127.0.0.1
	}
	if s := r.Header.Get("Sec-Fetch-Site"); s == "cross-site" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a browser
	}
	u, err := url.Parse(o)
	return err == nil && isLocal(u.Host)
}

// Only rejects requests that did not come from this PC.
func Only(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !OK(r) {
			http.Error(w, "Fenr1r Game Control only talks to programs on this PC.", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// Upgrader accepts WebSocket connections from this PC only.
var Upgrader = websocket.Upgrader{ReadBufferSize: 8 << 10, WriteBufferSize: 32 << 10, CheckOrigin: OK}

// ErrPortTaken means another program is using a port.
var ErrPortTaken = errors.New("port in use")

// Serve runs an HTTP server on a local port until ctx ends.
func Serve(ctx context.Context, port int, h http.Handler, ready func()) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("%w: port %d is being used by another program; close it or choose another port in Settings", ErrPortTaken, port)
	}
	return ServeOn(ctx, ln, h, ready)
}

// ServeOn is Serve for a listener that is already open.
func ServeOn(ctx context.Context, ln net.Listener, h http.Handler, ready func()) error {
	srv := &http.Server{Handler: Only(h), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	if ready != nil {
		ready()
	}
	err := srv.Serve(ln)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
