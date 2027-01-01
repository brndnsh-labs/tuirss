package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// fakeManager stands in for a backend that manages its feeds: "bad" addresses
// and names fail. Others work, and a new feed has one article. Like FreshRSS,
// one for a synced account gives a renamed folder a new id.
type fakeManager struct {
	fakeBackend
	st  *store.Store
	ctx context.Context // from the last call
}

func (f *fakeManager) remote() bool { return f.id != "local" }

func (f *fakeManager) Subscribe(ctx context.Context, url, folder string) (store.Feed, int, error) {
	f.ctx = ctx
	if strings.Contains(url, "bad") {
		return store.Feed{}, 0, errors.New("no feed found at this address")
	}
	if old, err := f.st.FeedByURL(ctx, f.id, url); err == nil {
		return old, 0, store.ErrFeedExists
	}
	id, _ := f.st.EnsureFolder(ctx, f.id, folder)
	feed := store.Feed{AccountID: f.id, FolderID: id, FolderName: folder, URL: url, Title: "New " + url}
	if f.remote() {
		feed.RemoteID = "feed/" + url
	}
	feed, err := f.st.AddFeed(ctx, feed)
	if err != nil || f.remote() {
		return feed, 0, err
	}
	n, err := f.st.UpsertItems(ctx, feed.ID, []store.Item{{GUID: "1", Title: "Hello", Content: "<p>hi</p>"}})
	return feed, n, err
}

func (f *fakeManager) EditFeed(ctx context.Context, feed store.Feed, title, folder string) error {
	f.ctx = ctx
	if strings.Contains(title, "bad") {
		return errors.New("the server refused")
	}
	return f.st.EditFeed(ctx, feed, title, folder)
}

func (f *fakeManager) RenameFolder(ctx context.Context, folder store.Folder, name string) (int64, error) {
	f.ctx = ctx
	if f.remote() {
		if _, err := f.st.EnsureFolder(ctx, f.id, name); err != nil {
			return folder.ID, err
		}
	}
	return f.st.RenameFolder(ctx, folder, name)
}

func (f *fakeManager) Unsubscribe(ctx context.Context, feed store.Feed) error {
	f.ctx = ctx
	if strings.Contains(feed.DisplayTitle(), "bad") {
		return errors.New("the server refused")
	}
	return f.st.DeleteFeed(ctx, feed.ID)
}

func typeText(m *Model, s string) {
	for _, r := range s {
		press(m, string(r))
	}
}

func pressKey(m *Model, code rune) { m.Update(tea.KeyPressMsg{Code: code}) }

// finishUnsubscribe runs the unsubscription that was just confirmed and delivers
// its result. It's the last command; the ones before it are timers.
func finishUnsubscribe(t *testing.T, m *Model) {
	t.Helper()
	if len(m.cmds) == 0 {
		t.Fatal("nothing was started")
	}
	msg, ok := m.cmds[len(m.cmds)-1]().(editedMsg)
	if !ok {
		t.Fatal("nothing was started")
	}
	m.Update(msg)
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
	m, st := setup(t)
	press(m, "]", "a") // Local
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
	finishForm[subscribedMsg](t, m)
	if m.overlay != overlayNone || m.account().ID != "local" || m.view.title != "New https://qa.example/feed" || len(m.items) != 1 {
		t.Fatalf("after adding: overlay=%v account=%s view=%+v items=%d", m.overlay, m.account().ID, m.view, len(m.items))
	}

	// Adding it again just goes there.
	press(m, "g", "a", "a")
	typeText(m, "https://qa.example/feed")
	press(m, "enter")
	finishForm[subscribedMsg](t, m)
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
	finishForm[subscribedMsg](t, m)
	if m.view.folder != "Tech" || m.view.kind != sideFeed {
		t.Errorf("added to %+v, want the existing Tech folder, unfolded", m.view)
	}
}

func TestAddFeedErrorAndCancel(t *testing.T) {
	m, _ := setup(t)
	press(m, "a")
	typeText(m, "bad.example")
	press(m, "enter")
	finishForm[subscribedMsg](t, m)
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
	mgr, _ := m.manager()
	msg := run()
	if mgr.(*fakeManager).ctx.Err() == nil {
		t.Error("esc should cancel the request")
	}
	press(m, "a")
	m.Update(msg)
	if m.form.err != "" || m.overlay != overlayForm {
		t.Errorf("a cancelled result reached the next form: %q", m.form.err)
	}

	m.backends = []backend.Backend{fakeBackend{id: m.account().ID}}
	press(m, "esc", "a")
	if m.overlay != overlayNone {
		t.Error("a shouldn't open for an account that can't be managed")
	}
}

func TestRenameAndMoveFeed(t *testing.T) {
	m, st := setup(t)
	press(m, "]", "j") // Local, All articles, an article open
	from := m.open.FeedTitle
	press(m, "R")
	if m.overlay != overlayForm || m.form.value(0) != from {
		t.Fatalf("R should edit the open article's feed, got %q", m.form.value(0))
	}
	m.form.inputs[0].SetValue("Renamed")
	m.form.inputs[1].SetValue("Fresh folder")
	press(m, "enter")
	finishForm[editedMsg](t, m)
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
	finishForm[editedMsg](t, m)
	if f := feedNamed(t, st, from); f.CustomTitle != "" {
		t.Errorf("custom title = %q", f.CustomTitle)
	}
}

func TestRenameFolder(t *testing.T) {
	m, st := setup(t)
	press(m, "]", "J")
	if m.view.title != "Tech" {
		t.Fatalf("view = %+v", m.view)
	}
	press(m, "R")
	m.form.inputs[0].SetValue("Geekery")
	press(m, "enter")
	finishForm[editedMsg](t, m)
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
	m, st := setup(t)
	press(m, "]", "J", "J", "J") // LWN
	press(m, "j", "s", "D")
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "LWN") || !strings.Contains(m.confirm.prompt, "1 starred") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
	press(m, "n")
	lwn := feedNamed(t, st, "LWN")
	press(m, "D", "y")
	finishUnsubscribe(t, m)
	if _, err := st.Feed(context.Background(), lwn.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("feed still there: %v", err)
	}
	if m.view.kind != sideAll || m.open != nil || len(m.items) != 5 || m.unreadByAcct["local"] != 5 {
		t.Errorf("after: view=%+v open=%v items=%d unread=%d", m.view, m.open, len(m.items), m.unreadByAcct["local"])
	}
	checkView(t, m)
}

// The same keys manage a synced account's feeds, through its server.
func TestManageSyncedFeeds(t *testing.T) {
	m, st := setup(t)
	ctx := context.Background()
	old := m.feeds[0]
	if err := st.DeleteFeed(ctx, old.ID); err != nil { // setup's has no remote id
		t.Fatal(err)
	}
	press(m, "a")
	if out := checkView(t, m); !strings.Contains(out, "Add a feed to rss.example") {
		t.Errorf("the form should say where the feed goes:\n%s", out)
	}
	m.Update(tea.PasteMsg{Content: "https://new.example/feed"})
	m.form.inputs[1].SetValue("News")
	press(m, "enter")
	finishForm[subscribedMsg](t, m)
	if m.account().ID != "freshrss:home" || m.view.title != "New https://new.example/feed" || m.view.folder != "News" {
		t.Fatalf("after adding: %s, %+v", m.account().ID, m.view)
	}
	if !m.syncing && !m.syncNext {
		t.Error("its articles come with a sync, so there should be one")
	}

	press(m, "R")
	if out := checkView(t, m); strings.Contains(out, "clear the name") {
		t.Errorf("the server has no other name to go back to:\n%s", out)
	}
	m.form.inputs[0].SetValue("bad name")
	press(m, "enter")
	if out := checkView(t, m); !strings.Contains(out, "saving") {
		t.Errorf("no progress shown:\n%s", out)
	}
	finishForm[editedMsg](t, m)
	if m.overlay != overlayForm || m.form.err != "the server refused" {
		t.Fatalf("a failure should stay in the form: overlay=%v err=%q", m.overlay, m.form.err)
	}
	m.form.inputs[0].SetValue("Newest")
	press(m, "enter")
	finishForm[editedMsg](t, m)
	if m.overlay != overlayNone || m.view.title != "Newest" {
		t.Fatalf("after renaming: overlay=%v view=%+v", m.overlay, m.view)
	}

	press(m, "K") // its folder
	was := m.view.id
	press(m, "R")
	m.form.inputs[0].SetValue("Headlines")
	press(m, "enter")
	finishForm[editedMsg](t, m)
	if m.view.title != "Headlines" || m.view.id == was {
		t.Errorf("after renaming the folder: %+v, was %d", m.view, was)
	}

	press(m, "J", "D")
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "on the server") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
	press(m, "y")
	if len(m.feeds) != 1 {
		t.Fatal("it isn't gone until the server says so")
	}
	finishUnsubscribe(t, m)
	if len(m.feeds) != 0 || !strings.Contains(m.status, "unsubscribed from Newest") {
		t.Errorf("after: feeds=%+v status=%q", m.feeds, m.status)
	}
	checkView(t, m)
}

func TestUnsubscribeFailureAndCancelledEdit(t *testing.T) {
	m, st := setup(t)
	press(m, "J", "J", "R")
	m.form.inputs[0].SetValue("Another name")
	press(m, "enter")
	run := m.cmds[len(m.cmds)-1]
	press(m, "esc", "/") // gave up waiting
	m.Update(run())
	if m.overlay != overlayNone || !m.searching {
		t.Error("the result of a cancelled edit got in the way")
	}
	press(m, "esc")
	if err := st.EditFeed(context.Background(), m.feeds[0], "bad feed", "News"); err != nil {
		t.Fatal(err)
	}
	m.feedsChanged()
	press(m, "D", "y")
	finishUnsubscribe(t, m)
	if len(m.feeds) != 1 || !m.statusErr || !strings.Contains(m.status, "the server refused") {
		t.Errorf("feeds=%d status=%q", len(m.feeds), m.status)
	}
}

func TestFormFitsSmallTerminals(t *testing.T) {
	m, _ := setup(t)
	press(m, "a")
	for _, size := range [][2]int{{140, 40}, {80, 24}, {40, 12}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkView(t, m)
	}
}
