package freshrss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

// handleManage adds FreshRSS's subscription endpoints to the fake server, with
// the real one's quirks: feeds without a folder go in the default one, which
// can't be renamed, and a folder can't take another's name.
func (f *fakeServer) handleManage(mux *http.ServeMux, p string, authed func(http.HandlerFunc) http.HandlerFunc) {
	const uncategorized = "Uncategorized"
	find := func(id string) *Subscription {
		for i := range f.subs {
			if f.subs[i].ID == id {
				return &f.subs[i]
			}
		}
		return nil
	}
	setLabel := func(s *Subscription, label string) {
		s.Categories = s.Categories[:0]
		s.Categories = append(s.Categories, struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		}{labelPrefix + label, label})
	}
	checked := func(h http.HandlerFunc) http.HandlerFunc {
		return authed(func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			if r.Method != http.MethodPost || r.Form.Get("T") != fakeToken {
				http.Error(w, "bad T", http.StatusUnauthorized)
				return
			}
			h(w, r)
		})
	}
	bad := func(w http.ResponseWriter) { http.Error(w, "Bad Request!", http.StatusBadRequest) }

	mux.HandleFunc(p+"/reader/api/0/subscription/quickadd", checked(func(w http.ResponseWriter, r *http.Request) {
		u := r.Form.Get("quickadd")
		fail := func(msg string) { json.NewEncoder(w).Encode(map[string]any{"numResults": 0, "error": msg}) }
		for _, s := range f.subs {
			if s.URL == u {
				fail("Already subscribed! " + u)
				return
			}
		}
		if strings.Contains(u, "nothing") {
			fail("Feed not added! " + u)
			return
		}
		s := Subscription{ID: fmt.Sprintf("feed/%d", 100+len(f.subs)), Title: "Added", URL: u}
		setLabel(&s, uncategorized)
		f.subs = append(f.subs, s)
		json.NewEncoder(w).Encode(map[string]any{"numResults": 1, "streamId": s.ID})
	}))
	mux.HandleFunc(p+"/reader/api/0/subscription/edit", checked(func(w http.ResponseWriter, r *http.Request) {
		for _, id := range r.Form["s"] {
			s := find(id)
			if s == nil {
				bad(w)
				return
			}
			if r.Form.Get("ac") == "unsubscribe" {
				for i := range f.subs {
					if f.subs[i].ID == id {
						f.subs = append(f.subs[:i:i], f.subs[i+1:]...)
						break
					}
				}
				continue
			}
			if t := r.Form.Get("t"); t != "" {
				s.Title = t
			}
			if a := r.Form.Get("a"); a != "" {
				if label := strings.TrimPrefix(a, labelPrefix); label != "Full" { // as if over the limit
					setLabel(s, label)
				}
			} else if r.Form.Get("r") != "" {
				setLabel(s, uncategorized)
			}
		}
		fmt.Fprint(w, "OK")
	}))
	mux.HandleFunc(p+"/reader/api/0/rename-tag", checked(func(w http.ResponseWriter, r *http.Request) {
		from, to := strings.TrimPrefix(r.Form.Get("s"), labelPrefix), strings.TrimPrefix(r.Form.Get("dest"), labelPrefix)
		var in []*Subscription
		for i := range f.subs {
			for _, c := range f.subs[i].Categories {
				if c.Label == to {
					bad(w)
					return
				}
				if c.Label == from {
					in = append(in, &f.subs[i])
				}
			}
		}
		if len(in) == 0 {
			bad(w)
			return
		}
		for _, s := range in {
			if from != uncategorized {
				setLabel(s, to)
			}
		}
		fmt.Fprint(w, "OK")
	}))
}

func feedsByTitle(t *testing.T, st *store.Store) map[string]store.Feed {
	t.Helper()
	feeds, err := st.Feeds(context.Background(), "freshrss:Home")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]store.Feed{}
	for _, f := range feeds {
		out[f.Title] = f
	}
	return out
}

func TestSubscribe(t *testing.T) {
	srv := newFake(t)
	b, st := newTestBackend(t, srv, fakePass)
	ctx := context.Background()

	// Without having synced first, and with the address as people type it.
	f, _, err := b.Subscribe(ctx, "blog.example/feed", "Reading")
	if err != nil || f.Title != "Added" || f.URL != "https://blog.example/feed" || f.FolderName != "Reading" || f.RemoteID == "" {
		t.Fatalf("added %+v, %v", f, err)
	}
	if f, _, err := b.Subscribe(ctx, "https://news.example/feed", ""); err != nil || f.FolderName != "Uncategorized" {
		t.Errorf("without a folder: %+v, %v", f, err)
	}
	if again, _, err := b.Subscribe(ctx, "blog.example/feed", ""); !errors.Is(err, store.ErrFeedExists) || again.ID != f.ID {
		t.Errorf("again: %+v, %v", again, err)
	}
	if _, _, err := b.Subscribe(ctx, "nothing.example", ""); err == nil || !strings.Contains(err.Error(), "couldn't add a feed") {
		t.Errorf("no feed there: %v", err)
	}
	if f, _, err := b.Subscribe(ctx, "late.example/feed", "Full"); err == nil || f.ID == 0 || !strings.Contains(err.Error(), "put it in Uncategorized") {
		t.Errorf("when it can't go in the folder: %+v, %v", f, err)
	}
	if n := len(feedsByTitle(t, st)); n == 0 {
		t.Error("nothing in the store")
	}
}

func TestEditAndUnsubscribe(t *testing.T) {
	srv := newFake(t)
	b, st := newTestBackend(t, srv, fakePass)
	ctx := context.Background()
	if _, err := b.Sync(ctx, nil); err != nil {
		t.Fatal(err)
	}
	kernel := feedsByTitle(t, st)["Kernel News"]
	if err := b.EditFeed(ctx, kernel, "Kernel", "Tech"); err != nil {
		t.Fatal(err)
	}
	if f := feedsByTitle(t, st)["Kernel"]; f.ID != kernel.ID || f.FolderName != "Tech" || f.UnreadCount != kernel.UnreadCount {
		t.Errorf("renamed: %+v", f)
	}
	kernel = feedsByTitle(t, st)["Kernel"]
	if err := b.EditFeed(ctx, kernel, "Kernel", ""); err != nil {
		t.Fatal(err)
	}
	if f := feedsByTitle(t, st)["Kernel"]; f.FolderName != "Uncategorized" {
		t.Errorf("out of its folder: %+v", f)
	}
	kernel = feedsByTitle(t, st)["Kernel"]
	if err := b.EditFeed(ctx, kernel, "", ""); err == nil {
		t.Error("an empty name should be refused")
	}
	if err := b.EditFeed(ctx, kernel, "Kernel", "Full"); err == nil || !strings.Contains(err.Error(), "didn't move") {
		t.Errorf("when the server doesn't move it: %v", err)
	}

	if err := b.Unsubscribe(ctx, kernel); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Feed(ctx, kernel.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("still there: %v", err)
	}
	if err := b.Unsubscribe(ctx, kernel); err == nil || !strings.Contains(err.Error(), "FreshRSS refused") {
		t.Errorf("unsubscribing twice: %v", err)
	}
	if _, err := b.Sync(ctx, nil); err != nil { // its articles are still on the fake server
		t.Errorf("sync afterwards: %v", err)
	}
}

func TestFeedName(t *testing.T) {
	for in, want := range map[string]string{
		"Q＆A： What now？ Salt， pepper ＆ ＂more＂": `Q&A： What now? Salt, pepper & "more"`,
		"今日は，何？": "今日は，何？",
		"Plain":  "Plain",
	} {
		if got := feedName(in); got != want {
			t.Errorf("feedName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenameFolder(t *testing.T) {
	srv := newFake(t)
	b, st := newTestBackend(t, srv, fakePass)
	ctx := context.Background()
	b.Subscribe(ctx, "one.example", "Blogs")
	folder := func(name string) store.Folder {
		t.Helper()
		folders, _ := st.Folders(ctx, b.AccountID())
		for _, f := range folders {
			if f.Name == name {
				return f
			}
		}
		t.Fatalf("no folder %q in %+v", name, folders)
		return store.Folder{}
	}
	id, err := b.RenameFolder(ctx, folder("Tech"), "Geekery")
	if err != nil || id != folder("Geekery").ID {
		t.Fatalf("renamed: %d, %v", id, err)
	}
	// An existing name merges the two.
	id, err = b.RenameFolder(ctx, folder("Blogs"), "Geekery")
	if err != nil || id != folder("Geekery").ID {
		t.Fatalf("merged: %d, %v", id, err)
	}
	for _, title := range []string{"Kernel News", "Added"} {
		if f := feedsByTitle(t, st)[title]; f.FolderID != id {
			t.Errorf("%s is in %q", title, f.FolderName)
		}
	}
	b.Subscribe(ctx, "two.example", "")
	if _, err := b.RenameFolder(ctx, folder("Uncategorized"), "Misc"); err == nil || !strings.Contains(err.Error(), "default folder") {
		t.Errorf("the default folder: %v", err)
	}
}

// An item that turns up for a feed that was just removed is skipped.
func TestUnsubscribeDuringSync(t *testing.T) {
	srv := newFake(t)
	b, st := newTestBackend(t, srv, fakePass)
	ctx := context.Background()
	if _, err := b.Sync(ctx, nil); err != nil {
		t.Fatal(err)
	}
	f := feedsByTitle(t, st)["Cooking"]
	st.DeleteFeed(ctx, f.ID)
	it := Item{ID: "1700000000000099", Title: "Late"}
	it.Origin.StreamID = f.RemoteID
	if n, err := b.save(ctx, []Item{it}, map[string]int64{f.RemoteID: f.ID}); err != nil || n != 0 {
		t.Errorf("saved %d, %v", n, err)
	}
}

func TestManageWithWrongPassword(t *testing.T) {
	srv := newFake(t)
	b, _ := newTestBackend(t, srv, "wrong")
	if _, _, err := b.Subscribe(context.Background(), "x.example", ""); !errors.Is(err, ErrBadLogin) || !strings.Contains(err.Error(), "tuirss login") {
		t.Errorf("err = %v", err)
	}
}
