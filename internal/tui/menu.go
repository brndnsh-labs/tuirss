package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// The menu (.) lists what can be done where you are. Choosing an item presses
// its shortcut for you, and the shortcut is shown beside it, so the menu
// teaches the keys and can't do anything different from them.
type menuItem struct {
	key   string // the shortcut
	label string // empty for a line between groups
	run   func() // instead of pressing key
}

type menu struct {
	title    string
	items    []menuItem
	cursor   int
	numbered bool // typing a number selects that item
	typed    int
}

func (m *Model) showMenu(mn menu) {
	// Tidy up after groups that turned out empty.
	var items []menuItem
	for _, it := range mn.items {
		if it.label == "" && (len(items) == 0 || items[len(items)-1].label == "") {
			continue
		}
		items = append(items, it)
	}
	for len(items) > 0 && items[len(items)-1].label == "" {
		items = items[:len(items)-1]
	}
	if len(items) == 0 {
		return
	}
	mn.items = items
	m.menu = mn
	m.overlay = overlayMenu
}

func (m *Model) openMenu() {
	line := menuItem{}
	var title string
	var items []menuItem
	switch m.place() {
	case placeFeeds:
		title = m.view.title
		if m.onAccount {
			title = m.account().Name
		}
		items = append(items, m.feedItems()...)
		items = append(items, line)
		items = append(items, m.subscriptionItems()...)
		items = append(items, line)
		for i, a := range m.accounts {
			if i != m.acct {
				items = append(items, menuItem{key: fmt.Sprintf("g %d", i+1), label: "Switch to " + a.Name, run: func() { m.enterAccount(i) }})
			}
		}
	case placeList:
		title = m.viewTitle()
		if it := m.current(); it != nil {
			title = headline(*it)
			items = append(items, menuItem{key: "o", label: "Read"})
			items = append(items, m.articleItems(*it)...)
			items = append(items, line, menuItem{key: "A", label: "Mark everything here as read"})
		}
		if m.query == "" && m.view.kind != sideStarred {
			show := "Show read articles too"
			if !m.unreadOnly {
				show = "Show only unread articles"
			}
			items = append(items, menuItem{key: "t", label: show})
		}
		if !m.compactList(m.layout().listH) {
			items = append(items, menuItem{key: "d", label: "Compact list"})
		} else if m.compact {
			items = append(items, menuItem{key: "d", label: "Roomy list"})
		}
		items = append(items, line, menuItem{key: "g u", label: "Jump to a feed…", run: m.openPicker})
		items = append(items, menuItem{key: "/", label: "Search…"})
	case placeArticle:
		title = headline(*m.open)
		if len(m.links) > 0 {
			items = append(items, menuItem{key: "l", label: "Open a link…"})
		}
		items = append(items, m.articleItems(*m.open)...)
		items = append(items, line)
		if m.fullscreen {
			items = append(items, menuItem{key: "f", label: "Show the list"})
		} else if m.layout().list {
			items = append(items, menuItem{key: "f", label: "Hide the list"})
		}
	}
	items = append(items, line, menuItem{key: "r", label: "Check for new articles"}, menuItem{key: "?", label: "All keys"})
	m.showMenu(menu{title: title, items: items})
}

func (m *Model) articleItems(it store.Item) []menuItem {
	star, read := "Star", "Mark as read"
	if it.Starred {
		star = "Remove star"
	}
	if it.Read {
		read = "Mark as unread"
	}
	var items []menuItem
	if it.URL != "" {
		items = append(items, menuItem{key: "v", label: "Open in browser"}, menuItem{key: "y", label: "Copy link"})
	}
	items = append(items, menuItem{key: "s", label: star}, menuItem{key: "m", label: read})
	if it.URL != "" && m.extractor != nil {
		full, always := "Get the full article", "Always get full articles from this feed"
		if m.wantFull(it) {
			full = "Show the feed's own text"
		}
		if it.FeedFullText {
			always = "Stop getting full articles from this feed"
		}
		items = append(items, menuItem{key: "e", label: full}, menuItem{key: "E", label: always})
	}
	return items
}

func (m *Model) feedItems() []menuItem {
	items := []menuItem{{key: "A", label: "Mark everything here as read"}}
	if m.onAccount {
		return items
	}
	_, managed := m.manager()
	switch m.view.kind {
	case sideFolder:
		if f, ok := m.selectedFolder(); ok {
			fold := "Fold"
			if f.collapsed {
				fold = "Unfold"
			}
			items = append(items, menuItem{key: "x", label: fold})
		}
		if managed {
			items = append(items, menuItem{key: "R", label: "Rename…"})
		}
	case sideFeed:
		if managed {
			items = append(items, menuItem{key: "R", label: "Rename or move…"}, menuItem{key: "D", label: "Unsubscribe…"})
		}
	}
	return items
}

func (m *Model) subscriptionItems() []menuItem {
	var items []menuItem
	if _, ok := m.manager(); ok {
		items = append(items, menuItem{key: "a", label: "Add a feed…"})
	}
	if _, ok := m.localAccount(); ok && m.importOPML != nil {
		label := "Import feeds from a file…"
		if m.account().Kind != store.KindLocal { // that's the only place they go
			label = "Import a file of feeds to Local…"
		}
		items = append(items, menuItem{key: "i", label: label})
	}
	if m.connector != nil {
		items = append(items, menuItem{key: "c", label: "Connect FreshRSS…"})
	}
	return items
}

// openLinks lists the open article's links, numbered like in its text.
func (m *Model) openLinks() {
	if len(m.links) == 0 {
		m.flash("no links in this article")
		return
	}
	mn := menu{title: "Open a link", numbered: true}
	for i, u := range m.links {
		mn.items = append(mn.items, menuItem{key: fmt.Sprint(i + 1), label: shortURL(u, menuWidth), run: func() { m.openURL(u) }})
	}
	m.showMenu(mn)
}

func (m *Model) menuKey(k string) (quit bool) {
	mn := &m.menu
	typed := mn.typed
	mn.typed = 0
	switch k {
	case "esc", "left", "h", "q", ".", "menu", "shift+f10":
		m.overlay = overlayNone
		return false
	case "down", "j", "ctrl+n", "tab":
		mn.move(1)
		return false
	case "up", "k", "ctrl+p", "shift+tab":
		mn.move(-1)
		return false
	case "home", "pgup":
		mn.cursor = 0
		return false
	case "end", "pgdown":
		mn.cursor = len(mn.items) - 1
		return false
	case "enter", "space", "right":
		return m.choose(mn.items[mn.cursor])
	}
	if mn.numbered {
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			d := int(k[0] - '0')
			if n := typed*10 + d; n >= 1 && n <= len(mn.items) {
				mn.typed = n
			} else if d >= 1 && d <= len(mn.items) {
				mn.typed = d
			}
			if mn.typed > 0 {
				mn.cursor = mn.typed - 1
			}
		}
		return false
	}
	for _, it := range mn.items {
		if it.label != "" && it.key == k {
			return m.choose(it)
		}
	}
	return false
}

func (m *Model) choose(it menuItem) (quit bool) {
	m.overlay = overlayNone
	if it.run != nil {
		it.run()
		return false
	}
	return m.pressed(it.key)
}

// move goes to the next item, past lines and around the ends.
func (mn *menu) move(delta int) {
	n := len(mn.items)
	mn.cursor = (mn.cursor + delta + n) % n
	if mn.items[mn.cursor].label == "" {
		mn.cursor = (mn.cursor + delta + n) % n
	}
}

const menuWidth = 50

func (m *Model) viewMenu() string {
	mn := &m.menu
	w := clamp(m.width-6, 16, menuWidth)
	rows := clamp(m.height-7, 1, len(mn.items))
	start := clamp(mn.cursor-rows/2, 0, len(mn.items)-rows)
	lines := []string{m.st.boxTitle.Render(ansi.Truncate(mn.title, w, "…")), ""}
	for i := start; i < start+rows; i++ {
		it := mn.items[i]
		if it.label == "" {
			lines = append(lines, m.st.sep.Render(strings.Repeat("─", w)))
			continue
		}
		key := m.st.boxKey.Render(it.key) + " "
		bar, label := "  ", it.label
		if i == mn.cursor {
			bar, label = m.st.bar.Render("▌ "), m.st.boxSel.Render(it.label)
		}
		row := fit(bar+fit(label, w-3-ansi.StringWidth(key)), w-ansi.StringWidth(key)) + key
		if i == mn.cursor {
			row = m.st.tint(row)
		}
		lines = append(lines, row)
	}
	return m.st.box.Padding(0, 1).Render(strings.Join(lines, "\n"))
}

// menuPosition puts the menu next to what it's about: beside the selected
// feed, under (or else above) the selected headline, or over the article.
func (m *Model) menuPosition(l layout, w, h int) (x, y int) {
	switch m.place() {
	case placeFeeds:
		x, y = l.sideW, l.top+m.sideRowY
	case placeList:
		if l.side {
			x = l.sideW + 1
		}
		x += itemGutter - 1
		y = l.top + m.cursorEnd
		if above := l.top + m.cursorTop - h; y+h > m.height-1 && above >= 0 {
			y = above
		}
	case placeArticle:
		x, y = l.readerX+(l.readerW-w)/2, l.readerY+(l.readerH-h)/3
	}
	// Keep clear of the hints at the bottom, if there's room to.
	return clamp(x, 0, max(m.width-w, 0)), clamp(y, 0, max(m.height-1-h, 0))
}
