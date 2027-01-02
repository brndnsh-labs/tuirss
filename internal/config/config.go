// Package config loads and validates ~/.config/tuirss/config.toml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Duration is a time.Duration that reads from TOML strings like "30m".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(strings.TrimSpace(string(b)))
	if err != nil {
		return fmt.Errorf("invalid duration %q", b)
	}
	d.Duration = v
	return nil
}

func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

type Config struct {
	// RefreshInterval is how often feeds refresh while tuirss is running.
	RefreshInterval Duration `toml:"refresh_interval"`
	// Animations turns on smooth scrolling and new-article highlights.
	Animations bool `toml:"animations"`
	// KeepReadDays is how long articles are kept after they're read, unless
	// they're starred. 0 keeps them forever.
	KeepReadDays int `toml:"keep_read_days"`
	// CompactList shows one line per article.
	CompactList bool `toml:"compact_list"`
	// PreloadImages gets the images of the article that's likely opened next:
	// the selected one or, while reading, the one after it.
	PreloadImages bool `toml:"preload_images"`
	// ImageCacheMB is how many megabytes of images are kept on disk. 0 keeps
	// none.
	ImageCacheMB int `toml:"image_cache_mb"`
	// Notifications announces new articles on the desktop while another
	// window has the focus.
	Notifications bool       `toml:"notifications"`
	Local         Local      `toml:"local"`
	FreshRSS      []FreshRSS `toml:"freshrss"`
}

// Local configures feeds that tuirss fetches itself.
type Local struct {
	Enabled     bool     `toml:"enabled"`
	Concurrency int      `toml:"concurrency"`
	Timeout     Duration `toml:"timeout"`
}

// FreshRSS configures one FreshRSS account, synced over the Google Reader API.
type FreshRSS struct {
	Name     string `toml:"name"`
	URL      string `toml:"url"`
	Username string `toml:"username"`
	// PasswordCommand, if set, is run through `sh -c` and its first line of
	// output is used as the API password. Otherwise the system keyring is used.
	PasswordCommand string `toml:"password_command,omitempty"`
}

func Default() Config {
	return Config{
		RefreshInterval: Duration{30 * time.Minute},
		KeepReadDays:    180,
		Animations:      true,
		PreloadImages:   true,
		ImageCacheMB:    200,
		Local: Local{
			Enabled:     true,
			Concurrency: 8,
			Timeout:     Duration{20 * time.Second},
		},
	}
}

// Load reads the config at path, layered over the defaults. A missing file is
// not an error: the defaults are returned.
func Load(path string) (Config, error) {
	cfg := Default()
	md, err := toml.DecodeFile(path, &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		return cfg, fmt.Errorf("%s: unknown setting(s): %s", path, strings.Join(keys, ", "))
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// KeepRead is KeepReadDays as a duration.
func (c Config) KeepRead() time.Duration {
	return time.Duration(c.KeepReadDays) * 24 * time.Hour
}

// ImageCacheBytes is ImageCacheMB in bytes.
func (c Config) ImageCacheBytes() int64 { return int64(c.ImageCacheMB) << 20 }

func (c Config) Validate() error {
	var errs []error
	if c.RefreshInterval.Duration < time.Minute {
		errs = append(errs, errors.New("refresh_interval must be at least 1m"))
	}
	if c.KeepReadDays < 0 {
		errs = append(errs, errors.New("keep_read_days can't be negative (0 keeps articles forever)"))
	}
	if c.ImageCacheMB < 0 {
		errs = append(errs, errors.New("image_cache_mb can't be negative (0 keeps no images on disk)"))
	}
	if c.Local.Concurrency < 1 || c.Local.Concurrency > 64 {
		errs = append(errs, errors.New("local.concurrency must be between 1 and 64"))
	}
	if c.Local.Timeout.Duration <= 0 {
		errs = append(errs, errors.New("local.timeout must be positive"))
	}
	seen := map[string]bool{}
	for i, f := range c.FreshRSS {
		where := fmt.Sprintf("freshrss[%d]", i)
		if f.Name != "" {
			where = fmt.Sprintf("freshrss %q", f.Name)
		}
		switch {
		case f.Name == "":
			errs = append(errs, fmt.Errorf("%s: name is required", where))
		case strings.EqualFold(f.Name, "local"):
			errs = append(errs, fmt.Errorf("%s: the name \"local\" is reserved", where))
		case seen[f.Name]:
			errs = append(errs, fmt.Errorf("%s: duplicate name", where))
		}
		seen[f.Name] = true
		if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s: url must be an http(s) address", where))
		}
		if f.Username == "" {
			errs = append(errs, fmt.Errorf("%s: username is required", where))
		}
	}
	return errors.Join(errs...)
}

// Example is written to the config path on first run.
const Example = `# tuirss configuration

# How often to refresh feeds while tuirss is running.
refresh_interval = "30m"

# Delete articles this many days after you read them. Unread and starred ones
# are always kept. 0 keeps everything.
keep_read_days = 180

# Smooth scrolling and a brief highlight for newly arrived articles.
animations = true

# Fit more headlines on screen, with one line each. Press d to switch while
# reading.
compact_list = false

# Get the images of the selected article, and of the next one while you read, so
# they're there when you open it. Sites can see that, even if you never do.
preload_images = true

# Keep up to this many megabytes of images on disk, so they show right away next
# time and work offline. Ones that weren't shown for 30 days are deleted.
# 0 keeps none.
image_cache_mb = 200

# Desktop notifications for articles that arrive while tuirss is open but you're
# in another window. Needs a terminal that supports them (foot, Ghostty, kitty,
# WezTerm, …).
notifications = false

[local]
# Feeds tuirss fetches itself. Add them with ` + "`tuirss add <url>`" + ` or
# ` + "`tuirss import feeds.opml`" + `.
enabled = true
concurrency = 8
timeout = "20s"

# FreshRSS accounts sync over the Google Reader API. The easy way to add one is to
# press c in tuirss. To do it by hand, create an API password in FreshRSS under
# Settings → Profile → API management, then fill this in:
#
# [[freshrss]]
# name = "Home"
# url = "https://freshrss.example.com"
# username = "me"
# Optional: a command that prints the API password. If unset, tuirss stores
# it in the system keyring when you run ` + "`tuirss login`" + `.
# password_command = "pass show freshrss"
`

// AddFreshRSS adds an account to the end of the config at path, leaving the rest
// of the file as it is. It creates the file if there isn't one.
func AddFreshRSS(path string, f FreshRSS) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // keep a config that's linked from a dotfiles repo linked
	}
	if err := WriteExample(path); err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	b.Write(bytes.TrimRight(old, "\n"))
	b.WriteString("\n\n")
	enc := toml.NewEncoder(&b)
	enc.Indent = ""
	if err := enc.Encode(struct {
		FreshRSS []FreshRSS `toml:"freshrss"`
	}{[]FreshRSS{f}}); err != nil {
		return err
	}

	// Write to a temporary file and check it, so a mistake can't damage the config.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b.Bytes())
	if err = errors.Join(err, tmp.Chmod(info.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	if _, err := Load(tmp.Name()); err != nil {
		return fmt.Errorf("couldn't add the account to %s: %w", path, err)
	}
	return os.Rename(tmp.Name(), path)
}

// WriteExample writes Example to path unless a file already exists there.
func WriteExample(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(Example); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
