package freshrss

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/brndnsh-labs/tuirss/internal/backend"
	"github.com/brndnsh-labs/tuirss/internal/store"
)

// Managing subscriptions. Unlike read and starred states, these changes aren't
// queued: they're made on the server right away, and then the store is brought
// up to date from the server's own list.

// syncFeeds makes the store's feeds match the server's, after making a change
// there if one is given. It returns remote id → local feed id. Only one runs at
// a time, so that a list from before a change can't undo it here.
func (b *Backend) syncFeeds(ctx context.Context, c *Client, change func() error) (map[string]int64, error) {
	b.feedMu.Lock()
	defer b.feedMu.Unlock()
	if change != nil {
		if err := change(); err != nil {
			return nil, err
		}
	}
	subs, err := c.Subscriptions(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing subscriptions: %w", err)
	}
	remote := make([]store.RemoteFeed, 0, len(subs))
	for _, s := range subs {
		rf := store.RemoteFeed{RemoteID: s.ID, URL: s.URL, SiteURL: s.HTMLURL, Title: feedName(s.Title)}
		for _, cat := range s.Categories {
			if strings.HasPrefix(cat.ID, labelPrefix) {
				rf.FolderRemoteID = cat.ID
				rf.Folder = cat.Label
				if rf.Folder == "" {
					rf.Folder = strings.TrimPrefix(cat.ID, labelPrefix)
				}
				break
			}
		}
		if rf.URL == "" {
			rf.URL = s.ID // the url column must be unique and non-empty
		}
		remote = append(remote, rf)
	}
	return b.store.SyncFeeds(ctx, b.AccountID(), remote)
}

var lookalikes = strings.NewReplacer("＆", "&", "＜", "<", "＞", ">", "＂", `"`,
	"＾", "^", "？", "?", "＼", `\`, "／", "/", "，", ",", "；", ";")

// feedName undoes the full-width characters FreshRSS puts in the names it
// sends in place of some ASCII ones, which would otherwise end up in the real
// name when it's edited. Chinese, Japanese and Korean names have their own use
// for those, so they're left alone.
func feedName(s string) string {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return s
		}
	}
	return lookalikes.Replace(s)
}

// manage makes a change to the server's feeds and updates the store.
func (b *Backend) manage(ctx context.Context, change func(c *Client) error) (map[string]int64, error) {
	c, err := b.getClient(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := b.syncFeeds(ctx, c, func() error { return change(c) })
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusBadRequest {
		err = errors.New("FreshRSS refused that change; the feed or folder may have changed there since the last sync")
	}
	return ids, b.checkLogin(err)
}

// Subscribe adds a feed on the server, which looks for one if the address is a
// web page's. Its articles arrive with the next sync.
func (b *Backend) Subscribe(ctx context.Context, rawURL, folder string) (store.Feed, int, error) {
	u, err := backend.NormalizeURL(rawURL)
	if err != nil {
		return store.Feed{}, 0, err
	}
	if f, err := b.store.FeedByURL(ctx, b.AccountID(), u); err == nil {
		return f, 0, store.ErrFeedExists
	}
	var stream string
	var moveErr error
	ids, err := b.manage(ctx, func(c *Client) error {
		var err error
		if stream, err = c.QuickAdd(ctx, u); err != nil {
			return err
		}
		if folder = strings.TrimSpace(folder); folder != "" {
			moveErr = c.EditSubscriptions(ctx, []string{stream}, "", labelPrefix+folder, "")
		}
		return nil
	})
	if err != nil {
		return store.Feed{}, 0, err
	}
	f, err := b.store.Feed(ctx, ids[stream])
	if err != nil {
		return f, 0, fmt.Errorf("FreshRSS added the feed but doesn't list it: %w", err)
	}
	if folder != "" && (moveErr != nil || !strings.EqualFold(f.FolderName, folder)) {
		return f, 0, fmt.Errorf("the feed was added, but FreshRSS put it in %s", f.FolderName)
	}
	return f, 0, nil
}

// EditFeed renames a feed and moves it, on the server. Without a folder it goes
// to FreshRSS's default one, since every feed there is in some folder.
func (b *Backend) EditFeed(ctx context.Context, f store.Feed, title, folder string) error {
	title, folder = strings.TrimSpace(title), strings.TrimSpace(folder)
	if title == "" {
		return errors.New("the feed needs a name")
	}
	if title == f.DisplayTitle() {
		title = ""
	}
	var add, remove string
	if folder != f.FolderName {
		if folder != "" {
			add = labelPrefix + folder
		} else {
			remove = labelPrefix + f.FolderName
		}
	}
	if title == "" && add == "" && remove == "" {
		return nil
	}
	ids, err := b.manage(ctx, func(c *Client) error {
		return c.EditSubscriptions(ctx, []string{f.RemoteID}, title, add, remove)
	})
	if err != nil {
		return err
	}
	if now, err := b.store.Feed(ctx, ids[f.RemoteID]); add != "" && err == nil && !strings.EqualFold(now.FolderName, folder) {
		return fmt.Errorf("FreshRSS didn't move the feed; it's still in %s", now.FolderName)
	}
	return nil
}

// RenameFolder renames a folder on the server. To merge it into another, it
// moves the feeds there. FreshRSS keeps the empty folder, but tuirss only shows
// folders with feeds in them.
func (b *Backend) RenameFolder(ctx context.Context, f store.Folder, name string) (int64, error) {
	name = strings.TrimSpace(name)
	switch name {
	case "":
		return f.ID, errors.New("a folder needs a name")
	case f.Name:
		return f.ID, nil
	}
	other, err := b.folder(ctx, name)
	if err != nil {
		return f.ID, err
	}
	var feeds []string
	if other != 0 {
		all, err := b.store.Feeds(ctx, b.AccountID())
		if err != nil {
			return f.ID, err
		}
		for _, fd := range all {
			if fd.FolderID == f.ID {
				feeds = append(feeds, fd.RemoteID)
			}
		}
	}
	if _, err := b.manage(ctx, func(c *Client) error {
		if len(feeds) > 0 {
			return c.EditSubscriptions(ctx, feeds, "", labelPrefix+name, "")
		}
		return c.RenameLabel(ctx, labelPrefix+f.Name, labelPrefix+name)
	}); err != nil {
		return f.ID, err
	}
	id, err := b.folder(ctx, name)
	if err == nil && id == 0 {
		err = fmt.Errorf("FreshRSS didn't rename %s; its default folder always keeps its name", f.Name)
	}
	if err != nil {
		return f.ID, err
	}
	return id, nil
}

// folder is the id of the account's folder by that name, or 0.
func (b *Backend) folder(ctx context.Context, name string) (int64, error) {
	folders, err := b.store.Folders(ctx, b.AccountID())
	if err != nil {
		return 0, err
	}
	for _, f := range folders {
		if f.Name == name {
			return f.ID, nil
		}
	}
	return 0, nil
}

// Unsubscribe removes a feed on the server, with its articles.
func (b *Backend) Unsubscribe(ctx context.Context, f store.Feed) error {
	_, err := b.manage(ctx, func(c *Client) error { return c.Unsubscribe(ctx, f.RemoteID) })
	return err
}
