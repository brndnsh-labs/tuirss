package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/config"
	"github.com/brndnsh-labs/tuirss/internal/freshrss"
	"github.com/brndnsh-labs/tuirss/internal/opml"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// connector adds FreshRSS accounts: the password goes in the keyring and the
// rest in the config file.
type connector struct {
	cfgPath string
	store   *store.Store
}

// Connect checks the details with the server, then saves them. For an account
// that's already in the config, it saves the new password.
func (c connector) Connect(ctx context.Context, address, username, password string) (backend.Backend, error) {
	addr, err := freshrss.Connect(ctx, address, username, password)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(c.cfgPath) // it may have been edited since we started
	if err != nil {
		return nil, err
	}
	fc, known := findAccount(cfg, addr, username)
	if fc.PasswordCommand != "" {
		return nil, fmt.Errorf("already connected as %q, which gets its password from password_command", fc.Name)
	}
	if !known {
		name, err := c.freeName(ctx, cfg)
		if err != nil {
			return nil, err
		}
		fc = config.FreshRSS{Name: name, URL: addr, Username: username}
	}
	if err := ctx.Err(); err != nil { // cancelled while checking: save nothing
		return nil, err
	}
	secret := freshrss.SecretFor(fc)
	if err := secret.Set(password); err != nil {
		return nil, err
	}
	if !known {
		if err := config.AddFreshRSS(c.cfgPath, fc); err != nil {
			_ = secret.Delete()
			return nil, err
		}
	}
	b := freshrss.New(c.store, fc)
	return b, b.Init(context.WithoutCancel(ctx))
}

func findAccount(cfg config.Config, addr, username string) (config.FreshRSS, bool) {
	for _, fc := range cfg.FreshRSS {
		if have, err := freshrss.CleanAddress(fc.URL); err == nil && have == addr && fc.Username == username {
			return fc, true
		}
	}
	return config.FreshRSS{}, false
}

// freeName picks a name no account uses. That includes accounts that are only
// left in the database, whose articles belong to another server.
func (c connector) freeName(ctx context.Context, cfg config.Config) (string, error) {
	taken := map[string]bool{}
	for _, fc := range cfg.FreshRSS {
		taken[strings.ToLower(fc.Name)] = true
	}
	accounts, err := c.store.Accounts(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range accounts {
		taken[strings.ToLower(a.Name)] = true
	}
	name := "FreshRSS"
	for i := 2; taken[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("FreshRSS %d", i)
	}
	return name, nil
}

// importOPML adds the feeds in an OPML file, without fetching them.
func (a *app) importOPML(ctx context.Context, path string) (added, skipped int, err error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	entries, err := opml.Parse(f)
	if err != nil {
		return 0, 0, err
	}
	return a.local.Import(ctx, entries)
}
