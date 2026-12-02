// Dorm Movie Log — a tiny local web server for Jake, Liam and Owen's movie list.
// Runs on the laptop, stores everything in %LOCALAPPDATA%\DormMovieLog\data.json.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	appName   = "Dorm Movie Log"
	password  = "1234"
	port      = 8080
	pingReply = "dorm-movie-log-ok"
	cookieKey = "dml_session"
)

var crew = []string{"Jake", "Liam", "Owen"}

type Item struct {
	ID string         `json:"id"`
	T  string         `json:"t"`  // title
	Y  string         `json:"y"`  // year
	K  string         `json:"k"`  // movie | show
	L  string         `json:"l"`  // watched | next
	R  map[string]int `json:"r"`  // ratings by person, 1-5
	N  string         `json:"n"`  // notes
	D  string         `json:"d"`  // date watched, YYYY-MM-DD
	By string         `json:"by"` // who added it
	At int64          `json:"at"` // when added (unix)
}

type Store struct {
	Seq    int               `json:"seq"`
	Rev    int64             `json:"rev"`
	Items  []Item            `json:"items"`
	IPs    map[string]string `json:"ips"`    // remembered devices: IP -> name
	Tokens map[string]string `json:"tokens"` // browser cookies: token -> name
}

var (
	mu       sync.Mutex
	st       Store
	dataDir  string
	dataPath string
)

// ---------- storage ----------

func seed() Store {
	type s struct{ t, y, k, l string }
	list := []s{
		{"Spider-Man", "2002", "movie", "watched"}, {"Spider-Man 2", "2004", "movie", "watched"},
		{"Spider-Man 3", "2007", "movie", "watched"}, {"The Amazing Spider-Man", "2012", "movie", "watched"},
		{"The Amazing Spider-Man 2", "2014", "movie", "watched"}, {"Spider-Man: Homecoming", "2017", "movie", "watched"},
		{"Spider-Man: Into the Spider-Verse", "2018", "movie", "watched"}, {"Spider-Man: Far From Home", "2019", "movie", "watched"},
		{"Spider-Man: No Way Home", "2021", "movie", "watched"}, {"Spider-Man: Across the Spider-Verse", "2023", "movie", "watched"},
		{"Creed", "2015", "movie", "watched"}, {"Creed II", "2018", "movie", "watched"}, {"Creed III", "2023", "movie", "watched"},
		{"Rocky", "1976", "movie", "watched"}, {"Scooby-Doo", "2002", "movie", "watched"}, {"Shutter Island", "2010", "movie", "watched"},
		{"Heat", "1995", "movie", "watched"}, {"Pulp Fiction", "1994", "movie", "watched"}, {"The Thing", "1982", "movie", "watched"},
		{"Hellraiser", "1987", "movie", "watched"}, {"Chainsaw Man – The Movie: Reze Arc", "2025", "movie", "watched"},
		{"Chainsaw Man (the series)", "2022", "show", "watched"}, {"Eyes Wide Shut", "1999", "movie", "watched"},
		{"End of Watch", "2012", "movie", "watched"}, {"Top Gun: Maverick", "2022", "movie", "watched"},
		{"Zodiac", "2007", "movie", "watched"}, {"Jarhead", "2005", "movie", "watched"}, {"True Detective", "2014", "show", "watched"},
		{"Obsession", "", "movie", "watched"}, {"Forrest Gump", "1994", "movie", "watched"}, {"Good Will Hunting", "1997", "movie", "watched"},
		{"Guardians of the Galaxy", "2014", "movie", "watched"},
		{"No Country for Old Men", "2007", "movie", "next"}, {"Baby Driver", "2017", "movie", "next"},
	}
	out := Store{IPs: map[string]string{}, Tokens: map[string]string{}, Rev: 1}
	now := time.Now().Unix()
	for _, x := range list {
		out.Seq++
		out.Items = append(out.Items, Item{ID: fmt.Sprintf("m%d", out.Seq), T: x.t, Y: x.y, K: x.k, L: x.l, R: map[string]int{}, At: now})
	}
	return out
}

func load() {
	b, err := os.ReadFile(dataPath)
	if errors.Is(err, os.ErrNotExist) {
		st = seed()
		saveLocked()
		return
	}
	if err == nil && json.Unmarshal(b, &st) == nil {
		fix()
		return
	}
	// Damaged file: keep a copy, then try the backup.
	log.Printf("data file unreadable (%v), trying backup", err)
	_ = os.Rename(dataPath, dataPath+fmt.Sprintf(".broken-%d", time.Now().Unix()))
	if b, err := os.ReadFile(dataPath + ".bak"); err == nil && json.Unmarshal(b, &st) == nil {
		fix()
		saveLocked()
		return
	}
	st = seed()
	saveLocked()
}

func fix() {
	if st.IPs == nil {
		st.IPs = map[string]string{}
	}
	if st.Tokens == nil {
		st.Tokens = map[string]string{}
	}
	for i := range st.Items {
		if st.Items[i].R == nil {
			st.Items[i].R = map[string]int{}
		}
	}
}

// saveLocked writes the store atomically and keeps the previous version as data.json.bak.
func saveLocked() {
	b, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		log.Println("marshal:", err)
		return
	}
	tmp := dataPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Println("write:", err)
		return
	}
	if _, err := os.Stat(dataPath); err == nil {
		_ = os.Remove(dataPath + ".bak")
		_ = os.Rename(dataPath, dataPath+".bak")
	}
	if err := os.Rename(tmp, dataPath); err != nil {
		log.Println("rename:", err)
	}
}

// ---------- helpers ----------

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "::1" {
		host = "127.0.0.1"
	}
	return strings.TrimPrefix(host, "::ffff:")
}

// userLocked returns who is making the request: browser cookie first, then remembered IP.
func userLocked(r *http.Request) string {
	if c, err := r.Cookie(cookieKey); err == nil {
		if u, ok := st.Tokens[c.Value]; ok {
			return u
		}
	}
	return st.IPs[clientIP(r)]
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, 400, "Bad request")
		return false
	}
	return true
}

func listLocked() map[string]any { return map[string]any{"rev": st.Rev, "items": st.Items} }

func changedLocked() { st.Rev++; saveLocked() }

func today() string { return time.Now().Format("2006-01-02") }

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

func digits(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' && b.Len() < 4 {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func listName(l string) string {
	if l == "next" {
		return "Up next"
	}
	return "Watched"
}

func lanURLs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipn.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, fmt.Sprintf("http://%s:%d", ip, port))
	}
	return out
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func findLocked(id string) int {
	for i := range st.Items {
		if st.Items[i].ID == id {
			return i
		}
	}
	return -1
}

func dupLocked(title, exceptID string) *Item {
	for i := range st.Items {
		if st.Items[i].ID != exceptID && strings.EqualFold(st.Items[i].T, title) {
			return &st.Items[i]
		}
	}
	return nil
}

// ---------- handlers ----------

func session(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	u := userLocked(r)
	mu.Unlock()
	writeJSON(w, 200, map[string]any{"user": u, "crew": crew, "lan": lanURLs()})
}

func login(w http.ResponseWriter, r *http.Request) {
	var in struct{ User, Pass string }
	if !readBody(w, r, &in) {
		return
	}
	name := clean(in.User, 24)
	if in.Pass != password {
		fail(w, 401, "Wrong password")
		return
	}
	if name == "" {
		fail(w, 400, "Pick who you are first")
		return
	}
	tok := newToken()
	mu.Lock()
	st.IPs[clientIP(r)] = name
	st.Tokens[tok] = name
	saveLocked()
	mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieKey, Value: tok, Path: "/", MaxAge: 400 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	log.Printf("login: %s from %s", name, clientIP(r))
	writeJSON(w, 200, map[string]any{"user": name, "crew": crew, "lan": lanURLs()})
}

func logout(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	delete(st.IPs, clientIP(r))
	if c, err := r.Cookie(cookieKey); err == nil {
		delete(st.Tokens, c.Value)
	}
	saveLocked()
	mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieKey, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// authed wraps item handlers: runs with the lock held and the caller's name.
func authed(h func(w http.ResponseWriter, r *http.Request, user string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		u := userLocked(r)
		if u == "" {
			fail(w, 401, "Please sign in")
			return
		}
		h(w, r, u)
	}
}

func getItems(w http.ResponseWriter, r *http.Request, _ string) {
	if r.URL.Query().Get("since") == fmt.Sprint(st.Rev) {
		writeJSON(w, 200, map[string]any{"rev": st.Rev, "same": true})
		return
	}
	writeJSON(w, 200, listLocked())
}

func addItem(w http.ResponseWriter, r *http.Request, user string) {
	var in Item
	if !readBody(w, r, &in) {
		return
	}
	in.T = clean(in.T, 120)
	if in.T == "" {
		fail(w, 400, "Type a title first")
		return
	}
	if d := dupLocked(in.T, ""); d != nil {
		fail(w, 409, "Already on "+listName(d.L))
		return
	}
	if in.L != "next" {
		in.L = "watched"
	}
	if in.K != "show" {
		in.K = "movie"
	}
	in.Y = digits(in.Y)
	in.N = clean(in.N, 400)
	restore := in.ID != "" && findLocked(in.ID) == -1 // undo of a delete keeps its details
	if !restore {
		st.Seq++
		in.ID = fmt.Sprintf("m%d", st.Seq)
		in.By = user
		in.At = time.Now().Unix()
		in.R = map[string]int{}
		in.D = ""
		if in.L == "watched" {
			in.D = today()
		}
	}
	if in.R == nil {
		in.R = map[string]int{}
	}
	st.Items = append(st.Items, in)
	changedLocked()
	log.Printf("%s added %q", user, in.T)
	writeJSON(w, 200, listLocked())
}

func patchItem(w http.ResponseWriter, r *http.Request, user string) {
	i := findLocked(r.PathValue("id"))
	if i < 0 {
		fail(w, 404, "That title was removed")
		return
	}
	var in map[string]json.RawMessage
	if !readBody(w, r, &in) {
		return
	}
	it := &st.Items[i]
	str := func(k string) (string, bool) {
		raw, ok := in[k]
		if !ok {
			return "", false
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		return s, true
	}
	if v, ok := str("t"); ok {
		v = clean(v, 120)
		if v == "" {
			fail(w, 400, "Title can't be empty")
			return
		}
		if d := dupLocked(v, it.ID); d != nil {
			fail(w, 409, "Already on "+listName(d.L))
			return
		}
		it.T = v
	}
	if v, ok := str("y"); ok {
		it.Y = digits(v)
	}
	if v, ok := str("k"); ok && (v == "movie" || v == "show") {
		it.K = v
	}
	if v, ok := str("n"); ok {
		it.N = clean(v, 400)
	}
	if v, ok := str("d"); ok {
		if _, err := time.Parse("2006-01-02", v); err == nil || v == "" {
			it.D = v
		}
	}
	if v, ok := str("l"); ok && (v == "watched" || v == "next") && v != it.L {
		it.L = v
		if v == "watched" && it.D == "" {
			it.D = today()
		}
		if v == "next" {
			it.D = ""
		}
	}
	if raw, ok := in["rate"]; ok {
		var n int
		if json.Unmarshal(raw, &n) == nil && n >= 0 && n <= 5 {
			if n == 0 {
				delete(it.R, user)
			} else {
				it.R[user] = n
			}
		}
	}
	changedLocked()
	writeJSON(w, 200, listLocked())
}

func deleteItem(w http.ResponseWriter, r *http.Request, user string) {
	i := findLocked(r.PathValue("id"))
	if i >= 0 {
		log.Printf("%s removed %q", user, st.Items[i].T)
		st.Items = append(st.Items[:i], st.Items[i+1:]...)
		changedLocked()
	}
	writeJSON(w, 200, listLocked())
}

// ---------- app ----------

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func alreadyRunning() bool {
	c := http.Client{Timeout: 1500 * time.Millisecond}
	res, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", port))
	if err != nil {
		return false
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64))
	return string(b) == pingReply
}

func main() {
	background := flag.Bool("background", false, "start without opening the browser (used at Windows startup)")
	dirFlag := flag.String("data", "", "folder for data.json (default: %LOCALAPPDATA%\\DormMovieLog)")
	flag.Parse()

	local := fmt.Sprintf("http://localhost:%d", port)
	if alreadyRunning() {
		if !*background {
			openBrowser(local)
		}
		return
	}

	dataDir = *dirFlag
	if dataDir == "" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base, _ = os.UserConfigDir()
		}
		dataDir = filepath.Join(base, "DormMovieLog")
	}
	_ = os.MkdirAll(dataDir, 0o700)
	dataPath = filepath.Join(dataDir, "data.json")

	logPath := filepath.Join(dataDir, "server.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 1<<20 {
		_ = os.Remove(logPath)
	}
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(lf)
	}

	mu.Lock()
	load()
	mu.Unlock()

	sub, _ := fs.Sub(webFS, "web")
	page, _ := fs.ReadFile(sub, "index.html")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, pingReply) })
	mux.HandleFunc("GET /api/session", session)
	mux.HandleFunc("POST /api/login", login)
	mux.HandleFunc("POST /api/logout", logout)
	mux.HandleFunc("GET /api/items", authed(getItems))
	mux.HandleFunc("POST /api/items", authed(addItem))
	mux.HandleFunc("PATCH /api/items/{id}", authed(patchItem))
	mux.HandleFunc("DELETE /api/items/{id}", authed(deleteItem))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		log.Println("listen:", err)
		showMessage(appName, fmt.Sprintf("Couldn't start: port %d is being used by another program.\n\nClose that program and open Dorm Movie Log again.", port))
		os.Exit(1)
	}
	log.Printf("%s running on %s (friends: %v), data in %s", appName, local, lanURLs(), dataPath)
	if !*background {
		go func() { time.Sleep(400 * time.Millisecond); openBrowser(local) }()
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Println(srv.Serve(ln))
}
