package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

type fakeConnector struct {
	st  *store.Store
	got [3]string
	ctx context.Context
}

func (f *fakeConnector) Connect(ctx context.Context, address, username, password string) (backend.Backend, error) {
	f.ctx, f.got = ctx, [3]string{address, username, password}
	if password == "wrong" {
		return nil, errors.New("FreshRSS rejected the username or API password")
	}
	err := f.st.EnsureAccount(ctx, store.Account{ID: "freshrss:FreshRSS", Kind: store.KindFreshRSS, Name: "FreshRSS"})
	return fakeBackend{id: "freshrss:FreshRSS"}, err
}

// setupEmpty is a first run, with or without local feeds turned on.
func setupEmpty(t *testing.T, withLocal bool) (*Model, *store.Store, *fakeConnector) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.EnsureAccount(ctx, store.Account{ID: "local", Kind: store.KindLocal, Name: "Local"}); err != nil {
		t.Fatal(err)
	}
	conn := &fakeConnector{st: st}
	opts := Options{Store: st, Connector: conn}
	if withLocal {
		opts.Backends = []backend.Backend{&fakeManager{fakeBackend: fakeBackend{id: "local"}, st: st}}
		opts.Import = func(ctx context.Context, path string) (int, int, error) {
			switch path {
			case "/missing.opml":
				return 0, 0, errors.New("no such file")
			case "/empty.opml":
				return 0, 0, nil
			}
			_, err := st.AddFeed(ctx, store.Feed{AccountID: "local", URL: "https://a.example/feed", Title: "Imported"})
			return 1, 2, err
		}
	}
	m := New(ctx, opts)
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	return m, st, conn
}

// finishForm runs the work a form started and delivers its result.
func finishForm[T tea.Msg](t *testing.T, m *Model) {
	t.Helper()
	if m.form.busy == "" {
		t.Fatalf("nothing in progress: %q", m.form.err)
	}
	for _, cmd := range append([]tea.Cmd(nil), m.cmds...) {
		if msg, ok := cmd().(T); ok {
			m.Update(msg)
			return
		}
	}
	t.Fatal("the form started nothing")
}

func TestWelcome(t *testing.T) {
	m, _, _ := setupEmpty(t, true)
	for _, sz := range [][2]int{{100, 24}, {200, 50}, {50, 16}, {20, 6}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		out := checkView(t, m)
		if sz[0] >= 50 && !(strings.Contains(out, "Add a feed") && strings.Contains(out, "Import feeds") && strings.Contains(out, "Connect FreshRSS")) {
			t.Errorf("%v: choices missing:\n%s", sz, out)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	for i, title := range []string{"Add a feed", "Import feeds", "Connect FreshRSS"} {
		press(m, "enter")
		if m.overlay != overlayForm || m.form.title != title {
			t.Errorf("choice %d opened %q, want %q", i, m.form.title, title)
		}
		checkView(t, m)
		press(m, "esc", "j")
	}
	if m.setupCursor != 0 {
		t.Error("the cursor should wrap around")
	}

	// With feeds, it's gone; without them again, it's back.
	press(m, "a")
	typeText(m, "https://qa.example/feed")
	press(m, "enter")
	finishForm[subscribedMsg](t, m)
	if out := checkView(t, m); m.welcoming() || !strings.Contains(out, "New https://qa") {
		t.Errorf("after adding a feed:\n%s", out)
	}
	press(m, "D", "y")
	finishUnsubscribe(t, m)
	if !m.welcoming() {
		t.Error("should welcome again once every feed is gone")
	}
}

func TestConnectForm(t *testing.T) {
	for _, withLocal := range []bool{true, false} {
		m, _, conn := setupEmpty(t, withLocal)
		press(m, "c", "enter")
		if m.form.err == "" {
			t.Error("an empty address should be refused")
		}
		m.Update(tea.PasteMsg{Content: "http://freshrss.example.com"})
		if out := checkView(t, m); !strings.Contains(out, "unencrypted") || !strings.Contains(out, "Allow API access") {
			// the error stays until enter, then the note shows
			press(m, "enter")
			if out = checkView(t, m); !strings.Contains(out, "unencrypted") {
				t.Errorf("no warning about http:\n%s", out)
			}
		}
		if m.form.focus != 1 {
			t.Fatalf("enter should move on to the username, not field %d", m.form.focus)
		}
		typeText(m, "me")
		press(m, "enter")
		typeText(m, "wrong")
		if out := checkView(t, m); strings.Contains(out, "wrong") || !strings.Contains(out, "•••••") {
			t.Errorf("the password shows:\n%s", out)
		}
		press(m, "enter")
		finishForm[connectedMsg](t, m)
		if out := checkView(t, m); !strings.Contains(out, "rejected") || m.form.value(0) == "" {
			t.Errorf("should stay open with the error:\n%s", out)
		}

		m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
		typeText(m, "right")
		press(m, "enter")
		m.syncing = true // a sync that began before the account existed
		finishForm[connectedMsg](t, m)
		if conn.got != [3]string{"http://freshrss.example.com", "me", "right"} {
			t.Errorf("sent %q", conn.got)
		}
		if m.overlay != overlayNone || m.welcoming() || m.account().ID != "freshrss:FreshRSS" || len(m.side) == 0 {
			t.Fatalf("local=%v: account=%q side=%d", withLocal, m.account().ID, len(m.side))
		}
		if out := checkView(t, m); !strings.Contains(out, "connected to FreshRSS") {
			t.Errorf("view:\n%s", out)
		}
		m.Update(syncDoneMsg{})
		if !m.syncing || m.syncNext {
			t.Error("the new account should sync as soon as the running sync ends")
		}
		m.Update(syncDoneMsg{})
		if m.syncing {
			t.Error("it should only sync once more")
		}

		// Connecting it again must not sync it twice.
		n := len(m.backends)
		press(m, "c")
		typeText(m, "a")
		press(m, "enter")
		typeText(m, "me")
		press(m, "enter")
		typeText(m, "new")
		press(m, "enter")
		finishForm[connectedMsg](t, m)
		if len(m.backends) != n {
			t.Errorf("%d backends, want %d", len(m.backends), n)
		}
	}
}

func TestCancelConnect(t *testing.T) {
	m, _, conn := setupEmpty(t, true)
	press(m, "c")
	for _, s := range []string{"a", "me", "pw"} {
		typeText(m, s)
		press(m, "enter")
	}
	cmds := append([]tea.Cmd(nil), m.cmds...)
	press(m, "esc")
	for _, cmd := range cmds {
		if msg, ok := cmd().(connectedMsg); ok {
			if conn.ctx.Err() == nil {
				t.Error("closing the form should cancel the check")
			}
			m.Update(connectedMsg{form: msg.form, err: context.Canceled})
		}
	}
	if !m.welcoming() || m.status != "" {
		t.Errorf("welcoming=%v status=%q", m.welcoming(), m.status)
	}
}

func TestImportForm(t *testing.T) {
	m, _, _ := setupEmpty(t, true)
	for path, want := range map[string]string{"/missing.opml": "no such file", "/empty.opml": "there are no feeds in that file"} {
		press(m, "i")
		m.Update(tea.PasteMsg{Content: path})
		press(m, "enter")
		finishForm[importedMsg](t, m)
		if m.form.err != want {
			t.Errorf("%s: %q", path, m.form.err)
		}
		press(m, "esc")
	}
	press(m, "i")
	m.Update(tea.PasteMsg{Content: "'/my feeds.opml'"})
	press(m, "enter")
	finishForm[importedMsg](t, m)
	if out := checkView(t, m); !strings.Contains(out, "Imported") || !strings.Contains(out, "imported 1 feed · skipped 2") {
		t.Errorf("view:\n%s", out)
	}
}
