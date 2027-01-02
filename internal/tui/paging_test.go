package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// setupPages has 65 articles in a feed of their own, selected, and loads 20 at
// a time.
func setupPages(t *testing.T) (*Model, *store.Store, store.Feed) {
	t.Helper()
	m, st := setup(t)
	f := feedNamed(t, st, "xkcd")
	addPosts(t, st, f, "old", 63, 30*24*time.Hour)
	m.pageSize = 20
	press(m, "]")
	for m.view.title != "xkcd" {
		press(m, "J")
	}
	if len(m.items) != 20 || !m.more {
		t.Fatalf("loaded %d, more=%v", len(m.items), m.more)
	}
	return m, st, f
}

func addPosts(t *testing.T, st *store.Store, f store.Feed, name string, n int, age time.Duration) {
	t.Helper()
	var items []store.Item
	for i := range n {
		items = append(items, store.Item{GUID: fmt.Sprint(name, i), Title: fmt.Sprint(name, i), Content: "<p>x</p>",
			PublishedAt: time.Now().Add(-age - time.Duration(i)*time.Hour)})
	}
	if _, err := st.UpsertItems(context.Background(), f.ID, items); err != nil {
		t.Fatal(err)
	}
}

// checkOrder checks the list has no gaps, repeats or misplaced items, compared
// with what's in the store.
func checkOrder(t *testing.T, m *Model, st *store.Store) {
	t.Helper()
	q := m.itemQuery()
	q.Limit, q.UnreadOnly = 10_000, false
	all, err := st.Items(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range m.items {
		if i >= len(all) || all[i].ID != it.ID {
			t.Fatalf("item %d of %d is %q, which is out of place", i, len(m.items), it.Title)
		}
	}
}

func TestListLoadsMore(t *testing.T) {
	m, st, _ := setupPages(t)
	if out := checkView(t, m); !strings.Contains(out, "65 unread") {
		t.Errorf("header:\n%s", out)
	}
	for range 64 {
		press(m, "down")
	}
	if len(m.items) != 65 || m.cursor != 64 || m.more {
		t.Fatalf("at the end: %d items, cursor=%d more=%v", len(m.items), m.cursor, m.more)
	}
	checkOrder(t, m, st)
	checkView(t, m)

	// Reading straight through works too, though read articles drop out of
	// what's being paged through.
	m, st, _ = setupPages(t)
	for range 65 {
		press(m, "j")
	}
	if m.cursor != 64 || m.open == nil || m.open.ID != m.items[64].ID || m.view.unread != 0 {
		t.Fatalf("read to the end: cursor=%d of %d, unread=%d", m.cursor, len(m.items), m.view.unread)
	}
	checkOrder(t, m, st)
}

func TestHeaderSaysThereIsMore(t *testing.T) {
	m, _, _ := setupPages(t)
	press(m, "t")
	if out := checkView(t, m); !strings.Contains(out, "20+ articles") && !strings.Contains(out, "40+ articles") {
		t.Errorf("header:\n%s", out)
	}
	for range 4 {
		press(m, "end")
	}
	if out := checkView(t, m); !strings.Contains(out, "all · 65 articles") {
		t.Errorf("header:\n%s", out)
	}
}

func TestReloadKeepsYourPlaceFarDown(t *testing.T) {
	m, st, f := setupPages(t)
	for range 45 {
		press(m, "down")
	}
	press(m, "enter", "right")
	open := m.open.ID
	addPosts(t, st, f, "new", 30, 0)
	m.loadItems(0, true)
	m.settle()
	if m.open == nil || m.current().ID != open || m.cursor < 75 {
		t.Fatalf("cursor=%d of %d", m.cursor, len(m.items))
	}
	checkOrder(t, m, st)
	press(m, "esc", "end", "end", "end")
	if len(m.items) != 95 {
		t.Errorf("%d items, want all 95", len(m.items))
	}
	checkOrder(t, m, st)
}

// An open article can be in the list without having been loaded with it. That
// shouldn't leave a gap between it and the items that are.
func TestOpenArticlePastWhatIsLoaded(t *testing.T) {
	m, st, _ := setupPages(t)
	press(m, "t") // or it'd leave the list once it's read and closed
	for range 50 {
		press(m, "down")
	}
	press(m, "enter")
	open := m.open.ID
	m.loadItems(0, false) // only the first page, and the open one
	if m.current().ID != open {
		t.Fatal("the open article should be in the list")
	}
	m.settle()
	if m.current().ID != open {
		t.Error("the cursor left the open article")
	}
	for m.more {
		m.cursor = len(m.items) - 1
		m.closeReader()
		m.settle()
	}
	if len(m.items) != 65 {
		t.Errorf("%d items", len(m.items))
	}
	checkOrder(t, m, st)
}

func TestSyncCleansUp(t *testing.T) {
	m, st := setup(t)
	press(m, "j")
	read := m.open.ID
	press(m, "esc")
	sync := func() {
		t.Helper()
		m.syncing = false
		m.startSync()
		for m.syncing {
			m.Update(<-m.syncCh)
		}
	}
	sync()
	if _, err := st.Item(context.Background(), read); err != nil {
		t.Fatalf("keeps everything unless told otherwise: %v", err)
	}
	m.keepRead = time.Nanosecond
	time.Sleep(1100 * time.Millisecond) // times are in whole seconds
	sync()
	if _, err := st.Item(context.Background(), read); err == nil {
		t.Error("the read article should be gone")
	}
	if len(m.items) != 3 {
		t.Errorf("%d items left in the list, want the 3 unread", len(m.items))
	}
}
