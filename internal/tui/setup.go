package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// Getting started: a welcome screen while there's nothing to read, and the
// forms for connecting a FreshRSS account (c) and importing an OPML file (i).

// Connector checks a FreshRSS address, username and API password, saves them,
// and returns the account's backend. If the account exists already, it gets the
// new password.
type Connector interface {
	Connect(ctx context.Context, address, username, password string) (backend.Backend, error)
}

// ImportFunc adds the feeds in an OPML file to the local account.
type ImportFunc func(ctx context.Context, path string) (added, skipped int, err error)

type (
	connectedMsg struct {
		form    int
		backend backend.Backend
		err     error
	}
	importedMsg struct {
		form           int
		added, skipped int
		err            error
	}
)

// --- welcome screen --------------------------------------------------------

type setupOption struct {
	key, title, detail string
	run                func()
}

func (m *Model) setupOptions() []setupOption {
	var out []setupOption
	if _, ok := m.manager(); ok {
		out = append(out, setupOption{"a", "Add a feed", "from any site's address", m.askSubscribe})
	}
	if m.importOPML != nil {
		out = append(out, setupOption{"i", "Import feeds", "from another reader's OPML file", m.askImport})
	}
	if m.connector != nil {
		out = append(out, setupOption{"c", "Connect FreshRSS", "and sync with your server", m.askConnect})
	}
	return out
}

// welcoming reports whether there's nothing set up yet.
func (m *Model) welcoming() bool {
	for _, a := range m.accounts {
		if a.Kind != store.KindLocal {
			return false
		}
	}
	return len(m.feeds) == 0 && len(m.setupOptions()) > 0
}

func (m *Model) welcomeKey(k string) (quit bool) {
	opts := m.setupOptions()
	switch k {
	case "q":
		return true
	case "?":
		m.overlay = overlayHelp
	case "j", "down", "tab":
		m.setupCursor = (m.setupCursor + 1) % len(opts)
	case "k", "up", "shift+tab":
		m.setupCursor = (m.setupCursor + len(opts) - 1) % len(opts)
	case "enter", "space":
		opts[clamp(m.setupCursor, 0, len(opts)-1)].run()
	default:
		for i, o := range opts {
			if o.key == k {
				m.setupCursor = i
				o.run()
			}
		}
	}
	return false
}

func (m *Model) viewWelcome(w, h int) []string {
	var rows []string
	for i, o := range m.setupOptions() {
		bar, title := "  ", o.title
		if i == m.setupCursor {
			bar, title = m.st.bar.Render("▌ "), m.st.boxSel.Render(o.title)
		}
		rows = append(rows, bar+m.st.key.Render(o.key)+"  "+fit(title, 18)+m.st.muted.Render(o.detail))
	}
	content := lipgloss.JoinVertical(lipgloss.Center,
		m.st.splashLogo.Render(logo), "",
		m.st.splash.Render("Welcome! Where should your articles come from?"), "",
		lipgloss.JoinVertical(lipgloss.Left, rows...), "",
		m.st.muted.Render("You can add more of each later."))
	return block(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, content), w, h)
}

// --- connecting FreshRSS ---------------------------------------------------

func (m *Model) askConnect() {
	if m.connector == nil {
		return
	}
	m.openForm("Connect FreshRSS", "enter to connect · tab for the next field · esc to cancel", m.connect,
		field{label: "Address", placeholder: "https://freshrss.example.com"},
		field{label: "Username"},
		field{label: "API password", secret: true})
	m.form.intro = "First, in FreshRSS's settings:\n" +
		"1. Authentication: turn on “Allow API access”\n" +
		"2. Profile → API management: set an API password. It's separate from the one you log in with."
	m.form.note = func() string {
		if strings.HasPrefix(strings.ToLower(m.form.value(0)), "http://") {
			return "http:// sends your password unencrypted. Use https:// unless the server is on your own network."
		}
		return ""
	}
}

func (m *Model) connect() {
	f := &m.form
	for i, name := range []string{"FreshRSS's address", "your username", "your API password"} {
		if f.value(i) == "" {
			if i == f.focus {
				f.err = "enter " + name
			}
			m.focusField(i)
			return
		}
	}
	address, username, password := f.value(0), f.value(1), f.value(2)
	id, c := f.id, m.connector
	m.runForm("connecting…", func(ctx context.Context) tea.Msg {
		b, err := c.Connect(ctx, address, username, password)
		return connectedMsg{form: id, backend: b, err: err}
	})
}

func (m *Model) connected(msg connectedMsg) {
	waiting := m.overlay == overlayForm && m.form.id == msg.form
	if msg.err != nil {
		if waiting { // otherwise it was cancelled
			m.form.busy, m.form.err = "", msg.err.Error()
		}
		return
	}
	// A sync may be going through the old slice, so make a new one.
	id := msg.backend.AccountID()
	backends := []backend.Backend{msg.backend}
	for _, b := range m.backends {
		if b.AccountID() != id {
			backends = append(backends, b)
		}
	}
	m.backends = backends
	delete(m.acctErr, id)
	m.reloadAccounts()
	if waiting { // otherwise it was cancelled too late to stop it
		m.closeForm()
	}
	for i, a := range m.accounts {
		if a.ID == id && (waiting || len(m.side) == 0) {
			m.enterAccount(i)
		}
	}
	m.flash("✓ connected to " + m.accountName(id))
	m.syncNow()
}

// --- importing -------------------------------------------------------------

func (m *Model) askImport() {
	if m.importOPML == nil {
		m.flash("local feeds are turned off: set local.enabled = true in the config")
		return
	}
	m.openForm("Import feeds", "enter to import · esc to cancel", m.runImport,
		field{label: "File", placeholder: "~/Downloads/subscriptions.opml"})
	m.form.intro = "Export your feeds from the other reader as an OPML file, then enter where you saved it."
}

func (m *Model) runImport() {
	path := m.form.value(0)
	if path == "" {
		m.form.err = "enter the file's path"
		return
	}
	// File managers and terminals may quote a path that's dropped or pasted.
	if n := len(path); n > 1 && path[0] == path[n-1] && (path[0] == '\'' || path[0] == '"') {
		path = path[1 : n-1]
	}
	id, imp := m.form.id, m.importOPML
	m.runForm("importing…", func(ctx context.Context) tea.Msg {
		added, skipped, err := imp(ctx, path)
		return importedMsg{form: id, added: added, skipped: skipped, err: err}
	})
}

func (m *Model) imported(msg importedMsg) {
	waiting := m.overlay == overlayForm && m.form.id == msg.form
	err := msg.err
	if err == nil && msg.added+msg.skipped == 0 {
		err = errors.New("there are no feeds in that file")
	}
	if waiting && err != nil {
		m.form.busy, m.form.err = "", err.Error()
	}
	if msg.added > 0 { // even if it failed or was cancelled partway
		if i, ok := m.localAccount(); ok && i != m.acct && waiting && err == nil {
			m.enterAccount(i)
		}
		m.feedsChanged()
		m.syncNow()
	}
	if err != nil {
		return
	}
	if waiting {
		m.closeForm()
	}
	switch {
	case msg.added == 0:
		m.flash("already subscribed to everything in that file")
	case msg.skipped > 0:
		m.flash(fmt.Sprintf("✓ imported %s · skipped %d duplicate or invalid", plural(msg.added, "feed"), msg.skipped))
	default:
		m.flash("✓ imported " + plural(msg.added, "feed"))
	}
}
