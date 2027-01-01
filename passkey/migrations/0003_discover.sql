-- rastrillo: post-adoption
-- The key that seals the challenges DiscoverBegin hands out, made at the
-- first one. It is here so that every process has the same one, and so that
-- a ceremony goes on over a restart.
CREATE TABLE IF NOT EXISTS passkey_discover_key (
  id  INTEGER PRIMARY KEY CHECK (id = 1),
  key BLOB NOT NULL
);

-- The ones a passkey has answered, until long after they end. They are not
-- in passkey_challenges, where a row is a challenge that can still be used,
-- and where an older version of the app deletes any it is asked about.
-- expires is in seconds, for SQLite's own clock to compare.
CREATE TABLE IF NOT EXISTS passkey_discover_spent (
  challenge TEXT PRIMARY KEY,
  expires   INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS passkey_discover_spent_expires
  ON passkey_discover_spent (expires);
