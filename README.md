# Dorm Movie Log

A small self-hosted website for Jake, Liam and Owen's dorm movie list: what we've **watched** and what's **up next**. It runs on Jacob's Windows laptop, starts with Windows, and saves everything locally.

## Features

- Sign in by picking your name. Password: `1234`
- Devices are remembered by IP address (plus a browser cookie), so friends don't have to keep signing in
- Add, edit, move and remove titles on both lists; changes show up for everyone within ~5 seconds
- Per-person ratings out of 10 stars (in half stars) with an average, notes, watched dates, "added by"
- A poster reel in the header: drag or swipe it, tap a poster to bring it forward, switch between Top rated, Recent and Up next, or hit "Spin for tonight" to land on a random Up next pick
- Crew Wrapped: a Wrapped tab with the crew's stats as cards (crowd favorite, harshest critic, taste match, most controversial, hot takes, decades, movie night, and with smart search on, top genres and hours watched), which also plays as a full-screen story
- Blurbs: with smart search on, the laptop looks up a few lines on what each title is about (TMDB's overview). They show in the details window, and Up next tickets show the first two lines to help pick what to watch
- Trailers and where to watch: with smart search on, a title's details show its trailer (it plays over the page, from YouTube), the US services streaming it, free or to rent or buy (from TMDB, data by JustWatch), and its main actors
- More like this: with smart search on, the Up next tab suggests titles like the crew's favorites (watched, rated 7 of 10 stars or more) that aren't on the list yet, from TMDB's recommendations. Tap one for its blurb, trailer and cast, then add it to Up next (or to Watched, to rate it)
- Crew vs. TMDB: with smart search on, a title's details put the crew's average next to TMDB users' score both out of 10, and a movie links to its Letterboxd page (Letterboxd has no open API, so the page links there rather than reading it)
- The details window glows in its poster's own color (worked out in the page from the poster image; posters with no strong color keep the usual gold)
- Sort by order added, A to Z, top rated (with smart search on, a title nobody has rated yet goes by TMDB users' score) or not rated by you (the ones you still need to rate come first)
- Tickets or a poster wall; on a computer the page uses the full width (2–3 columns of tickets, a centred details dialog with a big poster)
- Posters are kept on the laptop: each is downloaded once (shrunk if it's big) into `%LOCALAPPDATA%\DormMovieLog\posters`, so pages load them from the laptop instead of the internet, and browsers keep them for a year
- Data stored in `%LOCALAPPDATA%\DormMovieLog\data.json` (previous save kept as `data.json.bak`)

## How it's built

- `main.go` — Go web server, standard library only. Serves the page (compressed, and kept by browsers until the laptop is updated) and a small JSON API, stores data in one JSON file.
- `tailscale.go` — "friends from anywhere": the app joins Tailscale itself (via [`tsnet`](https://tailscale.com/kb/1244/tsnet)) as a machine called `dorm-movie-log` and serves the same site there on port 80, for when campus Wi-Fi blocks phones from reaching the laptop. Off until turned on from the laptop. The only non-standard-library code.
- `web/index.html` — the whole front end (HTML, CSS, JS in one file), embedded into the exe at build time.
- `msg_windows.go` / `msg_other.go` — error message box on Windows, console print elsewhere.
- `power_windows.go` / `power_other.go` — runs the server at Low priority in Windows efficiency mode (EcoQoS), and starts the browser it opens at normal priority. With nobody connected it uses no CPU; the page also pauses its animations and checks for changes less often after a minute without input.
- `build/installer.nsi` — NSIS script for the Windows installer (Program Files install, Startup shortcut with `-background`, firewall rules for port 8080 and for Tailscale's UDP traffic, uninstaller).

## Build

Requires [Go](https://go.dev/dl/) 1.27.4+ (Tailscale's library needs it) and, for the installer, [NSIS](https://nsis.sourceforge.io/).

Double-click `build.cmd`, or run it from a terminal:

```powershell
.\build.cmd            # check, build the app and installer, update the installed app
.\build.cmd -NoUpdate  # only build
```

It runs `go vet`, builds `build/DormMovieLog.exe` and `build/DormMovieLog-Setup.exe`, and, if the app is installed on this laptop, reinstalls it silently (click Yes once when Windows asks for admin permission) and starts it again in the background. Pages that friends have open notice the new version on their next check and reload themselves (unless someone is in the middle of typing; then it waits). The first install is by hand: run `build/DormMovieLog-Setup.exe` once.

The same steps by hand:

```powershell
# Windows app (no console window)
go build -trimpath -ldflags "-H windowsgui -s -w" -o build/DormMovieLog.exe .

# Installer -> build/DormMovieLog-Setup.exe
makensis build/installer.nsi
```

Run locally for development (opens the browser, uses a data folder you choose). Build to a fixed path rather than `go run`, which makes a new exe in a temp folder each time, so Windows Firewall asks again on every run:

```powershell
go build -o build/dml-dev.exe .; if ($?) { build/dml-dev.exe -data .\devdata -port 8081 }
```

## API

Every JSON answer carries an `X-Page-Version` header (a hash of the page built into the exe); the page compares it with its own and reloads after an update.

| Method | Path | Notes |
| --- | --- | --- |
| GET | `/api/session` | who you are (`user` empty if signed out), crew list, LAN URLs, Tailscale URLs (`ts`) |
| POST | `/api/login` | `{user, pass}` |
| POST | `/api/logout` | forgets this device |
| GET | `/api/items?since=rev` | list (or `{same:true}` if unchanged) |
| POST | `/api/items` | add `{t, y, k, l}` (title, year, movie/show, watched/next) |
| PATCH | `/api/items/{id}` | any of `t y k l n d`, or `rate` (0.25–5 in quarters, shown as half a star to 10 stars; 0 clears) for the signed-in user |
| DELETE | `/api/items/{id}` | remove |
| GET | `/api/items/{id}/extras` | trailer (YouTube id), US streaming services, main actors and TMDB users' score for one title, from TMDB: `{ready, region, x:{tm, trailer, tname, score, votes, link, stream, free, rent, cast}}` (`score` out of 10) (`ready:false` until a key is set; answers kept 12 hours) |
| GET | `/api/extras?tm=movie/949` | the same for a title that isn't on the list (a pick in More like this) |
| GET | `/posters/{name}` | a poster kept on the laptop (the item's `pf`); browsers keep it for a year, and a missing file redirects to the original link |
| GET | `/api/picks` | More like this: `{ready, favs, picks:[{t, y, k, p, tm, o, why}]}`, titles like the crew's favorites that aren't on the list, best first (`why` is the ids of the favorites each is like; TMDB's recommendations kept 12 hours) |
| GET | `/api/search?q=` | smart search suggestions from TMDB (`ready:false` until a key is set) |
| POST | `/api/tmdb` | `{key}`: save the TMDB key (laptop only) |
| GET | `/api/tailscale` | friends-from-anywhere status: `off`, `starting`, `login` (+`auth` link), `approve`, `on` (+`urls`), `error` (laptop only) |
| POST | `/api/tailscale` | `{on}`: turn it on or off (laptop only) |
