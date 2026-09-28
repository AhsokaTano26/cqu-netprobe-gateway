-- Persist when a probe was last accepted, so "online" survives a restart and
-- "has this probe ever reported?" is answerable from the database alone.
--
-- Nullable, and NULL means "never pushed". The column is deliberately not
-- NOT NULL DEFAULT 0: with a zero sentinel, "the migration ran but this row was
-- not backfilled" and "never pushed" would be the same value, which is the one
-- distinction an automatic deletion has to get right.
ALTER TABLE probes ADD COLUMN last_seen_at INTEGER;

-- Backfill every pre-existing row so none of them can be read as "never pushed"
-- and swept. It is total by construction: created_at is set on every row, so
-- after this statement no row is left NULL regardless of its timestamp. Rows
-- created after this migration start NULL, which is the intended meaning.
--
-- The value is a lie in the sense that these probes may never have pushed — but
-- it is the safe lie. The alternative is deleting a whole fleet on the first
-- sweep after an upgrade, and the plaintext token is unrecoverable by design.
UPDATE probes SET last_seen_at = created_at WHERE last_seen_at IS NULL;
