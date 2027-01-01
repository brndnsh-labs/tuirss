package store

import (
	"context"
	"time"
)

const cleanupBatch = 500 // small enough that the UI's own writes don't wait long

// Cleanup deletes items that were last read before the given time. Unread and
// starred items stay, and so do those with changes the server hasn't got yet.
// It returns how many it deleted.
func (s *Store) Cleanup(ctx context.Context, before time.Time) (int, error) {
	total := 0
	for {
		n, err := s.cleanupSome(ctx, before)
		total += n
		if err != nil || n < cleanupBatch {
			return total, err
		}
	}
}

func (s *Store) cleanupSome(ctx context.Context, before time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM items
		WHERE is_read = 1 AND is_starred = 0 AND read_at < ?
		  AND id NOT IN (SELECT item_id FROM outbox)
		LIMIT ?`, before.Unix(), cleanupBatch)
	if err != nil {
		return 0, err
	}
	var ids []any
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return 0, err
	}
	in := ` IN (` + placeholders(len(ids)) + `)`
	// A server only sends an item again if it's become unread or starred, and
	// then it should come back, so only local feeds need to remember.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO cleaned (feed_id, guid)
		SELECT i.feed_id, i.guid
		FROM items i JOIN feeds f ON f.id = i.feed_id JOIN accounts a ON a.id = f.account_id
		WHERE a.kind = 'local' AND i.id`+in, ids...); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE id`+in, ids...); err != nil {
		return 0, err
	}
	return len(ids), tx.Commit()
}

// Opened notes that a read item was opened again, which puts off its cleanup.
func (s *Store) Opened(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET read_at = ? WHERE id = ? AND is_read = 1`, time.Now().Unix(), id)
	return err
}
