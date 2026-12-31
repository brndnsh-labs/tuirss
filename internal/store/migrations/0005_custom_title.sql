-- A name the user gave the feed. It's kept apart from title, which every
-- fetch overwrites with the publisher's own.
ALTER TABLE feeds ADD COLUMN custom_title TEXT NOT NULL DEFAULT '';
