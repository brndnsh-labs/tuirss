package tui

import "strings"

// Getting around: there are three places, side by side in a wide window. The
// arrow keys work on the one you're in: up and down move through it (or
// scroll), right or enter goes deeper, left or escape goes back.
//
//	feeds → headlines → article
//
// An open article is always the one under the list's cursor.
type place int

const (
	placeFeeds place = iota
	placeList
	placeArticle
)

const arrowLines = 3 // how far the up and down keys scroll an article

func (m *Model) place() place {
	switch {
	case m.open != nil:
		return placeArticle
	case m.inFeeds:
		return placeFeeds
	}
	return placeList
}

func (m *Model) goToFeeds() {
	if m.open != nil {
		m.closeReader()
	}
	m.inFeeds, m.onAccount = true, false
}

func (m *Model) goToList() { m.inFeeds, m.onAccount = false, false }

// selectedFolder is the folder selected in the sidebar, if one is.
func (m *Model) selectedFolder() (sideEntry, bool) {
	if m.onAccount || m.sideCursor >= len(m.side) || m.side[m.sideCursor].kind != sideFolder {
		return sideEntry{}, false
	}
	return m.side[m.sideCursor], true
}

// enter opens what's selected.
func (m *Model) enter() {
	if m.place() == placeFeeds {
		m.goToList()
	} else {
		m.openAt(m.cursor)
	}
}

// goToAccount puts the sidebar's cursor on an account, which shows all of its
// articles.
func (m *Model) goToAccount(i int) {
	if i != m.acct {
		m.enterAccount(i)
	}
	m.selectSide(1)
	m.onAccount = true
}

// forward is the right arrow.
func (m *Model) forward() {
	switch m.place() {
	case placeFeeds:
		if f, ok := m.selectedFolder(); ok && f.collapsed {
			m.toggleFolder()
			return
		}
		m.goToList()
	case placeList:
		m.openAt(m.cursor)
	case placeArticle:
		m.openLinks()
	}
}

// back leaves the innermost thing you're in.
func (m *Model) back() {
	switch {
	case m.fullscreen:
		m.fullscreen = false
	case m.open != nil:
		m.closeReader()
	case m.query != "":
		m.clearSearch()
	default:
		if !m.inFeeds {
			m.goToFeeds()
		}
	}
}

// left is back, and in the feeds it folds folders like a file tree does.
func (m *Model) left() {
	if m.place() != placeFeeds {
		m.back()
		return
	}
	if f, ok := m.selectedFolder(); ok {
		if !f.collapsed {
			m.toggleFolder()
		}
		return
	}
	if m.onAccount || m.sideCursor >= len(m.side) || m.side[m.sideCursor].depth == 0 {
		return
	}
	for i := m.sideCursor; i >= 0; i-- {
		if m.side[i].kind == sideFolder {
			m.selectSide(i)
			return
		}
	}
}

// vertical is the up and down arrows.
func (m *Model) vertical(delta int) {
	switch m.place() {
	case placeFeeds:
		m.moveInFeeds(delta)
	case placeList:
		m.cursor += delta
	case placeArticle:
		m.stopScroll()
		if delta > 0 {
			m.reader.ScrollDown(arrowLines)
		} else {
			m.reader.ScrollUp(arrowLines)
		}
	}
}

// moveInFeeds moves one row in the sidebar, where the accounts (if there are
// several) are above the feeds.
func (m *Model) moveInFeeds(delta int) {
	switch {
	case m.onAccount && delta > 0 && m.acct == len(m.accounts)-1:
		m.selectSide(0)
	case m.onAccount:
		if i := m.acct + delta; i >= 0 && i < len(m.accounts) {
			m.goToAccount(i)
		}
	case delta < 0 && m.sideCursor == 0:
		if len(m.accounts) > 1 {
			m.goToAccount(m.acct)
		}
	default:
		m.selectSide(m.sideCursor + delta)
	}
}

// page moves by a screenful, or a part of one.
func (m *Model) page(screens float64) {
	rows := func(h int) int {
		n := max(int(float64(h)*max(screens, -screens)), 1)
		if screens < 0 {
			return -n
		}
		return n
	}
	l := m.layout()
	switch m.place() {
	case placeFeeds:
		m.selectSide(clamp(m.sideCursor+rows(l.bodyH), 0, len(m.side)-1))
	case placeList:
		per := 3 // rows an article takes, mostly
		if m.compactList(l.listH) {
			per = 1
		}
		m.cursor += rows(l.listH / per)
	case placeArticle:
		m.scrollBy(rows(m.reader.Height()))
	}
}

// toEnd goes to the very top (-1) or bottom (1).
func (m *Model) toEnd(dir int) {
	switch m.place() {
	case placeFeeds:
		m.selectSide(clamp(dir*len(m.side), 0, len(m.side)-1))
	case placeList:
		m.cursor = clamp(dir*len(m.items), 0, len(m.items)-1)
	case placeArticle:
		m.scrollBy(dir * m.reader.TotalLineCount())
	}
}

func (m *Model) clearSearch() {
	var keep int64
	if it := m.current(); it != nil {
		keep = it.ID
	}
	m.query = ""
	m.loadItems(keep, false)
}

// needsArticle reports whether a key acts on an article. In the feeds none is
// highlighted, so it would act on one you can't tell.
func needsArticle(k string) bool { return len(k) == 1 && strings.Contains("smvyeE", k) }

// placeHints are the keys shown at the bottom, most useful first.
func (m *Model) placeHints() [][2]string {
	menu := [2]string{".", "menu"}
	switch m.place() {
	case placeFeeds:
		into := [2]string{"→", "articles"}
		if f, ok := m.selectedFolder(); ok && f.collapsed {
			into[1] = "unfold"
		}
		return [][2]string{{"↑↓", "choose"}, into, menu, {"/", "search"}, {"?", "help"}}
	case placeArticle:
		space := "page down"
		if m.atBottom() {
			space = "next article"
		}
		return [][2]string{{"↑↓", "scroll"}, {"space", space}, {"←", "back"}, menu, {"j/k", "next/prev"}, {"?", "help"}}
	}
	left := [2]string{"←", "feeds"}
	if m.query != "" {
		left[1] = "clear search"
	}
	return [][2]string{{"↑↓", "choose"}, {"enter", "read"}, left, menu, {"/", "search"}, {"?", "help"}}
}
