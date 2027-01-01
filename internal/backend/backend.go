// Package backend defines what every account type (local feeds, FreshRSS)
// provides. Backends sync remote state into the store; the UI only reads the store.
package backend

import (
	"context"

	"github.com/brndnsh-labs/tuirss/internal/store"
)

type Backend interface {
	// AccountID is the store account this backend owns.
	AccountID() string
	// Init creates the backend's account in the store if needed.
	Init(ctx context.Context) error
	// Sync brings the store up to date. progress may be nil.
	Sync(ctx context.Context, progress func(Progress)) (SyncResult, error)
}

// Manager is a backend whose subscriptions can be changed. Each method returns
// once the change is in the store too.
type Manager interface {
	Backend
	// Subscribe adds a feed, given its address or that of a page that links to
	// it, and returns it with how many articles it came with. If the account
	// already has the feed, it returns that with store.ErrFeedExists.
	Subscribe(ctx context.Context, rawURL, folder string) (store.Feed, int, error)
	// EditFeed renames a feed and moves it to the named folder. An empty folder
	// takes it out of its folder.
	EditFeed(ctx context.Context, f store.Feed, title, folder string) error
	// RenameFolder renames a folder, or merges it into the one that has the
	// name already. It returns the id of the folder the feeds are in now.
	RenameFolder(ctx context.Context, f store.Folder, name string) (int64, error)
	// Unsubscribe removes a feed and its articles.
	Unsubscribe(ctx context.Context, f store.Feed) error
}

type Progress struct {
	Done, Total int
	Current     string // title of the feed just finished
}

type FeedError struct {
	FeedID int64
	Title  string
	Err    error
}

type SyncResult struct {
	Feeds       int // feeds checked
	Updated     int // feeds that returned new content
	NotModified int // feeds the server said were unchanged
	NewItems    int
	Failed      []FeedError
}
