package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMissingFileUsesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RefreshInterval.Duration != 30*time.Minute || !cfg.Local.Enabled {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestExampleParses(t *testing.T) {
	cfg, err := Load(write(t, Example))
	if err != nil {
		t.Fatalf("example config should load: %v", err)
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("the example says %+v, but the defaults are %+v", cfg, Default())
	}
}

func TestPartialOverridesKeepDefaults(t *testing.T) {
	cfg, err := Load(write(t, "[local]\nconcurrency = 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Local.Concurrency != 2 || cfg.Local.Timeout.Duration != 20*time.Second || !cfg.Local.Enabled {
		t.Fatalf("got %+v", cfg.Local)
	}
}

func TestImageCache(t *testing.T) {
	cfg, err := Load(write(t, "preload_images = false\nimage_cache_mb = 50\n"))
	if err != nil || cfg.PreloadImages || cfg.ImageCacheBytes() != 50<<20 {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if _, err := Load(write(t, "image_cache_mb = -1")); err == nil {
		t.Error("a negative size should be refused")
	}
}

func TestKeepRead(t *testing.T) {
	for body, want := range map[string]time.Duration{
		"":                    180 * 24 * time.Hour,
		"keep_read_days = 30": 30 * 24 * time.Hour,
		"keep_read_days = 0":  0,
	} {
		if cfg, err := Load(write(t, body)); err != nil || cfg.KeepRead() != want {
			t.Errorf("%q: %v, %v; want %v", body, cfg.KeepRead(), err, want)
		}
	}
	if _, err := Load(write(t, "keep_read_days = -1")); err == nil {
		t.Error("a negative number should be refused")
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	_, err := Load(write(t, "refersh_interval = \"5m\"\n"))
	if err == nil || !strings.Contains(err.Error(), "refersh_interval") {
		t.Fatalf("want unknown-key error, got %v", err)
	}
}

func TestFreshRSSValidation(t *testing.T) {
	_, err := Load(write(t, `
[[freshrss]]
name = "local"
url = "ftp://x"
`))
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"reserved", "url must be", "username is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}

	cfg, err := Load(write(t, `
[[freshrss]]
name = "Home"
url = "https://rss.example.com"
username = "me"
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.FreshRSS) != 1 || cfg.FreshRSS[0].Name != "Home" {
		t.Fatalf("got %+v", cfg.FreshRSS)
	}
}

func TestAddFreshRSS(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.toml")
	one := FreshRSS{Name: "FreshRSS", URL: "https://freshrss.example.com", Username: `od"d\name`}
	if err := AddFreshRSS(path, one); err != nil { // no file yet
		t.Fatal(err)
	}

	// A hand-edited config, linked from elsewhere, with its own permissions.
	real := filepath.Join(dir, "dotfiles.toml")
	mine := "# mine\nrefresh_interval = \"1h\" # slow\n\n[local]\nenabled = false"
	if err := os.WriteFile(real, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.toml")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	two := FreshRSS{Name: "FreshRSS 2", URL: "https://other.example", Username: "me"}
	for _, f := range []FreshRSS{one, two} {
		if err := AddFreshRSS(link, f); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(link)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.FreshRSS, []FreshRSS{one, two}) || cfg.Local.Enabled || cfg.RefreshInterval.Duration != time.Hour {
		t.Errorf("config = %+v", cfg)
	}
	b, _ := os.ReadFile(real)
	if !strings.HasPrefix(string(b), mine+"\n\n[[freshrss]]\n") || strings.Contains(string(b), "password_command") {
		t.Errorf("file = %s", b)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if info, _ := os.Stat(real); info.Mode().Perm() != 0o600 {
		t.Errorf("permissions became %v", info.Mode())
	}

	// Anything that would break the config leaves it alone.
	if err := AddFreshRSS(link, two); err == nil {
		t.Error("a duplicate name should be refused")
	}
	if after, _ := os.ReadFile(real); string(after) != string(b) {
		t.Error("a failed change altered the file")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".config-*")); len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
}
