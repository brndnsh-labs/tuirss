# Roadmap

## v1

- [x] **M0 — Scaffold:** config, XDG paths, SQLite store + migrations, file logging
- [x] **M1 — Local feeds:** RSS/Atom/JSON parsing, concurrent conditional fetching,
      dedupe, feed autodiscovery, OPML import/export, CLI (`add`, `remove`,
      `import`, `export`, `feeds`, `refresh`, `items`)
- [x] **M2 — Core TUI:** Bubble Tea, responsive three-pane layout, Reeder-style
      account switcher above folders, Google Reader keymap, HTML → terminal
      renderer, `v` open in browser, `?` help, `/` search (SQLite FTS5)
- [x] **M3 — FreshRSS:** Google Reader API (`/api/greader.php`), `tuirss login`
      with keyring / `password_command`, incremental sync, outbox for offline
      actions with retry
- [x] **M4 — Polish:**
  - [x] theme follows the terminal's palette (so Omarchy themes apply)
  - [x] sync spinner, reading-time estimates
  - [x] full-text extraction for summary-only feeds (`e` / `E`)
  - [x] inline sixel images in the reader (pulled forward from post-v1)
  - [x] tested against a live FreshRSS server
  - [x] smooth scrolling and new-article highlights (`animations = false` to disable)
  - [x] unread sparklines (sidebar and header)
  - [x] readable secondary text in every theme, Omarchy accents, live theme switches

## After v1

- [x] Manage local subscriptions and folders from inside the TUI (`a`, `R`, `D`)
- [x] Kitty graphics, iTerm2 images and a block-character fallback, besides sixel
- [x] Friendlier network error messages
- [x] Welcome screen, and connecting FreshRSS (`c`) or importing OPML (`i`) in the TUI
- [x] Desktop notifications for new articles (`notifications = true`)
- [x] Easier skimming: bold headlines on up to two lines, a compact list (`d`),
      and the list above the article in half-width windows
- [x] Get around with the arrow keys, a menu of actions (`.`), and opening an
      article's links from the keyboard
- [x] Add, rename, move and remove FreshRSS feeds from inside the TUI
- [x] Lists load more articles as you scroll, however many there are
- [x] Old read articles are cleaned up (`keep_read_days`)
- [x] Images are ready when you open an article: the selected and next one's
      are preloaded, and they're cached on disk (`preload_images`, `image_cache_mb`)
- Rename, edit and remove accounts from inside the TUI
- `:` command palette (`:subscribe`, `:import`, `:unsubscribe`, …)
- Full-screen image viewer (zoom into a comic)
- Pipe an article to a command (`|` → `$PAGER`, summarizer, notes script)
- Follow permanent redirects (301/308) by updating the stored feed URL
- Mouse support (wheel scrolling in the reader, click to select)
- FreshRSS: first sync caches at most 3000 unread/starred articles (newest
  first); fetch older ones on demand
- Show the number of changes waiting to sync in the status bar
