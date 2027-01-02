package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/format"
	"github.com/brndnsh-labs/tuirss/internal/htmltext"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

type layout struct {
	top, bodyH         int // the first row under the header, and how many there are
	sideW, listW       int
	listH              int
	readerW, readerH   int
	readerX, readerY   int
	side, list, reader bool
	stacked            bool // the list sits above the article, not beside it
}

const (
	threePanes  = 130 // columns needed for sidebar, list and article side by side
	stackHeight = 36  // rows needed to put the list above the article
	roomyHeight = 30  // rows needed to spend one on space under the header
)

// layout decides which panes fit. Wide windows show sidebar | list | article.
// In narrower ones an open article takes over: tall windows (half a screen,
// say) keep a short list above it, so headlines and article both get the full
// width; short ones show the article beside the list or on its own.
func (m *Model) layout() layout {
	w := m.width
	l := layout{top: 1}
	if m.height >= roomyHeight {
		l.top = 2
	}
	l.bodyH = max(m.height-l.top-1, 1)
	l.listH, l.readerH, l.readerY = l.bodyH, l.bodyH, l.top
	open := m.open != nil
	if open && m.fullscreen {
		l.reader, l.readerW = true, w
		return l
	}
	if open && w < threePanes && m.height >= stackHeight {
		l.list, l.reader, l.stacked = true, true, true
		l.listW, l.readerW = w, w
		l.listH = m.compactRows(clamp(l.bodyH/4, 7, 13))
		l.readerH = l.bodyH - l.listH - 1 // and a line between them
		l.readerY = l.top + l.listH + 1
		return l
	}
	if m.inFeeds && !open && w < 60 {
		l.side, l.sideW = true, w // no room for anything beside it
		return l
	}
	l.list = !open || w >= 110
	l.reader = open || w >= threePanes
	l.side = (m.showSidebar || m.inFeeds) && w >= 60 && !(open && w < threePanes)

	panes := 0
	for _, on := range []bool{l.side, l.list, l.reader} {
		if on {
			panes++
		}
	}
	avail := w - (panes - 1) // one column per separator
	if l.side {
		l.sideW = clamp(w/5, 24, 34)
		l.readerX += l.sideW + 1
	}
	rest := avail - l.sideW
	switch {
	case l.list && l.reader:
		l.listW = clamp(rest*2/5, 32, 64)
		l.readerW = rest - l.listW
		l.readerX += l.listW + 1
	case l.list:
		l.listW = rest
	default:
		l.readerW = rest
	}
	return l
}

// openLayout is the layout with an article open, even while none is.
func (m *Model) openLayout() layout {
	if m.open == nil {
		feeds := m.inFeeds
		m.open, m.inFeeds = &store.Item{}, false
		defer func() { m.open, m.inFeeds = nil, feeds }()
	}
	return m.layout()
}

func (m *Model) View() tea.View {
	var v tea.View
	v.AltScreen = true
	v.ReportFocus = m.notify
	unread := 0
	for _, n := range m.unreadByAcct {
		unread += n
	}
	v.WindowTitle = "tuirss"
	if unread > 0 {
		v.WindowTitle = fmt.Sprintf("tuirss (%d)", unread)
	}
	if m.width == 0 || m.height == 0 {
		v.SetContent("")
		return v
	}
	l := m.layout()
	var panes [][]string
	if m.welcoming() {
		l = layout{top: l.top, bodyH: l.bodyH}
		panes = append(panes, m.viewWelcome(m.width, l.bodyH))
	}
	if l.side {
		panes = append(panes, m.viewSidebar(l.sideW, l.bodyH))
	}
	if l.stacked {
		rows := m.viewList(l.listW, l.listH)
		rows = append(rows, m.st.sep.Render(strings.Repeat("─", l.listW)))
		panes = append(panes, append(rows, m.viewReader(l.readerW, l.readerH)...))
	} else {
		if l.list {
			panes = append(panes, m.viewList(l.listW, l.listH))
		}
		if l.reader {
			panes = append(panes, m.viewReader(l.readerW, l.readerH))
		}
	}
	sep := m.st.sep.Render("│")
	var b strings.Builder
	b.WriteString(m.viewHeader(m.width))
	b.WriteString(strings.Repeat("\n", l.top))
	for row := 0; row < l.bodyH; row++ {
		for i, p := range panes {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(p[row])
		}
		b.WriteByte('\n')
	}
	b.WriteString(m.viewStatus(m.width))
	screen := b.String()

	if box := m.viewOverlay(); box != "" {
		if lipgloss.Width(box) > m.width || lipgloss.Height(box) > m.height {
			box = strings.Join(block(box, min(lipgloss.Width(box), m.width), min(lipgloss.Height(box), m.height)), "\n")
		}
		x := max((m.width-lipgloss.Width(box))/2, 0)
		y := max((m.height-lipgloss.Height(box))/3, 0)
		if m.overlay == overlayMenu {
			x, y = m.menuPosition(l, lipgloss.Width(box), lipgloss.Height(box))
		}
		screen = lipgloss.NewCompositor(
			lipgloss.NewLayer(screen),
			lipgloss.NewLayer(box).X(x).Y(y).Z(1),
		).Render()
	}
	v.SetContent(screen)
	v.Images = m.viewImages(l)
	return v
}

// fit pads or truncates a styled line to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if sw := ansi.StringWidth(s); sw > w {
		s = ansi.Truncate(s, w, "…")
	}
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// block fits text into exactly h lines of width w.
func block(text string, w, h int) []string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = fit(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return out
}

// spread puts left and right on one line of width w.
func spread(left, right string, w int) string {
	gap := w - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return fit(left, w)
	}
	return left + strings.Repeat(" ", gap) + right
}

// --- header and status -----------------------------------------------------

func (m *Model) viewTitle() string {
	if m.query != "" {
		return fmt.Sprintf("“%s”", m.query)
	}
	return m.view.title
}

func (m *Model) viewHeader(w int) string {
	if m.welcoming() {
		return fit(m.st.logo.Render("◆ tuirss"), w)
	}
	sep := m.st.crumbSep.Render(" › ")
	crumbs := []string{m.account().Name}
	if m.query != "" {
		crumbs = append(crumbs, "Search", m.viewTitle())
	} else {
		if m.view.kind == sideFeed && m.view.folder != "" {
			crumbs = append(crumbs, m.view.folder)
		}
		crumbs = append(crumbs, m.view.title)
	}
	left := m.st.logo.Render("◆ tuirss") + " " + m.st.crumb.Render(strings.Join(crumbs, sep))

	var right string
	switch {
	case m.query != "":
		right = m.countItems("result")
	case m.view.kind == sideStarred:
		right = fmt.Sprintf("%d starred", m.starred)
	case m.unreadOnly:
		right = fmt.Sprintf("%d unread", m.count("s:"+m.view.key(), m.view.unread))
	default:
		right = "all · " + m.countItems("article")
	}
	right = m.st.headerRight.Render(right + " ")
	// The current view's unread sparkline, when there's room for it.
	if m.query == "" && m.view.kind != sideStarred && slices.ContainsFunc(m.view.spark, func(n int) bool { return n > 0 }) {
		spark := m.st.headerRight.Render(fmt.Sprintf("%dd ", sparkDays)) +
			sparkline(m.view.spark, sparkDays, m.st.sparkBar, m.st.sparkBase) + "  "
		if ansi.StringWidth(left)+ansi.StringWidth(spark+right)+2 <= w {
			right = spark + right
		}
	}
	return spread(left, right, w)
}

// countItems is how many items the list has, or "1000+" if they aren't all
// loaded.
func (m *Model) countItems(noun string) string {
	if m.more {
		return fmt.Sprintf("%d+ %ss", len(m.items), noun)
	}
	return plural(len(m.items), noun)
}

func (m *Model) viewStatus(w int) string {
	var right string
	switch {
	case m.syncing:
		right = m.st.spinner.Render(spinner[m.spin%len(spinner)]) + m.st.status.Render(" syncing")
		if m.syncProg.Total > 0 {
			right += m.st.status.Render(fmt.Sprintf(" %d/%d", m.syncProg.Done, m.syncProg.Total))
		}
	case len(m.fetching) > 0:
		right = m.st.spinner.Render(spinner[m.spin%len(spinner)]) + m.st.status.Render(" fetching article")
	case !m.lastSync.IsZero():
		right = m.st.status.Render("synced " + format.Ago(m.lastSync, m.now()))
		if !strings.HasPrefix(format.Ago(m.lastSync, m.now()), "just") {
			right += m.st.status.Render(" ago")
		}
	}
	if m.open != nil {
		if pct := m.reader.ScrollPercent(); m.reader.TotalLineCount() > m.reader.Height() {
			right = m.st.status.Render(fmt.Sprintf("%3.0f%%  ", pct*100)) + right
		}
	}
	if m.welcoming() {
		right = ""
	}
	room := w - ansi.StringWidth(right) - 3

	var left string
	switch {
	case m.confirm != nil:
		left = m.st.key.Render(" ? ") + m.confirm.prompt + m.st.status.Render("  y/n")
	case m.overlay == overlayMenu:
		left = " " + m.hints(room, [][2]string{{"↑↓", "choose"}, {"enter", "do it"}, {"esc", "close"}})
	case m.searching:
		m.search.SetWidth(max(w-30, 10))
		left = " " + m.search.View()
	case m.pendingG:
		left = m.st.status.Render(" g… ") + m.hints(room-4, [][2]string{{"u", "jump to feed"}, {"a", "all"}, {"s", "starred"}, {"1-9", "account"}, {"g", "top"}})
	case m.status != "":
		st := m.st.ok
		if m.statusErr {
			st = m.st.errMsg
		}
		left = " " + st.Render(m.status)
	case m.welcoming():
		left = " " + m.hints(room, [][2]string{{"↑↓", "choose"}, {"enter", "select"}, {"?", "help"}, {"q", "quit"}})
	default:
		left = " " + m.hints(room, m.placeHints())
	}
	return spread(left, right+" ", w)
}

// hints shows keys and what they do, as many as there's room for.
func (m *Model) hints(room int, pairs [][2]string) string {
	var out string
	for i, p := range pairs {
		next := m.st.key.Render(p[0]) + " " + m.st.status.Render(p[1])
		if i > 0 {
			next = m.st.status.Render(" · ") + next
		}
		if ansi.StringWidth(out+next) > room && i > 0 {
			break
		}
		out += next
	}
	return out
}

// --- sidebar ---------------------------------------------------------------

func (m *Model) viewSidebar(w, h int) []string {
	var top []string
	accounts := m.accounts
	if len(accounts) == 1 && m.acctErr[accounts[0].ID] == "" {
		accounts = nil // the header names it already
	}
	for i, a := range accounts {
		mark, name := m.st.acct.Render("◇"), m.st.acct.Render(a.Name)
		if i == m.acct {
			mark, name = m.st.acctMark.Render("◆"), m.st.acctActive.Render(a.Name)
		}
		count := ""
		if n := m.count("a:"+a.ID, m.unreadByAcct[a.ID]); n > 0 {
			count = m.st.sideCount.Render(fmt.Sprint(n))
		}
		if m.acctErr[a.ID] != "" {
			count = m.st.sideErr.Render("!") + " " + count
		}
		bar, focused := " ", m.onAccount && i == m.acct
		if focused {
			bar = m.st.bar.Render("▌")
		}
		row := fit(spread(bar+mark+" "+name, count+" ", w), w)
		if focused {
			row = m.st.tint(row)
		}
		top = append(top, row)
	}
	if len(m.accounts) == 0 {
		top = append(top, m.st.sideEmpty.Render(" no accounts configured"))
	}
	if len(top) > 0 {
		top = append(top, m.st.sep.Render(strings.Repeat("─", w)))
	}

	rows := h - len(top)
	if rows <= 0 {
		return block(strings.Join(top, "\n"), w, h)
	}
	// keep the cursor visible
	if m.sideCursor < m.sideOffset {
		m.sideOffset = m.sideCursor
	}
	if m.sideCursor >= m.sideOffset+rows {
		m.sideOffset = m.sideCursor - rows + 1
	}
	m.sideOffset = clamp(m.sideOffset, 0, max(len(m.side)-rows, 0))

	// One column for counts, sized to the widest visible one, so the
	// sparklines to its left line up.
	end := min(len(m.side), m.sideOffset+rows)
	countW := 0
	for _, e := range m.side[m.sideOffset:end] {
		if n := m.count("s:"+e.key(), e.unread); n > 0 {
			countW = max(countW, len(fmt.Sprint(n)))
		}
	}
	// bar + deepest indent + icon + space, then the title, the sparkline and
	// the count, each after a space
	spark := w-(1+2+2)-sideSparkMinTitle-(1+sideSparkDays)-(1+countW)-1 >= 0

	m.sideRowY = len(top) + m.sideCursor - m.sideOffset
	if m.onAccount {
		m.sideRowY = m.acct
	}
	lines := top
	for i := m.sideOffset; i < end; i++ {
		lines = append(lines, m.sideRow(m.side[i], i == m.sideCursor, w, countW, spark))
	}
	if len(m.feeds) == 0 && len(m.accounts) > 0 {
		lines = append(lines, "", m.st.sideEmpty.Render(" no feeds yet"))
	}
	return block(strings.Join(lines, "\n"), w, h)
}

func (m *Model) sideRow(e sideEntry, selected bool, w, countW int, spark bool) string {
	focused := selected && m.inFeeds && !m.onAccount
	var icon string
	switch e.kind {
	case sideStarred:
		icon = m.st.star.Render("★")
	case sideAll:
		icon = m.st.dot.Render("◉")
	case sideFolder:
		icon = m.st.muted.Render("▾")
		if e.collapsed {
			icon = m.st.muted.Render("▸")
		}
	case sideFeed:
		icon = " "
		if e.hasErr {
			icon = m.st.sideErr.Render("!")
		}
	}
	title := m.st.sideItem.Render(e.title)
	if e.unread == 0 && e.kind != sideStarred {
		title = m.st.sideEmpty.Render(e.title)
	}
	if selected {
		title = m.st.sideSel.Render(e.title)
	}
	bar := " "
	if focused {
		bar = m.st.bar.Render("▌")
	}
	indent := strings.Repeat("  ", e.depth)
	count := ""
	if n := m.count("s:"+e.key(), e.unread); n > 0 {
		count = m.st.sideCount.Render(fmt.Sprint(n))
	}
	left := bar + indent + icon + " " + title
	right := strings.Repeat(" ", max(countW-ansi.StringWidth(count), 0)) + count
	if spark {
		line := strings.Repeat(" ", sideSparkDays)
		if e.kind != sideStarred {
			bars := m.st.sparkQuiet
			if selected {
				bars = m.st.sparkBar
			}
			line = sparkline(e.spark, sideSparkDays, bars, m.st.sparkBase)
		}
		right = line + " " + right
	}
	row := fit(left, w-ansi.StringWidth(right)-2) + " " + right + " "
	if focused {
		row = m.st.tint(row)
	}
	return row
}

// --- item list -------------------------------------------------------------

func dayLabel(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time { y, mo, d := x.Date(); return time.Date(y, mo, d, 0, 0, 0, 0, time.Local) }
	diff := int(day(now).Sub(day(t)).Hours() / 24)
	switch {
	case diff <= 0:
		return "Today"
	case diff == 1:
		return "Yesterday"
	case diff < 7:
		return t.Format("Monday")
	case t.Year() == now.Year():
		return t.Format("January 2")
	default:
		return t.Format("January 2, 2006")
	}
}

func (m *Model) viewList(w, h int) []string {
	if len(m.items) == 0 {
		msg := "No articles"
		switch {
		case m.query != "":
			msg = "No matches"
		case m.acctErr[m.account().ID] != "" && (len(m.feeds) == 0 || m.view.kind == sideAll):
			msg = "Couldn't sync " + m.account().Name + "\n\n" + lipgloss.Wrap(m.acctErr[m.account().ID], max(w-6, 10), " ")
		case len(m.feeds) == 0 && m.syncing:
			msg = "No subscriptions yet\n\nsyncing with the server…"
		case len(m.feeds) == 0 && m.account().Kind != store.KindLocal:
			msg = "No subscriptions yet\n\npress a to add one"
		case len(m.feeds) == 0:
			msg = "No feeds yet\n\npress a to add one, or import a list with\ntuirss import feeds.opml"
		case m.view.kind == sideFeed && m.feedErr(m.view.id) != "":
			msg = "Couldn't fetch this feed\n\n" + lipgloss.Wrap(m.feedErr(m.view.id), max(w-6, 10), "")
		case m.view.kind == sideStarred:
			msg = "Nothing starred yet\n\npress s on an article"
		case m.unreadOnly:
			msg = "✓ All caught up\n\npress t to show read articles"
		}
		return block(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, m.st.splash.Align(lipgloss.Center).Render(msg)), w, h)
	}

	now := m.now()
	compact := m.compactList(h)
	r := itemRenderer{m: m, w: w, now: now, compact: compact}
	r.multiFeed = m.view.kind != sideFeed || m.query != ""
	r.dots = !m.unreadOnly || m.query != "" || m.view.kind == sideStarred
	if compact {
		for _, it := range m.items {
			r.agoW = max(r.agoW, ansi.StringWidth(format.Ago(it.PublishedAt, now)))
		}
	}

	// Lay the whole list out, but only render the rows that show.
	type entry struct {
		y, item int // item is -1 for a day's heading
		day     string
	}
	var entries []entry
	y, lastDay := 0, ""
	var top, bottom int // the cursor's rows, with the heading above it
	var cursorY int     // and without
	for i, it := range m.items {
		start := y
		if d := dayLabel(it.PublishedAt, now); d != lastDay {
			entries = append(entries, entry{y: y, item: -1, day: d})
			lastDay = d
			y++
		}
		entries = append(entries, entry{y: y, item: i})
		if i == m.cursor {
			cursorY = y
		}
		y += r.height(it)
		if i == m.cursor {
			top, bottom = start, y
		}
	}

	// Keep a few rows in sight around the cursor, to see what's coming.
	margin := min(4, h/4)
	if bottom+margin > m.listOffset+h {
		m.listOffset = bottom + margin - h
	}
	if top-margin < m.listOffset {
		m.listOffset = top - margin
	}
	m.listOffset = clamp(m.listOffset, 0, max(y-h, 0))
	m.cursorTop, m.cursorEnd = cursorY-m.listOffset, bottom-m.listOffset

	lines := make([]string, 0, h)
	for i, e := range entries {
		end := y
		if i+1 < len(entries) {
			end = entries[i+1].y
		}
		if end <= m.listOffset || e.y >= m.listOffset+h {
			continue
		}
		rows := []string{" " + m.st.day.Render(strings.ToUpper(e.day))}
		if e.item >= 0 {
			rows = r.rows(m.items[e.item], e.item == m.cursor && !m.inFeeds)
		}
		for j, row := range rows {
			if at := e.y + j; at >= m.listOffset && at < m.listOffset+h {
				lines = append(lines, row)
			}
		}
	}
	return block(strings.Join(lines, "\n"), w, h)
}

// compactRows is how many rows a compact list of every article needs, up to
// limit.
func (m *Model) compactRows(limit int) int {
	now, rows, lastDay := m.now(), 0, ""
	for _, it := range m.items {
		if rows >= limit {
			break
		}
		if d := dayLabel(it.PublishedAt, now); d != lastDay {
			lastDay = d
			rows++
		}
		rows++
	}
	return clamp(rows, 1, limit)
}

// compactList reports whether a list h rows tall shows one line per article.
func (m *Model) compactList(h int) bool { return m.compact || h < 24 }

func (m *Model) feedErr(id int64) string {
	for _, f := range m.feeds {
		if f.ID == id {
			return f.LastError
		}
	}
	return ""
}

// itemRenderer draws articles in the list. Normally that's the headline, on up
// to two lines, then where it's from and how old it is, then a blank line. A
// compact list has one line per article.
type itemRenderer struct {
	m         *Model
	w         int
	now       time.Time
	compact   bool
	multiFeed bool // name the feed
	dots      bool // mark unread articles; pointless where all of them are
	agoW      int  // compact: width of the age column
}

const (
	itemGutter   = 3  // the cursor bar, the mark and a space
	compactFeedW = 18 // compact: width of the feed column
)

func headline(it store.Item) string {
	if title := strings.Join(strings.Fields(it.Title), " "); title != "" {
		return title
	}
	return "(untitled)"
}

func (r itemRenderer) titleW() int { return max(r.w-itemGutter-1, 4) }

func (r itemRenderer) height(it store.Item) int {
	switch {
	case r.compact:
		return 1
	case ansi.StringWidth(headline(it)) > r.titleW():
		return 4
	}
	return 3
}

func (r itemRenderer) rows(it store.Item, cur bool) []string {
	st := &r.m.st
	bar := " "
	if cur {
		bar = st.bar.Render("▌")
	}
	mark := " "
	glyph, pulsing := r.m.pulse(it.ID)
	pulsing = pulsing && !it.Read
	switch {
	case it.Starred:
		mark = st.star.Render("★")
	case pulsing:
		mark = st.fresh.Render(glyph)
	case !it.Read && r.dots:
		mark = st.dot.Render("●")
	}
	style := st.titleUnread
	switch {
	case cur:
		style = st.titleCur
	case pulsing:
		style = st.freshTitle
	case it.Read:
		style = st.titleRead
	}
	ago := format.Ago(it.PublishedAt, r.now)

	if r.compact {
		right := st.meta.Render(strings.Repeat(" ", max(r.agoW-ansi.StringWidth(ago), 0)) + ago)
		if r.multiFeed && r.w >= 70 {
			right = st.meta.Render(fit(it.FeedTitle, compactFeedW)) + "  " + right
		}
		title := style.Render(ansi.Truncate(headline(it), max(r.w-itemGutter-ansi.StringWidth(right)-3, 4), "…"))
		return []string{r.finish(spread(bar+mark+" "+title, right+" ", r.w), cur)}
	}

	var rows []string
	for i, line := range clampLines(headline(it), r.titleW(), 2) {
		if i > 0 {
			mark = " "
		}
		rows = append(rows, r.finish(bar+mark+" "+style.Render(line), cur))
	}
	meta := it.FeedTitle + " · " + ago
	if !r.multiFeed {
		meta = ago
		if about := cmp.Or(r.m.excerpt(it), it.Author); about != "" {
			meta += " · " + about
		}
	}
	meta = ansi.Truncate(meta, r.titleW(), "…")
	return append(rows, r.finish(bar+"  "+st.meta.Render(meta), cur), "")
}

func (r itemRenderer) finish(row string, cur bool) string {
	row = fit(row, r.w)
	if cur {
		row = r.m.st.tint(row)
	}
	return row
}

// clampLines wraps s to at most n lines of width w, with an ellipsis if there
// was more.
func clampLines(s string, w, n int) []string {
	if ansi.StringWidth(s) <= w {
		return []string{s}
	}
	lines := strings.Split(ansi.Wrap(s, w, ""), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	if len(lines) > n {
		lines[n-1] = ansi.Truncate(strings.Join(lines[n-1:], " "), w, "…")
		lines = lines[:n]
	}
	return lines
}

func (m *Model) excerpt(it store.Item) string {
	if e, ok := m.excerpts[it.ID]; ok {
		return e
	}
	src := it.Summary
	if src == "" {
		src = it.Content
	}
	e := htmltext.Excerpt(src, 200)
	m.excerpts[it.ID] = e
	return e
}
