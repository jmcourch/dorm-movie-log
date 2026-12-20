package main

// The Discover tab: a movie theater showing one title at a time that the crew hasn't logged, on one
// of a dozen screens (the crew's own taste, a mood, hidden gems). Everyone votes from their seat:
// "I'm in" or pass. Once two people are in, the title goes on Up next by itself. Titles come from
// TMDB: its recommendations for the crew's favorites (suggest, shared with More like this) and its
// discover search for the rest. The votes are kept in data.json (wants).

import (
	"cmp"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	showFavs = 20   // favorites asked about (More like this asks about 8)
	showMax  = 60   // titles on a screen at a time
	showMin  = 30   // a taste screen with fewer is filled up with ones nearly everybody likes
	wantKeep = 2000 // titles with votes kept; past that the oldest ones nobody is in for are forgotten
)

// screen is what one of Discover's screens shows: TMDB discover searches (a comma between genres means
// all of them, a | any of them), or the titles most like somebody's favorites.
type screen struct {
	tv    bool
	taste bool
	mine  bool // the favorites are the signed-in person's own, not the crew's
	votes int  // how many of TMDB's users must have voted on a title
	max   int  // at most this many minutes (TMDB's own filter goes by any cut of a film, so they're checked)
	old   bool // older films aren't held back
	find  []string
}

// The names on the board are in the page (SCREENS). Genre numbers are TMDB's (see genreName); {today}
// and {yearago} are dates.
var screens = map[string]screen{
	"crew":  {taste: true, votes: 5000, find: []string{greats}},
	"you":   {taste: true, mine: true, votes: 5000, find: []string{greats}},
	"laugh": {votes: 1500, find: []string{"with_genres=35&without_genres=16,10751,10749&vote_average.gte=6.7"}},
	"scare": {votes: 1000, find: []string{"with_genres=27&without_genres=16,10752&vote_average.gte=6.4"}},
	"mind":  {votes: 1000, find: []string{"with_genres=9648,53&vote_average.gte=7", "with_genres=878,53&vote_average.gte=7"}},
	"boom":  {votes: 2500, find: []string{"with_genres=28&without_genres=16,10751&vote_average.gte=6.8"}},
	"cry":   {votes: 800, find: []string{"with_genres=18,10749&without_genres=35,16,10752&vote_average.gte=7.3", "with_genres=18&without_genres=28,12,35,53,80,878,27,16,10752&vote_average.gte=7.8"}},
	"short": {votes: 800, max: 95, find: []string{"with_runtime.gte=60&with_runtime.lte=95&without_genres=10751,99,10402&vote_average.gte=6.8"}},
	"gems":  {votes: 200, find: []string{"vote_count.lte=1500&with_runtime.gte=70&without_genres=99,10402,10770,16&vote_average.gte=7.3"}},
	"new":   {votes: 150, find: []string{"primary_release_date.gte={yearago}&without_genres=99,10402,10751&vote_average.gte=6.4"}},
	"old":   {votes: 2500, old: true, find: []string{"primary_release_date.gte=1960-01-01&primary_release_date.lte=1999-12-31&vote_average.gte=7.5"}},
	"shows": {tv: true, votes: 600, find: []string{"without_genres=10762,10763,10764,10766,10767&vote_average.gte=8"}},
}

const greats = "without_genres=10751,10402,99&vote_average.gte=7.6"

// TMDB's genre ids, which don't change (its lists give only the numbers), under the names TMDB uses.
var genreName = map[int]string{
	28: "Action", 12: "Adventure", 16: "Animation", 35: "Comedy", 80: "Crime", 99: "Documentary", 18: "Drama",
	10751: "Family", 14: "Fantasy", 36: "History", 27: "Horror", 10402: "Music", 9648: "Mystery", 10749: "Romance",
	878: "Science Fiction", 10770: "TV Movie", 53: "Thriller", 10752: "War", 37: "Western",
	10759: "Action & Adventure", 10762: "Kids", 10763: "News", 10764: "Reality", 10765: "Sci-Fi & Fantasy",
	10766: "Soap", 10767: "Talk", 10768: "War & Politics",
}

func genreNames(ids []int) string {
	var out []string
	for _, id := range ids {
		if n := genreName[id]; n != "" && len(out) < 3 {
			out = append(out, n)
		}
	}
	return strings.Join(out, ",")
}

// findTitles runs a screen's TMDB searches: the best known, the best rated and the ones people are
// looking at now, two pages of each. Answers are kept for 12 hours with the recommendations. It also
// says how many people voted on each, for the ranking.
func findTitles(key string, s screen) ([]Pick, map[string]int, error) {
	media, date := "movie", "primary_release_date"
	if s.tv {
		media, date = "tv", "first_air_date"
	}
	fill := strings.NewReplacer("{yearago}", time.Now().AddDate(-1, 0, 0).Format("2006-01-02"))
	type ask struct {
		look string
		q    url.Values
	}
	var asks []ask
	for _, find := range s.find {
		for _, sort := range []string{"vote_count.desc", "vote_average.desc", "popularity.desc"} {
			for _, page := range []string{"1", "2"} {
				q, _ := url.ParseQuery(fill.Replace(find))
				q.Set("language", "en-US")
				q.Set("include_adult", "false")
				q.Set("vote_count.gte", fmt.Sprint(s.votes))
				q.Set(date+".lte", cmp.Or(q.Get(date+".lte"), today()))
				q.Set("sort_by", sort)
				q.Set("page", page)
				asks = append(asks, ask{"/discover/" + media + "?" + q.Encode(), q})
			}
		}
	}
	got, errs := make([][]tmdbResult, len(asks)), make([]error, len(asks))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, a := range asks {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			recMu.Lock()
			e, ok := recCache[a.look]
			recMu.Unlock()
			if ok && time.Since(e.at) < 12*time.Hour {
				got[i] = e.recs
				return
			}
			if got[i], errs[i] = tmdbSearch(key, "/discover/"+media, a.q); errs[i] == nil {
				keepRecs(a.look, recEntry{recs: got[i], at: time.Now()})
			}
		})
	}
	wg.Wait()
	var out []Pick
	votes := map[string]int{}
	for _, rs := range got {
		for _, r := range rs {
			if p := r.pick(media); votes[p.TM] == 0 && okResult(r, media, s.votes) {
				votes[p.TM] = r.Votes
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		for _, err := range errs {
			if err != nil {
				return nil, nil, err
			}
		}
	}
	return out, votes, nil
}

// within keeps the titles that run at most max minutes, in their order. Runtimes come with the extras,
// which the page asks for anyway when a title goes up (and are kept for 12 hours too).
func within(key string, ps []Pick, max int) []Pick {
	ok := make([]bool, len(ps))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, p := range ps {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			x, err := extrasFor(key, Item{T: p.T, Y: p.Y, K: p.K, TM: p.TM})
			ok[i] = err == nil && x.RT > 0 && x.RT <= max
		})
	}
	wg.Wait()
	var out []Pick
	for i, p := range ps {
		if ok[i] {
			out = append(out, p)
		}
	}
	return out
}

// daily is a number from 0 to 1 for a title that changes every day: it stirs the order, so there's
// something new up front each day, and the same for everyone, so the crew votes on the same titles.
func daily(tm string) float64 {
	h := fnv.New32a()
	io.WriteString(h, today()+tm)
	return float64(h.Sum32()%1000) / 1000
}

// discover answers GET /api/discover?show=crew with the titles on one of the screens, leaving out what's
// on the list and what this person already voted on. It goes online, so the lock is held only to read
// the list first and to check against it at the end.
func discover(w http.ResponseWriter, r *http.Request) {
	user, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	s, ok := screens[r.URL.Query().Get("show")]
	if !ok {
		fail(w, 400, "There's no screen like that")
		return
	}
	if key == "" {
		writeJSON(w, 200, map[string]any{"ready": false})
		return
	}
	who := ""
	if s.mine {
		who = user
	}
	mu.Lock()
	favs := favsLocked(who)
	mu.Unlock()
	favs = slices.DeleteFunc(favs, func(f fav) bool { return (f.it.K == "show") != s.tv }) // movies lead to movies, shows to shows
	favs = favs[:min(len(favs), showFavs)]
	like, err := suggest(key, favs)
	if err != nil && (s.taste || err == errBadKey) {
		log.Println("discover:", err)
		failTMDB(w, err)
		return
	}
	// being like a favorite isn't enough: the ones people didn't think much of are out, the best count for more
	like = slices.DeleteFunc(like, func(c *cand) bool { return (c.p.K == "show") != s.tv || c.p.SC > 0 && c.p.SC < 6.4 })
	for _, c := range like {
		c.score *= 0.7 + 0.6*daily(c.p.TM)
		if c.p.SC > 0 {
			c.score *= min((c.p.SC-5)/2, 1.6)
		}
	}

	// still open to this person: not on the list, and not voted on by them (call it with mu held)
	open := func(p Pick) bool {
		return dupLocked(p.T, p.Y, p.TM, "") == nil && (st.Wants[p.TM] == nil || st.Wants[p.TM].V[user] == 0)
	}
	var out []Pick
	if s.taste || s.tv { // the shows screen starts with ones like the shows the crew loved
		most := showMax
		if !s.taste {
			most = showMax / 4
		}
		mu.Lock()
		out = spread(slices.DeleteFunc(slices.Clone(like), func(c *cand) bool { return !open(c.p) }), most)
		mu.Unlock()
	}
	if len(out) < showMin {
		more, votes, err := findTitles(key, s)
		if err != nil && len(out) == 0 {
			log.Println("discover:", err)
			failTMDB(w, err)
			return
		}
		// well rated and well known first, one like the crew's favorites counting for more and a really old
		// one for less (except where that's the idea), stirred a little every day
		liked := map[string]*cand{}
		for _, c := range like {
			liked[c.p.TM] = c
		}
		rank := map[string]float64{}
		for i, p := range more {
			rank[p.TM] = (p.SC-6)/3 + 0.7*daily(p.TM) + 0.45*(math.Log10(float64(max(votes[p.TM], 1)))-3.5)
			if !s.old && p.Y < "1980" {
				rank[p.TM] -= 0.4
			}
			if c := liked[p.TM]; c != nil {
				more[i].Why = c.p.Why
				rank[p.TM] += 0.3 + math.Min(c.score, 3)/3
			}
		}
		slices.SortStableFunc(more, func(a, b Pick) int { return cmp.Compare(rank[b.TM], rank[a.TM]) })
		if s.max > 0 {
			more = within(key, more[:min(len(more), showMax)], s.max)
		}
		mu.Lock()
		for _, p := range more {
			if len(out) < showMax && open(p) && !slices.ContainsFunc(out, func(o Pick) bool { return o.TM == p.TM }) {
				out = append(out, p)
			}
		}
		mu.Unlock()
	}
	for i := range out {
		if out[i].Why == nil {
			out[i].Why = []string{}
		}
	}
	knowTitles(out)
	if out == nil {
		out = []Pick{}
	}
	// what somebody else is in for but this person passed on: the page doesn't bring those up again
	no := []string{}
	mu.Lock()
	for tm, x := range st.Wants {
		if x.V[user] < 0 && x.T != "" {
			no = append(no, tm)
		}
	}
	mu.Unlock()
	writeJSON(w, 200, map[string]any{"ready": true, "picks": out, "favs": len(favs), "no": no})
}

// ---------- votes ----------

// Want is a title somebody voted on. What it is comes from TMDB, never from a browser, and is only kept
// while somebody is in: a title everyone passed on is just its votes.
type Want struct {
	Pick
	V  map[string]int `json:"v"`  // by person: 1 in, -1 passed
	At int64          `json:"at"` // the latest vote (unix)
}

// in lists who wants to watch it, the crew first.
func (w *Want) in() []string {
	crew := settings().Crew
	var names []string
	for n, v := range w.V {
		if v > 0 {
			names = append(names, n)
		}
	}
	rank := func(n string) int {
		if i := slices.Index(crew, n); i >= 0 {
			return i
		}
		return len(crew)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(rank(a)-rank(b), strings.Compare(a, b)) })
	return names
}

// Wanted is a title on the crew's shortlist: who's in. Who passed stays between them and the laptop.
type Wanted struct {
	Pick
	In []string `json:"in"`
	At int64    `json:"at"`
}

// wantsLocked is the shortlist: titles somebody is in for that aren't on the list, the most wanted first.
func wantsLocked() []Wanted {
	out := []Wanted{}
	for _, w := range st.Wants {
		if in := w.in(); len(in) > 0 && dupLocked(w.T, w.Y, w.TM, "") == nil {
			out = append(out, Wanted{Pick: w.Pick, In: in, At: w.At})
		}
	}
	slices.SortFunc(out, func(a, b Wanted) int {
		return cmp.Or(len(b.In)-len(a.In), cmp.Compare(b.At, a.At), strings.Compare(a.TM, b.TM))
	})
	return out
}

// known remembers the titles shown on the screens, so a vote on one doesn't need another lookup.
var (
	knownMu sync.Mutex
	known   = map[string]Pick{}
)

func knowTitles(ps []Pick) {
	knownMu.Lock()
	defer knownMu.Unlock()
	if len(known) > 3000 {
		clear(known)
	}
	for _, p := range ps {
		known[p.TM] = p
	}
}

// titleByTM finds what a TMDB id is: from the screens, else by asking TMDB (the laptop restarted since).
func titleByTM(key, tm string) (Pick, error) {
	knownMu.Lock()
	p, ok := known[tm]
	knownMu.Unlock()
	if ok {
		return p, nil
	}
	if key == "" {
		return Pick{}, nil
	}
	res, err := tmdbGet(key, "/"+tm, url.Values{"language": {"en-US"}})
	if err != nil {
		return Pick{}, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 401:
		return Pick{}, errBadKey
	case res.StatusCode == 404:
		return Pick{}, nil
	case res.StatusCode != 200:
		return Pick{}, fmt.Errorf("tmdb: %s", res.Status)
	}
	var d struct {
		tmdbResult
		Genres []struct {
			ID int `json:"id"`
		} `json:"genres"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&d); err != nil {
		return Pick{}, err
	}
	for _, g := range d.Genres {
		d.GenreIDs = append(d.GenreIDs, g.ID)
	}
	media, _, _ := strings.Cut(tm, "/")
	p = d.pick(media)
	p.TM, p.Why = tm, []string{}
	if p.T != "" {
		knowTitles([]Pick{p})
	}
	return p, nil
}

// Match tells the page that a vote put a title on Up next: its id there, and who's in.
type Match struct {
	ID string   `json:"id"`
	T  string   `json:"t"`
	In []string `json:"in"`
}

// matched remembers the votes behind a match (only until the app restarts), so taking your vote back
// right after one undoes it: the title leaves Up next and the others are still in. Guarded by mu.
var matched = map[string]matchedWant{}

type matchedWant struct {
	id string // the title's id on Up next
	w  *Want
}

// unmatchLocked undoes a match, unless somebody has done something with the title since.
func unmatchLocked(tm, user string) {
	m, ok := matched[tm]
	if !ok || m.w.V[user] <= 0 {
		return
	}
	delete(matched, tm)
	i := findLocked(m.id)
	if i < 0 || st.Items[i].L != "next" || len(st.Items[i].R) > 0 || st.Items[i].N != "" {
		return
	}
	log.Printf("%s took it back: %q is off Up next", user, st.Items[i].T)
	st.Items = append(st.Items[:i], st.Items[i+1:]...)
	st.Wants[tm] = m.w
}

// vote answers POST /api/wants {"tm": "movie/949", "v": 1}: 1 in, -1 pass, 0 takes the vote back. With
// two people in (or everyone, in a crew of one) the title goes on Up next and the votes are done with.
func vote(w http.ResponseWriter, r *http.Request) {
	user, key, ok := signedIn(w, r)
	if !ok {
		return
	}
	var in struct {
		TM string
		V  int
	}
	if !readBody(w, r, &in) {
		return
	}
	if !okTM(in.TM) || in.V < -1 || in.V > 1 {
		fail(w, 400, "That isn't a title TMDB knows")
		return
	}
	var p Pick
	if in.V > 0 {
		mu.Lock()
		if x := st.Wants[in.TM]; x != nil {
			p = x.Pick
		}
		mu.Unlock()
		if p.T == "" { // nobody else is in yet
			var err error
			if p, err = titleByTM(key, in.TM); err != nil {
				log.Println("vote:", err)
				failTMDB(w, err)
				return
			}
			if p.T == "" {
				fail(w, 400, "That isn't a title TMDB knows")
				return
			}
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if st.Wants == nil {
		st.Wants = map[string]*Want{}
	}
	if in.V == 0 {
		unmatchLocked(in.TM, user)
	}
	x := st.Wants[in.TM]
	if in.V > 0 {
		if d := dupLocked(p.T, p.Y, in.TM, ""); d != nil {
			fail(w, 409, "Already on "+listName(d.L))
			return
		}
	}
	if x == nil {
		if in.V == 0 {
			writeJSON(w, 200, listLocked())
			return
		}
		x = &Want{Pick: Pick{Hit: Hit{TM: in.TM}}, V: map[string]int{}}
		st.Wants[in.TM] = x
	}
	if in.V == 0 {
		delete(x.V, user)
	} else {
		x.V[user], x.At = in.V, time.Now().Unix()
	}
	if in.V > 0 {
		x.Pick = p
	}
	who := x.in()
	switch {
	case len(x.V) == 0:
		delete(st.Wants, in.TM)
	case len(who) == 0:
		x.Pick = Pick{Hit: Hit{TM: in.TM}}
	}
	tidyWantsLocked()
	var match *Match
	if in.V > 0 && len(who) >= min(2, max(1, len(settings().Crew))) {
		st.Seq++
		it := Item{ID: fmt.Sprintf("m%d", st.Seq), T: x.T, Y: digits(x.Y), K: x.K, P: x.P, TM: in.TM, L: "next",
			R: map[string]float64{}, By: user, At: time.Now().Unix()}
		if !okPoster(it.P) {
			it.P = ""
		}
		st.Items = append(st.Items, it)
		delete(st.Wants, in.TM)
		if len(matched) > 100 {
			clear(matched)
		}
		matched[in.TM] = matchedWant{it.ID, x}
		match = &Match{ID: it.ID, T: it.T, In: who}
		log.Printf("%s are in: %q is on Up next", strings.Join(who, " and "), it.T)
	}
	changedLocked()
	out := listLocked()
	if match != nil {
		wakePosters()
		out["match"] = match
	}
	writeJSON(w, 200, out)
}

// tidyWantsLocked forgets the oldest passes once there are a great many, so data.json doesn't grow forever.
func tidyWantsLocked() {
	if len(st.Wants) <= wantKeep {
		return
	}
	var old []*Want
	for _, w := range st.Wants {
		if w.T == "" {
			old = append(old, w)
		}
	}
	slices.SortFunc(old, func(a, b *Want) int { return cmp.Compare(a.At, b.At) })
	for _, w := range old[:min(len(old), len(st.Wants)-wantKeep+100)] {
		delete(st.Wants, w.TM)
	}
}
