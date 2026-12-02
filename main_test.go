package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A stand-in for TMDB with one movie, one show and a key that it accepts.
func fakeTMDB(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			w.Write([]byte(`{"id":949,"runtime":170,"overview":"  A group of high-end professional thieves\r\n\r\nstart to feel the heat. ","genres":[{"id":80,"name":"Crime"},{"id":18,"name":"Drama"},{"id":53,"name":"Thriller"}]}`))
		case "/tv/114410":
			w.Write([]byte(`{"id":114410,"episode_run_time":[24],"genres":[{"id":16,"name":"Animation"},{"id":10759,"name":"Action & Adventure"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	old := tmdbAPI
	tmdbAPI = srv.URL
	t.Cleanup(func() { tmdbAPI = old; srv.Close() })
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
