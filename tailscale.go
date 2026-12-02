package main

// Friends whose Wi-Fi won't let their phones reach the laptop (common on campus networks)
// can connect over Tailscale instead. The app joins Jacob's Tailscale network by itself, as a
// machine named "dorm-movie-log", and serves the same pages there on port 80, so the laptop
// doesn't need the Tailscale app. It's off until turned on from the laptop (st.TS); the
// Tailscale login is kept in <data folder>\tailscale.
//
// This is the only file that uses a package outside the standard library.

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

const tsHostname = "dorm-movie-log"

var (
	appHandler http.Handler // the same pages and API as on port 8080

	tsOp  sync.Mutex // one start or stop at a time (tsnet must not Close during Start)
	tsMu  sync.Mutex // guards tsSrv and tsErr
	tsSrv *tsnet.Server
	tsErr string
)

// tsSync starts or stops Tailscale to match st.TS. Safe to call any number of times, from
// any goroutine: whichever call runs last sees the latest setting.
func tsSync() {
	tsOp.Lock()
	defer tsOp.Unlock()
	mu.Lock()
	want := st.TS
	mu.Unlock()
	tsMu.Lock()
	s := tsSrv
	if !want {
		tsSrv, tsErr = nil, ""
	}
	tsMu.Unlock()
	switch {
	case want && s == nil:
		tsUp()
	case !want && s != nil:
		s.Close()
		log.Println("tailscale: off")
	}
}

func tsUp() {
	tsMu.Lock()
	tsErr = ""
	tsMu.Unlock()
	s := &tsnet.Server{Hostname: tsHostname, Dir: filepath.Join(dataDir, "tailscale"), UserLogf: tsLog}
	var ln net.Listener
	err := s.Start()
	if err == nil {
		if ln, err = s.Listen("tcp", ":80"); err != nil {
			s.Close()
		}
	}
	tsMu.Lock()
	defer tsMu.Unlock()
	if err != nil {
		log.Println("tailscale:", err)
		tsErr = "Tailscale couldn't start: " + err.Error()
		return
	}
	tsSrv = s
	log.Println("tailscale: starting")
	srv := &http.Server{Handler: appHandler, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln) // returns once s.Close closes the listener
}

var (
	tsLogMu   sync.Mutex
	tsLogLast string
)

// tsLog writes Tailscale's messages to server.log, minus repeats: while waiting for sign-in it
// repeats the sign-in link every few seconds, which would fill the log.
func tsLog(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if strings.HasPrefix(msg, "To start this tsnet server") {
		msg = "tailscale: waiting for sign-in (Let friends connect from anywhere, on the laptop)"
	}
	tsLogMu.Lock()
	defer tsLogMu.Unlock()
	if msg == tsLogLast {
		return
	}
	tsLogLast = msg
	log.Print(msg)
}

// tsStatus is what the laptop's setup panel shows. state is one of: off, starting,
// login (auth is the sign-in link), approve, on (urls), error.
func tsStatus(ctx context.Context) map[string]any {
	mu.Lock()
	want := st.TS
	mu.Unlock()
	tsMu.Lock()
	s, e := tsSrv, tsErr
	tsMu.Unlock()
	switch {
	case !want:
		return map[string]any{"state": "off"}
	case e != "":
		return map[string]any{"state": "error", "error": e}
	case s == nil:
		return map[string]any{"state": "starting"}
	}
	ss := tsState(ctx, s)
	if ss == nil {
		return map[string]any{"state": "starting"}
	}
	switch ss.BackendState {
	case "Running":
		if u := tsURLsOf(ss); len(u) > 0 {
			return map[string]any{"state": "on", "urls": u}
		}
	case "NeedsLogin":
		if u, err := url.Parse(ss.AuthURL); err == nil && u.Scheme == "https" && u.Host != "" {
			return map[string]any{"state": "login", "auth": ss.AuthURL}
		}
	case "NeedsMachineAuth":
		return map[string]any{"state": "approve"}
	}
	return map[string]any{"state": "starting"} // still connecting, or no internet yet
}

// tsURLs lists the addresses friends on Tailscale can open; empty while it's off or connecting.
func tsURLs() []string {
	tsMu.Lock()
	s := tsSrv
	tsMu.Unlock()
	if s == nil {
		return []string{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if ss := tsState(ctx, s); ss != nil && ss.BackendState == "Running" {
		return tsURLsOf(ss)
	}
	return []string{}
}

func tsState(ctx context.Context, s *tsnet.Server) *ipnstate.Status {
	lc, err := s.LocalClient()
	if err != nil {
		return nil
	}
	ss, err := lc.StatusWithoutPeers(ctx)
	if err != nil {
		return nil
	}
	return ss
}

func tsURLsOf(ss *ipnstate.Status) []string {
	out := []string{}
	for _, ip := range ss.TailscaleIPs {
		if ip.Is4() {
			out = append(out, "http://"+ip.String())
		}
	}
	if ss.Self != nil {
		if name := strings.TrimSuffix(ss.Self.DNSName, "."); name != "" {
			out = append(out, "http://"+name)
		}
	}
	return out
}

// tailscaleInfo and setTailscale run the laptop's "friends from anywhere" panel.
func tailscaleInfo(w http.ResponseWriter, r *http.Request) {
	if !laptopOnly(w, r) {
		return
	}
	writeJSON(w, 200, tsStatus(r.Context()))
}

func setTailscale(w http.ResponseWriter, r *http.Request) {
	if !laptopOnly(w, r) {
		return
	}
	var in struct{ On bool }
	if !readBody(w, r, &in) {
		return
	}
	mu.Lock()
	st.TS = in.On
	saveLocked()
	mu.Unlock()
	go tsSync()
	writeJSON(w, 200, tsStatus(r.Context()))
}
