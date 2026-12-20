package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// theater sets up a small crew with a list, signed in from 192.0.2.1 (Jake), .2 (Liam) and .3 (Owen).
func theater(t *testing.T) func() int64 {
	t.Helper()
	calls := fakeTMDB(t)
	old, oldPath := st, dataPath
	reset := func() { clear(recCache); clear(known); clear(exCache); clear(matched) }
	t.Cleanup(func() { st, dataPath = old, oldPath; reset() })
	reset()
	useSettings(t)
	dataPath = filepath.Join(t.TempDir(), "data.json")
	st = Store{
		Seq: 9, Rev: 1, TMDB: "good",
		Items: []Item{
			{ID: "m1", T: "Heat", Y: "1995", K: "movie", L: "watched", TM: "movie/949", R: map[string]float64{"Jake": 5, "Liam": 4.5}},
			{ID: "m2", T: "Chainsaw Man", Y: "2022", K: "show", L: "watched", TM: "tv/114410", R: map[string]float64{"Owen": 4}},
			{ID: "m3", T: "Spider-Man", Y: "2002", K: "movie", L: "watched", R: map[string]float64{"Jake": 2}},
		},
		IPs:    map[string]string{"192.0.2.1": "Jake", "192.0.2.2": "Liam", "192.0.2.3": "Owen"},
		Tokens: map[string]string{},
	}
	return calls
}

func showing(t *testing.T, from int, show string) (int, []string, []Pick) {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/discover?show="+show, nil)
	r.RemoteAddr = fmt.Sprintf("192.0.2.%d:5000", from)
	w := httptest.NewRecorder()
	discover(w, r)
	var a struct{ Picks []Pick }
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, p := range a.Picks {
		titles = append(titles, p.T)
	}
	slices.Sort(titles) // the order changes every day
	return w.Code, titles, a.Picks
}

func TestDiscover(t *testing.T) {
	calls := theater(t)
	if code, got, _ := showing(t, 1, "crew"); code != 200 || !reflect.DeepEqual(got, []string{"Collateral", "Thief"}) {
		t.Errorf("crew: got %d %v (no shows, nothing on the list, nothing obscure)", code, got)
	}
	if _, got, _ := showing(t, 3, "you"); got != nil { // Owen only loved a show
		t.Errorf("Owen's own: got %v", got)
	}
	if _, got, _ := showing(t, 2, "you"); !reflect.DeepEqual(got, []string{"Collateral", "Thief"}) {
		t.Errorf("Liam's own: got %v", got)
	}
	if _, got, _ := showing(t, 1, "shows"); !reflect.DeepEqual(got, []string{"Both Lists", "Jujutsu Kaisen"}) {
		t.Errorf("shows: got %v", got)
	}
	code, got, ps := showing(t, 1, "laugh")
	if code != 200 || !reflect.DeepEqual(got, []string{"Collateral", "Superbad"}) {
		t.Fatalf("laugh: got %d %v", code, got)
	}
	for _, p := range ps {
		switch p.T {
		case "Superbad":
			if p.B != "https://image.tmdb.org/t/p/w1280/sb-wide.jpg" || p.G != "Comedy" || p.SC != 7.3 || p.Why == nil || len(p.Why) != 0 {
				t.Errorf("Superbad: got %+v", p)
			}
		case "Collateral": // also recommended for Heat, so it says why
			if !reflect.DeepEqual(p.Why, []string{"m1"}) {
				t.Errorf("Collateral: got %+v", p)
			}
		}
	}
	// TMDB's search lets a three-hour film through as short (and one with no runtime): the laptop checks
	if _, got, _ := showing(t, 1, "short"); !reflect.DeepEqual(got, []string{"Collateral"}) {
		t.Errorf("short: got %v", got)
	}
	before := calls()
	showing(t, 2, "short")
	showing(t, 2, "laugh")
	showing(t, 2, "crew")
	if calls() != before {
		t.Errorf("asking again asked TMDB again (%d calls, was %d)", calls(), before)
	}
	if code, _, _ := showing(t, 1, "nope"); code != 400 {
		t.Errorf("unknown screen: got %d", code)
	}
	if code, _, _ := showing(t, 9, "crew"); code != 401 {
		t.Errorf("not signed in: got %d", code)
	}
	st.TMDB = "bad"
	clear(recCache)
	for _, show := range []string{"crew", "laugh"} {
		if code, _, _ := showing(t, 1, show); code != 502 {
			t.Errorf("%s with a bad key: got %d", show, code)
		}
	}
}

// Every screen's search has to parse, and ask for enough votes to mean something.
func TestScreens(t *testing.T) {
	for name, s := range screens {
		if len(s.find) == 0 || s.votes < minVotes {
			t.Errorf("%s: %+v", name, s)
		}
		for _, f := range s.find {
			if strings.ContainsAny(f, "{} ") && !strings.Contains(f, "{yearago}") {
				t.Errorf("%s: %q", name, f)
			}
		}
	}
}

func TestVote(t *testing.T) {
	theater(t)
	type answer struct {
		Error string
		Items []Item
		Wants []Wanted
		Match *Match
	}
	say := func(from int, tm string, v int) (int, answer) {
		r := httptest.NewRequest("POST", "/api/wants", strings.NewReader(fmt.Sprintf(`{"tm":%q,"v":%d}`, tm, v)))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = fmt.Sprintf("192.0.2.%d:5000", from)
		w := httptest.NewRecorder()
		vote(w, r)
		var a answer
		json.Unmarshal(w.Body.Bytes(), &a)
		return w.Code, a
	}

	// one in: on the shortlist, with what it is looked up by the laptop (no screen showed it yet)
	code, a := say(1, "movie/1", 1)
	if code != 200 || len(a.Wants) != 1 || a.Match != nil || len(a.Items) != 3 {
		t.Fatalf("first vote: got %d %+v", code, a)
	}
	if w := a.Wants[0]; w.T != "Collateral" || w.Y != "2004" || w.G != "Crime,Thriller" || w.B == "" || !reflect.DeepEqual(w.In, []string{"Jake"}) {
		t.Errorf("shortlist: got %+v", w)
	}
	if _, got, _ := showing(t, 1, "crew"); !reflect.DeepEqual(got, []string{"Thief"}) {
		t.Errorf("Jake voted, so it's off Jake's screen: got %v", got)
	}
	if _, got, _ := showing(t, 2, "crew"); !reflect.DeepEqual(got, []string{"Collateral", "Thief"}) {
		t.Errorf("Liam hasn't voted: got %v", got)
	}
	// it survives a restart
	st = Store{}
	load()
	if w := wantsLocked(); len(w) != 1 || w[0].T != "Collateral" {
		t.Errorf("after a restart: got %+v", w)
	}

	// a pass: nobody else hears about it, and it's kept as a bare vote
	if code, a := say(3, "movie/2", -1); code != 200 || len(a.Wants) != 1 {
		t.Errorf("pass: got %d %+v", code, a)
	}
	if w := st.Wants["movie/2"]; w == nil || w.V["Owen"] != -1 || w.T != "" {
		t.Errorf("pass kept as %+v", w)
	}
	if _, got, _ := showing(t, 3, "crew"); !reflect.DeepEqual(got, []string{"Collateral"}) {
		t.Errorf("Owen passed on Thief: got %v", got)
	}
	if say(3, "movie/2", 0); st.Wants["movie/2"] != nil {
		t.Errorf("pass taken back, but still there: %+v", st.Wants["movie/2"])
	}
	say(3, "movie/1", -1)
	if _, a := say(1, "movie/1", 0); len(a.Wants) != 0 || st.Wants["movie/1"] == nil || st.Wants["movie/1"].T != "" {
		t.Errorf("Jake took it back, Owen's pass stays: got %+v, %+v", a.Wants, st.Wants["movie/1"])
	}

	// two in: on Up next, and the vote is settled
	say(1, "movie/1", 1)
	code, a = say(2, "movie/1", 1)
	if code != 200 || a.Match == nil || a.Match.T != "Collateral" || !reflect.DeepEqual(a.Match.In, []string{"Jake", "Liam"}) || len(a.Wants) != 0 || st.Wants["movie/1"] != nil {
		t.Fatalf("match: got %d %+v", code, a)
	}
	it := a.Items[len(a.Items)-1]
	if it.ID != a.Match.ID || it.L != "next" || it.TM != "movie/1" || it.By != "Liam" || it.K != "movie" || it.P == "" || it.R == nil {
		t.Errorf("added as %+v", it)
	}
	if code, a := say(3, "movie/1", 1); code != 409 || a.Error != "Already on Up next" {
		t.Errorf("already there: got %d %+v", code, a)
	}
	// Owen wasn't part of it and can't undo it; Liam can, and Jake is still in
	if _, a := say(3, "movie/1", 0); len(a.Items) != 4 {
		t.Errorf("Owen undid it: got %+v", a)
	}
	if _, a := say(2, "movie/1", 0); len(a.Items) != 3 || len(a.Wants) != 1 || !reflect.DeepEqual(a.Wants[0].In, []string{"Jake"}) {
		t.Errorf("undone: got %+v", a)
	}
	// once somebody rated it, it stays
	say(2, "movie/1", 1)
	st.Items[len(st.Items)-1].R["Owen"] = 4
	if _, a := say(2, "movie/1", 0); len(a.Items) != 4 || len(a.Wants) != 0 {
		t.Errorf("rated since, so it stays: got %+v", a)
	}

	for _, c := range []struct {
		tm   string
		v    int
		code int
	}{{"person/1", 1, 400}, {"movie/1", 2, 400}, {"movie/77", 1, 400}, {"movie/77", 0, 200}} {
		if code, _ := say(1, c.tm, c.v); code != c.code {
			t.Errorf("%s %d: got %d, want %d", c.tm, c.v, code, c.code)
		}
	}
	if code, _ := say(9, "movie/2", 1); code != 401 {
		t.Errorf("not signed in: got %d", code)
	}
}

func TestTidyWants(t *testing.T) {
	old := st
	t.Cleanup(func() { st = old })
	st = Store{Wants: map[string]*Want{}}
	for i := range wantKeep + 1 {
		tm := fmt.Sprintf("movie/%d", i+1)
		st.Wants[tm] = &Want{Pick: Pick{Hit: Hit{TM: tm}}, V: map[string]int{"Jake": -1}, At: int64(i)}
	}
	st.Wants["movie/1"] = &Want{Pick: Pick{Hit: Hit{TM: "movie/1", T: "Wanted"}}, V: map[string]int{"Jake": 1}}
	tidyWantsLocked()
	if st.Wants["movie/1"] == nil || st.Wants["movie/2"] != nil || st.Wants[fmt.Sprintf("movie/%d", wantKeep+1)] == nil || len(st.Wants) > wantKeep {
		t.Errorf("%d kept; the wanted one: %+v", len(st.Wants), st.Wants["movie/1"])
	}
}
