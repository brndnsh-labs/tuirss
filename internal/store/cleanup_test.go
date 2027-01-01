package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// readLongAgo makes every read item look like it was read on the given day.
func readLongAgo(t *testing.T, s *Store, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE items SET read_at = ? WHERE is_read = 1`, at.Unix()); err != nil {
		t.Fatal(err)
	}
}

func titles(t *testing.T, s *Store, q ItemQuery) map[string]bool {
	t.Helper()
	items, err := s.Items(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, it := range items {
		out[it.Title] = true
	}
	return out
}

func TestCleanup(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	f := seed(t, s)
	batch := []Item{
		{GUID: "1", Title: "old", Content: "zebra"},
		{GUID: "2", Title: "starred"},
		{GUID: "3", Title: "unread"},
		{GUID: "4", Title: "recent"},
		{GUID: "5", Title: "reopened"},
		{GUID: "6", Title: "unread again"},
	}
	if _, err := s.UpsertItems(ctx, f.ID, batch); err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, ItemQuery{})
	id := map[string]int64{}
	for _, it := range items {
		id[it.Title] = it.ID
	}
	for _, name := range []string{"old", "starred", "reopened", "unread again"} {
		s.SetRead(ctx, id[name], true)
	}
	s.SetStarred(ctx, id["starred"], true)
	readLongAgo(t, s, time.Now().AddDate(0, 0, -100))
	s.SetRead(ctx, id["recent"], true)
	s.Opened(ctx, id["reopened"])
	s.SetRead(ctx, id["unread again"], false)

	cutoff := time.Now().AddDate(0, 0, -90)
	n, err := s.Cleanup(ctx, cutoff)
	if err != nil || n != 1 {
		t.Fatalf("cleaned up %d, %v; want just the old one", n, err)
	}
	left := titles(t, s, ItemQuery{})
	if len(left) != 5 || left["old"] {
		t.Errorf("left = %v", left)
	}
	if got := titles(t, s, ItemQuery{Search: "zebra"}); len(got) != 0 {
		t.Errorf("search still finds %v", got)
	}

	// The feed still lists it, but it doesn't come back.
	if n, err := s.UpsertItems(ctx, f.ID, append(batch, Item{GUID: "7", Title: "brand new"})); err != nil || n != 1 {
		t.Errorf("next fetch added %d, %v; want 1", n, err)
	}
	if left := titles(t, s, ItemQuery{}); left["old"] || !left["brand new"] {
		t.Errorf("after the next fetch: %v", left)
	}

	// Subscribing again starts over.
	if err := s.DeleteFeed(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	f = seed(t, s)
	if n, err := s.UpsertItems(ctx, f.ID, batch); err != nil || n != 6 {
		t.Errorf("after subscribing again: %d items, %v", n, err)
	}
}

func TestCleanupSyncedAccount(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	const acct = "freshrss:x"
	s.EnsureAccount(ctx, Account{ID: acct, Kind: KindFreshRSS, Name: "x"})
	f, err := s.AddFeed(ctx, Feed{AccountID: acct, URL: "https://r.example/feed", RemoteID: "feed/1"})
	if err != nil {
		t.Fatal(err)
	}
	batch := []Item{
		{GUID: "a", RemoteID: "a", Title: "read there", Read: true},
		{GUID: "b", RemoteID: "b", Title: "waiting to sync"},
		{GUID: "c", RemoteID: "c", Title: "read elsewhere just now"},
	}
	s.UpsertItems(ctx, f.ID, batch)
	items, _ := s.Items(ctx, ItemQuery{})
	for _, it := range items {
		if it.Title == "waiting to sync" {
			s.SetRead(ctx, it.ID, true)
		}
	}
	readLongAgo(t, s, time.Now().AddDate(0, 0, -100))
	// The server says c was read. That's news, and a was known already.
	if err := s.ApplyRemoteState(ctx, acct, nil, nil); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().AddDate(0, 0, -90)
	if n, err := s.Cleanup(ctx, cutoff); err != nil || n != 1 {
		t.Fatalf("cleaned up %d, %v", n, err)
	}
	if left := titles(t, s, ItemQuery{}); len(left) != 2 || left["read there"] {
		t.Errorf("left = %v", left)
	}
	if changes, _ := s.PendingChanges(ctx, acct); len(changes) != 1 {
		t.Errorf("pending changes = %+v", changes)
	}
	// Marked unread on the server, it's sent again, and should be back.
	if n, err := s.UpsertItems(ctx, f.ID, batch[:1]); err != nil || n != 1 {
		t.Errorf("sent again: added %d, %v", n, err)
	}
}

func TestCleanupManyAndMarkAllRead(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	f := seed(t, s)
	var batch []Item
	for i := range 2*cleanupBatch + 1 {
		batch = append(batch, Item{GUID: fmt.Sprint(i), Title: fmt.Sprint(i)})
	}
	s.UpsertItems(ctx, f.ID, batch)
	if n, err := s.MarkAllRead(ctx, ItemQuery{}); err != nil || int(n) != len(batch) {
		t.Fatal(n, err)
	}
	if n, err := s.Cleanup(ctx, time.Now().AddDate(0, 0, -1)); err != nil || n != 0 {
		t.Errorf("just read, but cleaned up %d, %v", n, err)
	}
	if n, err := s.Cleanup(ctx, time.Now().Add(time.Minute)); err != nil || n != len(batch) {
		t.Errorf("cleaned up %d, %v; want all", n, err)
	}
}

// Articles that were read before the upgrade get the full time from then on.
func TestCleanupWaitsAfterUpgrade(t *testing.T) {
	s, path := open(t)
	ctx := context.Background()
	f := seed(t, s)
	s.UpsertItems(ctx, f.ID, []Item{{GUID: "1", Title: "read in spring", Read: true}, {GUID: "2", Title: "unread"}})
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		DROP INDEX items_cleanup; ALTER TABLE items DROP COLUMN read_at; DROP TABLE cleaned;
		DELETE FROM schema_migrations WHERE version = 6`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n, err := s.Cleanup(ctx, time.Now().AddDate(0, 0, -1)); err != nil || n != 0 {
		t.Errorf("right after upgrading: %d, %v", n, err)
	}
	if n, err := s.Cleanup(ctx, time.Now().Add(time.Minute)); err != nil || n != 1 {
		t.Errorf("later: %d, %v", n, err)
	}
}

func TestPaging(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	f := seed(t, s)
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	var batch []Item
	for i := range 25 { // five at a time share a date
		batch = append(batch, Item{GUID: fmt.Sprint(i), Title: fmt.Sprint(i), PublishedAt: day.AddDate(0, 0, i/5)})
	}
	s.UpsertItems(ctx, f.ID, batch)
	all, _ := s.Items(ctx, ItemQuery{})
	var paged []Item
	q := ItemQuery{Limit: 7}
	for range 10 {
		page, err := s.Items(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		paged = append(paged, page...)
		at := page[len(page)-1].Position()
		q.Before = &at
	}
	if len(paged) != len(all) {
		t.Fatalf("paged through %d of %d", len(paged), len(all))
	}
	for i := range all {
		if paged[i].ID != all[i].ID {
			t.Fatalf("item %d differs", i)
		}
		if i > 0 && !all[i].Position().After(all[i-1].Position()) {
			t.Errorf("item %d should come after the one before", i)
		}
	}
	at := all[12].Position()
	if got, _ := s.Items(ctx, ItemQuery{Through: &at, Limit: 100}); len(got) != 13 || got[12].ID != all[12].ID {
		t.Errorf("through item 12: %d items", len(got))
	}
	// More ids than SQLite takes as separate arguments.
	ids := make([]int64, 40_000)
	ids[0] = all[3].ID
	if _, err := s.MarkAllRead(ctx, ItemQuery{}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Items(ctx, ItemQuery{UnreadOnly: true, IncludeIDs: ids}); err != nil || len(got) != 1 {
		t.Errorf("included %d, %v", len(got), err)
	}
}
