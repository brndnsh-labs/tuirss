# tuirss

A terminal RSS reader for local feeds and FreshRSS, with Google Reader-style
keyboard shortcuts. See [ROADMAP.md](ROADMAP.md) for what's next.

![tuirss in a wide window: feeds on the left, headlines in the middle, and an
open article with an image on the right](docs/screenshot.png)

## Install

**Download:** grab the archive for your system from
[Releases](https://github.com/brndnsh-labs/tuirss/releases) (Linux and macOS,
x86-64 and ARM), unpack it, and put `tuirss` somewhere on your `PATH`.

**With Go 1.27+:**

```sh
go install github.com/brndnsh-labs/tuirss/cmd/tuirss@latest
```

**From a clone:** `go build -o bin/tuirss ./cmd/tuirss` (and `go test ./...`).
`tuirss version` shows which build you're running. See
[RELEASING.md](RELEASING.md) for how releases are made. Passwords are stored with the Secret Service API
(gnome-keyring, KeePassXC, …) unless you set `password_command`.

## Local feeds

tuirss fetches these itself and keeps everything in a database on your
computer, so they need no account or server. Press `a` and paste a feed's
address, or any page that links to its feed. `R` renames a feed or moves it to
another folder (on a folder, it renames the folder), and `D` unsubscribes.
To bring feeds over from another reader, export them there as OPML and press
`i`, or run `tuirss import subscriptions.opml`.

## FreshRSS

1. In FreshRSS, enable the API (Settings → Authentication → "Allow API access")
   and set an API password (Settings → Profile → API management).
2. In tuirss, press `c` and enter your server's address, your username and that
   API password. tuirss checks them, then starts syncing.

What you read and star syncs back to the server in the background; if you're
offline it's queued and sent on the next sync.

`a`, `R` and `D` work here as they do for local feeds, and change your
subscriptions on the server, so you need to be online. FreshRSS keeps feeds that
aren't in a folder in its default one.

The password goes in your keyring, and the account is added to
`~/.config/tuirss/config.toml`. `tuirss login` does the same from the command
line. To get the password from a command instead of the keyring, add the account
to the config yourself:

```toml
[[freshrss]]
name = "Home"                       # shown in the sidebar
url = "https://freshrss.example.com"
username = "your-freshrss-username"
password_command = "pass show freshrss"
```

## Keys

The arrow keys are enough to get around. tuirss has three places: your feeds,
their headlines, and the open article. `↑`/`↓` move through the one you're in
(or scroll the article), `→` or `enter` goes in, and `←` or `esc` goes back.

`.` opens a menu of what you can do where you are, such as starring an article
or renaming a feed, with each action's shortcut beside it. In an open article,
`enter` opens it too, and `→` lists the article's links.

Google Reader's keys work as well: `j`/`k` open the next/previous article,
`space` pages down and then goes on to the next one, `s` stars, `m` toggles
read, `v` opens the browser, `J`/`K` switch feeds and `g u` jumps to one.
`/` searches, `[`/`]` switch accounts, and `?` shows all keys.

**Layout** follows the window. Wide ones show the sidebar, list and article
side by side; in a tall half-screen tile, the list moves above the open
article, so both get the full width. `d` switches to a compact list with one
line per article (`compact_list = true` in the config makes that the default),
`u` hides the sidebar, and `f` shows only the article.

<img src="docs/half-width.png" width="480" alt="tuirss in a half-screen window, with the list above the open article">

**Full articles:** for feeds that only send a teaser, `e` fetches the article
from the web page and shows it in the reader (cached after the first fetch);
`E` makes a feed always do this.

**Images** are drawn inline with whatever your terminal supports, detected
automatically: Kitty graphics (kitty, Ghostty), iTerm2 images, or sixel (foot).
Other terminals, such as Alacritty, show a coarser version made of colored
blocks. Set `TUIRSS_IMAGES=0` to show `▣` placeholders instead.

tuirss gets an article's images before you open it: the selected one's while
you're in the list, and the next one's while you read. The sites they're on can
see that, even if you never open it; set `preload_images = false` in the config
if you'd rather they didn't. (Feeds set to always show full articles have those
fetched early too, whatever this is set to.) Images are
also kept on disk, up to 200 MB, so they show right away next time and work
offline. Ones you haven't looked at for 30 days are deleted. `image_cache_mb`
changes the limit, and `0` keeps none.

**Colors** come from your terminal's theme and follow it when it changes. On
[Omarchy](https://omarchy.org), tuirss also uses the current theme's accent.

**Old articles** are deleted 180 days after you last read them, so the database
doesn't grow forever. Unread and starred ones are always kept. Set
`keep_read_days` in the config to change that, or to `0` to keep everything. This
only affects tuirss's own copy, not what's on a FreshRSS server.

**Animations:** the reader scrolls smoothly, and articles that arrive while
you're reading pulse briefly as the unread counts count up. Set
`animations = false` in the config to turn both off.

**Notifications:** set `notifications = true` in the config to hear about
articles that arrive while tuirss is open and you're in another window. Your
terminal has to support them (foot, Ghostty and kitty do).

**Unread sparklines** show when your unread articles were published, one bar
per day with today on the right: the last 7 days beside each feed and folder
(when the sidebar is wide enough), and the last 14 for the current view in
the header. A backlog that's all on the left is old news.

## Command line

```sh
tuirss                                 # open the reader
tuirss add lwn.net -folder Tech        # a feed URL or any page that links to one
tuirss import subscriptions.opml       # adds feeds, then refreshes
tuirss refresh
tuirss feeds
tuirss items -unread -n 20
tuirss export > backup.opml
tuirss remove 3
```

## Files

| What   | Where                                |
|--------|--------------------------------------|
| Config | `~/.config/tuirss/config.toml` (a commented example is written on first run) |
| Data   | `~/.local/share/tuirss/tuirss.db`    |
| Images | `~/.cache/tuirss/images/` (safe to delete) |
| Log    | `~/.local/state/tuirss/tuirss.log` (`TUIRSS_DEBUG=1` for more detail) |

## Layout

```
cmd/tuirss/         CLI entry point and subcommands
internal/backend/   Backend interface every account type implements
internal/local/     Local feeds: fetching, discovery, conversion, sync
internal/freshrss/  FreshRSS: Google Reader API client and sync
internal/neterr/    plain-language network errors
internal/secret/    passwords from password_command or the keyring
internal/tui/       Bubble Tea interface
internal/render/    article HTML → styled terminal text
internal/images/    downloading, caching and preparing images
internal/htmltext/  HTML → plain text (search, excerpts)
internal/store/     SQLite cache (the UI reads only from here)
internal/opml/      OPML import/export
internal/config/    config.toml loading and validation
internal/paths/     XDG paths
internal/format/    display helpers shared by CLI and TUI
```

Backends sync remote state into the store; the UI never waits on the network.

## License

MIT — see [LICENSE](LICENSE).
