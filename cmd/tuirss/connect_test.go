package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/brndnsh-labs/tuirss/internal/config"
	"github.com/brndnsh-labs/tuirss/internal/local"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// fakeFreshRSS accepts any username with the given password.
func fakeFreshRSS(t *testing.T, password *string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/greader.php") {
		case "":
			fmt.Fprint(w, "OK")
		case "/accounts/ClientLogin":
			if r.FormValue("Passwd") != *password {
				http.Error(w, "Unauthorized!", http.StatusUnauthorized)
				return
			}
			fmt.Fprintln(w, "Auth=x/y")
		case "/reader/api/0/subscription/list":
			fmt.Fprint(w, `{"subscriptions":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func newConnector(t *testing.T) connector {
	t.Helper()
	keyring.MockInit()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return connector{cfgPath: filepath.Join(dir, "config.toml"), store: st}
}

func TestConnector(t *testing.T) {
	ctx := context.Background()
	password := "one"
	url := fakeFreshRSS(t, &password)
	c := newConnector(t)

	if _, err := c.Connect(ctx, url, "me", "wrong"); err == nil {
		t.Fatal("a wrong password should be refused")
	}
	if _, err := os.Stat(c.cfgPath); err == nil {
		t.Error("a failed attempt wrote the config")
	}

	b, err := c.Connect(ctx, url+"/i/", "me", "one")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(c.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	want := config.FreshRSS{Name: "FreshRSS", URL: url, Username: "me"}
	if len(cfg.FreshRSS) != 1 || cfg.FreshRSS[0] != want || b.AccountID() != "freshrss:FreshRSS" {
		t.Errorf("account = %s, config = %+v", b.AccountID(), cfg.FreshRSS)
	}
	if raw, _ := os.ReadFile(c.cfgPath); strings.Contains(string(raw), `"one"`) {
		t.Error("the password is in the config file")
	}
	if _, err := b.Sync(ctx, nil); err != nil && !strings.Contains(err.Error(), "404") {
		t.Errorf("the new account can't log in: %v", err)
	}

	// The same account again: only the password changes.
	password = "two"
	if b, err = c.Connect(ctx, url, "me", "two"); err != nil || b.AccountID() != "freshrss:FreshRSS" {
		t.Fatalf("reconnecting: %v", err)
	}
	if pw, _ := keyring.Get("tuirss", "freshrss:FreshRSS"); pw != "two" {
		t.Errorf("saved password = %q", pw)
	}
	// Another user on the server is another account.
	if b, err = c.Connect(ctx, url, "you", "two"); err != nil || b.AccountID() != "freshrss:FreshRSS 2" {
		t.Fatalf("second account: %v", err)
	}
	if cfg, _ = config.Load(c.cfgPath); len(cfg.FreshRSS) != 2 {
		t.Errorf("config = %+v", cfg.FreshRSS)
	}
}

func TestConnectorSavesNothingOnFailure(t *testing.T) {
	password := "pw"
	url := fakeFreshRSS(t, &password)
	c := newConnector(t)
	// This form can't be added to with a [[freshrss]] section.
	inline := `freshrss = [{name = "Old", url = "https://old.example", username = "me"}]` + "\n"
	if err := os.WriteFile(c.cfgPath, []byte(inline), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Connect(context.Background(), url, "me", "pw"); err == nil {
		t.Fatal("should fail")
	}
	if raw, _ := os.ReadFile(c.cfgPath); string(raw) != inline {
		t.Errorf("config changed: %s", raw)
	}
	if _, err := keyring.Get("tuirss", "freshrss:FreshRSS"); err == nil {
		t.Error("left a password behind")
	}
}

func TestImportOPMLFromHome(t *testing.T) {
	c := newConnector(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	opml := `<opml version="2.0"><body><outline text="Tech"><outline type="rss" text="A" xmlUrl="https://a.example/feed"/></outline></body></opml>`
	if err := os.WriteFile(filepath.Join(home, "subs.opml"), []byte(opml), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app{store: c.store, local: local.New(c.store, local.NewFetcher(0), 1)}
	if err := a.local.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if added, skipped, err := a.importOPML(context.Background(), "~/subs.opml"); err != nil || added != 1 || skipped != 0 {
		t.Errorf("added=%d skipped=%d err=%v", added, skipped, err)
	}
}
