package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// The trailers and services TMDB lists for Heat, asked for with append_to_response. Only the
// official YouTube trailer should be picked, and each service listed once.
const heatExtras = `,"videos":{"results":[
	{"key":"ttttttttttt","name":"Teaser","site":"YouTube","type":"Teaser","official":true},
	{"key":"vvvvvvvvvvv","name":"On Vimeo","site":"Vimeo","type":"Trailer","official":true},
	{"key":"not-an-id","name":"Broken","site":"YouTube","type":"Trailer","official":true},
	{"key":"aaaaaaaaaaa","name":"Fan trailer","site":"YouTube","type":"Trailer","official":false},
	{"key":"bbbbbbbbbbb","name":"Official Trailer","site":"YouTube","type":"Trailer","official":true},
	{"key":"ccccccccccc","name":"Making of","site":"YouTube","type":"Featurette","official":true}]},
"watch/providers":{"results":{
	"GB":{"link":"https://www.themoviedb.org/movie/949-heat/watch?locale=GB","flatrate":[{"provider_name":"BBC iPlayer","logo_path":"/bbc.jpg"}]},
	"US":{"link":"https://www.themoviedb.org/movie/949-heat/watch?locale=US",
		"flatrate":[{"provider_name":"Netflix","logo_path":"/nf.jpg"},{"provider_name":"Max","logo_path":"/max.jpg"}],
		"free":[{"provider_name":"Tubi","logo_path":"/tubi.jpg"}],
		"ads":[{"provider_name":"Tubi","logo_path":"/tubi.jpg"},{"provider_name":"Pluto TV","logo_path":"/pluto.jpg"}],
		"rent":[{"provider_name":"Apple TV","logo_path":"/apple.jpg"},{"provider_name":"Amazon Video","logo_path":"/amazon.jpg"}],
		"buy":[{"provider_name":"Apple TV","logo_path":"/apple.jpg"},{"provider_name":"Vudu","logo_path":"/\"><x.jpg"}]}}}`

// A stand-in for TMDB with one movie, one show and a key that it accepts. It returns how many
// requests it has had.
func fakeTMDB(t *testing.T) func() int64 {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer eyJgood" && r.URL.Query().Get("api_key") != "good" {
			w.WriteHeader(401)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/search/movie":
			if q.Get("query") == "Heat" && (q.Get("year") == "1995" || q.Get("year") == "") {
				w.Write([]byte(`{"results":[{"id":949,"title":"Heat","release_date":"1995-12-15","poster_path":"/heat.jpg"}]}`))
				return
			}
			w.Write([]byte(`{"results":[]}`))
		case "/search/tv":
			if q.Get("query") == "Chainsaw Man" {
				w.Write([]byte(`{"results":[{"id":114410,"name":"Chainsaw Man","first_air_date":"2022-10-12"}]}`))
				return
			}
			w.Write([]byte(`{"results":[]}`))
		case "/movie/949":
			extras := ""
			if q.Get("append_to_response") == "videos,watch/providers" {
				extras = heatExtras
			}
			w.Write([]byte(`{"id":949,"runtime":170,"overview":"  A group of high-end professional thieves\r\n\r\nstart to feel the heat. ","genres":[{"id":80,"name":"Crime"},{"id":18,"name":"Drama"},{"id":53,"name":"Thriller"}]` + extras + `}`))
		case "/tv/114410": // no trailer, and streaming only outside the US
			w.Write([]byte(`{"id":114410,"episode_run_time":[24],"genres":[{"id":16,"name":"Animation"},{"id":10759,"name":"Action & Adventure"}],` +
				`"videos":{"results":[]},"watch/providers":{"results":{"JP":{"link":"https://www.themoviedb.org/tv/114410/watch?locale=JP","flatrate":[{"provider_name":"Crunchyroll","logo_path":"/cr.jpg"}]}}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	old := tmdbAPI
	tmdbAPI = srv.URL
	t.Cleanup(func() { tmdbAPI = old; srv.Close() })
	return calls.Load
}

func TestTMDBInfo(t *testing.T) {
	fakeTMDB(t)
	const heat = "A group of high-end professional thieves start to feel the heat." // tidied into one line
	cases := []struct {
		name, key string
		it        Item
		g         string
		rt        int
		o         string
		err       error
	}{
		{"movie found by search", "good", Item{T: "Heat", Y: "1995", K: "movie"}, "Crime,Drama,Thriller", 170, heat, nil},
		{"movie by its TMDB id", "eyJgood", Item{T: "anything", K: "movie", TM: "movie/949"}, "Crime,Drama,Thriller", 170, heat, nil},
		{"show: genres but no runtime or blurb", "good", Item{T: "Chainsaw Man (the series)", Y: "2022", K: "show"}, "Animation,Action & Adventure", 0, "", nil},
		{"unknown title", "good", Item{T: "Nothing Like It", Y: "2001", K: "movie"}, "", 0, "", nil},
		{"id TMDB doesn't have", "good", Item{T: "Gone", K: "movie", TM: "movie/1"}, "", 0, "", nil},
		{"key no longer accepted", "bad", Item{T: "Heat", Y: "1995", K: "movie"}, "", 0, "", errBadKey},
	}
	for _, c := range cases {
		g, rt, o, err := tmdbInfo(c.key, c.it)
		if g != c.g || rt != c.rt || o != c.o || err != c.err {
			t.Errorf("%s: got %q, %d, %q, %v; want %q, %d, %q, %v", c.name, g, rt, o, err, c.g, c.rt, c.o, c.err)
		}
	}
}

func TestShortBlurb(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"Short enough", "Short enough"},
		{" One  two\r\n\r\nsix ", "One two six"},
		{"aaaa bbbb cccc dddd", "aaaa bbbb…"}, // cut between words, not inside one
		{"aaaaaa, bbbbbbbbb", "aaaaaa…"},      // no comma left hanging
		{"Pokémon évolue encore", "Pokémon…"}, // counts characters, not bytes
	}
	for _, c := range cases {
		if got := shortBlurb(c.in, 12); got != c.want {
			t.Errorf("shortBlurb(%q, 12) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTMDBPoster(t *testing.T) {
	fakeTMDB(t)
	if p, err := tmdbPoster("good", "Heat", "1995", "movie"); err != nil || p != "https://image.tmdb.org/t/p/w342/heat.jpg" {
		t.Errorf("poster: got %q, %v", p, err)
	}
	if p, err := tmdbPoster("good", "Chainsaw Man", "2022", "show"); err != nil || p != "" { // no poster_path
		t.Errorf("show without a poster: got %q, %v", p, err)
	}
}

func TestTMDBExtras(t *testing.T) {
	fakeTMDB(t)
	logo := func(f string) string { return "https://image.tmdb.org/t/p/w92/" + f }
	x, err := tmdbExtras("good", "movie/949")
	want := Extras{
		Trailer: "bbbbbbbbbbb", TName: "Official Trailer",
		Link:   "https://www.themoviedb.org/movie/949-heat/watch?locale=US",
		Stream: []Provider{{"Netflix", logo("nf.jpg")}, {"Max", logo("max.jpg")}},
		Free:   []Provider{{"Tubi", logo("tubi.jpg")}, {"Pluto TV", logo("pluto.jpg")}},
		Rent:   []Provider{{"Apple TV", logo("apple.jpg")}, {"Amazon Video", logo("amazon.jpg")}, {"Vudu", ""}},
	}
	if err != nil || !reflect.DeepEqual(x, want) {
		t.Errorf("movie: got %+v, %v; want %+v", x, err, want)
	}
	empty := Extras{Stream: []Provider{}, Free: []Provider{}, Rent: []Provider{}}
	if x, err := tmdbExtras("good", "tv/114410"); err != nil || !reflect.DeepEqual(x, empty) {
		t.Errorf("show with nothing in the US: got %+v, %v", x, err)
	}
	if x, err := tmdbExtras("good", "movie/1"); err != nil || !reflect.DeepEqual(x, empty) {
		t.Errorf("id TMDB doesn't have: got %+v, %v", x, err)
	}
	if _, err := tmdbExtras("bad", "movie/949"); err != errBadKey {
		t.Errorf("bad key: got %v", err)
	}
}

func TestExtrasHandler(t *testing.T) {
	calls := fakeTMDB(t)
	old := st
	t.Cleanup(func() { st = old; clear(exCache) })
	clear(exCache)
	st = Store{
		Items:  []Item{{ID: "1", T: "Heat", Y: "1995", K: "movie"}, {ID: "2", T: "Nothing Like It", K: "movie"}},
		IPs:    map[string]string{"192.0.2.1": "Liam"}, // httptest's client address
		Tokens: map[string]string{},
	}
	get := func(id string) (int, map[string]any) {
		r := httptest.NewRequest("GET", "/api/items/"+id+"/extras", nil)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		extras(w, r)
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	if code, body := get("1"); code != 200 || body["ready"] != false {
		t.Errorf("no key: got %d %v", code, body)
	}
	st.TMDB = "good"
	code, body := get("1")
	x, _ := body["x"].(map[string]any)
	if code != 200 || body["ready"] != true || x["trailer"] != "bbbbbbbbbbb" {
		t.Errorf("found by search: got %d %v", code, body)
	}
	before := calls()
	if code, _ := get("1"); code != 200 || calls() != before {
		t.Errorf("opening it again asked TMDB again (%d calls, was %d)", calls(), before)
	}
	if code, body := get("2"); code != 200 || body["ready"] != true || body["x"].(map[string]any)["trailer"] != nil {
		t.Errorf("title TMDB doesn't know: got %d %v", code, body)
	}
	if code, _ := get("9"); code != 404 {
		t.Errorf("removed title: got %d", code)
	}
	st.TMDB = "bad"
	st.Items[0].TM = "movie/949" // a different cache entry, so TMDB is asked
	if code, _ := get("1"); code != 502 {
		t.Errorf("bad key: got %d", code)
	}
	st.IPs = map[string]string{}
	if code, _ := get("1"); code != 401 {
		t.Errorf("not signed in: got %d", code)
	}
}

// Half stars: a list saved with whole stars loads unchanged, a half star is kept, anything that
// isn't a half or whole star from 0.5 to 5 is ignored, and 0 takes the rating away.
func TestHalfStarRatings(t *testing.T) {
	oldSt, oldPath := st, dataPath
	t.Cleanup(func() { st, dataPath = oldSt, oldPath })
	dataPath = filepath.Join(t.TempDir(), "data.json")
	saved := `{"seq":1,"rev":3,"items":[{"id":"m1","t":"Heat","y":"1995","k":"movie","l":"watched","r":{"Jake":4,"Owen":2},"n":"","d":"","by":"Jake","at":1}],"ips":{},"tokens":{}}`
	if err := os.WriteFile(dataPath, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	load()
	if r := st.Items[0].R; r["Jake"] != 4 || r["Owen"] != 2 {
		t.Fatalf("whole stars from an older list: got %v", r)
	}
	rate := func(body string) int {
		r := httptest.NewRequest("PATCH", "/api/items/m1", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", "m1")
		w := httptest.NewRecorder()
		patchItem(w, r, "Liam")
		return w.Code
	}
	for _, c := range []struct {
		body string
		want float64
	}{
		{`{"rate":3.5}`, 3.5},
		{`{"rate":0.5}`, 0.5},
		{`{"rate":5}`, 5},
		{`{"rate":2.3}`, 5}, // not a half star: ignored
		{`{"rate":5.5}`, 5}, // more than five
		{`{"rate":-1}`, 5},  // less than nothing
		{`{"rate":"4"}`, 5}, // not a number
		{`{"rate":4.5}`, 4.5},
	} {
		if code := rate(c.body); code != 200 || st.Items[0].R["Liam"] != c.want {
			t.Errorf("%s: got %d, Liam %v; want %v", c.body, code, st.Items[0].R["Liam"], c.want)
		}
	}
	b, _ := os.ReadFile(dataPath)
	if !strings.Contains(string(b), `"Jake": 4,`) || !strings.Contains(string(b), `"Liam": 4.5`) {
		t.Errorf("saved list should keep whole stars as whole numbers: %s", b)
	}
	if rate(`{"rate":0}`); len(st.Items[0].R) != 2 {
		t.Errorf("0 should take Liam's rating away: %v", st.Items[0].R)
	}
	load() // and it all reads back
	if r := st.Items[0].R; r["Jake"] != 4 || r["Owen"] != 2 || len(r) != 2 {
		t.Errorf("after reloading: %v", r)
	}
}
