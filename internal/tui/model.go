// Package tui is tuirss's terminal interface. It reads and writes only the
// local store; backends sync in the background.
package tui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/images"
	"github.com/brndnsh-labs/tuirss/internal/paths"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

type Options struct {
	Store           *store.Store
	Backends        []backend.Backend
	RefreshInterval time.Duration
	FullText        Extractor  // optional; enables e / E
	Import          ImportFunc // optional; enables i
	Connector       Connector  // optional; enables c
	NoImages        bool       // don't draw inline images even if the terminal can
	PreloadImages   bool       // get the images of the article that's likely opened next
	Notify          bool       // desktop notifications for articles that arrive while you're elsewhere
	Compact         bool       // one line per article in the list
	NoAnimations    bool       // no smooth scrolling or arrival highlights
	// KeepRead is how long articles are kept after they're read, unless
	// they're starred. Zero keeps them forever.
	KeepRead time.Duration
	// ImageDisk keeps downloaded images between runs. Without one they're only
	// kept in memory.
	ImageDisk *images.Disk
}

// Extractor fetches an article's page and returns its main content as HTML.
type Extractor interface {
	Extract(ctx context.Context, pageURL string) (string, error)
}

// Run starts the TUI and blocks until it exits.
func Run(ctx context.Context, opts Options) error {
	_, err := tea.NewProgram(New(ctx, opts), tea.WithContext(ctx)).Run()
	return err
}

type sideKind int

const (
	sideStarred sideKind = iota
	sideAll
	sideFolder
	sideFeed
)

type sideEntry struct {
	kind      sideKind
	id        int64 // folder or feed id
	title     string
	folder    string // for feeds: the folder name, if any
	unread    int
	depth     int
	hasErr    bool
	collapsed bool
	spark     []int // unread articles per day, oldest first (see spark.go)
}

func (e sideEntry) key() string { return fmt.Sprintf("%d:%d", e.kind, e.id) }

type acctState struct {
	view   sideEntry
	itemID int64
}

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayHelp
	overlayPicker
	overlayForm
	overlayMenu
)

type confirmation struct {
	prompt string
	yes    func()
}

type Model struct {
	ctx      context.Context
	store    *store.Store
	backends []backend.Backend
	refresh  time.Duration
	keepRead time.Duration
	st       styles
	theme    themeState
	now      func() time.Time
	cmds     []tea.Cmd // collected during Update

	width, height int

	accounts     []store.Account
	unreadByAcct map[string]int
	acctErr      map[string]string // last sync error per account
	acct         int
	saved        map[string]acctState

	feeds      []store.Feed
	starred    int
	side       []sideEntry
	sideCursor int
	sideOffset int
	inFeeds    bool // the keyboard is in the sidebar (see nav.go)
	onAccount  bool // on an account there, above the feeds
	collapsed  map[int64]bool
	view       sideEntry
	unreadOnly bool

	items      []store.Item
	pageSize   int            // how many items to load at a time
	more       bool           // there are more items past tail
	tail       store.Position // of the last item loaded
	cursor     int
	listOffset int
	compact    bool // one line per article
	// Where the selected rows were last drawn in their panes, for the menu.
	sideRowY, cursorTop, cursorEnd int
	excerpts                       map[int64]string

	extractor  Extractor
	importOPML ImportFunc
	connector  Connector
	gfx        gfxState

	animate     bool
	animTicking bool
	scroll      scrollAnim
	fresh       map[int64]time.Time // items that just arrived → when
	tweens      map[string]tween    // unread counts counting up
	history     map[int64][]int     // feed id → unread per day, for sparklines
	syncMaxID   int64               // highest item id when the sync started
	fullMode    map[int64]bool      // per-article e overrides for this session
	fetching    map[int64]bool      // full-text extractions in flight
	ticking     bool                // spinner tick loop running

	open      *store.Item // the item in the reader
	reader    viewport.Model
	readerKey string
	// readerStale re-renders the same article in place; clearing readerKey
	// starts it from the top.
	readerStale bool
	renders     int // how often it was rendered
	links       []string

	resting int64 // the article under the cursor while none is open
	rested  bool  // it has been for a moment

	showSidebar bool
	fullscreen  bool

	overlay overlayKind
	picker  picker
	menu    menu
	form    form

	setupCursor int // on the welcome screen

	searching bool
	search    textinput.Model
	query     string

	confirm  *confirmation
	pendingG bool

	status      string
	statusErr   bool
	statusToken int

	notify  bool
	blurred bool // another window has the focus
	resizes int  // counts resizes, to redraw once they stop

	resizing bool // the last resize was only just now

	syncing  bool
	loudSync bool // the user asked for this sync
	syncNext bool // sync again after this one, which started too early
	syncCh   chan tea.Msg
	syncProg backend.Progress
	syncAcct string
	lastSync time.Time
	spin     int
}

func New(ctx context.Context, opts Options) *Model {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "search titles, authors and text"
	refresh := opts.RefreshInterval
	if refresh <= 0 {
		refresh = 30 * time.Minute
	}
	pick := newPicker()
	ti.SetStyles(inputStyles(ansiPalette()))
	pick.input.SetStyles(inputStyles(ansiPalette()))
	return &Model{
		ctx:          ctx,
		store:        opts.Store,
		backends:     opts.Backends,
		refresh:      refresh,
		keepRead:     opts.KeepRead,
		pageSize:     1000,
		st:           newStyles(ansiPalette()),
		theme:        themeState{omarchy: paths.OmarchyColors(), pal: ansiPalette()},
		now:          time.Now,
		saved:        map[string]acctState{},
		collapsed:    map[int64]bool{},
		excerpts:     map[int64]string{},
		unreadByAcct: map[string]int{},
		acctErr:      map[string]string{},
		unreadOnly:   true,
		extractor:    opts.FullText,
		importOPML:   opts.Import,
		connector:    opts.Connector,
		gfx:          newGfx(opts),
		animate:      !opts.NoAnimations,
		notify:       opts.Notify,
		compact:      opts.Compact,
		fresh:        map[int64]time.Time{},
		tweens:       map[string]tween{},
		fullMode:     map[int64]bool{},
		fetching:     map[int64]bool{},
		showSidebar:  true,
		reader:       viewport.New(),
		search:       ti,
		picker:       pick,
	}
}

func (m *Model) Init() tea.Cmd {
	m.reloadAccounts()
	m.enterAccount(0)
	m.do(m.scheduleRefresh())
	m.do(m.startSync())
	if !m.gfx.disabled {
		m.do(tea.RequestImageSupport)
	}
	m.do(queryTheme())
	cmds := m.cmds
	m.cmds = nil
	return tea.Batch(cmds...)
}

func (m *Model) do(cmd tea.Cmd) {
	if cmd != nil {
		m.cmds = append(m.cmds, cmd)
	}
}

// --- status line -----------------------------------------------------------

type statusClearMsg struct{ token int }

func (m *Model) flash(text string) { m.setStatus(text, false) }

func (m *Model) fail(err error) {
	if err != nil {
		m.setStatus("✗ "+err.Error(), true)
	}
}

func (m *Model) setStatus(text string, isErr bool) {
	m.status, m.statusErr = text, isErr
	m.statusToken++
	tok := m.statusToken
	d := 4 * time.Second
	if isErr {
		d = 8 * time.Second
	}
	m.do(tea.Tick(d, func(time.Time) tea.Msg { return statusClearMsg{tok} }))
}

// --- accounts and sidebar --------------------------------------------------

func (m *Model) account() store.Account {
	if m.acct < len(m.accounts) {
		return m.accounts[m.acct]
	}
	return store.Account{}
}

func (m *Model) reloadAccounts() {
	accts, err := m.store.Accounts(m.ctx)
	if err != nil {
		m.fail(err)
		return
	}
	have := map[string]bool{}
	for _, b := range m.backends {
		have[b.AccountID()] = true
	}
	var out []store.Account
	for _, a := range accts {
		if have[a.ID] {
			out = append(out, a)
		}
	}
	// Synced accounts first; local feeds last, like Reeder's "On My Device".
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Kind != store.KindLocal && out[j].Kind == store.KindLocal
	})
	cur := m.account().ID
	m.accounts = out
	for i, a := range out {
		if a.ID == cur {
			m.acct = i
		}
	}
	if u, err := m.store.UnreadByAccount(m.ctx); err == nil {
		m.unreadByAcct = u
	}
}

func (m *Model) reloadSidebar() {
	a := m.account()
	feeds, err := m.store.Feeds(m.ctx, a.ID)
	if err != nil {
		m.fail(err)
		return
	}
	m.feeds = feeds
	m.starred, _ = m.store.CountItems(m.ctx, store.ItemQuery{AccountID: a.ID, StarredOnly: true})
	key := m.view.key()
	m.side = buildSidebar(feeds, m.starred, m.unreadByAcct[a.ID], m.collapsed)
	m.loadHistory(a.ID)
	m.addSparks(m.side)
	m.sideCursor = clamp(m.sideCursor, 0, len(m.side)-1)
	for i, e := range m.side {
		if e.key() == key {
			m.sideCursor = i
			m.view = e // fresh counts
		}
	}
}

func buildSidebar(feeds []store.Feed, starred, unread int, collapsed map[int64]bool) []sideEntry {
	out := []sideEntry{
		{kind: sideStarred, title: "Starred", unread: starred},
		{kind: sideAll, title: "All articles", unread: unread},
	}
	var loose []store.Feed
	for i := 0; i < len(feeds); {
		f := feeds[i]
		if f.FolderID == 0 {
			loose = append(loose, f)
			i++
			continue
		}
		j, sum, anyErr := i, 0, false
		for j < len(feeds) && feeds[j].FolderID == f.FolderID {
			sum += feeds[j].UnreadCount
			anyErr = anyErr || feeds[j].LastError != ""
			j++
		}
		out = append(out, sideEntry{kind: sideFolder, id: f.FolderID, title: f.FolderName, unread: sum, hasErr: anyErr, collapsed: collapsed[f.FolderID]})
		if !collapsed[f.FolderID] {
			for _, ff := range feeds[i:j] {
				out = append(out, feedEntry(ff, 1))
			}
		}
		i = j
	}
	for _, f := range loose {
		out = append(out, feedEntry(f, 0))
	}
	return out
}

func feedEntry(f store.Feed, depth int) sideEntry {
	return sideEntry{kind: sideFeed, id: f.ID, title: f.DisplayTitle(), folder: f.FolderName, unread: f.UnreadCount, depth: depth, hasErr: f.LastError != ""}
}

// enterAccount switches to account i, restoring where you were in it.
func (m *Model) enterAccount(i int) {
	if len(m.accounts) == 0 {
		return
	}
	if cur := m.account(); cur.ID != "" && len(m.side) > 0 {
		st := acctState{view: m.view}
		if m.cursor < len(m.items) {
			st.itemID = m.items[m.cursor].ID
		}
		m.saved[cur.ID] = st
	}
	m.acct = (i%len(m.accounts) + len(m.accounts)) % len(m.accounts)
	m.closeReader()
	m.query = ""
	saved, ok := m.saved[m.account().ID]
	m.view = sideEntry{kind: sideAll}
	if ok {
		m.view = saved.view
	}
	m.reloadSidebar()
	m.sideOffset = 0
	m.loadItems(saved.itemID, false)
}

// selectSide opens sidebar entry i in the item list.
func (m *Model) selectSide(i int) {
	if i < 0 || i >= len(m.side) {
		return
	}
	m.sideCursor, m.onAccount = i, false
	m.view = m.side[i]
	m.query = ""
	m.closeReader()
	m.loadItems(0, false)
}

// --- items -----------------------------------------------------------------

func (m *Model) itemQuery() store.ItemQuery {
	q := store.ItemQuery{AccountID: m.account().ID, Limit: m.pageSize}
	if m.query != "" {
		q.Search = m.query
		return q
	}
	switch m.view.kind {
	case sideStarred:
		q.StarredOnly = true
		return q
	case sideFolder:
		q.FolderID = m.view.id
	case sideFeed:
		q.FeedID = m.view.id
	}
	q.UnreadOnly = m.unreadOnly
	return q
}

// loadItems re-queries the list. With preserve, items read since the last
// load stay visible (so the list doesn't shift under you), the cursor stays on
// the same item, and the list goes on as far down as it did.
func (m *Model) loadItems(keepID int64, preserve bool) {
	q := m.itemQuery()
	more := false
	if preserve {
		if keepID == 0 && m.cursor < len(m.items) {
			keepID = m.items[m.cursor].ID
		}
		if m.more {
			tail := m.tail
			q.Through, more = &tail, true
		}
		if len(m.items) >= m.pageSize {
			q.Limit = len(m.items) + m.pageSize
		}
		if q.UnreadOnly {
			for _, it := range m.items {
				if it.Read {
					q.IncludeIDs = append(q.IncludeIDs, it.ID)
				}
			}
		}
	}
	items, err := m.store.Items(m.ctx, q)
	if err != nil {
		m.fail(err)
		return
	}
	m.more = more || len(items) == q.Limit
	if len(items) > 0 {
		m.tail = items[len(items)-1].Position()
	}
	if !preserve {
		m.cursor, m.listOffset = 0, 0
	}
	m.setItems(items, keepID)
}

// setItems shows items, with the cursor on the open article or else on keepID.
func (m *Model) setItems(items []store.Item, keepID int64) {
	if m.open != nil {
		items = m.keepOpen(items)
	}
	if m.open != nil {
		keepID = m.open.ID
	}
	m.items = items
	if keepID != 0 {
		for i, it := range items {
			if it.ID == keepID {
				m.cursor = i
			}
		}
	}
	m.cursor = clamp(m.cursor, 0, max(len(items)-1, 0))
}

// loadMore adds the next items to the end of the list once the cursor gets
// close to it.
func (m *Model) loadMore() {
	if near := min(100, m.pageSize/2); !m.more || m.cursor < len(m.items)-near {
		return
	}
	q := m.itemQuery()
	tail := m.tail
	q.Before = &tail
	page, err := m.store.Items(m.ctx, q)
	if err != nil {
		m.more = false
		m.fail(err)
		return
	}
	m.more = len(page) == q.Limit
	if len(page) == 0 {
		return
	}
	m.tail = page[len(page)-1].Position()
	var keepID int64
	if it := m.current(); it != nil {
		keepID = it.ID
	}
	items := m.items
	// keepOpen may have put the open article past the tail. It'll be put where
	// it belongs again.
	if n := len(items); n > 0 && items[n-1].Position().After(tail) {
		items = items[:n-1]
	}
	m.setItems(append(items, page...), keepID)
}

// keepOpen puts the open article back in its place if a reload dropped it, as
// when it was unstarred while reading the starred ones: the list's cursor has
// to be on it. If it was deleted, the reader closes.
func (m *Model) keepOpen(items []store.Item) []store.Item {
	id := m.open.ID
	if slices.ContainsFunc(items, func(it store.Item) bool { return it.ID == id }) {
		return items
	}
	it, err := m.store.Item(m.ctx, id)
	if err != nil {
		m.closeReader()
		return items
	}
	at := slices.IndexFunc(items, func(o store.Item) bool {
		return o.PublishedAt.Before(it.PublishedAt) || o.PublishedAt.Equal(it.PublishedAt) && o.ID < id
	})
	if at < 0 {
		at = len(items)
	}
	return slices.Insert(items, at, it)
}

func (m *Model) current() *store.Item {
	if m.cursor >= 0 && m.cursor < len(m.items) {
		return &m.items[m.cursor]
	}
	return nil
}

func (m *Model) openAt(i int) {
	if i < 0 || i >= len(m.items) {
		return
	}
	m.goToList()
	m.cursor = i
	it := m.items[i]
	m.open = &it
	m.readerKey = ""
	m.scroll = scrollAnim{}
	m.reader.GotoTop()
	if it.Read {
		if err := m.store.Opened(m.ctx, it.ID); err != nil {
			m.fail(err)
		}
	}
	m.setRead(i, true)
	if m.wantFull(it) {
		m.fetchFull(it, false)
	}
	m.readAhead(i)
}

func (m *Model) closeReader() {
	m.open = nil
	m.fullscreen = false
	m.readerKey = ""
}

func (m *Model) setRead(i int, read bool) {
	it := &m.items[i]
	if it.Read == read {
		return
	}
	if err := m.store.SetRead(m.ctx, it.ID, read); err != nil {
		m.fail(err)
		return
	}
	it.Read = read
	if m.open != nil && m.open.ID == it.ID {
		m.open.Read = read
	}
	m.refreshCounts()
}

func (m *Model) toggleStar(i int) {
	it := &m.items[i]
	if err := m.store.SetStarred(m.ctx, it.ID, !it.Starred); err != nil {
		m.fail(err)
		return
	}
	it.Starred = !it.Starred
	if m.open != nil && m.open.ID == it.ID {
		m.open.Starred = it.Starred
	}
	m.refreshCounts()
}

func (m *Model) refreshCounts() {
	if u, err := m.store.UnreadByAccount(m.ctx); err == nil {
		m.unreadByAcct = u
	}
	m.reloadSidebar()
}

func (m *Model) markAllRead() {
	q := m.itemQuery()
	n, err := m.store.MarkAllRead(m.ctx, q)
	if err != nil {
		m.fail(err)
		return
	}
	for i := range m.items {
		m.items[i].Read = true
	}
	if m.open != nil {
		m.open.Read = true
	}
	m.refreshCounts()
	m.flash(fmt.Sprintf("✓ marked %d articles read", n))
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return min(max(v, lo), hi)
}
