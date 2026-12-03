package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// useSettings points settings() at a fresh data folder and has it look at the file on every call.
func useSettings(t *testing.T) {
	t.Helper()
	oldDir, oldEvery, oldNow, oldStamp := dataDir, settingsEvery, setNow, setStamp
	t.Cleanup(func() {
		dataDir, settingsEvery, setNow, setStamp, setChecked = oldDir, oldEvery, oldNow, oldStamp, time.Time{}
	})
	dataDir, settingsEvery, setNow, setStamp, setChecked = t.TempDir(), 0, defaultSettings(), "", time.Time{}
}

var saves int

// writeSettings saves settings.txt the way Notepad would, with a newer time on each save.
func writeSettings(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(settingsPath(), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	saves++
	when := time.Now().Add(time.Duration(saves) * time.Second)
	if err := os.Chtimes(settingsPath(), when, when); err != nil {
		t.Fatal(err)
	}
}

func TestParseSettings(t *testing.T) {
	def := defaultSettings()
	if s, problems := parseSettings(settingsText(def)); !reflect.DeepEqual(s, def) || len(problems) > 0 {
		t.Errorf("a fresh file: got %+v, %v", s, problems)
	}
	// a # or = in a password is part of it, and a blank owner stays blank
	custom := Settings{Password: "pop#corn = 2", Crew: []string{"Ana", "Bo"}, TMDB: "eyJabc"}
	if s, problems := parseSettings(settingsText(custom)); !reflect.DeepEqual(s, custom) || len(problems) > 0 {
		t.Errorf("a changed file: got %+v, %v", s, problems)
	}
	with := func(f func(*Settings)) Settings { s := defaultSettings(); f(&s); return s }
	bom := string(rune(0xFEFF))
	cases := []struct {
		name, text string
		want       Settings
		problems   int
	}{
		{"Notepad's BOM and line ends", bom + "password = abc\r\nnames = A, B\r\n",
			with(func(s *Settings) { s.Password, s.Crew = "abc", []string{"A", "B"} }), 0},
		{"names tidied", "names = , Sam ,sam, Someone Else, " + strings.Repeat("x", 30),
			with(func(s *Settings) { s.Crew = []string{"Sam", strings.Repeat("x", 24)} }), 0},
		{"too many names", "names = a,b,c,d,e,f,g,h,i,j,k,l,m,n",
			with(func(s *Settings) { s.Crew = strings.Split("a,b,c,d,e,f,g,h,i,j,k,l", ",") }), 1},
		{"no names", "names = , ,", def, 1},
		{"blank password", "password =", def, 1},
		{"password too long", "password = " + strings.Repeat("p", 201), def, 1},
		{"other spellings", "Password=x\nTMDB key = k\nLaptop-Owner = Sam's\nCrew = Al",
			Settings{Password: "x", Crew: []string{"Al"}, Owner: "Sam's", TMDB: "k"}, 0},
		{"blank owner", "laptop_owner =", with(func(s *Settings) { s.Owner = "" }), 0},
		{"mistakes are skipped", "pasword = x\njust words\n; a note\n  # another", def, 2},
		{"missing settings keep their defaults", "", def, 0},
		{"key too long", "tmdb_key = " + strings.Repeat("k", 401), def, 1},
	}
	for _, c := range cases {
		s, problems := parseSettings(c.text)
		if !reflect.DeepEqual(s, c.want) || len(problems) != c.problems {
			t.Errorf("%s: got %+v, %q; want %+v with %d problems", c.name, s, problems, c.want, c.problems)
		}
		for _, p := range problems {
			if strings.Contains(p, "abc") || strings.Contains(p, "ppp") || strings.Contains(p, "kkk") {
				t.Errorf("%s: a problem gives a password or key away: %q", c.name, p)
			}
		}
	}
}

func TestSettingsReload(t *testing.T) {
	useSettings(t)
	if s := settings(); !reflect.DeepEqual(s, defaultSettings()) {
		t.Errorf("no file: got %+v", s)
	}
	ensureSettings()
	if b, err := os.ReadFile(settingsPath()); err != nil || string(b) != settingsText(defaultSettings()) {
		t.Fatalf("fresh file: %v, %q", err, b)
	}
	writeSettings(t, "password = one\nnames = Ana")
	if s := settings(); s.Password != "one" || !reflect.DeepEqual(s.Crew, []string{"Ana"}) {
		t.Errorf("after a save: got %+v", s)
	}
	writeSettings(t, "password = two")
	if s := settings(); s.Password != "two" || !reflect.DeepEqual(s.Crew, defaultSettings().Crew) {
		t.Errorf("after another save: got %+v", s)
	}
	ensureSettings() // keeps the file that's there
	if s := settings(); s.Password != "two" {
		t.Errorf("ensureSettings wrote over the file: got %+v", s)
	}
	os.Remove(settingsPath())
	if s := settings(); !reflect.DeepEqual(s, defaultSettings()) {
		t.Errorf("file deleted: got %+v", s)
	}
	settingsEvery = time.Hour // between looks the file isn't read again
	writeSettings(t, "password = three")
	if s := settings(); s.Password != "1234" {
		t.Errorf("read again too soon: got %+v", s)
	}
}

func TestSignInWithSettings(t *testing.T) {
	useSettings(t)
	oldSt, oldPath, oldOpen := st, dataPath, openInEditor
	t.Cleanup(func() { st, dataPath, openInEditor = oldSt, oldPath, oldOpen })
	st = Store{IPs: map[string]string{}, Tokens: map[string]string{}, TMDB: "fromdata"}
	dataPath = filepath.Join(dataDir, "data.json")
	writeSettings(t, "password = open sesame\nnames = Ana, Bo\nlaptop_owner = Ana\ntmdb_key = fromfile")

	try := func(pass string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"user":"Bo","pass":"`+pass+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		login(w, r)
		return w
	}
	if w := try("1234"); w.Code != 401 {
		t.Errorf("the default password still works: %d", w.Code)
	}
	w := try("open sesame")
	var info struct {
		User, Owner string
		Crew        []string
		Search      bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); w.Code != 200 || err != nil {
		t.Fatalf("sign in: %d, %v", w.Code, err)
	}
	if info.User != "Bo" || info.Owner != "Ana" || !reflect.DeepEqual(info.Crew, []string{"Ana", "Bo"}) || !info.Search {
		t.Errorf("signed in: got %+v", info)
	}

	mu.Lock()
	key := tmdbKeyLocked()
	mu.Unlock()
	if key != "fromfile" {
		t.Errorf("the key in settings.txt should win: got %q", key)
	}
	writeSettings(t, "tmdb_key =")
	mu.Lock()
	key = tmdbKeyLocked()
	mu.Unlock()
	if key != "fromdata" {
		t.Errorf("a blank key should use the one saved from the page: got %q", key)
	}
	if laptopName() != "Jacob's laptop" { // the rest of the file went too
		t.Errorf("laptop name: %q", laptopName())
	}
}

func TestEditSettings(t *testing.T) {
	useSettings(t)
	oldSt, oldOpen := st, openInEditor
	t.Cleanup(func() { st, openInEditor = oldSt, oldOpen })
	st = Store{IPs: map[string]string{"127.0.0.1": "Ana", "192.0.2.7": "Bo"}, Tokens: map[string]string{}}
	opened := ""
	openInEditor = func(path string) error { opened = path; return nil }
	writeSettings(t, "laptop_owner = Ana")
	post := func(from, body, ct string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/settings", strings.NewReader(body))
		r.RemoteAddr = from
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		w := httptest.NewRecorder()
		editSettings(w, r)
		return w
	}
	if w := post("192.0.2.7:5000", "{}", "application/json"); w.Code != 403 || !strings.Contains(w.Body.String(), "Ana's laptop") || opened != "" {
		t.Errorf("from a phone: %d %s, opened %q", w.Code, w.Body, opened)
	}
	if w := post("127.0.0.1:5000", "", "text/plain"); w.Code != 415 || opened != "" { // what a form on another website sends
		t.Errorf("without JSON: %d, opened %q", w.Code, opened)
	}
	os.Remove(settingsPath())
	if w := post("127.0.0.1:5000", "{}", "application/json"); w.Code != 200 || opened != settingsPath() {
		t.Errorf("from the laptop: %d %s, opened %q", w.Code, w.Body, opened)
	}
	if _, err := os.Stat(settingsPath()); err != nil {
		t.Errorf("a missing file should be written first: %v", err)
	}
}
