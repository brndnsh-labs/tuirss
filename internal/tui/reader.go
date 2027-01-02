package tui

import (
	"fmt"
	"net/url"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/brndnsh-labs/tuirss/internal/htmltext"
	"github.com/brndnsh-labs/tuirss/internal/render"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

const (
	readerPad  = 2  // at least this much space beside the text
	maxMeasure = 80 // comfortable line length for reading
)

// column is the article's place in a pane w wide: centered, with its line
// length kept comfortable.
func column(w int) (pad, measure int) {
	measure = min(max(w-2*readerPad, 20), maxMeasure)
	return max((w-measure)/2, readerPad), measure
}

// ensureReader re-renders the open article when it or the pane width changes.
func (m *Model) ensureReader() {
	l := m.layout()
	if m.open == nil || !l.reader {
		return
	}
	m.reader.SetWidth(l.readerW)
	m.reader.SetHeight(l.readerH)
	key := fmt.Sprintf("%d:%d:%v:%v:%v:%d:%s", m.open.ID, l.readerW, m.open.Starred,
		m.wantFull(*m.open), m.fetching[m.open.ID], len(m.open.FullContent), m.open.FullError)
	if key == m.readerKey && !m.readerStale {
		return
	}
	sameItem := strings.HasPrefix(m.readerKey, fmt.Sprintf("%d:", m.open.ID))
	if !sameItem {
		m.gfx.forget() // it may have been loading another article's images
	}
	content, links := m.article(*m.open, l.readerW, l.readerH)
	old, y := m.reader.GetContent(), m.reader.YOffset()
	m.reader.SetContent(content)
	m.links = links
	m.readerKey, m.readerStale = key, false
	m.renders++
	if !sameItem {
		m.scroll = scrollAnim{}
		m.reader.GotoTop()
		return
	}
	moved := 0
	if y > 0 {
		moved = samePlace(old, content, y, m.reader.Height()) - y
	}
	m.reader.SetYOffset(y + moved)
	if s := &m.scroll; s.active { // go on from there
		s.pos += float64(moved)
		s.target = clamp(s.target+moved, 0, m.maxScroll())
	}
}

// samePlace finds the line that has to be at the top of the pane for the text
// in it to stay where it is, after lines were added or removed above it (as
// when an image arrives). top is the line that was there, and h the pane's
// height.
func samePlace(old, now string, top, h int) int {
	was, is := strings.Split(ansi.Strip(old), "\n"), strings.Split(ansi.Strip(now), "\n")
	// find looks for a line of the old text, and says where that puts the top.
	find := func(i int) (int, bool) {
		line := was[i]
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "▣") {
			return 0, false
		}
		// The same text may be there more than once, so go by which one it is.
		nth := 0
		for _, l := range was[:i] {
			if l == line {
				nth++
			}
		}
		for j, l := range is {
			if l != line {
				continue
			}
			if nth == 0 {
				return max(j-(i-top), 0), true
			}
			nth--
		}
		return 0, false
	}
	for i := top; i < min(top+h, len(was)); i++ {
		if y, ok := find(i); ok {
			return y
		}
	}
	// It's all picture, so go by the text above it.
	for i := min(top, len(was)) - 1; i >= 0; i-- {
		if y, ok := find(i); ok {
			return y
		}
	}
	// The lines are broken differently, so go by how far down it was.
	return top * len(is) / max(len(was), 1)
}

// articleBody is the HTML to show for an article, and whether that's its
// extracted full text.
func (m *Model) articleBody(it store.Item) (body string, full bool) {
	switch {
	case m.extractor != nil && it.URL != "" && m.wantFull(it) && it.FullContent != "":
		return it.FullContent, true
	case hasContent(it.Content):
		return it.Content, false
	}
	return it.Summary, false
}

// bodyKey tells apart articles, and versions of the same one.
func bodyKey(it store.Item, body string) string { return fmt.Sprintf("%d:%d", it.ID, len(body)) }

func (m *Model) article(it store.Item, w, bodyH int) (string, []string) {
	left, measure := column(w)
	m.gfx.place = m.gfx.place[:0]
	clear(m.gfx.shown)
	var b strings.Builder

	body, isFull := m.articleBody(it)
	full := m.wantFull(it)
	var banner string
	switch {
	case m.extractor == nil || it.URL == "":
	case isFull:
		banner = m.st.key.Render("◆") + m.st.muted.Render(" full article from "+hostOf(it.URL)+" · ") +
			m.st.key.Render("e") + m.st.muted.Render(" feed version")
	case full && m.fetching[it.ID]:
		banner = m.st.spinner.Render("◌") + m.st.muted.Render(" fetching the full article…")
	case full && it.FullError != "":
		banner = m.st.errMsg.Render("✗ couldn't get the full article: "+it.FullError) +
			m.st.muted.Render(" · showing the feed's text")
	case !full && looksLikeSummary(body):
		banner = m.st.muted.Render("looks like a summary · ") + m.st.key.Render("e") +
			m.st.muted.Render(" full article · ") + m.st.key.Render("E") + m.st.muted.Render(" always for this feed")
	}
	meta := []string{it.FeedTitle}
	if it.Author != "" && !strings.Contains(strings.ToLower(it.FeedTitle), strings.ToLower(it.Author)) {
		meta = append(meta, it.Author)
	}
	if !it.PublishedAt.IsZero() {
		meta = append(meta, dayLabel(it.PublishedAt, m.now())+", "+it.PublishedAt.Local().Format("3:04 PM"))
	}
	meta = append(meta, fmt.Sprintf("%d min read", render.ReadingMinutes(htmltext.PlainText(body))))
	for i := range meta { // only break lines between the parts
		meta[i] = strings.ReplaceAll(meta[i], " ", "\u00a0")
	}
	b.WriteString(m.articleHead(it, strings.Join(meta, " · "), w))
	headRows := strings.Count(b.String(), "\n")
	if banner != "" {
		b.WriteString(lipgloss.Wrap(banner, measure, " "))
		b.WriteString("\n\n")
	}

	var links []string
	if !hasContent(body) {
		b.WriteString(m.st.muted.Render("This feed didn't include the article text.\nPress v to open it in your browser."))
		b.WriteString("\n")
	} else {
		res := render.Render(body, measure, it.URL, m.st.render, m.imageFunc(measure, bodyH, it.URL))
		m.placeImages(res, strings.Count(b.String(), "\n"), measure, bodyH, it.URL)
		b.WriteString(res.Body)
		links = res.Links
	}

	if len(links) > 0 {
		b.WriteString("\n")
		b.WriteString(m.st.rRule.Render(strings.Repeat("─", measure)))
		b.WriteString("\n")
		b.WriteString(m.st.render.Heading.Render("Links"))
		b.WriteString("\n")
		for i, l := range links {
			num := m.st.render.LinkRef.Render(fmt.Sprintf("%*d  ", len(fmt.Sprint(len(links))), i+1))
			b.WriteString(num + m.st.rLink.Hyperlink(l).Render(shortURL(l, measure-lipgloss.Width(num))))
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")

	// The head spans the pane; everything after it is indented to the column.
	pad := strings.Repeat(" ", left)
	lines := strings.Split(b.String(), "\n")
	for i := headRows; i < len(lines); i++ {
		if lines[i] != "" {
			lines[i] = pad + lines[i]
		}
	}
	return strings.Join(lines, "\n"), links
}

// articleHead is the headline and, like in the list, where it's from under it.
// Terminals can't make text larger, so a shaded band across the pane sets it
// apart, or a line where the shade isn't known.
func (m *Model) articleHead(it store.Item, meta string, w int) string {
	left, measure := column(w)
	title := m.st.rTitle
	if it.URL != "" {
		title = title.Hyperlink(it.URL)
	}
	rows := []string{""}
	for _, line := range strings.Split(ansi.Wrap(headline(it), measure, ""), "\n") {
		rows = append(rows, title.Render(strings.TrimSpace(line)))
	}
	star := ""
	if it.Starred {
		star = m.st.star.Render("★ ")
	}
	for _, line := range strings.Split(ansi.Wrap(star+m.st.rMeta.Render(meta), measure, ""), "\n") {
		rows = append(rows, line)
	}
	last := ""
	if m.st.selection == nil {
		last = m.st.rRule.Render(strings.Repeat("─", measure))
	}
	rows = append(rows, last)
	for i, row := range rows {
		rows[i] = m.st.tint(fit(strings.Repeat(" ", left)+row, w))
	}
	return strings.Join(rows, "\n") + "\n\n"
}

// hasContent reports whether HTML has anything to show: text or an image
// (comics are often a lone <img>).
func hasContent(html string) bool {
	return strings.TrimSpace(htmltext.PlainText(html)) != "" || strings.Contains(strings.ToLower(html), "<img")
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return strings.TrimPrefix(u.Host, "www.")
	}
	return "the web"
}

// shortURL drops the scheme and trims to n cells.
func shortURL(raw string, n int) string {
	s := raw
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		s = u.Host + u.EscapedPath()
		if u.RawQuery != "" {
			s += "?" + u.RawQuery
		}
	}
	s = strings.TrimSuffix(s, "/")
	if r := []rune(s); len(r) > n && n > 1 {
		s = string(r[:n-1]) + "…"
	}
	return s
}

const logo = "▀█▀ █ █ █ █▀█ █▀ █▀\n █  █▄█ █ █▀▄ ▄█ ▄█"

func (m *Model) viewReader(w, h int) []string {
	if m.open != nil {
		rows := block(m.reader.View(), w, h)
		m.markMargins(rows, w)
		return rows
	}
	// Nothing open: a splash with a summary of the current account.
	unread := m.unreadByAcct[m.account().ID]
	var sub string
	switch {
	case len(m.feeds) == 0 && m.account().Kind != store.KindLocal && m.syncing:
		sub = "fetching your feeds…"
	case len(m.feeds) == 0 && m.account().Kind != store.KindLocal:
		sub = "no feeds on " + m.account().Name + " yet"
	case len(m.feeds) == 0:
		sub = "press a to add a feed"
	case unread == 0:
		sub = fmt.Sprintf("all caught up across %s ✓", plural(len(m.feeds), "feed"))
	default:
		sub = fmt.Sprintf("%d unread across %s", unread, plural(len(m.feeds), "feed"))
	}
	hint := m.st.muted.Render("press ") + m.st.key.Render("enter") + m.st.muted.Render(" to start reading · ") +
		m.st.key.Render("?") + m.st.muted.Render(" for keys")
	content := lipgloss.JoinVertical(lipgloss.Center,
		m.st.splashLogo.Render(logo), "", m.st.splash.Render(sub), "", hint)
	return block(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, content), w, h)
}
