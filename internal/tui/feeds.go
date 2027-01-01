package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// Managing subscriptions: a adds a feed, R renames or moves one (or renames a
// folder), D unsubscribes. They work on the account you're in, through its
// backend, and in the background, since that may be a server.

// form is a small dialog of text fields.
type form struct {
	id     int // tells apart results meant for an earlier form
	title  string
	intro  string // shown above the fields
	labels []string
	inputs []textinput.Model
	focus  int
	hint   string
	note   func() string // optional; a warning to show in place of the hint
	err    string
	busy   string // what it's waiting for, if anything
	cancel context.CancelFunc
	submit func()
}

type subscribedMsg struct {
	form int
	feed store.Feed
	n    int
	err  error
}

type field struct {
	label, value, placeholder string
	suggest                   []string
	secret                    bool // hide what's typed
}

func (m *Model) openForm(title, hint string, submit func(), fields ...field) {
	f := form{id: m.form.id + 1, title: title, hint: hint, submit: submit}
	for _, fd := range fields {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = fd.placeholder
		ti.SetStyles(inputStyles(m.theme.pal))
		ti.ShowSuggestions = len(fd.suggest) > 0
		ti.SetSuggestions(fd.suggest)
		ti.SetValue(fd.value)
		ti.CursorEnd()
		if fd.secret {
			ti.EchoMode = textinput.EchoPassword
			ti.EchoCharacter = '•'
		}
		f.labels = append(f.labels, fd.label)
		f.inputs = append(f.inputs, ti)
	}
	m.form = f
	m.overlay = overlayForm
	m.do(m.form.inputs[0].Focus())
}

func (m *Model) closeForm() {
	if m.form.cancel != nil {
		m.form.cancel()
	}
	m.form = form{id: m.form.id}
	m.overlay = overlayNone
}

func (f *form) value(i int) string { return strings.TrimSpace(f.inputs[i].Value()) }

func (m *Model) focusField(i int) {
	f := &m.form
	f.inputs[f.focus].Blur()
	f.focus = (i + len(f.inputs)) % len(f.inputs)
	m.do(f.inputs[f.focus].Focus())
}

func (m *Model) formKey(msg tea.KeyPressMsg) {
	f := &m.form
	if msg.String() == "esc" {
		m.closeForm()
		return
	}
	if f.busy != "" {
		return
	}
	switch msg.String() {
	case "enter":
		f.err = ""
		f.submit()
	case "tab":
		in := &f.inputs[f.focus]
		if s := in.CurrentSuggestion(); in.Value() != "" && s != "" && s != in.Value() {
			in.SetValue(s)
			in.CursorEnd()
			return
		}
		m.focusField(f.focus + 1)
	case "down":
		m.focusField(f.focus + 1)
	case "shift+tab", "up":
		m.focusField(f.focus - 1)
	default:
		m.formInput(msg)
	}
}

// formInput passes typing, pastes and cursor blinks to the focused field.
func (m *Model) formInput(msg tea.Msg) {
	f := &m.form
	if f.busy != "" {
		return
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	m.do(cmd)
}

func (m *Model) viewForm() string {
	f := &m.form
	w := clamp(m.width-8, 30, 60)
	labelW := 0
	for _, l := range f.labels {
		labelW = max(labelW, len(l)+2)
	}
	lines := []string{m.st.boxTitle.Render(f.title), ""}
	if f.intro != "" {
		lines = append(lines, m.st.muted.Render(lipgloss.Wrap(f.intro, w, " ")), "")
	}
	for i := range f.inputs {
		label := m.st.muted.Render(f.labels[i])
		if i == f.focus {
			label = m.st.boxKey.Render(f.labels[i])
		}
		f.inputs[i].SetWidth(w - labelW - 1) // and a cell for the cursor
		lines = append(lines, fit(fit(label, labelW)+f.inputs[i].View(), w))
	}
	lines = append(lines, "")
	switch {
	case f.busy != "":
		lines = append(lines, m.st.spinner.Render(spinner[m.spin%len(spinner)])+m.st.muted.Render(" "+f.busy))
	case f.err != "":
		lines = append(lines, m.st.errMsg.Render(lipgloss.Wrap("✗ "+f.err, w, " ")))
	default:
		hint := f.hint
		if f.note != nil && f.note() != "" {
			hint = f.note()
		}
		lines = append(lines, m.st.muted.Render(lipgloss.Wrap(hint, w, " ")))
	}
	return m.st.box.Render(strings.Join(lines, "\n"))
}

// --- subscribing -----------------------------------------------------------

func (m *Model) localAccount() (int, bool) {
	for i, a := range m.accounts {
		if a.Kind == store.KindLocal {
			return i, true
		}
	}
	return 0, false
}

// manager is the current account's backend, if its feeds can be managed.
func (m *Model) manager() (backend.Manager, bool) {
	id := m.account().ID
	for _, b := range m.backends {
		if b.AccountID() == id {
			mgr, ok := b.(backend.Manager)
			return mgr, ok
		}
	}
	return nil, false
}

// canManage is manager, with a word about it if there's none.
func (m *Model) canManage() (backend.Manager, bool) {
	mgr, ok := m.manager()
	if !ok {
		m.flash("local feeds are turned off: set local.enabled = true in the config")
	}
	return mgr, ok
}

// inAccount says which account a form is about, when there are several.
func (m *Model) inAccount(prefix string) string {
	if len(m.accounts) < 2 {
		return ""
	}
	return prefix + m.account().Name
}

func (m *Model) folderNames() []string {
	folders, err := m.store.Folders(m.ctx, m.account().ID)
	if err != nil {
		m.fail(err)
	}
	var names []string
	for _, f := range folders {
		names = append(names, f.Name)
	}
	return names
}

// knownFolder matches what was typed to an existing folder, so "tech" goes in
// Tech rather than beside it.
func (m *Model) knownFolder(name string) string {
	folders := m.folderNames()
	for _, f := range folders {
		if f == name {
			return f
		}
	}
	for _, f := range folders {
		if strings.EqualFold(f, name) {
			return f
		}
	}
	return name
}

func (m *Model) askSubscribe() {
	mgr, ok := m.canManage()
	if !ok {
		return
	}
	folder := ""
	switch m.view.kind { // most likely wanted beside what's selected
	case sideFolder:
		folder = m.view.title
	case sideFeed:
		folder = m.view.folder
	}
	m.openForm("Add a feed"+m.inAccount(" to "), "enter to add · tab for folder · esc to cancel", func() { m.subscribe(mgr) },
		field{label: "Address", placeholder: "a site or feed, like lwn.net"},
		field{label: "Folder", value: folder, placeholder: "none", suggest: m.folderNames()})
}

func (m *Model) subscribe(mgr backend.Manager) {
	f := &m.form
	addr, folder := f.value(0), m.knownFolder(f.value(1))
	if addr == "" {
		f.err = "enter the address of a site or feed"
		return
	}
	id := f.id
	m.runForm("looking for a feed…", func(ctx context.Context) tea.Msg {
		feed, n, err := mgr.Subscribe(ctx, addr, folder)
		return subscribedMsg{form: id, feed: feed, n: n, err: err}
	})
}

// runForm does the form's work in the background, until it's done or the form
// is closed.
func (m *Model) runForm(busy string, work func(ctx context.Context) tea.Msg) {
	ctx, cancel := context.WithCancel(m.ctx)
	m.form.cancel = cancel
	m.form.busy = busy
	m.startTicking()
	m.do(func() tea.Msg {
		defer cancel()
		return work(ctx)
	})
}

func (m *Model) subscribed(msg subscribedMsg) {
	waiting := m.overlay == overlayForm && m.form.id == msg.form
	exists := errors.Is(msg.err, store.ErrFeedExists) && msg.feed.ID != 0
	if msg.err != nil && !exists {
		if waiting { // otherwise it was cancelled
			m.form.busy, m.form.err = "", msg.err.Error()
		}
		if msg.feed.ID != 0 { // it was added all the same
			m.feedsChanged()
			m.syncNow()
		}
		return
	}
	if waiting {
		m.closeForm()
		m.showFeed(msg.feed)
	} else {
		m.feedsChanged() // cancelled too late to stop it
	}
	switch {
	case exists:
		m.flash("already subscribed to " + msg.feed.DisplayTitle())
	case msg.feed.RemoteID != "":
		m.flash("✓ added " + msg.feed.DisplayTitle() + " · getting its articles…")
		m.syncNow()
	default:
		m.flash(fmt.Sprintf("✓ added %s · %s", msg.feed.DisplayTitle(), plural(msg.n, "article")))
	}
}

// showFeed switches to a feed, unfolding its folder.
func (m *Model) showFeed(f store.Feed) {
	for i, a := range m.accounts {
		if a.ID == f.AccountID && i != m.acct {
			m.enterAccount(i)
		}
	}
	if now, err := m.store.Feed(m.ctx, f.ID); err == nil {
		delete(m.collapsed, now.FolderID)
	}
	m.reloadAccounts()
	m.reloadSidebar()
	for i, e := range m.side {
		if e.kind == sideFeed && e.id == f.ID {
			m.selectSide(i)
		}
	}
}

// feedsChanged reloads after feeds were added, edited or removed, falling back
// to All articles if what was selected is gone.
func (m *Model) feedsChanged() {
	m.reloadAccounts()
	m.reloadSidebar()
	if !m.inSidebar(m.view) {
		m.closeReader()
		m.view = sideEntry{kind: sideAll}
		m.reloadSidebar()
		m.loadItems(0, false)
		return
	}
	m.loadItems(0, true)
	if m.open == nil {
		return
	}
	for _, it := range m.items {
		if it.ID == m.open.ID {
			m.open.FeedTitle = it.FeedTitle
			m.readerStale = true
			return
		}
	}
	m.closeReader()
}

func (m *Model) inSidebar(e sideEntry) bool {
	for _, s := range m.side {
		if s.key() == e.key() {
			return true
		}
	}
	return false
}

// --- editing and unsubscribing ---------------------------------------------

// editedMsg is the outcome of a change to a feed or folder.
type editedMsg struct {
	form int // the form it came from, or 0
	err  error
	done func() // shows the change
}

// runEdit makes the form's change in the background.
func (m *Model) runEdit(work func(ctx context.Context) error, done func()) {
	id := m.form.id
	m.runForm("saving…", func(ctx context.Context) tea.Msg {
		return editedMsg{form: id, err: work(ctx), done: done}
	})
}

func (m *Model) edited(msg editedMsg) {
	waiting := msg.form != 0 && m.overlay == overlayForm && m.form.id == msg.form
	switch {
	case msg.err != nil && waiting:
		m.form.busy, m.form.err = "", msg.err.Error()
	case msg.err != nil && msg.form == 0:
		m.fail(msg.err)
	case msg.err != nil: // it was cancelled
	default:
		if waiting {
			m.closeForm()
		}
		msg.done()
	}
}

// targetFeed is the selected feed or, in lists that mix feeds, the one the
// open article came from.
func (m *Model) targetFeed() (store.Feed, bool) {
	var id int64
	switch {
	case m.open != nil && (m.query != "" || m.view.kind == sideAll || m.view.kind == sideStarred):
		id = m.open.FeedID
	case m.query == "" && m.view.kind == sideFeed:
		id = m.view.id
	}
	for _, f := range m.feeds {
		if f.ID == id {
			return f, true
		}
	}
	m.flash("select a feed first: ← goes to your feeds")
	return store.Feed{}, false
}

func (m *Model) askEdit() {
	mgr, ok := m.canManage()
	if !ok {
		return
	}
	if m.query == "" && m.view.kind == sideFolder {
		m.askRenameFolder(mgr)
		return
	}
	feed, ok := m.targetFeed()
	if !ok {
		return
	}
	hint, own := "enter to save · clear the name to use the feed's own · esc to cancel", feed.Title
	if feed.RemoteID != "" { // the server only keeps the one name
		hint, own = "enter to save · esc to cancel", ""
	}
	m.openForm("Edit feed"+m.inAccount(" in "), hint, func() {
		title, folder := m.form.value(0), m.knownFolder(m.form.value(1))
		m.runEdit(func(ctx context.Context) error { return mgr.EditFeed(ctx, feed, title, folder) }, func() {
			if f, err := m.store.Feed(m.ctx, feed.ID); err == nil {
				delete(m.collapsed, f.FolderID)
			}
			m.feedsChanged()
			m.flash("✓ saved")
		})
	},
		field{label: "Name", value: feed.DisplayTitle(), placeholder: own},
		field{label: "Folder", value: feed.FolderName, placeholder: "none", suggest: m.folderNames()})
}

func (m *Model) askRenameFolder(mgr backend.Manager) {
	folder := store.Folder{ID: m.view.id, AccountID: m.account().ID, Name: m.view.title}
	m.openForm("Rename folder"+m.inAccount(" in "), "enter to save · an existing folder's name merges the two · esc to cancel", func() {
		name, id := m.form.value(0), folder.ID
		m.runEdit(func(ctx context.Context) (err error) {
			id, err = mgr.RenameFolder(ctx, folder, name)
			return err
		}, func() {
			if m.view.kind == sideFolder && m.view.id == folder.ID {
				m.view.id = id
			}
			if m.collapsed[folder.ID] {
				m.collapsed[id] = true
			}
			m.feedsChanged()
			m.flash("✓ saved")
		})
	}, field{label: "Name", value: folder.Name})
}

func (m *Model) askUnsubscribe() {
	mgr, ok := m.canManage()
	if !ok {
		return
	}
	feed, ok := m.targetFeed()
	if !ok {
		return
	}
	starred, err := m.store.CountItems(m.ctx, store.ItemQuery{AccountID: feed.AccountID, FeedID: feed.ID, StarredOnly: true})
	if err != nil {
		m.fail(err)
		return
	}
	where := ""
	if feed.RemoteID != "" {
		where = " on the server"
	}
	prompt := fmt.Sprintf("Unsubscribe from %s and delete its articles%s?", feed.DisplayTitle(), where)
	if starred > 0 {
		prompt = fmt.Sprintf("Unsubscribe from %s and delete its articles%s, %d starred?", feed.DisplayTitle(), where, starred)
	}
	m.confirm = &confirmation{prompt: prompt, yes: func() {
		m.flash("unsubscribing from " + feed.DisplayTitle() + "…")
		ctx := m.ctx
		m.do(func() tea.Msg {
			return editedMsg{err: mgr.Unsubscribe(ctx, feed), done: func() {
				m.feedsChanged()
				m.flash("✓ unsubscribed from " + feed.DisplayTitle())
			}}
		})
	}}
}
