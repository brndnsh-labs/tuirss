-- When an item was last marked read or opened, so that old read items can be
-- cleaned up. Items read before this was recorded count from the upgrade.
ALTER TABLE items ADD COLUMN read_at INTEGER NOT NULL DEFAULT 0;
UPDATE items SET read_at = unixepoch() WHERE is_read = 1;
CREATE INDEX items_cleanup ON items (read_at) WHERE is_read = 1 AND is_starred = 0;

-- Items cleaned up from local feeds. A feed may go on listing an item long
-- after that, which would bring it back as unread.
CREATE TABLE cleaned (
    feed_id INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    guid    TEXT NOT NULL,
    PRIMARY KEY (feed_id, guid)
) WITHOUT ROWID;
