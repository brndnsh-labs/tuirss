package tui

import (
	"fmt"
	"os/exec"
	"runtime"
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
		m.width, m.height = msg.Width, msg.Height
		m.resizes++
		n := m.resizes
		m.do(tea.Tick(resizeSettle, func(time.Time) tea.Msg { return resizeSettledMsg{n} }))
	case resizeSettledMsg:
		if msg.n == m.resizes {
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

// settle re-renders the reader if needed and keeps cursors in range.
func (m *Model) settle() {
	m.cursor = clamp(m.cursor, 0, max(len(m.items)-1, 0))
	m.sideCursor = clamp(m.sideCursor, 0, max(len(m.side)-1, 0))
	if m.open == nil {
		m.fullscreen = false
		m.gfx.place = m.gfx.place[:0]
	}
	m.ensureReader()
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

	switch k {
	case "q":
		return true
	case "?":
		m.overlay = overlayHelp

	// Items
	case "j":
		m.step(1)
	case "k":
		m.step(-1)
	case "n", "down":
		m.cursor++
	case "p", "up":
		m.cursor--
	case "o", "enter":
		if it := m.current(); it != nil {
			if m.open != nil && m.open.ID == it.ID {
				m.closeReader()
			} else {
				m.openAt(m.cursor)
			}
		}
	case "space":
		switch {
		case m.open == nil:
			m.openAt(m.cursor)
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
	case "ctrl+d", "pgdown":
		m.scrollBy(max(m.reader.Height()/2, 1))
	case "ctrl+u", "pgup":
		m.scrollBy(-max(m.reader.Height()/2, 1))
	case "ctrl+e":
		m.stopScroll()
		m.reader.ScrollDown(1)
	case "ctrl+y":
		m.stopScroll()
		m.reader.ScrollUp(1)
	case "G", "end":
		m.cursor = len(m.items) - 1
	case "home":
		m.cursor = 0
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
	case "]", "tab":
		m.enterAccount(m.acct + 1)
	case "[", "shift+tab":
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
	case "f", "z":
		if m.open != nil {
			m.fullscreen = !m.fullscreen
		}
	case "/":
		m.searching = true
		m.search.SetValue(m.query)
		m.search.CursorEnd()
		m.do(m.search.Focus())
	case "esc":
		switch {
		case m.query != "":
			m.query = ""
			m.loadItems(0, false)
		case m.fullscreen:
			m.fullscreen = false
		case m.open != nil:
			m.closeReader()
		}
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
	case "s":
		m.selectSide(0)
	case "u", "f":
		m.openPicker()
	case "g":
		m.cursor = 0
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
		m.cursor++
		return
	case "up", "ctrl+p":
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
		m.flash("x expands/collapses folders: select one with J/K")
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
