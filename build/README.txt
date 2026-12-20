DORM MOVIE LOG
==============

What it is
  A small website that runs on this laptop so Jake, Liam and Owen can keep
  the dorm's Watched and Up next lists together.

Opening it
  - On this laptop: double-click "Dorm Movie Log" on the desktop or in the
    Start menu. It opens http://localhost:8080 in your browser.
  - It also starts quietly every time Windows starts (no window pops up).
  - It's built to stay out of the way: it runs in Windows efficiency mode
    (the leaf in Task Manager) and uses no CPU while nobody has the site
    open. An open page holds still after a minute without input and wakes
    up when someone moves the mouse or touches the screen.
  - Friends on the same Wi-Fi: the page shows the address to give them at the
    bottom, something like http://192.168.1.23:8080
  - Friends anywhere else, or if the Wi-Fi blocks them: see "Friends from
    anywhere" below.

Signing in
  Pick your name, password 1234 (unless it was changed in the settings,
  below). The site remembers each device (by its network address, plus a
  browser cookie), so nobody has to sign in again unless they tap "Sign
  out" or their phone/laptop gets a new address and its cookie was cleared.
  Next to your name you can see who else has the site open: a green dot
  means they're on it now, a hollow one that they've left it sitting.

Ratings
  Tap a watched title's rating badge (or the title) and give it half a star
  to 10 stars: tap a star, or slide your finger along them, and tap the
  left side of a star for a half (on a computer, the arrow keys work too).
  Tap your own rating again to take it away. The badge shows the crew's
  average out of 10 and how many of you rated it. Ratings from before the
  switch to 10 stars count double: 4 stars became 8.
  "Top rated" in the sort menu puts the best ones first. With smart search
  on (below), a title nobody has rated yet goes by TMDB users' score,
  shown on its ticket.
  "Not rated by you" puts the ones you still haven't rated first.

The poster reel and Spin for tonight
  The posters at the top turn by themselves. Drag or swipe them, tap a
  poster to bring it to the front, and tap the front one to open it.
  Switch between Top rated, Recent and Up next above the reel.
  Can't decide what to watch? "Spin for tonight" spins the Up next list
  and lands on a random pick.
  Prefer posters to tickets? Tap "Posters" next to the sort menu.

Crew Wrapped
  The Wrapped tab shows the crew's stats since move-in: the crowd favorite,
  the harshest critic, who agrees most (taste match), the most controversial
  pick, everyone's hot takes, your era, movie night, and a card just for
  whoever is signed in. Tap "Play Crew Wrapped" to watch it as a story: it
  moves on by itself, hold to pause, tap the left side to go back.
  Top genres and hours watched need smart search turned on (below): the
  laptop then looks up each title's genres and running time from TMDB.

Trailers, where to watch and the cast
  With smart search on (below), open any title to see its trailer, where
  it's streaming in the US, free, or to rent or buy, and its main actors.
  Tap the trailer to play it big; tap Close or press Esc when you're done.
  Tap a service's logo to see all the options.

Discover
  With smart search on, the Discover tab is your own movie theater: one
  movie at a time goes up on the big screen, with its trailer and where to
  stream it. Tap "I'm in" or "Pass" (or swipe, or use the arrow keys). When
  two of you are in, it goes on Up next by itself. Pick a mood from the board
  under the screen, and look for tickets that need one more vote.

More like this
  With smart search on, the Up next tab suggests movies and shows like the
  crew's favorites (anything you've watched and rated 7 stars or more on
  average) that aren't on the list yet. Tap "+ Up next" to add one, or tap
  its poster to see what it's about, its trailer and cast first. Seen it
  already? "Seen it: add to Watched" adds it and opens it so you can rate it.

Crew vs. TMDB, and Letterboxd
  With smart search on, a title's details show the crew's average next to
  what TMDB's users give it, both out of 10, and say who likes it more.
  Movies also get a "See it on Letterboxd" button that opens the film's
  Letterboxd page, with its rating and reviews.
  The details window glows in the colors of the poster.

Posters and smart search
  Posters are looked up automatically (the laptop needs internet for that),
  and the laptop keeps its own copy of each one, so pages load them quickly
  from the laptop instead of from the internet. If one is wrong,
  open the title and paste a different image link, or clear the box to
  search again.
  Smart search suggests the exact movie or show while you type a new title,
  with poster and year, and gives every title a blurb: a few lines on what
  it's about, shown when you open it (Up next tickets show the first two
  lines, to help pick what to watch). It needs a free key from
  themoviedb.org, set up once on this laptop: click "Turn on smart search"
  at the bottom of the page and follow the steps. Without it, typing a name
  and pressing Enter still works.

Friends from anywhere (when the Wi-Fi blocks them)
  Campus Wi-Fi often won't let phones reach the laptop. Tailscale (free) gets
  around that, and it also works off campus. It's built into this app, so the
  laptop needs nothing else.
  1. On this laptop, click "Let friends connect from anywhere" at the bottom
     of the page, then "Turn on".
  2. Click "Sign in to Tailscale" and sign in (or make a free account).
  3. The page then shows the addresses to give friends. In the Tailscale
     admin console, find "dorm-movie-log", open its ... menu, choose Share,
     and send each friend the invite link.
  4. Each friend installs the Tailscale app (App Store, Google Play or
     tailscale.com/download), signs in, opens the invite, and then opens
     the address with Tailscale switched on.
  Tip: in the same ... menu, choose "Disable key expiry" so the laptop isn't
  signed out of Tailscale every few months.

Settings (password, names, TMDB key)
  On the laptop, open "Dorm Movie Log settings" from the Start menu (or
  tap "Edit settings" at the bottom of the page there). That opens
  settings.txt in Notepad: change what's after the = signs, save, then
  reload the page. No restart needed. You can change the password, the
  names on the sign-in screen, whose laptop it is, and the TMDB key.
  Devices that already signed in stay signed in.

Updates
  Installing a newer version over this one keeps your list and settings.
  Pages people have open switch to the new version by themselves (if
  someone is typing, it waits until they're done).

Where your data lives
  %LOCALAPPDATA%\DormMovieLog\data.json   (the list)
  %LOCALAPPDATA%\DormMovieLog\data.json.bak  (previous save)
  %LOCALAPPDATA%\DormMovieLog\server.log  (who added/removed what)
  %LOCALAPPDATA%\DormMovieLog\settings.txt  (password, names, TMDB key)
  %LOCALAPPDATA%\DormMovieLog\posters\    (copies of the posters)
  %LOCALAPPDATA%\DormMovieLog\tailscale\  (Tailscale sign-in, if turned on)
  Paste %LOCALAPPDATA%\DormMovieLog into File Explorer's address bar to find
  it. Copy data.json somewhere safe now and then as a backup.
  Uninstalling keeps your data.

If friends can't connect
  - The laptop has to be on and awake (closing the lid usually sleeps it).
  - Campus Wi-Fi often blocks devices from talking to each other. If that's
    the case, turn on "Friends from anywhere" (above), or connect everyone to
    one phone's hotspot.
  - The installer adds Windows Firewall rules for port 8080 and Tailscale.
    If you use a different antivirus/firewall, allow DormMovieLog.exe there
    too.

Stopping it
  Task Manager > Details > DormMovieLog.exe > End task. To stop it starting
  with Windows: Task Manager > Startup apps > Dorm Movie Log > Disable.
