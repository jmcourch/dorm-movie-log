# Dorm Movie Log

A small self-hosted website for Jake, Liam and Owen's dorm movie list: what we've **watched** and what's **up next**. It runs on Jacob's Windows laptop, starts with Windows, and saves everything locally.

## Features

- Sign in by picking your name. Password: `1234` (both are in `settings.txt`: see [Make it your own](#make-it-your-own))
- See who else has the site open, next to your name (a hollow dot means their page has been idle for a minute)
- Devices are remembered by IP address (plus a browser cookie), so friends don't have to keep signing in
- Add, edit, move and remove titles on both lists; changes show up for everyone within ~5 seconds
- Per-person ratings out of 10 stars (in half stars) with an average, notes, watched dates, "added by"
- A poster reel in the header: drag or swipe it, tap a poster to bring it forward, switch between Top rated, Recent and Up next, or hit "Spin for tonight" to land on a random Up next pick
- Crew Wrapped: a Wrapped tab with the crew's stats as cards (crowd favorite, harshest critic, taste match, most controversial, hot takes, decades, movie night, and with smart search on, top genres and hours watched), which also plays as a full-screen story
- Blurbs: with smart search on, the laptop looks up a few lines on what each title is about (TMDB's overview). They show in the details window, and Up next tickets show the first two lines to help pick what to watch
- Trailers and where to watch: with smart search on, a title's details show its trailer (it plays over the page, from YouTube), the US services streaming it, free or to rent or buy (from TMDB, data by JustWatch), and its main actors
- Discover: with smart search on, a tab that's the crew's own movie theater. One title at a time goes up on the big screen, with why it was picked, its trailer and where to stream it. Pass or say "I'm in" (buttons, a swipe or the arrow keys) and you take your seat in the front row; once two of you are in, it goes on Up next by itself. A letterboard picks the mood (the crew's picks, just for you, make us laugh, scare us, hidden gems and more), titles that need one more wait below as tickets, and every poster on the current screen hangs on the wall
- More like this: with smart search on, the Up next tab suggests titles like the crew's favorites (watched, rated 7 of 10 stars or more) that aren't on the list yet, from TMDB's recommendations. Tap one for its blurb, trailer and cast, then add it to Up next (or to Watched, to rate it)
- Crew vs. TMDB: with smart search on, a title's details put the crew's average next to TMDB users' score both out of 10, and a movie links to its Letterboxd page (Letterboxd has no open API, so the page links there rather than reading it)
- The details window glows in its poster's own color (worked out in the page from the poster image; posters with no strong color keep the usual gold)
- Sort by order added, A to Z, top rated (with smart search on, a title nobody has rated yet goes by TMDB users' score, which its ticket shows) or not rated by you (the ones you still need to rate come first). Watched opens on top rated, Up next in the order added
- Tickets or a poster wall; on a computer the page uses the full width (2–3 columns of tickets, a centred details dialog with a big poster)
- Posters are kept on the laptop: each is downloaded once (shrunk if it's big) into `%LOCALAPPDATA%\DormMovieLog\posters`, so pages load them from the laptop instead of the internet, and browsers keep them for a year
- Data stored in `%LOCALAPPDATA%\DormMovieLog\data.json` (previous save kept as `data.json.bak`)

## Make it your own

Running it for your own friends? Everything you'd want to change is in one text file, `settings.txt`, in `%LOCALAPPDATA%\DormMovieLog` next to the list. The app writes it the first time it runs. Open it from the Start menu (**Dorm Movie Log settings**) or with **Edit settings** at the bottom of the page on the laptop, change what's after the `=` signs, save, and reload the page. There's no need to restart anything.

| Setting | What it changes | Default |
| --- | --- | --- |
| `password` | what friends type to sign in | `1234` |
| `names` | the names on the sign-in screen, separated by commas, up to 12 ("Someone else" is always there too) | `Jake, Liam, Owen` |
| `laptop_owner` | whose laptop runs the site, for messages like "Can't reach Jacob's laptop" (blank says "the laptop") | `Jacob` |
| `tmdb_key` | a free [TMDB](https://www.themoviedb.org/settings/api) key for smart search, posters, trailers and More like this (blank uses the one set with "Turn on smart search") | blank |

Delete the file to go back to the defaults. A development build keeps its own copy in its `-data` folder.

A new install starts with an empty list: add what you've watched, or what's up next, and the poster reel, Spin for tonight and Crew Wrapped fill in as you go.

## How it's built

- `main.go` — Go web server, standard library only. Serves the page (compressed, and kept by browsers until the laptop is updated) and a small JSON API, stores data in one JSON file.
- `settings.go` — `settings.txt`: the password, the names, whose laptop it is and the TMDB key. Read again whenever it changes (checked when someone uses the site, never on a timer).
- `tailscale.go` — "friends from anywhere": the app joins Tailscale itself (via [`tsnet`](https://tailscale.com/kb/1244/tsnet)) as a machine called `dorm-movie-log` and serves the same site there on port 80, for when campus Wi-Fi blocks phones from reaching the laptop. Off until turned on from the laptop. The only non-standard-library code.
- `web/index.html` — the whole front end (HTML, CSS, JS in one file), embedded into the exe at build time.
- `msg_windows.go` / `msg_other.go` — error message box on Windows, console print elsewhere.
- `power_windows.go` / `power_other.go` — runs the server at Low priority in Windows efficiency mode (EcoQoS), and starts the browser it opens at normal priority. With nobody connected it uses no CPU; the page also pauses its animations and checks for changes less often after a minute without input.
- `build/installer.nsi` — NSIS script for the Windows installer (Program Files install, Startup shortcut with `-background`, a Start menu shortcut for the settings (`-settings` opens `settings.txt` in Notepad), firewall rules for port 8080 and for Tailscale's UDP traffic, uninstaller).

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
| GET | `/api/session` | who you are (`user` empty if signed out), crew list, whose laptop it is (`owner`), LAN URLs, Tailscale URLs (`ts`) |
| POST | `/api/login` | `{user, pass}` |
| POST | `/api/logout` | forgets this device |
| GET | `/api/items?since=rev` | list (or `{same:true}` if unchanged), with who's online: `on:[{n, away}]` (`&idle=1` from a page nobody has touched for a minute) |
| POST | `/api/items` | add `{t, y, k, l}` (title, year, movie/show, watched/next) |
| PATCH | `/api/items/{id}` | any of `t y k l n d`, or `rate` (0.25–5 in quarters, shown as half a star to 10 stars; 0 clears) for the signed-in user |
| DELETE | `/api/items/{id}` | remove |
| GET | `/api/items/{id}/extras` | trailer (YouTube id), US streaming services, main actors and TMDB users' score for one title, from TMDB: `{ready, region, x:{tm, trailer, tname, score, votes, link, stream, free, rent, cast}}` (`score` out of 10) (`ready:false` until a key is set; answers kept 12 hours) |
| GET | `/api/extras?tm=movie/949` | the same for a title that isn't on the list (a pick in More like this) |
| GET | `/posters/{name}` | a poster kept on the laptop (the item's `pf`); browsers keep it for a year, and a missing file redirects to the original link |
| GET | `/api/picks` | More like this: `{ready, favs, picks:[{t, y, k, p, tm, o, why}]}`, titles like the crew's favorites that aren't on the list, best first (`why` is the ids of the favorites each is like; TMDB's recommendations kept 12 hours) |
| GET | `/api/discover?show=crew` | Discover: `{ready, favs, no, picks:[{t, y, k, p, tm, o, why, b, g, sc}]}`, the titles on one of its screens (`crew`, `you`, `laugh`, `scare`, `mind`, `boom`, `cry`, `short`, `gems`, `new`, `old`, `shows`) that aren't on the list and you haven't voted on (`b` is a wide still, `no` the ids others want that you passed on; kept 12 hours) |
| POST | `/api/wants` | vote in Discover: `{"tm": "movie/949", "v": 1}` (1 in, -1 pass, 0 takes it back). With two people in, the title goes on Up next and the answer has `match`. The shortlist is `wants` in `/api/items` |
| GET | `/api/search?q=` | smart search suggestions from TMDB (`ready:false` until a key is set) |
| POST | `/api/tmdb` | `{key}`: save the TMDB key (laptop only; refused while `settings.txt` has one) |
| POST | `/api/settings` | `{}`: open `settings.txt` in Notepad on the laptop (laptop only) |
| GET | `/api/tailscale` | friends-from-anywhere status: `off`, `starting`, `login` (+`auth` link), `approve`, `on` (+`urls`), `error` (laptop only) |
| POST | `/api/tailscale` | `{on}`: turn it on or off (laptop only) |

## License

MIT: see [LICENSE](LICENSE). Use it, change it, run it for your own friends. Movie details and posters come from TMDB (and Wikipedia) and stay theirs: this product uses the TMDB API but is not endorsed or certified by TMDB. Where-to-watch data is from JustWatch, via TMDB.
