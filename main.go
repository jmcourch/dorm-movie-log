// Dorm Movie Log — a tiny local web server for Jake, Liam and Owen's movie list.
// Runs on the laptop, stores everything in %LOCALAPPDATA%\DormMovieLog\data.json.
package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // posters can be GIFs
	"image/jpeg"
	_ "image/png" // or PNGs
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	appName   = "Dorm Movie Log"
	pingReply = "dorm-movie-log-ok"
	cookieKey = "dml_session"
)

// The password, the crew's names and whose laptop it is come from settings.txt (settings.go).

// port the site listens on: 8080, or another one (-port) for a dev build while the installed app runs
var port = 8080

type Item struct {
	ID string             `json:"id"`
	T  string             `json:"t"`  // title
	Y  string             `json:"y"`  // year
	K  string             `json:"k"`  // movie | show
	L  string             `json:"l"`  // watched | next
	R  map[string]float64 `json:"r"`  // ratings by person: 0.25 to 5 in quarters, shown as 10 stars in half stars (older lists have half and whole numbers)
	N  string             `json:"n"`  // notes
	D  string             `json:"d"`  // date watched, YYYY-MM-DD
	By string             `json:"by"` // who added it
	At int64              `json:"at"` // when added (unix)
	// poster image URL; "" = not looked up yet, "-" = none found
	P string `json:"p,omitempty"`
	// the copy of the poster kept on the laptop, in <data>/posters and served at /posters/<pf>;
	// "" = not saved yet (or p changed since), "-" = p isn't an image that can be saved
	PF string `json:"pf,omitempty"`
	// TMDB id ("movie/949", "tv/1396") when picked from smart search
	TM string `json:"tm,omitempty"`
	// genres for Crew Wrapped, comma-separated ("Crime,Drama"); "" = not looked up yet, "-" = none found.
	// Looked up from TMDB by the background worker, only while a TMDB key is set.
	G string `json:"g,omitempty"`
	// runtime in minutes (movies only), looked up with the genres
	RT int `json:"rt,omitempty"`
	// blurb: what it's about in a few sentences (TMDB's overview), looked up with the genres;
	// "" = not looked up yet, "-" = none found
	O string `json:"o,omitempty"`
	// TMDB users' score out of 10, one decimal, looked up with the genres; 0 = not looked up yet,
	// -1 = none (TMDB doesn't know it, or fewer than minVotes people rated it). Sorting by top rated
	// ranks a title nobody in the crew has rated by it.
	SC float64 `json:"sc,omitempty"`
}

type Store struct {
	Seq    int               `json:"seq"`
	Rev    int64             `json:"rev"`
	Items  []Item            `json:"items"`
	IPs    map[string]string `json:"ips"`    // remembered devices: IP -> name
	Tokens map[string]string `json:"tokens"` // browser cookies: token -> name
	// TMDB API key or read access token for smart search; never sent to browsers
	TMDB string `json:"tmdb,omitempty"`
	// let friends connect over Tailscale (see tailscale.go); turned on from the laptop
	TS bool `json:"ts,omitempty"`
	// who wants to watch (or passed on) what on the Discover tab: TMDB id -> votes (see discover.go)
	Wants map[string]*Want `json:"wants,omitempty"`
}

var (
	mu       sync.Mutex
	st       Store
	dataDir  string
	dataPath string
	// short hash of the page this build serves; every API answer carries it (X-Page-Version)
	// so pages still open from an older build reload themselves after an update
	pageVersion string
)

// ---------- storage ----------

// newStore is the list a new install starts with: empty, for the crew to fill in. It's only used when
// there's no data.json and nothing to recover one from (see load): a list that exists is never replaced.
func newStore() Store {
	return Store{Items: []Item{}, IPs: map[string]string{}, Tokens: map[string]string{}, Rev: 1}
}

func load() {
	b, err := os.ReadFile(dataPath)
	if errors.Is(err, os.ErrNotExist) {
		// A save cut off between its two renames (the app killed right then) leaves no data.json,
		// but the new copy is complete in .tmp and the one before in .bak: use those before
		// starting over with an empty list.
		for _, p := range []string{dataPath + ".tmp", dataPath + ".bak"} {
			if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &st) == nil && st.Rev > 0 {
				log.Printf("data.json missing, recovered from %s", filepath.Base(p))
				fix()
				saveLocked()
				return
			}
			st = Store{}
		}
		st = newStore()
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
	st = Store{} // nothing half-read from the damaged file mixes into the backup
	if b, err := os.ReadFile(dataPath + ".bak"); err == nil && json.Unmarshal(b, &st) == nil {
		fix()
		saveLocked()
		return
	}
	st = newStore() // the damaged file is kept as data.json.broken-*
	saveLocked()
}

func fix() {
	if st.Items == nil { // "items": null, or none at all
		st.Items = []Item{}
	}
	if st.IPs == nil {
		st.IPs = map[string]string{}
	}
	if st.Tokens == nil {
		st.Tokens = map[string]string{}
	}
	for i := range st.Items {
		if st.Items[i].R == nil {
			st.Items[i].R = map[string]float64{}
		}
	}
	for tm, w := range st.Wants {
		if w == nil || len(w.V) == 0 || !okTM(tm) {
			delete(st.Wants, tm)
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
	b, _ := json.Marshal(v)
	b = append(b, '\n')
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Page-Version", pageVersion)
	if g, ok := w.(*gzipWriter); ok && g.ok && len(b) >= gzipMin {
		var z bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
		zw.Write(b)
		zw.Close()
		b = z.Bytes()
		h.Set("Content-Encoding", "gzip")
		h.Set("Vary", "Accept-Encoding")
	}
	w.WriteHeader(code)
	w.Write(b)
}

// Answers of gzipMin bytes or more go out compressed to browsers that take gzip (all of them do): the list
// is about 20 KB as JSON and 8 KB compressed, which counts on busy campus Wi-Fi and over Tailscale.
// Short answers, like the poll's "nothing changed", aren't worth it.
const gzipMin = 1024

// gzipWriter carries whether the browser takes gzip to writeJSON.
type gzipWriter struct {
	http.ResponseWriter
	ok bool
}

func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func compressing(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&gzipWriter{w, takesGzip(r)}, r)
	})
}

// takesGzip reports whether the request's Accept-Encoding lists gzip (and doesn't refuse it with q=0).
func takesGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			q := strings.ReplaceAll(params, " ", "")
			return !strings.HasPrefix(q, "q=") || strings.Trim(q[2:], "0.") != ""
		}
	}
	return false
}

// servePage sends the page. Browsers keep it and check back on each visit (no-cache with an ETag): until the
// laptop is updated the answer is a tiny "not modified", and the page loads from the browser's copy.
// It's compressed once, at start (about 145 KB down to 45 KB).
func servePage(page []byte, version string) http.HandlerFunc {
	var z bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
	zw.Write(page)
	zw.Close()
	gz, tag := z.Bytes(), `W/"`+version+`"`
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", tag)
		h.Set("Vary", "Accept-Encoding")
		if etagMatch(r.Header.Get("If-None-Match"), tag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if takesGzip(r) {
			h.Set("Content-Encoding", "gzip")
			w.Write(gz)
			return
		}
		w.Write(page)
	}
}

// etagMatch reports whether an If-None-Match header names tag (the weak comparison that header uses).
func etagMatch(header, tag string) bool {
	tag = strings.TrimPrefix(tag, "W/")
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || t != "" && strings.TrimPrefix(t, "W/") == tag {
			return true
		}
	}
	return false
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	// Requiring a JSON content type means other websites open in someone's browser can't
	// post here behind their back (browsers won't send it cross-site without permission),
	// which matters because devices are also recognized by their network address.
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		fail(w, 415, "Bad request")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, 400, "Bad request")
		return false
	}
	return true
}

func listLocked() map[string]any {
	return map[string]any{"rev": st.Rev, "items": st.Items, "wants": wantsLocked()}
}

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

// dupLocked finds another item that is the same title: same TMDB id, or same name with
// the same year (a missing year counts as a match, so "Heat" and "Heat 1995" collide).
func dupLocked(title, year, tm, exceptID string) *Item {
	for i := range st.Items {
		x := &st.Items[i]
		if x.ID == exceptID {
			continue
		}
		if tm != "" && x.TM == tm {
			return x
		}
		if strings.EqualFold(x.T, title) && (year == "" || x.Y == "" || x.Y == year) {
			return x
		}
	}
	return nil
}

// okRestoreID accepts only ids this server could have handed out ("m1".."m<seq>"),
// so an undo can never collide with an id given to a future item.
func okRestoreID(id string) bool {
	var n int
	if _, err := fmt.Sscanf(id, "m%d", &n); err != nil || fmt.Sprintf("m%d", n) != id {
		return false
	}
	return n >= 1 && n <= st.Seq
}

func okTM(s string) bool {
	kind, id, _ := strings.Cut(s, "/")
	if (kind != "movie" && kind != "tv") || id == "" || len(id) > 10 {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ---------- posters ----------

// Posters come from TMDB when a key is set, else Wikipedia's search API (no key needed). A background worker fills in
// any item whose poster is "" and stores the image link, or "-" when nothing matched.

var (
	posterWake  = make(chan struct{}, 1) // something may need a poster
	posterRetry = make(chan struct{}, 1) // a new TMDB key: retry now instead of after the pause
)

func wakePosters() { signal(posterWake) }

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func okPoster(s string) bool {
	if len(s) > 500 {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

var posterClient = &http.Client{Timeout: 10 * time.Second}

// findPoster returns an artwork URL, or "" with a nil error when nothing matched.
// It uses TMDB when a key is set up, otherwise Wikipedia.
func findPoster(key, title, year, kind string) (string, error) {
	if key != "" {
		p, err := tmdbPoster(key, title, year, kind)
		if err != errBadKey {
			return p, err
		}
	}
	return wikiPoster(title, year, kind)
}

func wikiPoster(title, year, kind string) (string, error) {
	term := title
	if i := strings.Index(term, "("); i > 0 {
		term = term[:i] // "Chainsaw Man (the series)" -> "Chainsaw Man"
	}
	term = strings.TrimSpace(term)
	want := strings.ToLower(term)
	term = strings.TrimSpace(term + " " + year)
	if kind == "show" {
		term += " TV series"
	} else {
		term += " film"
	}
	q := url.Values{
		"action": {"query"}, "format": {"json"},
		"generator": {"search"}, "gsrsearch": {term}, "gsrlimit": {"5"},
		"prop": {"pageimages"}, "piprop": {"thumbnail"}, "pithumbsize": {"400"},
		"pilicense": {"any"}, // posters are non-free images, so ask for any license
	}
	req, _ := http.NewRequest("GET", "https://en.wikipedia.org/w/api.php?"+q.Encode(), nil)
	req.Header.Set("User-Agent", "DormMovieLog/1.0 (personal movie list app)")
	res, err := posterClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("wikipedia: %s", res.Status)
	}
	var out struct {
		Query struct {
			Pages map[string]struct {
				Title     string `json:"title"`
				Index     int    `json:"index"` // search rank, 1 = best
				Thumbnail struct {
					Source string `json:"source"`
				} `json:"thumbnail"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	// An article named after the title wins ("Heat (1995 film)" for "Heat"), then
	// one that starts with it, then plain search rank.
	best, bestScore := "", -1<<30
	for _, p := range out.Query.Pages {
		if p.Thumbnail.Source == "" {
			continue
		}
		name, suffix := strings.ToLower(p.Title), ""
		if i := strings.Index(name, " ("); i > 0 {
			name, suffix = name[:i], name[i:]
		}
		// "(soundtrack)", "(novel)", "(video game)" articles are not the movie or show itself.
		itself := suffix == "" || strings.Contains(suffix, "film") || strings.Contains(suffix, "series")
		score := -p.Index
		if itself && name == want {
			score += 100
		} else if itself && strings.HasPrefix(name, want) {
			score += 50
		}
		if score > bestScore {
			best, bestScore = p.Thumbnail.Source, score
		}
	}
	if u, err := url.Parse(best); err == nil && best != "" {
		u.RawQuery = "" // drop Wikipedia's tracking parameters
		best = u.String()
	}
	return best, nil
}

// ---------- posters kept on the laptop ----------

// Each poster is downloaded once and kept in <data>/posters, so pages load it from the laptop (over
// the Wi-Fi or Tailscale) instead of from Wikipedia or TMDB every time, and browsers keep it for a
// year. A poster wider than posterW is shrunk, and a big PNG becomes a JPEG. The file's name is a
// hash of the link, so a new link gets a new file and an item's pf always matches its p.

const posterW = 500

var errNotImage = errors.New("not a poster image")

func posterDir() string { return filepath.Join(dataDir, "posters") }

// posterBase is the name (without the extension) a poster link is kept under.
func posterBase(link string) string {
	s := sha256.Sum256([]byte(link))
	return hex.EncodeToString(s[:8])
}

var posterExts = []string{"jpg", "png", "gif", "webp"}

func okPosterFile(name string) bool {
	base, ext, _ := strings.Cut(name, ".")
	if len(base) != 16 || !slices.Contains(posterExts, ext) {
		return false
	}
	_, err := hex.DecodeString(base)
	return err == nil && strings.ToLower(base) == base
}

// keepPoster downloads a poster and keeps it, and returns its file's name. errNotImage means the link
// will never give a poster (gone, or not an image); any other error may pass (offline).
func keepPoster(link string) (string, error) {
	base := posterBase(link)
	for _, ext := range posterExts { // kept already (the same link on another title, or before a restart)
		if _, err := os.Stat(filepath.Join(posterDir(), base+"."+ext)); err == nil {
			return base + "." + ext, nil
		}
	}
	req, err := http.NewRequest("GET", link, nil)
	if err != nil {
		return "", errNotImage
	}
	req.Header.Set("User-Agent", "DormMovieLog/1.0 (personal movie list app)")
	res, err := posterClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 404 || res.StatusCode == 410 || res.StatusCode == 403 || res.StatusCode == 401:
		return "", errNotImage
	case res.StatusCode != 200:
		return "", fmt.Errorf("poster: %s", res.Status)
	}
	const most = 15 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return "", err
	}
	if len(b) > most {
		return "", errNotImage
	}
	ext, b := shrinkPoster(b)
	if ext == "" {
		return "", errNotImage
	}
	if err := os.MkdirAll(posterDir(), 0o755); err != nil {
		return "", err
	}
	name := base + "." + ext
	tmp := filepath.Join(posterDir(), name+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return "", err
	}
	return name, os.Rename(tmp, filepath.Join(posterDir(), name))
}

// shrinkPoster makes a downloaded poster small enough to send around quickly: it returns the
// extension to keep it under ("" when it isn't an image) and its bytes.
func shrinkPoster(b []byte) (string, []byte) {
	ext := map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/gif": "gif", "image/webp": "webp"}[http.DetectContentType(b)]
	if ext == "" {
		return "", nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	switch {
	case err != nil: // a kind Go can't read (WebP): kept as it is
		return ext, b
	case cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > 40_000_000: // far too big to be a poster
		return "", nil
	case cfg.Width <= posterW && len(b) <= 60<<10: // small enough already
		return ext, b
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return ext, b
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, shrink(img, posterW), &jpeg.Options{Quality: 85}) != nil {
		return ext, b
	}
	if cfg.Width <= posterW && out.Len() >= len(b) { // a plain JPEG wouldn't be any smaller
		return ext, b
	}
	return "jpg", out.Bytes()
}

// shrink scales an image down to at most w pixels wide, keeping its shape, each new pixel the
// average of the ones it covers. See-through parts come out black.
func shrink(src image.Image, w int) *image.RGBA {
	r := src.Bounds()
	sw, sh := r.Dx(), r.Dy()
	w = min(w, sw)
	h := max(1, sh*w/sw)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var cr, cg, cb, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, _ := src.At(r.Min.X+sx, r.Min.Y+sy).RGBA() // premultiplied: over black already
					cr, cg, cb, n = cr+uint64(pr), cg+uint64(pg), cb+uint64(pb), n+1
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(cr / n >> 8), uint8(cg / n >> 8), uint8(cb / n >> 8), 255})
		}
	}
	return dst
}

// tidyPosters removes kept posters that no title uses anymore (removed, or given another link). It
// runs once at start.
func tidyPosters() {
	keep := map[string]bool{}
	mu.Lock()
	for _, it := range st.Items {
		keep[it.PF] = true
	}
	mu.Unlock()
	files, _ := os.ReadDir(posterDir())
	for _, f := range files {
		if !keep[f.Name()] {
			os.Remove(filepath.Join(posterDir(), f.Name()))
		}
	}
}

// posterFile answers GET /posters/{name}: a poster kept on the laptop. Its name changes with its
// link, so browsers may keep it for a year.
func posterFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	mu.Lock()
	user := userLocked(r)
	mu.Unlock()
	if user == "" {
		fail(w, 401, "Please sign in")
		return
	}
	if !okPosterFile(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(posterDir(), name))
	if err != nil { // gone from the folder: the original for now, and keep it again
		link := ""
		mu.Lock()
		for i := range st.Items {
			if st.Items[i].PF == name {
				link, st.Items[i].PF = st.Items[i].P, ""
			}
		}
		if link != "" {
			changedLocked()
		}
		mu.Unlock()
		if link == "" {
			http.NotFound(w, r)
			return
		}
		wakePosters()
		http.Redirect(w, r, link, http.StatusFound)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, name, time.Time{}, f)
}

// ---------- TMDB (smart search) ----------

var errBadKey = errors.New("TMDB didn't accept the key")

var tmdbAPI = "https://api.themoviedb.org/3" // tests point it at a stand-in server

func tmdbGet(key, path string, q url.Values) (*http.Response, error) {
	if q == nil {
		q = url.Values{}
	}
	req, _ := http.NewRequest("GET", tmdbAPI+path, nil)
	if strings.HasPrefix(key, "eyJ") { // v4 read access token
		req.Header.Set("Authorization", "Bearer "+key)
	} else { // v3 API key
		q.Set("api_key", key)
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Accept", "application/json")
	return posterClient.Do(req)
}

type tmdbResult struct {
	ID        int    `json:"id"`
	MediaType string `json:"media_type"`
	Title     string `json:"title"`
	Name      string `json:"name"`
	Released  string `json:"release_date"`
	FirstAir  string `json:"first_air_date"`
	Poster    string `json:"poster_path"`
	Overview  string `json:"overview"`
	Adult     bool   `json:"adult"`
	Votes     int    `json:"vote_count"`
	// for the Discover tab's screen
	Backdrop string  `json:"backdrop_path"`
	GenreIDs []int   `json:"genre_ids"`
	Score    float64 `json:"vote_average"`
}

// Hit is one smart-search suggestion, in the same short field names as Item.
type Hit struct {
	T  string `json:"t"`
	Y  string `json:"y"`
	K  string `json:"k"`
	P  string `json:"p,omitempty"`
	TM string `json:"tm"`
}

func (r tmdbResult) hit(media string) Hit {
	h := Hit{T: r.Title, Y: r.Released, K: "movie"}
	if media == "tv" {
		h.T, h.Y, h.K = r.Name, r.FirstAir, "show"
	}
	if len(h.Y) > 4 {
		h.Y = h.Y[:4]
	}
	if r.Poster != "" {
		h.P = "https://image.tmdb.org/t/p/w342" + r.Poster
	}
	h.TM = fmt.Sprintf("%s/%d", media, r.ID)
	return h
}

func tmdbSearch(key, path string, q url.Values) ([]tmdbResult, error) {
	res, err := tmdbGet(key, path, q)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 401:
		return nil, errBadKey
	case res.StatusCode == 404: // recommendations for an id TMDB doesn't have
		return nil, nil
	case res.StatusCode != 200:
		return nil, fmt.Errorf("tmdb: %s", res.Status)
	}
	var out struct {
		Results []tmdbResult `json:"results"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&out)
	return out.Results, err
}

// tmdbMatch searches TMDB for a movie or show (with its year first, then without) and returns the
// first result that passes ok, or nil when none does.
func tmdbMatch(key, title, year, kind string, ok func(tmdbResult) bool) (*tmdbResult, error) {
	if i := strings.Index(title, "("); i > 0 {
		title = strings.TrimSpace(title[:i]) // "Chainsaw Man (the series)" -> "Chainsaw Man"
	}
	path, yearKey := "/search/movie", "year"
	if kind == "show" {
		path, yearKey = "/search/tv", "first_air_date_year"
	}
	for _, y := range []string{year, ""} {
		q := url.Values{"query": {title}, "include_adult": {"false"}}
		if y != "" {
			q.Set(yearKey, y)
		}
		rs, err := tmdbSearch(key, path, q)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			if ok(r) {
				return &r, nil
			}
		}
		if year == "" {
			break
		}
	}
	return nil, nil
}

func tmdbPoster(key, title, year, kind string) (string, error) {
	r, err := tmdbMatch(key, title, year, kind, func(r tmdbResult) bool { return r.Poster != "" })
	if err != nil || r == nil {
		return "", err
	}
	return "https://image.tmdb.org/t/p/w342" + r.Poster, nil
}

// titleInfo is what tmdbInfo finds out about a title (the zero value when TMDB doesn't know it).
type titleInfo struct {
	G  string  // genres, "Crime,Drama"
	RT int     // runtime in minutes, movies only
	O  string  // blurb
	SC float64 // TMDB users' score out of 10, one decimal; 0 when fewer than minVotes rated it
}

// minVotes is how many of TMDB's users must have rated a title before their score is used: a score
// from a handful of votes says little. The page uses the same number.
const minVotes = 20

// tmdbInfo looks up a title's genres, its blurb, TMDB users' score and, for a movie, its runtime:
// by its TMDB id when it was picked from smart search, else by searching for it the way
// tmdbPoster does.
func tmdbInfo(key string, it Item) (titleInfo, error) {
	var info titleInfo
	id, err := tmdbID(key, it)
	if err != nil || id == "" {
		return info, err
	}
	res, err := tmdbGet(key, "/"+id, url.Values{"language": {"en-US"}})
	if err != nil {
		return info, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 401:
		return info, errBadKey
	case res.StatusCode == 404:
		return info, nil
	case res.StatusCode != 200:
		return info, fmt.Errorf("tmdb: %s", res.Status)
	}
	var out struct {
		Runtime     int     `json:"runtime"`
		Overview    string  `json:"overview"`
		VoteAverage float64 `json:"vote_average"`
		VoteCount   int     `json:"vote_count"`
		Genres      []struct {
			Name string `json:"name"`
		} `json:"genres"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&out); err != nil {
		return info, err
	}
	var names []string
	for _, g := range out.Genres {
		if n := clean(strings.ReplaceAll(g.Name, ",", " "), 40); n != "" && len(names) < 8 {
			names = append(names, n)
		}
	}
	info.G, info.O = strings.Join(names, ","), shortBlurb(out.Overview, 600)
	if strings.HasPrefix(id, "movie/") && out.Runtime > 0 && out.Runtime < 1000 {
		info.RT = out.Runtime
	}
	if out.VoteCount >= minVotes && out.VoteAverage > 0 && out.VoteAverage <= 10 {
		info.SC = math.Round(out.VoteAverage*10) / 10
	}
	return info, nil
}

// shortBlurb tidies an overview into one paragraph of at most max characters, cut between words.
func shortBlurb(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	s = string(r[:max])
	if i := strings.LastIndexByte(s, ' '); i > len(s)/2 {
		s = s[:i]
	}
	return strings.TrimRight(s, " ,;:-–—") + "…"
}

// tmdbID is a title's TMDB id ("movie/949"): the one picked in smart search, else the best search
// match, or "" when TMDB doesn't know it.
func tmdbID(key string, it Item) (string, error) {
	if it.TM != "" {
		return it.TM, nil
	}
	r, err := tmdbMatch(key, it.T, it.Y, it.K, func(tmdbResult) bool { return true })
	if err != nil || r == nil {
		return "", err
	}
	media := "movie"
	if it.K == "show" {
		media = "tv"
	}
	return fmt.Sprintf("%s/%d", media, r.ID), nil
}

// ---------- trailers and where to watch ----------

// watchRegion is the country whose streaming services are listed (the crew is in the US).
const watchRegion = "US"

// Provider is one streaming service, with its logo.
type Provider struct {
	N    string `json:"n"`
	Logo string `json:"logo,omitempty"`
}

// Actor is one of a title's main actors, with the part they play and a headshot.
type Actor struct {
	ID  int    `json:"id"` // TMDB person id, for their page on themoviedb.org
	N   string `json:"n"`
	C   string `json:"c,omitempty"` // character
	Img string `json:"img,omitempty"`
}

// Extras is what the details window shows besides the list's own data: a YouTube trailer, where
// the title is streaming, renting or free in watchRegion, its main actors, and how TMDB's users
// rate it. Link is TMDB's where-to-watch page, which links on to each service. TM is the TMDB id
// the answer is for (the page links a movie to Letterboxd with it). Discover's screen also shows
// its tagline, its runtime (or seasons) and its title as drawn for the poster (Art).
type Extras struct {
	TM      string     `json:"tm,omitempty"`
	Trailer string     `json:"trailer,omitempty"` // YouTube video id
	TName   string     `json:"tname,omitempty"`
	Score   float64    `json:"score,omitempty"` // TMDB users' average, out of 10
	Votes   int        `json:"votes,omitempty"` // how many of them voted
	Link    string     `json:"link,omitempty"`
	Stream  []Provider `json:"stream"`
	Free    []Provider `json:"free"`
	Rent    []Provider `json:"rent"` // to rent or buy
	Cast    []Actor    `json:"cast"`
	Tag     string     `json:"tag,omitempty"`
	RT      int        `json:"rt,omitempty"`      // minutes, movies only
	Seasons int        `json:"seasons,omitempty"` // shows only
	Art     string     `json:"art,omitempty"`
}

func noExtras() Extras {
	return Extras{Stream: []Provider{}, Free: []Provider{}, Rent: []Provider{}, Cast: []Actor{}}
}

// tmdbImg makes a TMDB image path ("/abc.jpg") into a link at the given size, or "" for a path
// that doesn't look like one.
func tmdbImg(size, path string) string {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, `"'<> ?#\`) {
		return ""
	}
	return "https://image.tmdb.org/t/p/" + size + path
}

// okYouTubeID accepts a YouTube video id: 11 letters, digits, - or _.
func okYouTubeID(s string) bool {
	if len(s) != 11 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// tmdbExtras looks up the trailer, the services, the cast and the users' score for a TMDB id ("movie/949",
// "tv/1396"), in one request. An id TMDB doesn't have gets no extras.
func tmdbExtras(key, id string) (x Extras, err error) {
	type service struct {
		Name string `json:"provider_name"`
		Logo string `json:"logo_path"`
	}
	type actor struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Char     string `json:"character"`
		Photo    string `json:"profile_path"`
		Order    int    `json:"order"`
		Episodes int    `json:"total_episode_count"` // a show's cast over all its seasons
		Roles    []struct {
			Char     string `json:"character"`
			Episodes int    `json:"episode_count"`
		} `json:"roles"`
	}
	type castList struct {
		Cast []actor `json:"cast"`
	}
	var d struct {
		VoteAverage float64  `json:"vote_average"`
		VoteCount   int      `json:"vote_count"`
		Tagline     string   `json:"tagline"`
		Runtime     int      `json:"runtime"`
		Seasons     int      `json:"number_of_seasons"`
		Credits     castList `json:"credits"`
		Shows       castList `json:"aggregate_credits"`
		Videos      struct {
			Results []struct {
				Key, Name, Site, Type string
				Official              bool
			} `json:"results"`
		} `json:"videos"`
		Where struct {
			Results map[string]struct {
				Link                           string
				Flatrate, Free, Ads, Rent, Buy []service
			} `json:"results"`
		} `json:"watch/providers"`
		Images struct {
			Logos []struct {
				Path string `json:"file_path"`
			} `json:"logos"`
		} `json:"images"`
	}
	x = noExtras()
	// a show's main actors are the ones in the most episodes (its plain credits are only the latest season's)
	credits := "credits"
	if strings.HasPrefix(id, "tv/") {
		credits = "aggregate_credits"
	}
	res, err := tmdbGet(key, "/"+id, url.Values{
		"language":               {"en-US"},
		"include_video_language": {"en,null"},
		"include_image_language": {"en"},
		"append_to_response":     {"videos,watch/providers," + credits + ",images"},
	})
	if err != nil {
		return x, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 401:
		return x, errBadKey
	case res.StatusCode == 404:
		return x, nil
	case res.StatusCode != 200:
		return x, fmt.Errorf("tmdb: %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 6<<20)).Decode(&d); err != nil { // a long-running show's cast and pictures add up
		return x, err
	}
	x.TM, x.Tag = id, shortBlurb(d.Tagline, 160)
	if strings.HasPrefix(id, "tv/") {
		x.Seasons = min(max(d.Seasons, 0), 100)
	} else if d.Runtime > 0 && d.Runtime < 1000 {
		x.RT = d.Runtime
	}
	for _, l := range d.Images.Logos { // TMDB's best liked comes first; an SVG isn't served in this size
		if strings.HasSuffix(l.Path, ".png") {
			x.Art = tmdbImg("w500", l.Path)
			break
		}
	}
	if d.VoteCount > 0 && d.VoteAverage > 0 && d.VoteAverage <= 10 {
		x.Score, x.Votes = math.Round(d.VoteAverage*10)/10, d.VoteCount
	}
	best := 0 // an official trailer beats a trailer beats an official teaser beats a teaser
	for _, v := range d.Videos.Results {
		score := map[string]int{"Trailer": 3, "Teaser": 1}[v.Type]
		if v.Official && score > 0 {
			score++
		}
		if v.Site == "YouTube" && okYouTubeID(v.Key) && score > best {
			x.Trailer, x.TName, best = v.Key, clean(v.Name, 100), score
		}
	}
	here := d.Where.Results[watchRegion]
	if u, err := url.Parse(here.Link); err == nil && u.Scheme == "https" && (u.Host == "www.themoviedb.org" || u.Host == "themoviedb.org") {
		x.Link = here.Link
	}
	seen := map[string]bool{}
	add := func(to *[]Provider, from ...[]service) { // each service once, in TMDB's order, at most 8 a row
		for _, list := range from {
			for _, s := range list {
				n := clean(s.Name, 60)
				if n == "" || seen[n] || len(*to) == 8 {
					continue
				}
				seen[n] = true
				*to = append(*to, Provider{N: n, Logo: tmdbImg("w92", s.Logo)})
			}
		}
	}
	add(&x.Stream, here.Flatrate)
	add(&x.Free, here.Free, here.Ads)
	add(&x.Rent, here.Rent, here.Buy)
	cast := d.Credits.Cast
	if len(d.Shows.Cast) > 0 {
		cast = d.Shows.Cast
		for i := range cast { // the part they played in the most episodes
			most := -1
			for _, r := range cast[i].Roles {
				if r.Episodes > most {
					cast[i].Char, most = r.Char, r.Episodes
				}
			}
		}
	}
	slices.SortStableFunc(cast, func(a, b actor) int { return cmp.Or(b.Episodes-a.Episodes, a.Order-b.Order) })
	for _, a := range cast {
		if n := clean(a.Name, 60); n != "" && len(x.Cast) < 8 {
			x.Cast = append(x.Cast, Actor{ID: a.ID, N: n, C: clean(a.Char, 60), Img: tmdbImg("w185", a.Photo)})
		}
	}
	return x, nil
}

// Extras change slowly, so they're kept for a while: opening the same title again doesn't ask TMDB.
var (
	exMu    sync.Mutex
	exCache = map[string]exEntry{} // the item's TMDB id, or "?kind|title|year" -> answer
)

type exEntry struct {
	x  Extras
	at time.Time
}

// lookKey is what a title's TMDB answers are kept under: its TMDB id, or its kind, name and year.
func lookKey(it Item) string {
	if it.TM != "" {
		return it.TM
	}
	return "?" + it.K + "|" + strings.ToLower(it.T) + "|" + it.Y
}

// extrasFor finds a title's extras, from the cache when they're fresh (12 hours).
func extrasFor(key string, it Item) (Extras, error) {
	look := lookKey(it)
	exMu.Lock()
	e, ok := exCache[look]
	exMu.Unlock()
	if ok && time.Since(e.at) < 12*time.Hour {
		return e.x, nil
	}
	x := noExtras()
	id, err := tmdbID(key, it)
	if err == nil && id != "" {
		x, err = tmdbExtras(key, id)
	}
	if err != nil {
		return Extras{}, err
	}
	exMu.Lock()
	if len(exCache) >= 300 { // a laptop that runs for weeks doesn't collect these forever
		clear(exCache)
	}
	exCache[look] = exEntry{x: x, at: time.Now()}
	exMu.Unlock()
	return x, nil
}

// extras answers GET /api/items/{id}/extras when someone opens a title. It goes online, so the lock
// is held only to read the item.
func extras(w http.ResponseWriter, r *http.Request) {
	_, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	mu.Lock()
	i := findLocked(r.PathValue("id"))
	var it Item
	if i >= 0 {
		it = st.Items[i]
	}
	mu.Unlock()
	if i < 0 {
		fail(w, 404, "That title was removed")
		return
	}
	sendExtras(w, key, it)
}

// extrasByTM answers GET /api/extras?tm=movie/949, for a title that isn't on the list (a pick in
// More like this).
func extrasByTM(w http.ResponseWriter, r *http.Request) {
	_, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	tm := r.URL.Query().Get("tm")
	if !okTM(tm) {
		fail(w, 400, "That isn't a title TMDB knows")
		return
	}
	sendExtras(w, key, Item{TM: tm})
}

func sendExtras(w http.ResponseWriter, key string, it Item) {
	if key == "" {
		writeJSON(w, 200, map[string]any{"ready": false})
		return
	}
	x, err := extrasFor(key, it)
	if err != nil {
		log.Println("extras:", err)
		failTMDB(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ready": true, "region": watchRegion, "x": x})
}

// failTMDB tells the page why a TMDB lookup didn't work.
func failTMDB(w http.ResponseWriter, err error) {
	if errors.Is(err, errBadKey) {
		fail(w, 502, "TMDB no longer accepts the laptop's key")
		return
	}
	fail(w, 502, "Couldn't reach TMDB right now")
}

// ---------- more like this ----------

// More like this suggests titles like the crew's favorites (watched, rated 3½ stars or more on
// average) that aren't on the list yet, from TMDB's recommendations for each favorite. A title
// recommended for several favorites, or near the top for a well-loved one, comes first.

// Pick is one suggestion: the title, what it's about, and which favorites it's like. The Discover
// tab shows the same ones, with their backdrop, genres and TMDB users' score.
type Pick struct {
	Hit
	O   string   `json:"o,omitempty"`
	Why []string `json:"why"`         // ids of the crew's titles it's like, the closest first (at most 2)
	B   string   `json:"b,omitempty"` // a wide still from it
	G   string   `json:"g,omitempty"`
	SC  float64  `json:"sc,omitempty"` // out of 10, one decimal
}

const (
	pickFavs = 8  // favorites asked about
	pickMax  = 20 // suggestions sent; the page shows the ones that still aren't on the list
)

var (
	recMu    sync.Mutex
	recCache = map[string]recEntry{} // a favorite's lookKey -> its TMDB id and recommendations, or a discover search -> what it found
)

type recEntry struct {
	id   string
	recs []tmdbResult
	at   time.Time
}

// recsFor finds TMDB's recommendations for a title, kept for 12 hours like the extras.
func recsFor(key string, it Item) (id string, recs []tmdbResult, err error) {
	look := lookKey(it)
	recMu.Lock()
	e, ok := recCache[look]
	recMu.Unlock()
	if ok && time.Since(e.at) < 12*time.Hour {
		return e.id, e.recs, nil
	}
	id, err = tmdbID(key, it)
	if err == nil && id != "" {
		recs, err = tmdbSearch(key, "/"+id+"/recommendations", url.Values{"language": {"en-US"}})
	}
	if err != nil {
		return "", nil, err
	}
	keepRecs(look, recEntry{id: id, recs: recs, at: time.Now()})
	return id, recs, nil
}

// keepRecs keeps an answer from TMDB (a laptop that runs for weeks doesn't collect them forever).
func keepRecs(look string, e recEntry) {
	recMu.Lock()
	defer recMu.Unlock()
	if len(recCache) >= 400 {
		clear(recCache)
	}
	recCache[look] = e
}

// fav is a title somebody loved, and how much it counts: 3½ stars a little, 5 stars four times as much.
type fav struct {
	it Item
	w  float64
	n  int // how many people rated it
}

// favsLocked lists the crew's favorites, or with a name that person's own, the best loved first (then
// the most rated, then the most recent).
func favsLocked(who string) []fav {
	var favs []fav
	for _, it := range st.Items {
		sum, n := 0.0, 0
		for name, v := range it.R {
			if v > 0 && (who == "" || name == who) {
				sum, n = sum+v, n+1
			}
		}
		if it.L == "watched" && n > 0 && sum/float64(n) >= 3.5 {
			favs = append(favs, fav{it, sum/float64(n) - 3, n})
		}
	}
	slices.SortStableFunc(favs, func(a, b fav) int {
		return cmp.Or(cmp.Compare(b.w, a.w), b.n-a.n, strings.Compare(b.it.D, a.it.D), cmp.Compare(b.it.At, a.it.At))
	})
	return favs
}

// cand is a title on its way to being suggested.
type cand struct {
	p     Pick
	score float64
	from  map[string]float64 // favorite's id -> what it added to the score
}

// okResult reports whether a TMDB result can be suggested: out already, with a poster, not for adults
// only, and seen by enough people that it isn't an obscure one.
func okResult(r tmdbResult, media string, minVotes int) bool {
	date := r.Released
	if media == "tv" {
		date = r.FirstAir
	}
	return (media == "movie" || media == "tv") && !r.Adult && r.Poster != "" && r.Votes >= minVotes &&
		date != "" && date <= today() && clean(r.hit(media).T, 120) != ""
}

func (r tmdbResult) pick(media string) Pick {
	p := Pick{Hit: r.hit(media), O: shortBlurb(r.Overview, 600), B: tmdbImg("w1280", r.Backdrop), G: genreNames(r.GenreIDs)}
	p.T = clean(p.T, 120)
	if r.Votes >= minVotes && r.Score > 0 && r.Score <= 10 {
		p.SC = math.Round(r.Score*10) / 10
	}
	return p
}

// suggest merges TMDB's recommendations for each favorite, in the order TMDB first listed them. It
// goes online (unless they're still cached), and only fails when there's nothing to show for it or
// the key stopped working.
func suggest(key string, favs []fav) ([]*cand, error) {
	type answer struct {
		media string
		recs  []tmdbResult
		err   error
	}
	got := make([]answer, len(favs))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4) // a few at a time
	for i, f := range favs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			id, recs, err := recsFor(key, f.it)
			media, _, _ := strings.Cut(id, "/")
			got[i] = answer{media, recs, err}
		})
	}
	wg.Wait()

	cands := map[string]*cand{}
	var list []*cand
	var failed error
	for i, a := range got {
		if a.err != nil {
			if failed == nil || errors.Is(a.err, errBadKey) {
				failed = a.err
			}
			continue
		}
		for rank, r := range a.recs {
			media := r.MediaType
			if media != "movie" && media != "tv" {
				media = a.media
			}
			votes := 500
			if media == "tv" { // shows get fewer
				votes = 150
			}
			if !okResult(r, media, votes) {
				continue
			}
			p := r.pick(media)
			c := cands[p.TM]
			if c == nil {
				c = &cand{p: p, from: map[string]float64{}}
				cands[p.TM] = c
				list = append(list, c)
			}
			s := favs[i].w * (1 - float64(rank)/25) // TMDB lists the closest first
			c.score += s
			c.from[favs[i].it.ID] += s
		}
	}
	if failed != nil && (len(list) == 0 || errors.Is(failed, errBadKey)) {
		return nil, failed
	}
	for _, c := range list {
		why := make([]string, 0, len(c.from))
		for id := range c.from {
			why = append(why, id)
		}
		slices.SortFunc(why, func(a, b string) int { return cmp.Or(cmp.Compare(c.from[b], c.from[a]), strings.Compare(a, b)) })
		c.p.Why = why[:min(len(why), 2)]
	}
	return list, nil
}

// spread puts the best first, but each favorite gets its turn: every pick already like the same
// favorite makes the next one count a quarter less, so two well-loved titles don't fill the whole row.
func spread(list []*cand, most int) []Pick {
	out := []Pick{}
	used := map[string]int{}
	list = slices.Clone(list)
	for len(out) < most && len(list) > 0 {
		best, bestScore := 0, -1.0
		for i, c := range list {
			if s := c.score * math.Pow(0.75, float64(used[c.p.Why[0]])); s > bestScore {
				best, bestScore = i, s
			}
		}
		c := list[best]
		used[c.p.Why[0]]++
		out = append(out, c.p)
		list = slices.Delete(list, best, best+1)
	}
	return out
}

// picks answers GET /api/picks. It goes online, so the lock is held only to read the list and,
// at the end, to leave out what's on it.
func picks(w http.ResponseWriter, r *http.Request) {
	_, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	if key == "" {
		writeJSON(w, 200, map[string]any{"ready": false})
		return
	}
	mu.Lock()
	favs := favsLocked("")
	mu.Unlock()
	favs = favs[:min(len(favs), pickFavs)]
	list, err := suggest(key, favs)
	if err != nil {
		log.Println("picks:", err)
		failTMDB(w, err)
		return
	}
	mu.Lock()
	list = slices.DeleteFunc(list, func(c *cand) bool { return dupLocked(c.p.T, c.p.Y, c.p.TM, "") != nil })
	mu.Unlock()
	writeJSON(w, 200, map[string]any{"ready": true, "picks": spread(list, pickMax), "favs": len(favs)})
}

// posterWorker fills in posters and keeps a copy of each on the laptop, then (while a TMDB key is
// set) looks up genres, runtimes, blurbs and scores, one title at a time. With nothing to look up it waits for posterWake, so it costs nothing while the
// list is done.
func posterWorker() {
	pause := 2 * time.Minute
	badKey := "" // a TMDB key that stopped working: no genre lookups with it until a new one is saved
	for {
		mu.Lock()
		var it Item
		key := tmdbKeyLocked()
		job := ""
		for _, x := range st.Items {
			if x.P == "" {
				it, job = x, "poster"
				break
			}
		}
		for _, x := range st.Items {
			if job != "" {
				break
			}
			if x.PF == "" && okPoster(x.P) {
				it, job = x, "save"
			}
		}
		if job == "" && key != "" && key != badKey {
			for _, x := range st.Items {
				if needsInfo(x) {
					it, job = x, "info"
					break
				}
			}
		}
		mu.Unlock()
		if job == "" {
			<-posterWake
			continue
		}
		var (
			p, f string
			info titleInfo
			err  error
		)
		if job == "poster" {
			p, err = findPoster(key, it.T, it.Y, it.K)
		} else if job == "save" {
			if f, err = keepPoster(it.P); errors.Is(err, errNotImage) {
				f, err = "-", nil // the page keeps loading it from its link
			}
		} else if info, err = tmdbInfo(key, it); err == errBadKey {
			log.Println("genre lookup: TMDB no longer accepts the key")
			badKey = key
			continue
		}
		if err != nil { // offline or rate-limited: wait, longer each time (edits don't cut this short)
			log.Printf("%s lookup: %v", job, err)
			select {
			case <-posterRetry:
			case <-time.After(pause):
			}
			pause = min(pause*2, 32*time.Minute)
			continue
		}
		pause = 2 * time.Minute
		mu.Lock()
		if i := findLocked(it.ID); i >= 0 {
			x := &st.Items[i]
			same := x.T == it.T && x.Y == it.Y && x.K == it.K
			if job == "poster" && same && x.P == "" {
				x.P = cmp.Or(p, "-")
				changedLocked()
			}
			if job == "save" && x.P == it.P && x.PF == "" {
				x.PF = f
				changedLocked()
			}
			if job == "info" && same && x.TM == it.TM && needsInfo(*x) {
				x.G, x.RT, x.O, x.SC = cmp.Or(info.G, "-"), info.RT, cmp.Or(info.O, "-"), cmp.Or(info.SC, -1)
				changedLocked()
			}
		}
		mu.Unlock()
		if key != "" || job == "save" {
			time.Sleep(300 * time.Millisecond)
		} else {
			time.Sleep(3 * time.Second) // Wikipedia rate-limits faster lookups
		}
	}
}

// needsInfo reports whether a title's genres, blurb or score haven't been looked up yet (titles
// saved before scores were kept get them on the next pass).
func needsInfo(x Item) bool { return x.G == "" || x.O == "" || x.SC == 0 }

// ---------- handlers ----------

// sessionInfo is what the page needs to know about the server and this device.
func sessionInfo(r *http.Request, user string) map[string]any {
	mu.Lock()
	search := tmdbKeyLocked() != ""
	mu.Unlock()
	set := settings()
	return map[string]any{"user": user, "crew": set.Crew, "owner": set.Owner, "lan": lanURLs(), "ts": tsURLs(), "search": search, "local": clientIP(r) == "127.0.0.1"}
}

func session(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	u := userLocked(r)
	mu.Unlock()
	writeJSON(w, 200, sessionInfo(r, u))
}

// signedIn checks the caller without holding the lock afterwards (for handlers that go online).
func signedIn(w http.ResponseWriter, r *http.Request) (user, key string, ok bool) {
	mu.Lock()
	user, key = userLocked(r), tmdbKeyLocked()
	mu.Unlock()
	if user == "" {
		fail(w, 401, "Please sign in")
		return "", "", false
	}
	return user, key, true
}

func search(w http.ResponseWriter, r *http.Request) {
	_, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	if key == "" {
		writeJSON(w, 200, map[string]any{"ready": false})
		return
	}
	q := clean(r.URL.Query().Get("q"), 100)
	hits := []Hit{}
	if len([]rune(q)) >= 2 {
		rs, err := tmdbSearch(key, "/search/multi", url.Values{"query": {q}, "include_adult": {"false"}, "language": {"en-US"}})
		if err != nil {
			log.Println("search:", err)
			fail(w, 502, "Search isn't working right now. Press Enter to add what you typed.")
			return
		}
		for _, x := range rs {
			if x.MediaType == "movie" || x.MediaType == "tv" {
				if h := x.hit(x.MediaType); h.T != "" {
					hits = append(hits, h)
				}
			}
			if len(hits) == 8 {
				break
			}
		}
	}
	writeJSON(w, 200, map[string]any{"ready": true, "results": hits})
}

// laptopOnly allows settings that only the laptop itself may change (signed in, from 127.0.0.1).
func laptopOnly(w http.ResponseWriter, r *http.Request) bool {
	if _, _, ok := signedIn(w, r); !ok {
		return false
	}
	if clientIP(r) != "127.0.0.1" {
		fail(w, 403, "Set this up on "+laptopName()+" itself")
		return false
	}
	return true
}

// setTMDB saves the smart search key. Only allowed from the laptop itself.
func setTMDB(w http.ResponseWriter, r *http.Request) {
	if !laptopOnly(w, r) {
		return
	}
	if settings().TMDB != "" {
		fail(w, 400, "The TMDB key is set in settings.txt, so change it there: Edit settings, at the bottom of the page.")
		return
	}
	var in struct{ Key string }
	if !readBody(w, r, &in) {
		return
	}
	key := strings.TrimSpace(in.Key)
	if key == "" || len(key) > 400 {
		fail(w, 400, "Paste your TMDB key first")
		return
	}
	res, err := tmdbGet(key, "/configuration", nil)
	if err != nil {
		fail(w, 502, "Couldn't reach TMDB. Check the laptop's internet connection.")
		return
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		fail(w, 400, "TMDB didn't accept that key. Copy it again from themoviedb.org → Settings → API.")
		return
	}
	mu.Lock()
	st.TMDB = key
	saveLocked()
	mu.Unlock()
	wakePosters()
	signal(posterRetry)
	log.Println("smart search key saved")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func login(w http.ResponseWriter, r *http.Request) {
	var in struct{ User, Pass string }
	if !readBody(w, r, &in) {
		return
	}
	name := clean(in.User, 24)
	if subtle.ConstantTimeCompare([]byte(in.Pass), []byte(settings().Password)) != 1 {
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
	writeJSON(w, 200, sessionInfo(r, name))
}

func logout(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	if u := userLocked(r); u != "" { // gone now (back on their next check if another device of theirs has it open)
		delete(seenAt, u)
		delete(busyAt, u)
	}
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

func getItems(w http.ResponseWriter, r *http.Request, user string) {
	now := time.Now()
	seenAt[user] = now
	if r.URL.Query().Get("idle") == "" {
		busyAt[user] = now
	}
	on := onlineLocked(now)
	if r.URL.Query().Get("since") == fmt.Sprint(st.Rev) {
		writeJSON(w, 200, map[string]any{"rev": st.Rev, "same": true, "on": on})
		return
	}
	list := listLocked()
	list["on"] = on
	writeJSON(w, 200, list)
}

// Who's online: every open page asks for changes (every 5 s, every 30 s once nobody has touched it for a
// minute, not at all while it's hidden), so those checks say who has the site open. Kept in memory only,
// and there's nothing to keep up while nobody's connected.
var (
	seenAt = map[string]time.Time{} // name -> their last check, from any of their devices
	busyAt = map[string]time.Time{} // name -> their last check from a page in use (not idle)
)

const (
	onlineFor = 75 * time.Second // an idle page checks every 30 s, so this allows for one missed check
	busyFor   = 20 * time.Second // a page in use checks every 5 s
)

// Presence is someone with the site open; Away when their page has been idle for a minute.
type Presence struct {
	N    string `json:"n"`
	Away bool   `json:"away,omitempty"`
}

// onlineLocked lists who has the site open: the crew in settings.txt's order, then anyone else by name.
func onlineLocked(now time.Time) []Presence {
	out := []Presence{}
	for n, t := range seenAt {
		if now.Sub(t) > onlineFor {
			delete(seenAt, n)
			delete(busyAt, n)
			continue
		}
		out = append(out, Presence{N: n, Away: now.Sub(busyAt[n]) > busyFor})
	}
	crew := settings().Crew
	rank := func(n string) int {
		if i := slices.Index(crew, n); i >= 0 {
			return i
		}
		return len(crew)
	}
	slices.SortFunc(out, func(a, b Presence) int { return cmp.Or(cmp.Compare(rank(a.N), rank(b.N)), strings.Compare(a.N, b.N)) })
	return out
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
	in.Y = digits(in.Y)
	if !okTM(in.TM) {
		in.TM = ""
	}
	if d := dupLocked(in.T, in.Y, in.TM, ""); d != nil {
		fail(w, 409, "Already on "+listName(d.L))
		return
	}
	if in.L != "next" {
		in.L = "watched"
	}
	if in.K != "show" {
		in.K = "movie"
	}
	in.N = clean(in.N, 400)
	if in.P != "-" && !okPoster(in.P) { // a smart-search pick brings its poster along
		in.P = ""
	}
	// genres, runtime, blurb and score are looked up by the server, never taken from a browser, and
	// the laptop keeps its own copy of the poster (one it kept before is found again)
	in.G, in.RT, in.O, in.SC, in.PF = "", 0, "", 0, ""
	restore := okRestoreID(in.ID) && findLocked(in.ID) == -1 // undo of a delete keeps its details
	if restore {
		ratings := map[string]float64{}
		for who, n := range in.R {
			if who = clean(who, 24); who != "" && okRating(n) {
				ratings[who] = n
			}
		}
		in.R = ratings
		in.By = clean(in.By, 24)
		if _, err := time.Parse("2006-01-02", in.D); err != nil {
			in.D = ""
		}
	} else {
		st.Seq++
		in.ID = fmt.Sprintf("m%d", st.Seq)
		in.By = user
		in.At = time.Now().Unix()
		in.R = map[string]float64{}
		in.D = ""
		if in.L == "watched" {
			in.D = today()
		}
	}
	if in.R == nil {
		in.R = map[string]float64{}
	}
	st.Items = append(st.Items, in)
	delete(st.Wants, in.TM) // it's on the list now, so the vote on it is settled
	changedLocked()
	wakePosters()
	log.Printf("%s added %q", user, in.T)
	writeJSON(w, 200, listLocked())
}

// okRating accepts a rating from 0.25 to 5 in quarters: the page shows it as half a star to
// 10 stars, in half stars (3.75 is 7½ stars). Older half and whole stars are quarters too.
func okRating(n float64) bool {
	return n >= 0.25 && n <= 5 && n*4 == float64(int(n*4))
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
	oldP := it.P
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
	poster, setPoster := str("p")
	poster = strings.TrimSpace(poster)
	if setPoster && poster != "" && !okPoster(poster) {
		fail(w, 400, "Poster needs to be an image link starting with http")
		return
	}
	before := it.T + "|" + it.Y + "|" + it.K
	if v, ok := str("t"); ok {
		v = clean(v, 120)
		if v == "" {
			fail(w, 400, "Title can't be empty")
			return
		}
		if d := dupLocked(v, it.Y, "", it.ID); d != nil {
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
	if before != it.T+"|"+it.Y+"|"+it.K {
		it.P = ""                               // title, year or kind changed: look the poster up again
		it.TM = ""                              // and it's no longer the exact TMDB pick
		it.G, it.RT, it.O, it.SC = "", 0, "", 0 // and its genres, runtime, blurb and score may be different
	}
	if setPoster {
		it.P = poster // "" searches again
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
		var n float64
		if json.Unmarshal(raw, &n) == nil && (n == 0 || okRating(n)) {
			if n == 0 {
				delete(it.R, user)
			} else {
				it.R[user] = n
			}
		}
	}
	if it.P != oldP {
		it.PF = "" // a new poster: keep a copy of that one instead
	}
	changedLocked()
	if it.P == "" || it.PF == "" || needsInfo(*it) {
		wakePosters()
	}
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
	normalPriority(cmd) // not the app's own low priority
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
	flag.IntVar(&port, "port", port, "port to listen on (a dev build uses another while the installed app holds 8080)")
	edit := flag.Bool("settings", false, "open settings.txt (password, names, TMDB key) in Notepad, then quit")
	flag.Parse()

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
	if *edit { // "Dorm Movie Log settings" in the Start menu
		ensureSettings()
		if err := openInEditor(settingsPath()); err != nil {
			showMessage(appName, "Couldn't open Notepad. The settings are in "+settingsPath())
		}
		return
	}

	local := fmt.Sprintf("http://localhost:%d", port)
	if alreadyRunning() {
		if !*background {
			openBrowser(local)
		}
		return
	}

	logPath := filepath.Join(dataDir, "server.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 1<<20 {
		_ = os.Remove(logPath)
	}
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(lf)
	}

	// Claim the port before touching the data, so a second copy started at the same moment
	// exits here without loading or saving anything.
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		log.Println("listen:", err)
		showMessage(appName, fmt.Sprintf("Couldn't start: port %d is being used by another program.\n\nClose that program and open Dorm Movie Log again.", port))
		os.Exit(1)
	}

	ensureSettings()
	settings() // read now, so any problem with them is in the log from the start
	mu.Lock()
	load()
	mu.Unlock()
	tidyPosters()
	go posterWorker()

	sub, _ := fs.Sub(webFS, "web")
	page, _ := fs.ReadFile(sub, "index.html")
	sum := sha256.Sum256(page)
	pageVersion = hex.EncodeToString(sum[:6])
	page = bytes.ReplaceAll(page, []byte("__PAGE_VERSION__"), []byte(pageVersion))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, pingReply) })
	mux.HandleFunc("GET /api/session", session)
	mux.HandleFunc("POST /api/login", login)
	mux.HandleFunc("POST /api/logout", logout)
	mux.HandleFunc("GET /api/items", authed(getItems))
	mux.HandleFunc("POST /api/items", authed(addItem))
	mux.HandleFunc("PATCH /api/items/{id}", authed(patchItem))
	mux.HandleFunc("DELETE /api/items/{id}", authed(deleteItem))
	mux.HandleFunc("GET /api/items/{id}/extras", extras)
	mux.HandleFunc("GET /api/extras", extrasByTM)
	mux.HandleFunc("GET /api/picks", picks)
	mux.HandleFunc("GET /api/discover", discover)
	mux.HandleFunc("POST /api/wants", vote)
	mux.HandleFunc("GET /posters/{name}", posterFile)
	mux.HandleFunc("GET /api/search", search)
	mux.HandleFunc("POST /api/tmdb", setTMDB)
	mux.HandleFunc("POST /api/settings", editSettings)
	mux.HandleFunc("GET /api/tailscale", tailscaleInfo)
	mux.HandleFunc("POST /api/tailscale", setTailscale)
	mux.HandleFunc("GET /{$}", servePage(page, pageVersion))

	log.Printf("%s running on %s (friends: %v), data in %s", appName, local, lanURLs(), dataPath)
	appHandler = compressing(mux)
	go tsSync() // joins Tailscale if it was turned on
	lowPower()  // background work: low priority and Windows efficiency mode
	if !*background {
		go func() { time.Sleep(400 * time.Millisecond); openBrowser(local) }()
	}
	log.Println(newServer(appHandler).Serve(ln))
}

// newServer sets the limits shared by the Wi-Fi and Tailscale listeners: idle connections
// from phones that went to sleep are closed after a minute instead of lingering.
func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
}
