package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// fakeSubscriber stands in for the network: "bad" addresses fail, others
// become a feed with one article.
type fakeSubscriber struct {
	st  *store.Store
	ctx context.Context // from the last call
}

func (f *fakeSubscriber) Subscribe(ctx context.Context, url, folder string) (store.Feed, int, error) {
	f.ctx = ctx
	if strings.Contains(url, "bad") {
		return store.Feed{}, 0, errors.New("no feed found at this address")
	}
	if old, err := f.st.FeedByURL(ctx, "local", url); err == nil {
		return old, 0, store.ErrFeedExists
	}
	id, _ := f.st.EnsureFolder(ctx, "local", folder)
	feed, err := f.st.AddFeed(ctx, store.Feed{AccountID: "local", FolderID: id, FolderName: folder, URL: url, Title: "New " + url})
	if err != nil {
		return feed, 0, err
	}
	n, err := f.st.UpsertItems(ctx, feed.ID, []store.Item{{GUID: "1", Title: "Hello", Content: "<p>hi</p>"}})
	return feed, n, err
}

func setupFeeds(t *testing.T) (*Model, *store.Store) {
	t.Helper()
	m, st := setup(t)
	m.subscriber = &fakeSubscriber{st: st}
	return m, st
}

func typeText(m *Model, s string) {
	for _, r := range s {
		press(m, string(r))
	}
}

func pressKey(m *Model, code rune) { m.Update(tea.KeyPressMsg{Code: code}) }

// finishSubscribe runs the subscription the form started and delivers its result.
func finishSubscribe(t *testing.T, m *Model) {
	t.Helper()
	if m.form.busy == "" {
		t.Fatalf("not subscribing: %q", m.form.err)
	}
	for _, cmd := range append([]tea.Cmd(nil), m.cmds...) {
		if msg, ok := cmd().(subscribedMsg); ok {
			m.Update(msg)
			return
		}
	}
	t.Fatal("no subscription was started")
}

func feedNamed(t *testing.T, st *store.Store, name string) store.Feed {
	t.Helper()
	feeds, err := st.Feeds(context.Background(), "local")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range feeds {
		if f.DisplayTitle() == name {
			return f
		}
	}
	t.Fatalf("no local feed named %q", name)
	return store.Feed{}
}

func TestAddFeed(t *testing.T) {
	m, st := setupFeeds(t)
	// From the FreshRSS account: the feed still goes to Local.
	press(m, "a")
	if m.overlay != overlayForm {
		t.Fatal("a should open the form")
	}
	checkView(t, m)
	press(m, "enter")
	if m.form.err == "" || m.form.busy != "" {
		t.Error("an empty address should be refused")
	}
	m.Update(tea.PasteMsg{Content: "https://qa.example/feed"})
	press(m, "enter")
	out := checkView(t, m)
	if !strings.Contains(out, "looking for a feed") {
		t.Errorf("no progress shown:\n%s", out)
	}
	finishSubscribe(t, m)
	if m.overlay != overlayNone || m.account().ID != "local" || m.view.title != "New https://qa.example/feed" || len(m.items) != 1 {
		t.Fatalf("after adding: overlay=%v account=%s view=%+v items=%d", m.overlay, m.account().ID, m.view, len(m.items))
	}

	// Adding it again just goes there.
	press(m, "g", "a", "a")
	typeText(m, "https://qa.example/feed")
	press(m, "enter")
	finishSubscribe(t, m)
	if m.view.kind != sideFeed || !strings.Contains(m.status, "already subscribed") {
		t.Errorf("duplicate: view=%+v status=%q", m.view, m.status)
	}

	// Tab completes a folder, and case doesn't make a second one.
	press(m, "x") // a feed, so just a hint
	m.collapsed[feedNamed(t, st, "LWN").FolderID] = true
	press(m, "g", "a", "a")
	typeText(m, "https://tech.example/feed")
	pressKey(m, tea.KeyTab)
	typeText(m, "te")
	pressKey(m, tea.KeyTab)
	if got := m.form.value(1); got != "Tech" {
		t.Errorf("completed folder = %q", got)
	}
	m.form.inputs[1].SetValue("tECH")
	press(m, "enter")
	finishSubscribe(t, m)
	if m.view.folder != "Tech" || m.view.kind != sideFeed {
		t.Errorf("added to %+v, want the existing Tech folder, unfolded", m.view)
	}
}

func TestAddFeedErrorAndCancel(t *testing.T) {
	m, _ := setupFeeds(t)
	press(m, "a")
	typeText(m, "bad.example")
	press(m, "enter")
	finishSubscribe(t, m)
	if m.overlay != overlayForm || !strings.Contains(checkView(t, m), "no feed found") {
		t.Fatal("a failure should show in the form")
	}
	if m.form.value(0) != "bad.example" {
		t.Error("the address should still be there to fix")
	}

	press(m, "enter")
	var run tea.Cmd
	for _, c := range m.cmds {
		run = c
	}
	press(m, "esc")
	if m.overlay != overlayNone {
		t.Fatal("esc should close the form while it's working")
	}
	sub := m.subscriber.(*fakeSubscriber)
	msg := run()
	if sub.ctx.Err() == nil {
		t.Error("esc should cancel the request")
	}
	press(m, "a")
	m.Update(msg)
	if m.form.err != "" || m.overlay != overlayForm {
		t.Errorf("a cancelled result reached the next form: %q", m.form.err)
	}

	m.subscriber = nil
	press(m, "esc", "a")
	if m.overlay != overlayNone {
		t.Error("a shouldn't open without local feeds")
	}
}

func TestRenameAndMoveFeed(t *testing.T) {
	m, st := setupFeeds(t)
	press(m, "R")
	if m.overlay != overlayNone {
		t.Fatal("FreshRSS feeds can't be edited here")
	}
	press(m, "]", "j") // Local, All articles, an article open
	from := m.open.FeedTitle
	press(m, "R")
	if m.overlay != overlayForm || m.form.value(0) != from {
		t.Fatalf("R should edit the open article's feed, got %q", m.form.value(0))
	}
	m.form.inputs[0].SetValue("Renamed")
	m.form.inputs[1].SetValue("Fresh folder")
	press(m, "enter")
	f := feedNamed(t, st, "Renamed")
	if f.Title != from || f.FolderName != "Fresh folder" {
		t.Errorf("stored %+v", f)
	}
	if m.open == nil || m.open.FeedTitle != "Renamed" {
		t.Errorf("open article = %+v", m.open)
	}
	if out := checkView(t, m); !strings.Contains(out, "Fresh folder") || !strings.Contains(out, "Renamed") {
		t.Errorf("sidebar not updated:\n%s", out)
	}

	// Clearing the name goes back to the feed's own.
	press(m, "R")
	m.form.inputs[0].SetValue("")
	press(m, "enter")
	if f := feedNamed(t, st, from); f.CustomTitle != "" {
		t.Errorf("custom title = %q", f.CustomTitle)
	}
}

func TestRenameFolder(t *testing.T) {
	m, st := setupFeeds(t)
	press(m, "]", "J")
	if m.view.title != "Tech" {
		t.Fatalf("view = %+v", m.view)
	}
	press(m, "R")
	m.form.inputs[0].SetValue("Geekery")
	press(m, "enter")
	if m.view.title != "Geekery" || len(m.items) != 8 {
		t.Errorf("view = %+v with %d items", m.view, len(m.items))
	}
	if f := feedNamed(t, st, "LWN"); f.FolderName != "Geekery" {
		t.Errorf("LWN is in %q", f.FolderName)
	}
	press(m, "D")
	if m.confirm != nil {
		t.Error("D on a folder shouldn't pick a feed to remove")
	}
}

func TestUnsubscribe(t *testing.T) {
	m, st := setupFeeds(t)
	press(m, "D")
	if m.confirm != nil {
		t.Fatal("FreshRSS feeds can't be removed here")
	}
	press(m, "]", "J", "J", "J") // LWN
	press(m, "j", "s", "D")
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "LWN") || !strings.Contains(m.confirm.prompt, "1 starred") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
	press(m, "n")
	lwn := feedNamed(t, st, "LWN")
	press(m, "D", "y")
	if _, err := st.Feed(context.Background(), lwn.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("feed still there: %v", err)
	}
	if m.view.kind != sideAll || m.open != nil || len(m.items) != 5 || m.unreadByAcct["local"] != 5 {
		t.Errorf("after: view=%+v open=%v items=%d unread=%d", m.view, m.open, len(m.items), m.unreadByAcct["local"])
	}
	checkView(t, m)
}

func TestFormFitsSmallTerminals(t *testing.T) {
	m, _ := setupFeeds(t)
	press(m, "a")
	for _, size := range [][2]int{{140, 40}, {80, 24}, {40, 12}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkView(t, m)
	}
}
