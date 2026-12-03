package main

// The settings file: settings.txt in the data folder (next to data.json), plain "name = value" lines
// anyone can change in Notepad, for whoever runs their own copy of the site. "Dorm Movie Log settings"
// in the Start menu opens it, and so does a link at the bottom of the page on the laptop itself.
// It's read again when it changes, on the next request that needs it, so a saved change takes effect
// without restarting the app; nothing watches it in between, so an idle server stays idle.

import (
	"cmp"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Settings are what settings.txt can change.
type Settings struct {
	Password string   // what friends type to sign in
	Crew     []string // the names on the sign-in screen
	Owner    string   // whose laptop runs the site, for "Can't reach Jacob's laptop" ("" says "the laptop")
	TMDB     string   // TMDB key; "" uses the one saved from the laptop's page (data.json's tmdb)
}

// defaultSettings are the ones a fresh settings.txt is written with (and used while there's none).
func defaultSettings() Settings {
	return Settings{Password: "1234", Crew: []string{"Jake", "Liam", "Owen"}, Owner: "Jacob"}
}

const (
	maxCrew     = 12  // names on the sign-in screen
	maxPassword = 200 // characters
)

func settingsPath() string { return filepath.Join(dataDir, "settings.txt") }

// settingsText is a settings.txt holding s, with notes on each setting. Windows line ends, so even
// an old Notepad shows it right.
func settingsText(s Settings) string {
	lines := []string{
		"# Dorm Movie Log settings",
		"#",
		"# Change what's after an = sign, save the file (Ctrl+S), then reload the website. There's no",
		"# need to restart anything. Lines starting with # are notes. Delete this file to go back to the",
		"# defaults: a fresh one is written the next time Dorm Movie Log starts.",
		"",
		"# The password friends type to sign in. It can't be blank. Devices that already signed in",
		"# stay signed in.",
		"password = " + s.Password,
		"",
		"# The names on the sign-in screen, separated by commas (up to 12, 24 characters each).",
		"# \"Someone else\" is always there too. Renaming someone doesn't move their old ratings.",
		"names = " + strings.Join(s.Crew, ", "),
		"",
		"# Whose laptop runs the site, for messages like \"Can't reach Jacob's laptop\".",
		"# Leave it blank to say \"the laptop\".",
		"laptop_owner = " + s.Owner,
		"",
		"# TMDB key for smart search, posters, genres, trailers and More like this. Get one free at",
		"# themoviedb.org (Settings, then API); the API Read Access Token or the API Key both work.",
		"# Leave it blank to use the key saved with \"Turn on smart search\" on the laptop's page.",
		"tmdb_key = " + s.TMDB,
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// settingName reduces a setting's name to its letters, so "TMDB key", "tmdb_key" and "Tmdb-Key" are
// the same one.
func settingName(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// parseSettings reads settings.txt. A setting that's missing or can't be used keeps its default, and
// problems says why (for the log; never a password or key).
func parseSettings(text string) (s Settings, problems []string) {
	s = defaultSettings()
	def := defaultSettings()
	text = strings.TrimPrefix(text, "\uFEFF") // Notepad may save one
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			problems = append(problems, fmt.Sprintf("line %d has no = sign", n+1))
			continue
		}
		value = strings.TrimSpace(value)
		switch settingName(name) {
		case "password":
			switch {
			case value == "":
				problems = append(problems, "password can't be blank, so it's the default")
				s.Password = def.Password
			case len([]rune(value)) > maxPassword:
				problems = append(problems, fmt.Sprintf("password is over %d characters, so it's the default", maxPassword))
				s.Password = def.Password
			default:
				s.Password = value
			}
		case "names", "crew":
			var names []string
			seen := map[string]bool{}
			for _, x := range strings.Split(value, ",") {
				x = clean(x, 24)
				k := strings.ToLower(x)
				if x == "" || seen[k] || k == "someone else" {
					continue
				}
				seen[k] = true
				names = append(names, x)
			}
			if len(names) > maxCrew {
				problems = append(problems, fmt.Sprintf("only the first %d names are used", maxCrew))
				names = names[:maxCrew]
			}
			if len(names) == 0 {
				problems = append(problems, "no names given, so they're the defaults")
				names = def.Crew
			}
			s.Crew = names
		case "laptopowner", "owner":
			s.Owner = clean(value, 24)
		case "tmdbkey", "tmdb":
			if len(value) > 400 {
				problems = append(problems, "tmdb_key is too long to be a TMDB key, so it isn't used")
				value = ""
			}
			s.TMDB = value
		default:
			problems = append(problems, fmt.Sprintf("line %d: %q isn't a setting", n+1, clean(name, 40)))
		}
	}
	return s, problems
}

var (
	setMu      sync.Mutex
	setNow     = defaultSettings()
	setStamp   string    // size and time of the settings.txt last read; "" while there's none
	setChecked time.Time // when the file was last looked at
	// how often the file is looked at while the site is in use (one stat each time); 0 in tests
	settingsEvery = time.Second
)

// settings returns the current settings, reading settings.txt again if it changed since. It never
// takes mu, so it's fine to call with mu held.
func settings() Settings {
	setMu.Lock()
	defer setMu.Unlock()
	if time.Since(setChecked) < settingsEvery {
		return setNow
	}
	setChecked = time.Now()
	stamp := ""
	if fi, err := os.Stat(settingsPath()); err == nil {
		stamp = fmt.Sprint(fi.Size(), fi.ModTime().UnixNano())
	}
	if stamp == setStamp {
		return setNow
	}
	old := setNow
	if stamp == "" {
		setNow = defaultSettings()
		log.Println("settings: no settings.txt, using the defaults")
	} else if b, err := os.ReadFile(settingsPath()); err != nil {
		log.Println("settings:", err)
		return setNow // try again on the next look
	} else {
		var problems []string
		setNow, problems = parseSettings(string(b))
		log.Printf("settings: read settings.txt (%d names)", len(setNow.Crew))
		for _, p := range problems {
			log.Println("settings:", p)
		}
	}
	setStamp = stamp
	if setNow.TMDB != old.TMDB { // look up what a new key can find now
		wakePosters()
		signal(posterRetry)
	}
	return setNow
}

// tmdbKeyLocked is the TMDB key in use: settings.txt's, else the one saved from the laptop's page.
func tmdbKeyLocked() string { return cmp.Or(settings().TMDB, st.TMDB) }

// ensureSettings writes settings.txt with the defaults if it isn't there yet.
func ensureSettings() {
	if _, err := os.Stat(settingsPath()); !os.IsNotExist(err) {
		return
	}
	if err := os.WriteFile(settingsPath(), []byte(settingsText(defaultSettings())), 0o600); err != nil {
		log.Println("settings:", err)
	}
}

// laptopName is how messages name the laptop: "Jacob's laptop", or "the laptop" with no owner set.
func laptopName() string {
	if o := settings().Owner; o != "" {
		return o + "'s laptop"
	}
	return "the laptop"
}

// openInEditor opens a text file in Notepad (TextEdit, or the usual editor, elsewhere). A variable,
// so tests don't open one.
var openInEditor = func(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("notepad.exe", path)
	case "darwin":
		cmd = exec.Command("open", "-t", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	normalPriority(cmd) // not the app's own low priority
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// editSettings opens settings.txt in Notepad on the laptop. Only from the laptop itself.
func editSettings(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !laptopOnly(w, r) || !readBody(w, r, &in) { // a JSON body, so another website can't open it
		return
	}
	ensureSettings()
	if err := openInEditor(settingsPath()); err != nil {
		log.Println("settings: open:", err)
		fail(w, 500, "Couldn't open Notepad. The settings are in "+settingsPath())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": settingsPath()})
}
