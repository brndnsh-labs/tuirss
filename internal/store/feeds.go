package store

import (
	"cmp"
	"context"
	"strings"
	"time"
)

type Feed struct {
	ID            int64
	AccountID     string
	FolderID      int64 // 0 = not in a folder
	FolderName    string
	RemoteID      string
	URL           string
	SiteURL       string
	Title         string // the publisher's
	CustomTitle   string // the user's, if they renamed it
	ETag          string
	LastModified  string
	LastFetchedAt time.Time
	LastError     string
	UnreadCount   int
	FullText      bool // show extracted full text by default
}

// DisplayTitle is what to call the feed: the user's name for it, else its own
// title, else its URL. displayTitle is the same in SQL.
func (f Feed) DisplayTitle() string { return cmp.Or(f.CustomTitle, f.Title, f.URL) }

const displayTitle = `COALESCE(NULLIF(f.custom_title, ''), NULLIF(f.title, ''), f.url)`

const feedSelect = `
	SELECT f.id, f.account_id, COALESCE(f.folder_id, 0), COALESCE(fo.name, ''), f.remote_id,
	       f.url, f.site_url, f.title, f.etag, f.last_modified, f.last_fetched_at, f.last_error,
	       (SELECT COUNT(*) FROM items i WHERE i.feed_id = f.id AND i.is_read = 0), f.full_text, f.custom_title
	FROM feeds f LEFT JOIN folders fo ON fo.id = f.folder_id`

func scanFeed(sc scanner) (Feed, error) {
	var f Feed
	var fetched int64
	err := sc.Scan(&f.ID, &f.AccountID, &f.FolderID, &f.FolderName, &f.RemoteID,
		&f.URL, &f.SiteURL, &f.Title, &f.ETag, &f.LastModified, &fetched, &f.LastError,
		&f.UnreadCount, &f.FullText, &f.CustomTitle)
	f.LastFetchedAt = fromUnix(fetched)
	return f, err
}

// AddFeed inserts a feed. It returns ErrFeedExists if the account already has its URL.
func (s *Store) AddFeed(ctx context.Context, f Feed) (Feed, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO feeds (account_id, folder_id, remote_id, url, site_url, title, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		f.AccountID, nullID(f.FolderID), f.RemoteID, f.URL, f.SiteURL, f.Title, time.Now().Unix())
	if isUniqueViolation(err) {
		return f, ErrFeedExists
	}
	if err != nil {
		return f, err
	}
	f.ID, err = res.LastInsertId()
	return f, err
}

// Feeds lists an account's feeds, sorted by folder then title, with unread counts.
func (s *Store) Feeds(ctx context.Context, accountID string) ([]Feed, error) {
	rows, err := s.db.QueryContext(ctx, feedSelect+`
		WHERE f.account_id = ?
		ORDER BY COALESCE(fo.name, '') COLLATE NOCASE,
		         `+displayTitle+` COLLATE NOCASE`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Feed
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) Feed(ctx context.Context, id int64) (Feed, error) {
	f, err := scanFeed(s.db.QueryRowContext(ctx, feedSelect+` WHERE f.id = ?`, id))
	return f, notFound(err)
}

func (s *Store) FeedByURL(ctx context.Context, accountID, url string) (Feed, error) {
	f, err := scanFeed(s.db.QueryRowContext(ctx, feedSelect+` WHERE f.account_id = ? AND f.url = ?`, accountID, url))
	return f, notFound(err)
}

// DeleteFeed removes a feed and all of its items.
func (s *Store) DeleteFeed(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM feeds WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// EditFeed renames a feed and moves it to the named folder. An empty title goes
// back to the publisher's; an empty folder takes it out of any folder.
func (s *Store) EditFeed(ctx context.Context, f Feed, title, folder string) error {
	title = strings.TrimSpace(title)
	if title == f.Title {
		title = "" // not a rename, so keep following the publisher
	}
	folderID, err := s.EnsureFolder(ctx, f.AccountID, folder)
	if err != nil {
		return err
	}
	return s.updateFeed(ctx, `UPDATE feeds SET custom_title = ?, folder_id = ? WHERE id = ?`, title, nullID(folderID), f.ID)
}

// SetFeedFullText sets whether a feed shows extracted full text by default.
func (s *Store) SetFeedFullText(ctx context.Context, feedID int64, on bool) error {
	return s.updateFeed(ctx, `UPDATE feeds SET full_text = ? WHERE id = ?`, boolInt(on), feedID)
}

// updateFeed runs a statement that should change one feed.
func (s *Store) updateFeed(ctx context.Context, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FetchState is the outcome of fetching a feed.
type FetchState struct {
	FetchedAt    time.Time
	Err          error  // on error, only the time and error are recorded
	Title        string // empty leaves the stored value alone
	SiteURL      string // empty leaves the stored value alone
	ETag         string
	LastModified string
}

func (s *Store) RecordFetch(ctx context.Context, feedID int64, st FetchState) error {
	if st.Err != nil {
		_, err := s.db.ExecContext(ctx, `UPDATE feeds SET last_fetched_at = ?, last_error = ? WHERE id = ?`,
			toUnix(st.FetchedAt), st.Err.Error(), feedID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE feeds SET
			title           = CASE WHEN ?1 = '' THEN title ELSE ?1 END,
			site_url        = CASE WHEN ?2 = '' THEN site_url ELSE ?2 END,
			etag            = ?3,
			last_modified   = ?4,
			last_fetched_at = ?5,
			last_error      = ''
		WHERE id = ?6`,
		st.Title, st.SiteURL, st.ETag, st.LastModified, toUnix(st.FetchedAt), feedID)
	return err
}

// FeedCount is how many articles a feed has, of some kind.
type FeedCount struct {
	Title string
	Count int
}

// NewUnread counts unread items added after item afterID in every feed that
// has any, most first.
func (s *Store) NewUnread(ctx context.Context, afterID int64) ([]FeedCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+displayTitle+`, COUNT(*) FROM items i JOIN feeds f ON f.id = i.feed_id
		WHERE i.id > ? AND i.is_read = 0
		GROUP BY f.id ORDER BY COUNT(*) DESC, 1 COLLATE NOCASE`, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedCount
	for rows.Next() {
		var f FeedCount
		if err := rows.Scan(&f.Title, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
