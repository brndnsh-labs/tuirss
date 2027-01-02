# tuirss

Terminal RSS reader in Go (Bubble Tea v2) for local feeds and FreshRSS.
User docs: README.md. Release process: RELEASING.md. Plans: ROADMAP.md.

## Commands

- Build: `go build -o bin/tuirss ./cmd/tuirss`
- Before pushing, run what CI runs: `gofmt -l .` (must print nothing),
  `go vet ./...`, `go test -race ./...`. CI also runs a GoReleaser snapshot
  build, so check config changes with
  `go run github.com/goreleaser/goreleaser/v2@latest release --snapshot --clean`.
- `go install ./cmd/tuirss` updates the maintainer's installed copy in
  `~/go/bin`. Do it after changes they'll want to use.

## Architecture

- **The UI never waits on the network.** Backends (`internal/local`,
  `internal/freshrss`, both implementing `internal/backend`) sync into the
  SQLite store, and the TUI reads and writes only the store. Network work
  started by the TUI (sync, full-text and image fetches) runs in `tea.Cmd`s.
- **Read/star changes on synced accounts go through the outbox.**
  `store.SetRead`, `SetStarred` and `MarkAllRead` queue them. FreshRSS
  `push()` sends them at the start of each sync, and `ApplyRemoteState`
  never overwrites a flag that still has a pending change.
- **Feed changes on synced accounts are online-only.** `backend.Manager` makes
  them on the server, then refreshes the store from the server's own list, since
  FreshRSS can answer OK without doing what was asked.
- **Cleaned-up local items** (`store.Cleanup`) are remembered in the `cleaned`
  table, because feeds go on listing them. Anything that deletes items from a
  feed that stays subscribed has to do the same.
- **Lists load a page at a time** (`loadMore` in `internal/tui/model.go`), so
  `m.items` may not be all there is. Count with the store instead.
- **Stay CGO-free.** SQLite is `modernc.org/sqlite` (pure Go), which is what
  lets GoReleaser cross-compile every target. Don't add C dependencies.
- **Migrations** are embedded files, `internal/store/migrations/NNNN_name.sql`.
  Add a new numbered file; never edit one that has shipped. Go code that must
  run after a migration goes in `migrationHooks`.
- **Inline images** are drawn by Bubble Tea (`View.Images`), which picks the
  terminal's protocol. `viewImages` in `internal/tui/images.go` places them for
  each frame. They sit on top of the text, so overlays must hide them.
- **Bubble Tea encodes images while the UI waits**, so `internal/images`
  hands it pictures that are already scaled to whole cells and, for Sixel,
  reduced to its colors. Sixel pictures are cut into strips that are revealed
  a few per frame. Hidden ones stay in the view with an empty clip: leaving
  them out would throw away their encoding.
- **Image sizes outlive their pixels.** `images.Cache` drops pictures when
  it's over its limit but never their sizes, which the article is laid out
  with. Only images near the viewport are loaded again (`settleImages`);
  loading all that are missing would never end in an article with more than
  fit.
- **The likely next article is made ready** (`internal/tui/ahead.go`): the one
  under the cursor once it rests there, or the one after the open one. Nothing
  may be open then, so sizes come from `openLayout`, not `layout`.
- **Rows mustn't look moved while Sixel pictures are shown**, or Bubble Tea has
  the terminal scroll them and pieces of pictures stay behind. That's what the
  no-break spaces in the article's margins are for (`settleMargins`).
- **Theme colors** are ANSI palette indexes (`internal/tui/styles.go`), so
  tuirss follows the terminal's theme. Don't hard-code RGB colors. Secondary
  text and the accent are derived from what the terminal (or Omarchy's current
  theme) reports, in `internal/tui/theme.go`; use `p.muted` for text, since
  palette color 8 is unreadable in many themes. Backgrounds go through
  `styles.tint`, which does nothing until the terminal's background is known.
- **Getting around** (`internal/tui/nav.go`): the keyboard is in the feeds, the
  list or the article (`Model.place`). Arrows, enter and escape follow that,
  and an open article is always the one under the list's cursor. Menu items
  press their own shortcut, so add the key first.
- **List rows vary in height.** `itemRenderer.height` must match what
  `itemRenderer.rows` draws, since scrolling is worked out from it.
- **Redrawing the open article in place** is `readerStale = true`. Clearing
  `readerKey` sends the reader back to the top.
- **Upgrading `modernc.org/sqlite`:** keep `modernc.org/libc` at exactly the
  version sqlite's own go.mod names, even when a newer one exists.
- **Feed items without a GUID** are identified by their link, so a parser
  change that alters links brings old articles back as unread. Compare before
  and after on real feeds when upgrading gofeed.
- Charm libraries are the v2 modules under `charm.land/…`; their APIs differ
  from the v1 `github.com/charmbracelet/…` docs most examples use.

## Testing safely

- **Never run dev builds against the maintainer's real data or FreshRSS
  server.** Point `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME` and
  `XDG_CACHE_HOME` at a scratch directory. To test with realistic data, copy
  the database and use a config whose `[[freshrss]]` url is unreachable (e.g.
  `https://freshrss.invalid`), so nothing can sync or push.
- Tests must not use the network or the real keyring: use `httptest` servers
  and `keyring.MockInit()`.
- TUI unit tests drive the model with key messages. The helpers in
  `internal/tui/tui_test.go` include `press` (which lets scroll animations
  finish) and `checkView` (which checks every line fits the terminal).
- For a real terminal, run the binary in a detached tmux session
  (`tmux -L tuirss-test new-session -d -x 150 -y 40 '…'`, then `send-keys`
  and `capture-pane -p`). Pause between keys: Escape followed quickly by a
  key arrives as alt+key.
- tmux captures can't show sixel images, and terminal windows mustn't open on
  the maintainer's desktop. To see images, run foot in an invisible sway
  (`WLR_BACKENDS=headless WLR_RENDERER=pixman`, its own `XDG_RUNTIME_DIR`, and
  `WAYLAND_DISPLAY` and `DISPLAY` unset) and take screenshots with `grim`. To
  find leftovers, compare one with the same state after a resize, which draws
  everything again. The maintainer still judges how it looks and feels.

## Conventions

- This repo's git config uses the maintainer's GitHub no-reply email. Keep
  it, so personal addresses stay out of the public history.
- The repo is public: docs and examples use generic names
  (`freshrss.example.com`), never the maintainer's own servers or accounts.
- Update ROADMAP.md when a feature is finished or deferred.
- New user-facing keys go in the menu (`openMenu` in `internal/tui/menu.go`)
  where they apply, the help overlay (`helpSections` in
  `internal/tui/overlay.go`) and, if notable, the README.
