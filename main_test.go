package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		"buy":[{"provider_name":"Apple TV","logo_path":"/apple.jpg"},{"provider_name":"Vudu","logo_path":"/\"><x.jpg"}]}}},
"credits":{"cast":[
	{"id":3,"name":"Val Kilmer","character":"Chris Shiherlis","profile_path":"/vk.jpg","order":2},
	{"id":1158,"name":"Al Pacino","character":"Lt. Vincent Hanna","profile_path":"/ap.jpg","order":0},
	{"id":380,"name":"Robert De Niro","character":"Neil McCauley","profile_path":"/bad path.jpg","order":1},
	{"id":9,"name":"  ","character":"Nobody","order":3},
	{"id":11,"name":"Extra 1","order":4},{"id":12,"name":"Extra 2","order":5},{"id":13,"name":"Extra 3","order":6},
	{"id":14,"name":"Extra 4","order":7},{"id":15,"name":"Extra 5","order":8},{"id":16,"name":"Extra 6","order":9}]},
"tagline":"A Los Angeles Crime Saga","images":{"logos":[{"file_path":"/heat-logo.svg"},{"file_path":"/heat-logo.png"},{"file_path":"/other.png"}]}`

// Chainsaw Man's cast over all its seasons: the main actors are the ones in the most episodes.
const chainsawCast = `,"number_of_seasons":2,"aggregate_credits":{"cast":[
	{"id":20,"name":"Guest Star","roles":[{"character":"Zombie","episode_count":1}],"total_episode_count":1,"order":0},
	{"id":21,"name":"Kikunosuke Toya","profile_path":"/kt.jpg","roles":[{"character":"Chainsaw Man","episode_count":3},{"character":"Denji","episode_count":12}],"total_episode_count":12,"order":1},
	{"id":22,"name":"Fairouz Ai","roles":[{"character":"Power","episode_count":10}],"total_episode_count":10,"order":2}]}`

// What TMDB recommends for Heat and for Chainsaw Man. Only titles that are out, have a poster,
// enough votes and aren't for adults count; "Both Lists" is recommended for both.
const heatRecs = `{"results":[
	{"id":1,"media_type":"movie","title":"Collateral","release_date":"2004-08-05","poster_path":"/col.jpg","overview":"A cab driver  picks up a hitman.","vote_count":7000},
	{"id":2,"title":"Thief","release_date":"1981-03-27","poster_path":"/thief.jpg","vote_count":900},
	{"id":3,"media_type":"movie","title":"No Poster","release_date":"2000-01-01","vote_count":900},
	{"id":4,"media_type":"movie","title":"Not Out Yet","release_date":"2999-01-01","poster_path":"/x.jpg","vote_count":900},
	{"id":5,"media_type":"movie","title":"Barely Seen","release_date":"2001-01-01","poster_path":"/x.jpg","vote_count":3},
	{"id":10,"media_type":"movie","title":"Little Known","release_date":"1962-01-01","poster_path":"/x.jpg","vote_count":400},
	{"id":6,"media_type":"movie","title":"Grown Ups Only","release_date":"2001-01-01","poster_path":"/x.jpg","vote_count":900,"adult":true},
	{"id":7,"media_type":"movie","title":"Spider-Man","release_date":"2002-05-01","poster_path":"/sm.jpg","vote_count":20000},
	{"id":8,"media_type":"tv","name":"Both Lists","first_air_date":"2010-01-01","poster_path":"/both.jpg","vote_count":500}]}`

const chainsawRecs = `{"results":[
	{"id":9,"media_type":"tv","name":"Jujutsu Kaisen","first_air_date":"2020-10-03","poster_path":"/jjk.jpg","vote_count":4000},
	{"id":8,"media_type":"tv","name":"Both Lists","first_air_date":"2010-01-01","poster_path":"/both.jpg","vote_count":500}]}`

const comedies = `{"results":[
	{"id":30,"title":"Superbad","release_date":"2007-08-17","poster_path":"/sb.jpg","backdrop_path":"/sb-wide.jpg","genre_ids":[35],"vote_average":7.26,"vote_count":7000},
	{"id":1,"title":"Collateral","release_date":"2004-08-05","poster_path":"/col.jpg","vote_average":7.2,"vote_count":7000},
	{"id":31,"title":"Hardly Seen","release_date":"2009-01-01","poster_path":"/hs.jpg","vote_average":9,"vote_count":40},
	{"id":7,"title":"Spider-Man","release_date":"2002-05-01","poster_path":"/sm.jpg","vote_average":7.3,"vote_count":20000}]}`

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
			if q.Get("append_to_response") == "videos,watch/providers,credits,images" {
				extras = heatExtras
			}
			w.Write([]byte(`{"id":949,"runtime":170,"vote_average":7.946,"vote_count":7123,"overview":"  A group of high-end professional thieves\r\n\r\nstart to feel the heat. ","genres":[{"id":80,"name":"Crime"},{"id":18,"name":"Drama"},{"id":53,"name":"Thriller"}]` + extras + `}`))
		case "/movie/2": // too few votes for a score to mean much
			w.Write([]byte(`{"id":2,"runtime":95,"vote_average":9.5,"vote_count":4,"overview":"Hardly anyone saw it.","genres":[{"id":35,"name":"Comedy"}]}`))
		case "/tv/114410": // no trailer, and streaming only outside the US
			cast := ""
			if q.Get("append_to_response") == "videos,watch/providers,aggregate_credits,images" {
				cast = chainsawCast
			}
			w.Write([]byte(`{"id":114410,"episode_run_time":[24],"genres":[{"id":16,"name":"Animation"},{"id":10759,"name":"Action & Adventure"}],` +
				`"videos":{"results":[]},"watch/providers":{"results":{"JP":{"link":"https://www.themoviedb.org/tv/114410/watch?locale=JP","flatrate":[{"provider_name":"Crunchyroll","logo_path":"/cr.jpg"}]}}}` + cast + `}`))
		case "/movie/1":
			w.Write([]byte(`{"id":1,"title":"Collateral","release_date":"2004-08-05","poster_path":"/col.jpg","backdrop_path":"/col-wide.jpg","vote_average":7.2,"vote_count":7000,"runtime":90,"overview":"A cab driver picks up a hitman.","genres":[{"id":80,"name":"Crime"},{"id":53,"name":"Thriller"}]}`))
		case "/discover/movie": // the same titles on every page, as long as the search asks for comedies
			if q.Get("with_genres") == "35" && q.Get("vote_count.gte") == "1500" && q.Get("primary_release_date.lte") == today() {
				w.Write([]byte(comedies))
				return
			}
			if q.Get("with_runtime.lte") == "95" {
				w.Write([]byte(`{"results":[
					{"id":1,"title":"Collateral","release_date":"2004-08-05","poster_path":"/col.jpg","vote_average":7.2,"vote_count":7000},
					{"id":949,"title":"A Long One","release_date":"1994-08-05","poster_path":"/lo.jpg","vote_average":7.9,"vote_count":7000},
					{"id":404,"title":"Who Knows","release_date":"1994-08-05","poster_path":"/wk.jpg","vote_average":7.9,"vote_count":7000}]}`))
				return
			}
			w.Write([]byte(`{"results":[]}`))
		case "/movie/949/recommendations":
			w.Write([]byte(heatRecs))
		case "/tv/114410/recommendations":
			w.Write([]byte(chainsawRecs))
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
	// the score is TMDB's 7.946, to one decimal
	heatInfo := titleInfo{"Crime,Drama,Thriller", 170, heat, 7.9}
	cases := []struct {
		name, key string
		it        Item
		want      titleInfo
		err       error
	}{
		{"movie found by search", "good", Item{T: "Heat", Y: "1995", K: "movie"}, heatInfo, nil},
		{"movie by its TMDB id", "eyJgood", Item{T: "anything", K: "movie", TM: "movie/949"}, heatInfo, nil},
		{"show: genres but no runtime, blurb or votes", "good", Item{T: "Chainsaw Man (the series)", Y: "2022", K: "show"}, titleInfo{G: "Animation,Action & Adventure"}, nil},
		{"score from 4 votes isn't kept", "good", Item{T: "Obscure", K: "movie", TM: "movie/2"}, titleInfo{"Comedy", 95, "Hardly anyone saw it.", 0}, nil},
		{"unknown title", "good", Item{T: "Nothing Like It", Y: "2001", K: "movie"}, titleInfo{}, nil},
		{"id TMDB doesn't have", "good", Item{T: "Gone", K: "movie", TM: "movie/404"}, titleInfo{}, nil},
		{"key no longer accepted", "bad", Item{T: "Heat", Y: "1995", K: "movie"}, titleInfo{}, errBadKey},
	}
	for _, c := range cases {
		info, err := tmdbInfo(c.key, c.it)
		if info != c.want || err != c.err {
			t.Errorf("%s: got %+v, %v; want %+v, %v", c.name, info, err, c.want, c.err)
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
	face := func(f string) string { return "https://image.tmdb.org/t/p/w185/" + f }
	x, err := tmdbExtras("good", "movie/949")
	want := Extras{
		TM: "movie/949", Score: 7.9, Votes: 7123, // TMDB's users, rounded to one decimal
		Tag: "A Los Angeles Crime Saga", RT: 170, Art: "https://image.tmdb.org/t/p/w500/heat-logo.png", // not the SVG
		Trailer: "bbbbbbbbbbb", TName: "Official Trailer",
		Link:   "https://www.themoviedb.org/movie/949-heat/watch?locale=US",
		Stream: []Provider{{"Netflix", logo("nf.jpg")}, {"Max", logo("max.jpg")}},
		Free:   []Provider{{"Tubi", logo("tubi.jpg")}, {"Pluto TV", logo("pluto.jpg")}},
		Rent:   []Provider{{"Apple TV", logo("apple.jpg")}, {"Amazon Video", logo("amazon.jpg")}, {"Vudu", ""}},
		Cast: []Actor{ // in billing order, at most 8, no nameless ones, no headshot from a strange path
			{1158, "Al Pacino", "Lt. Vincent Hanna", face("ap.jpg")}, {380, "Robert De Niro", "Neil McCauley", ""},
			{3, "Val Kilmer", "Chris Shiherlis", face("vk.jpg")}, {11, "Extra 1", "", ""}, {12, "Extra 2", "", ""},
			{13, "Extra 3", "", ""}, {14, "Extra 4", "", ""}, {15, "Extra 5", "", ""},
		},
	}
	if err != nil || !reflect.DeepEqual(x, want) {
		t.Errorf("movie: got %+v, %v; want %+v", x, err, want)
	}
	show := noExtras()
	show.TM, show.Seasons = "tv/114410", 2 // found: its cast, but no votes, trailer or US services
	show.Cast = []Actor{{21, "Kikunosuke Toya", "Denji", face("kt.jpg")}, {22, "Fairouz Ai", "Power", ""}, {20, "Guest Star", "Zombie", ""}}
	if x, err := tmdbExtras("good", "tv/114410"); err != nil || !reflect.DeepEqual(x, show) {
		t.Errorf("show with nothing in the US: got %+v, %v; want %+v", x, err, show)
	}
	empty := noExtras()
	if x, err := tmdbExtras("good", "movie/404"); err != nil || !reflect.DeepEqual(x, empty) {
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
	if code != 200 || body["ready"] != true || x["trailer"] != "bbbbbbbbbbb" || x["tm"] != "movie/949" || x["score"] != 7.9 {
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

// A pick in More like this isn't on the list, so its extras are found by its TMDB id.
func TestExtrasByTM(t *testing.T) {
	fakeTMDB(t)
	old := st
	t.Cleanup(func() { st = old; clear(exCache) })
	clear(exCache)
	st = Store{TMDB: "good", IPs: map[string]string{"192.0.2.1": "Liam"}, Tokens: map[string]string{}}
	get := func(tm string) (int, map[string]any) {
		w := httptest.NewRecorder()
		extrasByTM(w, httptest.NewRequest("GET", "/api/extras?tm="+tm, nil))
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	if code, body := get("movie/949"); code != 200 || body["x"].(map[string]any)["trailer"] != "bbbbbbbbbbb" {
		t.Errorf("by id: got %d %v", code, body)
	}
	for _, tm := range []string{"", "movie/", "person/3", "movie/1x", "../movie/949"} {
		if code, _ := get(tm); code != 400 {
			t.Errorf("%q: got %d, want 400", tm, code)
		}
	}
}

func TestPicks(t *testing.T) {
	calls := fakeTMDB(t)
	old := st
	t.Cleanup(func() { st = old; clear(recCache) })
	clear(recCache)
	st = Store{
		Items: []Item{
			{ID: "m1", T: "Heat", Y: "1995", K: "movie", L: "watched", TM: "movie/949", R: map[string]float64{"Jake": 5, "Liam": 4.5}},
			{ID: "m2", T: "Chainsaw Man", Y: "2022", K: "show", L: "watched", R: map[string]float64{"Owen": 4}}, // found by search
			{ID: "m3", T: "Spider-Man", Y: "2002", K: "movie", L: "watched", R: map[string]float64{"Jake": 2}},  // not a favorite
			{ID: "m4", T: "Nothing Like It", K: "movie", L: "next"},
		},
		IPs:    map[string]string{"192.0.2.1": "Liam"},
		Tokens: map[string]string{},
	}
	type answer struct {
		Ready bool
		Picks []Pick
		Favs  int
	}
	get := func() (int, answer) {
		w := httptest.NewRecorder()
		picks(w, httptest.NewRequest("GET", "/api/picks", nil))
		var a answer
		json.Unmarshal(w.Body.Bytes(), &a)
		return w.Code, a
	}
	titles := func(ps []Pick) (out []string) {
		for _, p := range ps {
			out = append(out, p.T)
		}
		return out
	}

	if code, a := get(); code != 200 || a.Ready {
		t.Errorf("no key: got %d %+v", code, a)
	}
	st.TMDB = "good"
	code, a := get()
	// recommended for both favorites first, then by how loved the favorite is and how close the match,
	// but after two like Heat, Chainsaw Man's gets a turn before Heat's third; Spider-Man is on the
	// list already and the rest don't count
	if want := []string{"Both Lists", "Collateral", "Jujutsu Kaisen", "Thief"}; code != 200 || !a.Ready || a.Favs != 2 || !reflect.DeepEqual(titles(a.Picks), want) {
		t.Fatalf("picks: got %d, %d favorites, %v; want %v", code, a.Favs, titles(a.Picks), want)
	}
	if p := a.Picks[0]; p.K != "show" || p.TM != "tv/8" || !reflect.DeepEqual(p.Why, []string{"m1", "m2"}) {
		t.Errorf("Both Lists: got %+v", p)
	}
	want := Pick{Hit: Hit{T: "Collateral", Y: "2004", K: "movie", P: "https://image.tmdb.org/t/p/w342/col.jpg", TM: "movie/1"}, O: "A cab driver picks up a hitman.", Why: []string{"m1"}}
	if !reflect.DeepEqual(a.Picks[1], want) {
		t.Errorf("Collateral: got %+v, want %+v", a.Picks[1], want)
	}
	if p := a.Picks[3]; p.K != "movie" || p.TM != "movie/2" { // no media_type: the same kind as the favorite
		t.Errorf("Thief: got %+v", p)
	}

	before := calls()
	st.Items = append(st.Items, Item{ID: "m5", T: "Collateral", Y: "2004", K: "movie", L: "next", TM: "movie/1"})
	if _, a := get(); calls() != before || !reflect.DeepEqual(titles(a.Picks), []string{"Both Lists", "Thief", "Jujutsu Kaisen"}) {
		t.Errorf("after adding Collateral: %v, %d new TMDB calls", titles(a.Picks), calls()-before)
	}

	st.Items[0].R, st.Items[1].R = map[string]float64{"Jake": 3}, map[string]float64{}
	if code, a := get(); code != 200 || a.Favs != 0 || a.Picks == nil || len(a.Picks) != 0 {
		t.Errorf("no favorites: got %d %+v", code, a)
	}

	st.Items[0].R = map[string]float64{"Jake": 4}
	clear(recCache)
	st.TMDB = "bad"
	if code, _ := get(); code != 502 {
		t.Errorf("bad key: got %d", code)
	}
	st.IPs = map[string]string{}
	if code, _ := get(); code != 401 {
		t.Errorf("not signed in: got %d", code)
	}
}

// A poster is downloaded once: a big PNG comes back a JPEG 500 pixels wide, a small JPEG is kept as
// it is, one carrying more than it needs is saved again without it, and a link that's gone or
// isn't an image gives errNotImage, so it isn't tried again.
func TestKeepPoster(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = oldDir })
	enc := func(w, h int, asPNG bool) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
			}
		}
		var b bytes.Buffer
		if asPNG {
			png.Encode(&b, img)
		} else {
			jpeg.Encode(&b, img, nil)
		}
		return b.Bytes()
	}
	bigPNG, smallJPG := enc(1000, 1500, true), enc(300, 450, false)
	heavyJPG := append(enc(300, 450, false), make([]byte, 100<<10)...) // small, but carrying 100 KB it doesn't need
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/big.png":
			w.Write(bigPNG)
		case "/small.jpg":
			w.Write(smallJPG)
		case "/heavy.jpg":
			w.Write(heavyJPG)
		case "/page.html":
			w.Write([]byte("<html>not a poster</html>"))
		case "/busy":
			w.WriteHeader(503)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	name, err := keepPoster(srv.URL + "/big.png")
	if err != nil || !strings.HasSuffix(name, ".jpg") || !okPosterFile(name) {
		t.Fatalf("big PNG: got %q, %v", name, err)
	}
	f, _ := os.Open(filepath.Join(posterDir(), name))
	cfg, format, err := image.DecodeConfig(f)
	f.Close()
	if err != nil || format != "jpeg" || cfg.Width != 500 || cfg.Height != 750 {
		t.Errorf("big PNG kept as %s %dx%d, %v; want a 500x750 jpeg", format, cfg.Width, cfg.Height, err)
	}
	small, err := keepPoster(srv.URL + "/small.jpg")
	if b, _ := os.ReadFile(filepath.Join(posterDir(), small)); err != nil || !bytes.Equal(b, smallJPG) {
		t.Errorf("small JPEG should be kept as it is: %q, %v", small, err)
	}
	heavy, err := keepPoster(srv.URL + "/heavy.jpg")
	if fi, _ := os.Stat(filepath.Join(posterDir(), heavy)); err != nil || fi == nil || fi.Size() > 60<<10 {
		t.Errorf("heavy JPEG should be saved again without what it doesn't need: %q, %v", heavy, err)
	}
	before := hits.Load()
	if again, err := keepPoster(srv.URL + "/big.png"); again != name || err != nil || hits.Load() != before {
		t.Errorf("a poster kept already was downloaded again: %q, %v", again, err)
	}
	for _, p := range []string{"/gone.jpg", "/page.html"} {
		if _, err := keepPoster(srv.URL + p); err != errNotImage {
			t.Errorf("%s: got %v, want errNotImage", p, err)
		}
	}
	if _, err := keepPoster(srv.URL + "/busy"); err == nil || err == errNotImage {
		t.Errorf("a server that's busy for now should be tried again later: %v", err)
	}
	if files, _ := os.ReadDir(posterDir()); len(files) != 3 {
		t.Errorf("only the three posters should be in the folder: %v", files)
	}
}

// The page loads kept posters from /posters/<name>; a name that isn't one of ours gets nothing, a
// missing file sends the browser to the original link and saves it again, a new link is saved
// again, and posters no title uses are tidied away at start.
func TestPosterFile(t *testing.T) {
	oldSt, oldDir, oldPath := st, dataDir, dataPath
	dataDir = t.TempDir()
	dataPath = filepath.Join(dataDir, "data.json")
	t.Cleanup(func() { st, dataDir, dataPath = oldSt, oldDir, oldPath })
	const kept, lost, img = "0123456789abcdef.jpg", "fedcba9876543210.jpg", "\xff\xd8\xff poster"
	os.MkdirAll(posterDir(), 0o755)
	os.WriteFile(filepath.Join(posterDir(), kept), []byte(img), 0o644)
	st = Store{
		Items: []Item{
			{ID: "m1", T: "Heat", P: "https://example.com/heat.jpg", PF: kept, R: map[string]float64{}},
			{ID: "m2", T: "Zodiac", P: "https://example.com/zodiac.jpg", PF: lost, R: map[string]float64{}},
		},
		IPs:    map[string]string{"192.0.2.1": "Liam"},
		Tokens: map[string]string{},
	}
	get := func(name string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/posters/x", nil)
		r.SetPathValue("name", name)
		w := httptest.NewRecorder()
		posterFile(w, r)
		return w
	}
	if w := get(kept); w.Code != 200 || w.Body.String() != img || w.Header().Get("Content-Type") != "image/jpeg" ||
		w.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Errorf("kept poster: got %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	for _, bad := range []string{"../data.json", `..\data.json`, "0123456789ABCDEF.jpg", "0123456789abcdef.exe", "0123456789abcde.jpg", kept + ".tmp", "0000000000000000.jpg"} {
		if w := get(bad); w.Code != 404 {
			t.Errorf("%q: got %d, want 404", bad, w.Code)
		}
	}
	if w := get(lost); w.Code != 302 || w.Header().Get("Location") != "https://example.com/zodiac.jpg" || st.Items[1].PF != "" {
		t.Errorf("missing file: got %d to %q, pf %q", w.Code, w.Header().Get("Location"), st.Items[1].PF)
	}

	patch := func(body string) {
		r := httptest.NewRequest("PATCH", "/api/items/m1", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", "m1")
		patchItem(httptest.NewRecorder(), r, "Liam")
	}
	if patch(`{"n":"great"}`); st.Items[0].PF != kept {
		t.Errorf("notes changed the kept poster: %q", st.Items[0].PF)
	}
	if patch(`{"p":"https://example.com/heat2.jpg"}`); st.Items[0].PF != "" {
		t.Errorf("a new poster link should be saved again: pf %q", st.Items[0].PF)
	}

	st.Items[0].PF = kept
	os.WriteFile(filepath.Join(posterDir(), "1111111111111111.png"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(posterDir(), "2222222222222222.jpg.tmp"), []byte("half"), 0o644)
	tidyPosters()
	if files, _ := os.ReadDir(posterDir()); len(files) != 1 || files[0].Name() != kept {
		t.Errorf("after tidying: %v, want only %s", files, kept)
	}

	st.IPs = map[string]string{}
	if w := get(kept); w.Code != 401 {
		t.Errorf("not signed in: got %d", w.Code)
	}
}

// 10 stars in half stars, saved out of 5 in quarters: a list saved with whole stars loads unchanged,
// a quarter (half a star of 10) is kept, anything that isn't a quarter from 0.25 to 5 is ignored,
// and 0 takes the rating away.
func TestRatings(t *testing.T) {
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
		{`{"rate":0.25}`, 0.25}, // half a star of 10
		{`{"rate":5}`, 5},       // 10 stars
		{`{"rate":2.3}`, 5},     // not a quarter: ignored
		{`{"rate":0.1}`, 5},
		{`{"rate":5.25}`, 5},    // more than 10 stars
		{`{"rate":-1}`, 5},      // less than nothing
		{`{"rate":"4"}`, 5},     // not a number
		{`{"rate":3.75}`, 3.75}, // 7½ stars
	} {
		if code := rate(c.body); code != 200 || st.Items[0].R["Liam"] != c.want {
			t.Errorf("%s: got %d, Liam %v; want %v", c.body, code, st.Items[0].R["Liam"], c.want)
		}
	}
	b, _ := os.ReadFile(dataPath)
	if !strings.Contains(string(b), `"Jake": 4,`) || !strings.Contains(string(b), `"Liam": 3.75`) {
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

// gunzip undoes gzip, failing the test if the body isn't gzip.
func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("bad gzip: %v", err)
	}
	return out
}

func TestTakesGzip(t *testing.T) {
	cases := map[string]bool{
		"gzip, deflate, br, zstd": true, "GZIP": true, "deflate, gzip;q=0.5": true, "gzip; q=1.0": true,
		"": false, "br": false, "x-gzip": false, "gzip;q=0": false, "gzip; q=0.000": false,
	}
	for ae, want := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", ae)
		if got := takesGzip(r); got != want {
			t.Errorf("takesGzip(%q) = %v, want %v", ae, got, want)
		}
	}
}

// The page goes out compressed, and a browser that already has this version gets "not modified".
func TestServePage(t *testing.T) {
	page := []byte(strings.Repeat("<p>Movie night: Heat, then Collateral.</p>\n", 300))
	h := servePage(page, "v1")
	get := func(header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	w := get("Accept-Encoding", "gzip, deflate, br")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("ETag") != `W/"v1"` ||
		w.Header().Get("Cache-Control") != "no-cache" || w.Body.Len() >= len(page)/4 {
		t.Fatalf("gzip: got %d, %v, %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	if !bytes.Equal(gunzip(t, w.Body.Bytes()), page) {
		t.Error("gzip: the page doesn't come back the same")
	}
	for _, ae := range []string{"", "gzip;q=0"} {
		if w := get("Accept-Encoding", ae); w.Code != 200 || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), page) {
			t.Errorf("plain for %q: got %d, %v", ae, w.Code, w.Header())
		}
	}
	for inm, want := range map[string]int{`W/"v1"`: 304, `"v1"`: 304, `"v0", W/"v1"`: 304, "*": 304, `W/"v0"`: 200, `W/"v10"`: 200} {
		w := get("If-None-Match", inm, "Accept-Encoding", "gzip")
		if w.Code != want || want == 304 && w.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: got %d with %d bytes, want %d", inm, w.Code, w.Body.Len(), want)
		}
	}
}

// Bigger answers go out compressed; the poll's short "nothing changed" doesn't.
func TestWriteJSONGzip(t *testing.T) {
	big := map[string]string{"t": strings.Repeat("Heat ", 400)}
	h := compressing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			writeJSON(w, 200, big)
		} else {
			writeJSON(w, 200, map[string]any{"rev": 163, "same": true})
		}
	}))
	for _, c := range []struct {
		path, accept string
		gz           bool
	}{{"/big", "gzip, br", true}, {"/big", "", false}, {"/small", "gzip, br", false}} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Header.Set("Accept-Encoding", c.accept)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.Bytes()
		if gz := w.Header().Get("Content-Encoding") == "gzip"; gz != c.gz {
			t.Errorf("%s with %q: gzip %v, want %v", c.path, c.accept, gz, c.gz)
			continue
		}
		if c.gz {
			body = gunzip(t, body)
		}
		var v map[string]any
		if err := json.Unmarshal(body, &v); err != nil || w.Header().Get("X-Page-Version") != pageVersion || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s with %q: %v, %v", c.path, c.accept, err, w.Header())
		}
	}
}

// Who's online comes from each page's checks for changes: idle pages show as away, and someone whose
// page stopped checking drops off.
func TestOnline(t *testing.T) {
	useSettings(t)
	oldSt, oldSeen, oldBusy, oldPath := st, seenAt, busyAt, dataPath
	t.Cleanup(func() { st, seenAt, busyAt, dataPath = oldSt, oldSeen, oldBusy, oldPath })
	st = Store{Rev: 7, Items: []Item{}, IPs: map[string]string{"192.0.2.1": "Owen"}, Tokens: map[string]string{}}
	now := time.Now()
	seenAt = map[string]time.Time{"Zed": now, "Owen": now.Add(-40 * time.Second), "Liam": now.Add(-80 * time.Second), "Jake": now.Add(-3 * time.Second)}
	busyAt = map[string]time.Time{"Zed": now, "Owen": now.Add(-90 * time.Second), "Liam": now.Add(-80 * time.Second), "Jake": now.Add(-3 * time.Second)}
	want := []Presence{{N: "Jake"}, {N: "Owen", Away: true}, {N: "Zed"}} // the crew in order, then anyone else
	if got := onlineLocked(now); !reflect.DeepEqual(got, want) {
		t.Errorf("online: got %+v, want %+v", got, want)
	}
	if _, ok := seenAt["Liam"]; ok {
		t.Error("someone gone for 80 s should be forgotten")
	}

	check := func(url, user string) (on []Presence, same bool) {
		r := httptest.NewRequest("GET", url, nil)
		w := httptest.NewRecorder()
		getItems(w, r, user)
		var out struct {
			On   []Presence
			Same bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.On, out.Same
	}
	if on, same := check("/api/items?since=7", "Owen"); !same || !reflect.DeepEqual(on, []Presence{{N: "Jake"}, {N: "Owen"}, {N: "Zed"}}) {
		t.Errorf("Owen's page in use: same %v, %+v", same, on)
	}
	if on, same := check("/api/items?since=7&idle=1", "Liam"); !same || !reflect.DeepEqual(on, []Presence{{N: "Jake"}, {N: "Liam", Away: true}, {N: "Owen"}, {N: "Zed"}}) {
		t.Errorf("Liam back on an idle page: same %v, %+v", same, on)
	}
	if on, same := check("/api/items", "Jake"); same || len(on) != 4 {
		t.Errorf("the whole list comes with who's online too: same %v, %+v", same, on)
	}

	r := httptest.NewRequest("POST", "/api/logout", nil)
	r.RemoteAddr = "192.0.2.1:4000"
	dataPath = filepath.Join(dataDir, "data.json")
	logout(httptest.NewRecorder(), r)
	if _, ok := seenAt["Owen"]; ok {
		t.Error("signing out should take Owen off the list")
	}
}

// A list that's there is always the one used: a new install starts empty only when there's no
// data.json and nothing to recover one from, and a damaged file is kept, never thrown away.
func TestLoadKeepsTheList(t *testing.T) {
	oldSt, oldPath := st, dataPath
	t.Cleanup(func() { st, dataPath = oldSt, oldPath })
	list := func(rev int64, titles ...string) string {
		s := Store{Rev: rev, Seq: len(titles), IPs: map[string]string{}, Tokens: map[string]string{}}
		for i, t := range titles {
			s.Items = append(s.Items, Item{ID: fmt.Sprintf("m%d", i+1), T: t, K: "movie", L: "watched", R: map[string]float64{"Jake": 4}})
		}
		b, _ := json.Marshal(s)
		return string(b)
	}
	titles := func() (out []string) {
		for _, it := range st.Items {
			out = append(out, it.T)
		}
		return out
	}
	cases := []struct {
		name               string
		data, bak, tmp     string // "" = no such file
		want               []string
		keepsBroken, empty bool
	}{
		{"the list that's there", list(9, "Heat", "Zodiac"), list(8, "Heat"), "", []string{"Heat", "Zodiac"}, false, false},
		{"brand new install", "", "", "", nil, false, true},
		{"no data.json, but its backup", "", list(8, "Heat"), "", []string{"Heat"}, false, false},
		{"no data.json, but a finished save", "", list(8, "Heat"), list(9, "Heat", "Zodiac"), []string{"Heat", "Zodiac"}, false, false},
		{"damaged, with a backup", "{not json", list(8, "Heat"), "", []string{"Heat"}, true, false},
		{"damaged, and no backup", "{not json", "", "", nil, true, true},
	}
	for _, c := range cases {
		dir := t.TempDir()
		dataPath = filepath.Join(dir, "data.json")
		for p, body := range map[string]string{dataPath: c.data, dataPath + ".bak": c.bak, dataPath + ".tmp": c.tmp} {
			if body != "" {
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		st = Store{}
		load()
		if got := titles(); !reflect.DeepEqual(got, c.want) || st.Items == nil {
			t.Errorf("%s: got %q (nil: %v), want %q", c.name, got, st.Items == nil, c.want)
		}
		if c.want != nil && st.Items[0].R["Jake"] != 4 {
			t.Errorf("%s: the ratings didn't come along: %+v", c.name, st.Items[0])
		}
		broken, _ := filepath.Glob(dataPath + ".broken-*")
		if c.keepsBroken != (len(broken) == 1) {
			t.Errorf("%s: damaged copies kept: %v", c.name, broken)
		}
		if c.empty { // and it's saved as an empty list, not as nothing
			if b, err := os.ReadFile(dataPath); err != nil || !strings.Contains(string(b), `"items": []`) {
				t.Errorf("%s: saved %q, %v", c.name, b, err)
			}
		}
	}
	// The list that's there isn't touched by loading it, not even rewritten.
	dir := t.TempDir()
	dataPath = filepath.Join(dir, "data.json")
	mine := list(9, "Heat", "Zodiac")
	os.WriteFile(dataPath, []byte(mine), 0o600)
	st = Store{}
	load()
	if b, _ := os.ReadFile(dataPath); string(b) != mine {
		t.Errorf("loading rewrote the list: %s", b)
	}
	if _, err := os.Stat(dataPath + ".bak"); err == nil {
		t.Error("loading made a backup, so it saved")
	}
}
