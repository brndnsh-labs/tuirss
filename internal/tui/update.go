package tui

import (
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// resizeSettle is how long after the last resize the screen is drawn once more,
// with the terminal's scroll region reset. Bubble Tea scrolls by setting a
// region and then setting it back to the full height it knows of. If the window
// grows just then, as when a new window gets tiled, the terminal is left with
// a region that's too short, and later frames scroll inside it.
const resizeSettle = 300 * time.Millisecond

// resetScrollRegion saves and restores the cursor, which DECSTBM moves.
const resetScrollRegion = ansi.SaveCursor + "\x1b[r" + ansi.RestoreCursor

type resizeSettledMsg struct{ n int }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.cmds = m.cmds[:0]
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width == m.width && msg.Height == m.height {
			break // the answer to the check below: nothing new
		}
		m.resizing = m.width != 0 // the first size isn't a change
		m.width, m.height = msg.Width, msg.Height
		m.resizes++
		n := m.resizes
		m.do(tea.Tick(resizeSettle, func(time.Time) tea.Msg { return resizeSettledMsg{n} }))
	case resizeSettledMsg:
		if msg.n == m.resizes {
			m.resizing = false
			// A resize during startup can be missed, so ask for the size too.
			m.do(tea.Sequence(tea.Raw(resetScrollRegion), tea.ClearScreen, tea.RequestWindowSize))
		}
	case tea.KeyPressMsg:
		if quit := m.handleKey(msg); quit {
			return m, tea.Quit
		}
	case statusClearMsg:
		if msg.token == m.statusToken {
			m.status = ""
		}
	case refreshMsg:
		m.do(m.startSync())
		m.do(m.scheduleRefresh())
	case syncProgressMsg:
		m.syncProg, m.syncAcct = msg.p, msg.account
		m.do(m.waitSync())
	case syncDoneMsg:
		m.finishSync(msg)
	case spinMsg:
		m.ticking = false
		if m.syncing || len(m.fetching) > 0 || m.form.busy != "" {
			m.spin++
			m.startTicking()
		}
	case subscribedMsg:
		m.subscribed(msg)
	case editedMsg:
		m.edited(msg)
	case connectedMsg:
		m.connected(msg)
	case importedMsg:
		m.imported(msg)
	case browserMsg:
		m.fail(msg.err)
	case fullTextMsg:
		m.gotFullText(msg)
	case animMsg:
		m.animStep()
	case imageLoadedMsg:
		m.imageLoaded(msg)
	case revealMsg:
		m.gfx.revealing, m.gfx.revealNow = false, true
	case restedMsg:
		m.gotRest(msg)
	case nextImagesMsg:
		m.gotNextImages(msg)
	case tea.ImageSupportMsg:
		m.imageSupport(msg)
	case tea.FocusMsg:
		m.blurred = false
	case tea.BlurMsg:
		m.blurred = true
	default:
		if m.themeReply(msg) {
			break
		}
		if m.overlay == overlayForm {
			m.formInput(msg)
		} else if m.searching {
			var cmd tea.Cmd
			m.search, cmd = m.search.Update(msg)
			m.do(cmd)
		}
	}
	m.settle()
	cmds := append([]tea.Cmd(nil), m.cmds...)
	return m, tea.Batch(cmds...)
}

// settle re-renders the reader if needed, keeps cursors in range and loads
// more of the list when it's running out.
func (m *Model) settle() {
	m.cursor = clamp(m.cursor, 0, max(len(m.items)-1, 0))
	m.sideCursor = clamp(m.sideCursor, 0, max(len(m.side)-1, 0))
	m.loadMore()
	if m.open == nil {
		m.fullscreen = false
		m.gfx.place = m.gfx.place[:0]
	}
	m.ensureReader()
	m.settleRest()
	m.settleImages()
	m.settleMargins()
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (quit bool) {
	k := msg.String()
	if k == "ctrl+c" {
		return true
	}
	if m.confirm != nil {
		c := m.confirm
		m.confirm = nil
		if k == "y" || k == "Y" || k == "enter" {
			c.yes()
		} else {
			m.flash("cancelled")
		}
		return false
	}
	switch m.overlay {
	case overlayHelp:
		if k == "?" || k == "esc" || k == "q" || k == "enter" {
			m.overlay = overlayNone
		}
		return false
	case overlayPicker:
		m.pickerKey(msg)
		return false
	case overlayForm:
		m.formKey(msg)
		return false
	case overlayMenu:
		return m.menuKey(k)
	}
	if m.welcoming() {
		return m.welcomeKey(k)
	}
	if m.searching {
		m.searchKey(msg)
		return false
	}
	if m.pendingG {
		m.pendingG = false
		m.gKey(k)
		return false
	}

	return m.pressed(k)
}

// pressed handles a key that isn't going to an overlay or a text field.
func (m *Model) pressed(k string) (quit bool) {
	if m.place() == placeFeeds && needsArticle(k) {
		m.flash("choose an article first: → goes to the list")
		return false
	}
	switch k {
	case "q":
		return true
	case "?":
		m.overlay = overlayHelp

	case ".", "menu", "shift+f10":
		m.openMenu()

	// Getting around: see nav.go
	case "down":
		m.vertical(1)
	case "up":
		m.vertical(-1)
	case "right", "l":
		m.forward()
	case "left", "h":
		m.left()
	case "esc":
		m.back()
	case "enter":
		if m.place() == placeArticle {
			m.openMenu()
		} else {
			m.enter()
		}
	case "tab", "shift+tab":
		if m.inFeeds {
			m.goToList()
		} else {
			m.goToFeeds()
		}
	case "pgdown":
		m.page(1)
	case "pgup":
		m.page(-1)
	case "ctrl+d":
		m.page(0.5)
	case "ctrl+u":
		m.page(-0.5)
	case "G", "end":
		m.toEnd(1)
	case "home":
		m.toEnd(-1)

	// Items
	case "j", "n", "k", "p":
		delta := 1
		if k == "k" || k == "p" {
			delta = -1
		}
		switch {
		case m.place() == placeFeeds:
			m.moveInFeeds(delta)
		case m.place() == placeList && (k == "n" || k == "p"):
			m.cursor += delta
		default:
			m.step(delta)
		}
	case "o":
		if m.place() == placeArticle {
			m.closeReader()
		} else {
			m.enter()
		}
	case "space":
		switch {
		case m.place() != placeArticle:
			m.enter()
		case !m.atBottom():
			m.scrollBy(m.reader.Height())
		default:
			m.step(1)
		}
	case "shift+space", "b":
		switch {
		case m.open == nil:
		case !m.atTop():
			m.scrollBy(-m.reader.Height())
		default:
			m.step(-1)
		}
	case "ctrl+e":
		m.stopScroll()
		m.reader.ScrollDown(1)
	case "ctrl+y":
		m.stopScroll()
		m.reader.ScrollUp(1)
	case "s":
		if it := m.current(); it != nil {
			m.toggleStar(m.cursor)
		}
	case "m":
		if it := m.current(); it != nil {
			m.setRead(m.cursor, !it.Read)
		}
	case "A":
		m.askMarkAllRead()
	case "v":
		m.openInBrowser()
	case "y":
		m.yank()
	case "e":
		m.toggleFull()
	case "E":
		m.toggleFeedFull()
	case "t":
		m.unreadOnly = !m.unreadOnly
		m.loadItems(0, true)
		if m.unreadOnly {
			m.flash("showing unread articles")
		} else {
			m.flash("showing all articles")
		}

	// Sidebar and accounts
	case "J", "N":
		m.selectSide(m.sideCursor + 1)
	case "K", "P":
		m.selectSide(m.sideCursor - 1)
	case "]":
		m.enterAccount(m.acct + 1)
	case "[":
		m.enterAccount(m.acct - 1)
	case "x":
		m.toggleFolder()
	case "a":
		m.askSubscribe()
	case "i":
		m.askImport()
	case "c":
		m.askConnect()
	case "R":
		m.askEdit()
	case "D":
		m.askUnsubscribe()
	case "g":
		m.pendingG = true

	// Layout
	case "d":
		m.compact = !m.compact
		switch {
		case m.compact:
			m.flash("compact list")
		case m.compactList(m.layout().listH):
			m.flash("this window is too short for the roomy list")
		default:
			m.flash("roomy list")
		}
	case "u":
		m.showSidebar = !m.showSidebar
		m.goToList()
	case "f", "z":
		if m.open != nil {
			m.fullscreen = !m.fullscreen
		}
	case "/":
		m.goToList()
		m.searching = true
		m.search.SetValue(m.query)
		m.search.CursorEnd()
		m.do(m.search.Focus())
	case "r":
		if m.syncing {
			m.flash("already syncing…")
		} else {
			m.loudSync = true
			m.do(m.startSync())
		}
	}
	return false
}

// step moves to the next/previous item and opens it, Google Reader style. If
// nothing is open yet, it opens the item under the cursor.
func (m *Model) step(delta int) {
	if len(m.items) == 0 {
		return
	}
	if m.open == nil {
		m.openAt(m.cursor)
		return
	}
	next := m.cursor + delta
	if next < 0 || next >= len(m.items) {
		if delta > 0 {
			m.flash("that's the last article")
		}
		return
	}
	m.openAt(next)
}

func (m *Model) gKey(k string) {
	switch k {
	case "a", "h":
		m.selectSide(1)
		m.goToList()
	case "s":
		m.selectSide(0)
		m.goToList()
	case "u", "f":
		m.openPicker()
	case "g":
		m.toEnd(-1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		i := int(k[0] - '1')
		if i < len(m.accounts) {
			m.enterAccount(i)
		}
	}
}

func (m *Model) searchKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "esc":
		m.searching = false
		m.search.Blur()
		if m.query != "" {
			m.query = ""
			m.loadItems(0, false)
		}
		return
	case "enter":
		m.searching = false
		m.search.Blur()
		return
	case "down", "ctrl+n":
		m.closeReader() // the cursor is leaving the open article
		m.cursor++
		return
	case "up", "ctrl+p":
		m.closeReader()
		m.cursor--
		return
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	m.do(cmd)
	if v := m.search.Value(); v != m.query {
		m.query = v
		m.closeReader()
		m.loadItems(0, false)
	}
}

func (m *Model) toggleFolder() {
	if m.sideCursor >= len(m.side) || m.side[m.sideCursor].kind != sideFolder {
		m.flash("x folds and unfolds folders: select one first")
		return
	}
	id := m.side[m.sideCursor].id
	m.collapsed[id] = !m.collapsed[id]
	m.reloadSidebar()
}

func (m *Model) askMarkAllRead() {
	q := m.itemQuery()
	q.UnreadOnly, q.IncludeIDs = true, nil
	n, err := m.store.CountItems(m.ctx, q)
	if err != nil {
		m.fail(err)
		return
	}
	if n == 0 {
		m.flash("nothing unread here")
		return
	}
	m.confirm = &confirmation{
		prompt: fmt.Sprintf("Mark %d articles in %s as read?", n, m.viewTitle()),
		yes:    m.markAllRead,
	}
}

type browserMsg struct{ err error }

func (m *Model) targetURL() string {
	if it := m.current(); it != nil && it.URL != "" {
		return it.URL
	}
	if m.open != nil {
		return m.open.URL
	}
	return ""
}

func (m *Model) openInBrowser() {
	u := m.targetURL()
	if u == "" {
		m.flash("this article has no link")
		return
	}
	m.openURL(u)
}

// openURL opens a link from a feed. Feeds can contain anything, so only web
// and mail links are handed to the system.
func (m *Model) openURL(raw string) {
	p, err := url.Parse(raw)
	if err != nil || !slices.Contains([]string{"http", "https", "mailto"}, p.Scheme) {
		m.flash("tuirss only opens web and mail links")
		return
	}
	u := p.String()
	m.flash("opening in browser…")
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	m.do(func() tea.Msg {
		cmd := exec.Command(opener, u)
		if err := cmd.Start(); err != nil {
			return browserMsg{fmt.Errorf("opening browser: %w", err)}
		}
		go cmd.Wait()
		return nil
	})
}

func (m *Model) yank() {
	u := m.targetURL()
	if u == "" {
		m.flash("this article has no link")
		return
	}
	m.do(tea.SetClipboard(u))
	m.flash("✓ copied link")
}
