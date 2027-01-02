-- Counting unread and starred items, and bucketing unread ones by day, happens
-- every time an article is read. With these, that only touches indexes, and
-- not the items themselves, which have whole articles in them.
DROP INDEX items_unread;
CREATE INDEX items_unread ON items (feed_id, published_at) WHERE is_read = 0;
CREATE INDEX items_starred_by_feed ON items (feed_id) WHERE is_starred = 1;
